package webapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/composer"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
)

// 移动端没有桌面 UI 的发送侧展开，因此 webapi 在提交前完成同样的语义：
//   - `/name`、`$name` 展开成技能/插件命令正文；
//   - `@path` 读取工作区文件并转成内容块；
//   - displayText 始终保留用户原文，消息气泡不展示展开后的模板。

const (
	composerMaxAttachments = 10
	composerMaxImageBytes  = 8 << 20   // 8MB
	composerMaxTextBytes   = 256 << 10 // 256KB
)

// prepareComposerImage 把上传/提及的图片压到模型预算内（对齐原版 prepareImageDataUrl）。
//
// 与桌面附件同一套预算：只限尺寸（最长边 2000）与字节数（5MB base64），不查 token。
// 压缩发生在消息落盘之前，压缩后的字节才是之后每轮真正重传的内容。
func prepareComposerImage(raw []byte, mediaType string) ([]byte, string, error) {
	prepared, err := tools.PrepareImageForModelWithBudget(context.Background(), raw, mediaType, tools.AttachmentImageBudget())
	if err != nil {
		return nil, "", err
	}
	return prepared.Data, prepared.MediaType, nil
}

// composerAppCommands 是必须由客户端执行的本地命令；服务端没有 UI 可操作，
// 收到时直接报错，避免把 `/new` 当成正文发给模型。
var composerAppCommands = map[string]bool{
	"new":      true,
	"model":    true,
	"settings": true,
	"skills":   true,
	"stop":     true,
	"clear":    true,
	"compact":  true,
	"side":     true,
	"btw":      true,
}

var (
	errComposerAppCommand    = errors.New("app command must run on the client")
	errComposerSkillDisabled = errors.New("skill is disabled")
)

// startsComposerTrigger 只做首字符判断，避免普通消息也去加载技能/插件目录。
func startsComposerTrigger(prompt string) bool {
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return false
	}
	runes := []rune(fields[0])
	if len(runes) == 0 {
		return false
	}
	switch runes[0] {
	case '/', '$', '¥', '￥':
		return true
	}
	return false
}

// expandComposerPrompt 展开首个 field 的 / 命令、$ 技能或插件命令。
//
// 返回的 error 只有两种业务拒绝：本地 app 命令与已停用技能；未知命令/技能
// 保持原文发送（与桌面 resolveSlashPrompt 一致）。
func expandComposerPrompt(
	prompt string,
	skillList []*skills.Skill,
	commands []plugin.ProjectedCommand,
) (string, error) {
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return prompt, nil
	}
	first := fields[0]
	runes := []rune(first)
	if len(runes) == 0 {
		return prompt, nil
	}
	switch runes[0] {
	case '/', '$', '¥', '￥':
	default:
		return prompt, nil
	}

	name := strings.TrimLeft(first, "/$¥￥")
	if name == "" {
		return prompt, nil
	}
	args := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(prompt), first))

	if runes[0] == '/' && composerAppCommands[strings.ToLower(name)] {
		return "", fmt.Errorf("%w: /%s", errComposerAppCommand, name)
	}

	for _, skill := range skillList {
		if skill == nil || !strings.EqualFold(skill.Name, name) {
			continue
		}
		if !skill.Enabled {
			return "", fmt.Errorf("%w: %s", errComposerSkillDisabled, skill.Name)
		}
		// 与桌面 resolveSlashPrompt 使用同一模板，保证两端发给模型的提示一致。
		return fmt.Sprintf(
			"Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
			skill.Name, skill.Path, args, skill.Content,
		), nil
	}

	// `$` / ¥ / ￥ 只找技能；找不到按普通文本发送。
	if runes[0] != '/' {
		return prompt, nil
	}

	for _, cmd := range commands {
		cmdName := cmd.FullName
		if cmdName == "" {
			cmdName = cmd.Name
		}
		if !strings.EqualFold(cmdName, name) {
			continue
		}
		text := cmd.Prompt
		args = strings.TrimSpace(args)
		if strings.Contains(text, "$ARGUMENTS") {
			text = strings.ReplaceAll(text, "$ARGUMENTS", args)
		} else if args != "" {
			text += "\n\nArguments: " + args
		}
		if strings.TrimSpace(text) == "" {
			text = "Run the plugin command /" + cmdName + "."
		}
		return text, nil
	}

	return prompt, nil
}

// isTextMime 判断 MIME 是否文本类；未知扩展名靠内容探测兜底。
func isTextMime(mediaType string) bool {
	m := strings.ToLower(strings.TrimSpace(mediaType))
	if strings.HasPrefix(m, "text/") {
		return true
	}
	for _, marker := range []string{"json", "xml", "yaml", "javascript", "x-sh"} {
		if strings.Contains(m, marker) {
			return true
		}
	}
	return false
}

// composerMentionAttachment 是 @ 提及解析出的一个工作区文件。
type composerMentionAttachment struct {
	Name     string
	MimeType string
	Path     string
	Size     int64
	Text     string
	DataURL  string
}

// resolveComposerMentions 读取 @ 提及的文件；目录/越界/超限/失败一律跳过，
// 原始 @path 文本仍保留在提示词里（与桌面 attachmentsFromMentions 一致）。
func resolveComposerMentions(workspace, prompt string) []composerMentionAttachment {
	root := strings.TrimSpace(workspace)
	if root == "" {
		root = "."
	}
	seen := make(map[string]bool)
	out := make([]composerMentionAttachment, 0, 4)
	for _, rel := range composer.MentionPaths(prompt) {
		if len(out) >= composerMaxAttachments {
			break
		}
		abs, err := resolveSafePathUnder(root, rel)
		if err != nil || seen[abs] {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() {
			continue
		}
		seen[abs] = true

		item := composerMentionAttachment{
			Name:     filepath.Base(abs),
			MimeType: mime.TypeByExtension(strings.ToLower(filepath.Ext(abs))),
			Path:     abs,
			Size:     info.Size(),
		}

		if strings.HasPrefix(strings.ToLower(item.MimeType), "image/") {
			if info.Size() > composerMaxImageBytes {
				continue
			}
			data, err := os.ReadFile(abs)
			if err != nil {
				continue
			}
			if item.MimeType == "" {
				item.MimeType = http.DetectContentType(data)
			}
			data, item.MimeType, err = prepareComposerImage(data, item.MimeType)
			if err != nil {
				continue
			}
			item.DataURL = "data:" + item.MimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
			out = append(out, item)
			continue
		}

		// 文本文件内联正文；含 NUL 或内容探测为二进制时只保留路径。
		if info.Size() <= composerMaxTextBytes {
			data, err := os.ReadFile(abs)
			if err == nil && !bytes.Contains(data, []byte{0x00}) {
				detected := http.DetectContentType(data)
				if isTextMime(item.MimeType) || isTextMime(detected) {
					if item.MimeType == "" {
						item.MimeType = detected
					}
					item.Text = string(data)
					out = append(out, item)
					continue
				}
			}
		}
		if item.MimeType == "" {
			item.MimeType = "application/octet-stream"
		}
		out = append(out, item)
	}
	return out
}

// buildComposerContent 把展开后的文本、上传附件与 @ 提及文件拼成一条用户消息。
//
// 上传附件保持原有语义（图片内嵌 DataURL、其它保留路径）；@ 提及的文本文件
// 额外带上 Text，模型侧会渲染成 <file> 正文，而不是只看到一个路径。
func buildComposerContent(
	text string,
	uploaded []AttachmentMeta,
	mentions []composerMentionAttachment,
) types.ModelMessageContent {
	if len(uploaded) == 0 && len(mentions) == 0 {
		return types.NewTextContent(text)
	}

	blocks := make([]types.ContentBlock, 0, len(uploaded)+len(mentions)+1)
	if strings.TrimSpace(text) != "" {
		blocks = append(blocks, types.ContentBlock{Type: types.BlockText, Text: text})
	}

	seen := make(map[string]bool)
	for _, a := range uploaded {
		if a.Path != "" && seen[a.Path] {
			continue
		}
		if a.Path != "" {
			seen[a.Path] = true
		}
		if strings.HasPrefix(strings.ToLower(a.MimeType), "image/") {
			block := types.ContentBlock{
				Type:      types.BlockImage,
				MediaType: a.MimeType,
				Name:      a.Name,
				URI:       a.Path,
			}
			inlined := false
			if a.Path != "" {
				// 上限从 4MB 提到 composerMaxImageBytes（8MB）：压缩会把图缩到
				// 模型预算内，没必要在入口就按未压缩体积拒掉 4–8MB 的截图。
				if data, err := os.ReadFile(a.Path); err == nil && len(data) <= composerMaxImageBytes {
					if prepared, preparedType, perr := prepareComposerImage(data, a.MimeType); perr == nil {
						block.MediaType = preparedType
						block.DataURL = fmt.Sprintf("data:%s;base64,%s", preparedType, base64.StdEncoding.EncodeToString(prepared))
						inlined = true
					}
				}
			}
			if !inlined {
				// 解不开或读不到的图不能以空 data URL 发给模型：降级成文本占位
				// （对齐原版 resolvedPlaceholderAttachment），否则整条请求会被上游拒收。
				block = types.ContentBlock{
					Type: types.BlockText,
					Text: fmt.Sprintf("[Attached %s: %s]（图片无法内联，已省略）", a.MimeType, a.Name),
				}
			}
			blocks = append(blocks, block)
			continue
		}
		blocks = append(blocks, types.ContentBlock{
			Type:      types.BlockFile,
			MediaType: a.MimeType,
			Name:      a.Name,
			URI:       a.Path,
		})
	}

	for _, m := range mentions {
		if seen[m.Path] {
			continue
		}
		seen[m.Path] = true
		if m.DataURL != "" {
			blocks = append(blocks, types.ContentBlock{
				Type:      types.BlockImage,
				MediaType: m.MimeType,
				Name:      m.Name,
				URI:       m.Path,
				DataURL:   m.DataURL,
			})
			continue
		}
		blocks = append(blocks, types.ContentBlock{
			Type:      types.BlockFile,
			MediaType: m.MimeType,
			Name:      m.Name,
			URI:       m.Path,
			Text:      m.Text,
		})
	}

	if len(blocks) == 0 {
		return types.NewTextContent(text)
	}
	return types.ModelMessageContent{IsText: false, Blocks: blocks}
}
