package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件实现「压缩后把最近读过的文件补回上下文」。
//
// 对齐原版 ZCode 的 runtime/helpers/compact-post-reminders.ts。为什么需要：
// 摘要压缩会把读过的文件内容折进一段文字，模型因此拿不到行号级的原文——
// 它最常见的反应是「那我再读一遍」。补回直接掐掉这个反应：压缩后的第一次
// 请求里就已经带着最近几个文件的当前内容。
//
// 与 Read 去重的关系（两条防线必须配套）：
//   - 补回保证「压缩后模型手里有正文」；
//   - 去重保证「模型重读时被告知去看那份正文」。
// 少了补回，去重会撒谎（说未变更，但正文根本不在请求里）；
// 少了去重，补回的内容会被下一轮重读顶出预算，再次触发压缩。
//
// 与原版的差异（有意）：
//   - 原版把补回做成 attachment entry 插在摘要之后、保留段之前；Go 的历史是
//     扁平 []ModelMessage，这里用两条 RoleUser synthetic 消息表达同一位置，
//     Synthetic 保证它不进 UI、不被 hydrate 当成用户气泡渲染。
//   - 原版会跳过被权限 deny 的文件；这里从简：读盘失败或超过 token 上限就
//     退回「引用提示」而不阻断压缩（压缩不能因为一个文件不可读而失败）。

const (
	// postCompactMaxFiles 是最多补回的文件数（对齐原版 POST_COMPACT_MAX_FILES）。
	// 取 5 的理由与原版一致：够覆盖一轮探索的工作集，又不至于把刚腾出来的
	// 预算立刻吃回去。
	postCompactMaxFiles = 5
	// postCompactMaxFileTokens 是单文件补回上限（对齐 POST_COMPACT_MAX_FILE_TOKENS）。
	// 超过它只补一条引用提示：一份大文件补进来等于没压缩。
	postCompactMaxFileTokens = 5000
	// postCompactMaxTotalTokens 是补回总量上限（对齐 POST_COMPACT_MAX_TOTAL_TOKENS）。
	postCompactMaxTotalTokens = 50000
	// readRestoreDefaultOffset / Limit 是 Read 工具的默认视图。
	//
	// 必须与 internal/tools/builtin/files.go 的 ReadTool.Execute 保持一致：
	// 补回之后记录的就是这个视图，模型的「整份文件重读」必须落在同一视图上
	// 才能命中 unchanged 短路。改 Read 的默认值时要同步这里。
	readRestoreDefaultOffset = 1
	readRestoreDefaultLimit  = 2000
)

// postCompactRestore 把最近读过的文件补回压缩后的消息尾部。
//
// history 是**压缩后**的消息（prefix + 摘要 + 保留段），返回值是插入了补回
// 内容的完整历史。state 里只会保留真正补进上下文的文件记录——其余作废，
// 否则下一次 Read 会被告知「未变更」，而那份正文并不在请求里。
func (l *TurnLoop) postCompactRestore(ctx context.Context, history []types.ModelMessage) []types.ModelMessage {
	paths := tools.RecentReadPaths(ctx)
	if len(paths) == 0 {
		return history
	}

	// 保留段里已经带着正文的文件不用补：模型此刻就能看到，补回去纯属重复。
	kept := preservedReadPaths(history)
	workDir := l.workspacePathSnapshot()

	var (
		entries  []types.ModelMessage
		restored []tools.ReadFileStateEntry
		total    int
	)
	for _, path := range paths {
		if len(restored) >= postCompactMaxFiles {
			break
		}
		if kept[path] {
			continue
		}
		content, size, modUnixNano, err := readFileForRestore(path, workDir)
		if err != nil || content == "" {
			// 文件被删/不可读：跳过，不占名额，也不写记录。
			continue
		}
		tokens := corecontext.EstimateStringTokens(content)
		if tokens > postCompactMaxFileTokens {
			// 太大的文件只给引用提示（对齐原版 compactFileReferenceEntry）。
			entries = append(entries, postCompactNote(fmt.Sprintf(
				"Note: %s was read before the last conversation was summarized, "+
					"but the contents are too large to include. Use Read tool if you need to access it.", path,
			)))
			continue
		}
		if total+tokens > postCompactMaxTotalTokens {
			continue
		}
		total += tokens
		entries = append(entries,
			postCompactNote(fmt.Sprintf("Called the Read tool with the following input: {\"file_path\":%q}", path)),
			postCompactNote("Result of calling the Read tool:\n"+content),
		)
		restored = append(restored, tools.ReadFileStateEntry{
			Path: path,
			// 视图必须与「模型接下来会怎么读」对齐，否则去重永远不命中。
			// Read 的默认值就是 offset=1 / limit=2000（见 ReadTool.Execute），
			// 补回的是整份文件，记成同一个视图才能在模型重读时短路。
			Offset:      readRestoreDefaultOffset,
			Limit:       readRestoreDefaultLimit,
			Size:        size,
			ModUnixNano: modUnixNano,
		})
	}

	// 状态表只保留这次真正补进来的文件：它们是模型此刻确实能看到正文的那些。
	tools.RestoreReadFileState(ctx, restored)
	if len(entries) == 0 {
		return history
	}
	return append(history, entries...)
}

// postCompactNote 构造一条模型可见、UI 不可见的补回消息。
//
// 用 RoleUser + Synthetic：RoleSystem 会被 Anthropic 适配器提升到请求顶层
// system 字段，位置语义丢失；Synthetic 保证 hydrate 不把它当用户气泡渲染。
func postCompactNote(text string) types.ModelMessage {
	return types.ModelMessage{
		Role:      types.RoleUser,
		Content:   types.NewTextContent(text),
		Synthetic: true,
	}
}

// preservedReadPaths 收集压缩保留段里仍有正文的 Read 目标。
//
// 对齐原版 collectPreservedReadPaths：只认「Read 调用的结果还在保留段里」，
// 且结果不是 unchanged 短路（那种结果只指向一段已被摘要的旧内容，不算）。
func preservedReadPaths(history []types.ModelMessage) map[string]bool {
	// 先找出被 unchanged 短路过的调用 ID：它们没有正文，不能算「保留段里有」。
	unchanged := make(map[string]bool)
	for _, m := range history {
		if m.Role == types.RoleTool && strings.TrimSpace(m.Content.Text) == tools.ReadFileUnchangedStub {
			unchanged[m.ToolCallID] = true
		}
	}
	paths := make(map[string]bool)
	for _, m := range history {
		if m.Role != types.RoleAssistant {
			continue
		}
		for _, tc := range m.ToolCalls {
			if !strings.EqualFold(tc.Name, "read") || unchanged[tc.ID] {
				continue
			}
			if p := readCallFilePath(tc.Input); p != "" {
				paths[p] = true
			}
		}
	}
	return paths
}

// readCallFilePath 从 Read 的入参里取 file_path。
//
// 用 JSON 反序列化而不是字符串切分：入参可能带换行、多余空格或以
// offset 开头，手写扫描很容易把路径切歪（切歪的后果是把错误路径补回给模型）。
func readCallFilePath(input []byte) string {
	if len(input) == 0 {
		return ""
	}
	var payload struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(input, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.FilePath)
}

// readFileForRestore 读一份文件的当前内容（补回用）。
//
// 返回 size / mtime 是为了让状态表记下与新内容匹配的指纹：
// 模型随后 Read 同一文件时才会正确地命中「未变更」而不是重新吐一遍。
func readFileForRestore(path, workDir string) (content string, size, modUnixNano int64, err error) {
	resolved := path
	if !filepath.IsAbs(resolved) && workDir != "" {
		resolved = filepath.Join(workDir, resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() {
		return "", 0, 0, fmt.Errorf("not a readable file")
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return "", 0, 0, err
	}
	return addLineNumbers(string(raw)), info.Size(), info.ModTime().UnixNano(), nil
}

// addLineNumbers 把正文渲染成 cat -n 形态（与 Read 工具输出同构）。
//
// 必须同构：补回的意义是「模型不必再读一次」，如果格式与 Read 结果不同，
// 模型会把它当成另一份材料，反而更想去读原文件。
func addLineNumbers(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	var sb strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&sb, "%6d\t%s\n", i+1, line)
	}
	return sb.String()
}

// workspacePathSnapshot 取当前工作区路径（补回时解析相对路径）。
func (l *TurnLoop) workspacePathSnapshot() string {
	l.stateMu.RLock()
	defer l.stateMu.RUnlock()
	return l.opts.WorkspacePath
}
