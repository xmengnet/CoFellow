package builtin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/diff"
	"os"
	"path/filepath"
	"strings"
)

// ReadTool 读取文件内容并附带行号
// Root 是工作区根目录：模型给的相对路径按它解析，避免落到进程启动目录。
type ReadTool struct{ Root string }

func (t *ReadTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本（并行会话不能共享可写根）。
func (t *ReadTool) CloneWithRoot(root string) any { return &ReadTool{Root: root} }

type ReadInput struct {
	FilePath string `json:"file_path"`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

func (t *ReadTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "read",
		Category:       "代码操作",
		DisplayTitle:   "read",
		Icon:           "file-text",
		Description:    "读取指定路径的文件，附带行号，支持按行分页。图片（PNG/JPG/GIF/WebP）会以视觉内容呈现给你；二进制与设备文件会被拒绝。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{"type": "string", "description": "文件的绝对路径或相对路径"},
				"offset":    map[string]interface{}{"type": "integer", "description": "起始行号（从 1 开始）"},
				"limit":     map[string]interface{}{"type": "integer", "description": "最多读取的行数，默认 2000"},
			},
			"required": []string{"file_path"},
		},
	}
}

// unsupportedBinaryExtensions 是 Read 明确拒绝的二进制后缀，逐字对齐原版
// contracts/src/tools/read.ts 的 UNSUPPORTED_BINARY_EXTENSIONS。
//
// 为什么要有这份名单：这些格式按文本读只会得到乱码，模型既看不懂又白烧上下文，
// 但会误以为「文件已读」，后续基于乱码下判断。图片不算二进制——它们走图片分支。
var unsupportedBinaryExtensions = map[string]bool{
	".7z": true, ".a": true, ".bin": true, ".bz2": true, ".class": true,
	".dll": true, ".dmg": true, ".dylib": true, ".exe": true, ".gz": true,
	".jar": true, ".o": true, ".pyc": true, ".rar": true, ".so": true,
	".tar": true, ".tgz": true, ".wasm": true, ".zip": true,
}

// blockingDevicePaths 是拒绝读取的设备/进程文件，对齐原版 BLOCKING_DEVICE_PATHS。
//
// 读 /dev/zero、/dev/urandom 会一直吐字节直到把内存读爆，
// 读 /dev/stdin 之类的会挂住当前工具调用。
var blockingDevicePaths = map[string]bool{
	"/dev/console": true, "/dev/fd/0": true, "/dev/fd/1": true, "/dev/fd/2": true,
	"/dev/full": true, "/dev/random": true, "/dev/stderr": true, "/dev/stdin": true,
	"/dev/stdout": true, "/dev/tty": true, "/dev/urandom": true, "/dev/zero": true,
}

func (t *ReadTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input ReadInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid read input: %w", err)
	}
	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}
	input.FilePath = tools.ResolvePath(t.Root, input.FilePath)

	// 预检必须发生在 stat 之前：设备文件 stat 能过，读起来却没有尽头。
	lowerPath := strings.ToLower(input.FilePath)
	if ext := strings.ToLower(filepath.Ext(lowerPath)); ext != "" && unsupportedBinaryExtensions[ext] {
		return "", fmt.Errorf("this tool cannot read binary files: the file appears to be a binary %s file. "+
			"Use a skill for this file type if one is available, or a shell command or script that can read the format", ext)
	}
	if blockingDevicePaths[lowerPath] {
		return "", fmt.Errorf("cannot read %q: this path names a device or process file that this tool does not read", input.FilePath)
	}

	info, err := os.Stat(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("cannot read file %q: %w", input.FilePath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a regular file", input.FilePath)
	}

	// 图片分支（对齐原版 read.ts 的 inferImageMimeFromPath → readImageFile）：
	// 工具本身仍只返回文本摘要，图片通过产物侧通道交给内核回灌成合成 user 消息。
	// 这样既满足「OpenAI tool 角色只收字符串」的兼容矩阵，模型也能真的看到图。
	if mediaType := tools.ReadImageMediaType(input.FilePath); mediaType != "" {
		return t.readImage(ctx, input.FilePath, mediaType)
	}

	offset := input.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 2000
	}

	// 同视图 + 文件未变时不再吐一遍全文（对齐原版 read.ts 的 ReadFileState）。
	//
	// 为什么这条对「死循环」是决定性的：上下文压缩把早期 tool_result 清掉之后，
	// 模型会重读同一批文件；若每次重读都返回几千 token 的正文，历史立刻又被顶回
	// 阈值以上，再次被压缩——读、压、再读无限循环。短路必须发生在读盘之前，
	// 省的不只是 token，还有重复解析的 CPU。
	//
	// 作用域由 ctx 决定（会话 + 子智能体）；没有作用域时状态为 nil，走旧行为。
	readState := tools.ReadFileStateFromContext(ctx)
	scope := tools.ReadFileStateScope(ctx)
	size, modUnixNano := info.Size(), info.ModTime().UnixNano()
	if readState.Match(scope, input.FilePath, offset, limit, size, modUnixNano) {
		return tools.ReadFileUnchangedStub, nil
	}

	file, err := os.Open(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("failed to open file %q: %w", input.FilePath, err)
	}
	defer file.Close()

	// 内容嗅探：扩展名不在黑名单里也可能是二进制（无后缀的可执行文件、
	// .dat、模型刚生成的中间产物）。对齐原版 fs 适配器的 looksBinary：
	// 文件头出现 NUL 就当二进制拒绝，比让模型读一屏乱码更省上下文。
	head := make([]byte, 512)
	n, _ := io.ReadFull(file, head)
	if n > 0 && bytes.IndexByte(head[:n], 0x00) >= 0 {
		return "", fmt.Errorf("this tool cannot read binary files: %q contains NUL bytes and is not text. "+
			"Use a shell command or script that can read the format", input.FilePath)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("failed to rewind file %q: %w", input.FilePath, err)
	}

	scanner := bufio.NewScanner(file)
	// 允许单行大文本 (最长 1MB)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	var sb strings.Builder
	currentLine := 0
	collected := 0

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		currentLine++
		if currentLine < offset {
			continue
		}
		if collected >= limit {
			break
		}

		sb.WriteString(fmt.Sprintf("%6d\t%s\n", currentLine, scanner.Text()))
		collected++
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return "", fmt.Errorf("error reading %q: %w", input.FilePath, err)
	}

	// 只有真实落盘读取后才记录视图：短路分支不能刷新指纹，否则文件在下一次
	// 读取前被外部改动时，mtime/size 变化才是唯一的判据。
	readState.Record(scope, input.FilePath, offset, limit, size, modUnixNano)
	return sb.String(), nil
}

// readImage 处理图片读取：压到模型预算内、登记产物、返回文字摘要。
//
// 为什么要返回文字而不是直接返回图片块：Tool.Execute 的契约是 string
// （见 docs/kernel/tool-artifacts-and-browser-spec.md §1），图片走产物侧通道，
// 由 loop.appendToolBatch 拼成 Synthetic user 消息回灌。模型因此仍能「看到」图，
// 而 OpenAI-compatible 中转不会因为 tool 角色带图而 400。
//
// 摘要里刻意写上尺寸与压缩策略：模型需要据此判断「我看到的图是缩过的」，
// 否则会在像素级问题上给出过度自信的结论（例如把 2000px 缩放当成原图）。
func (t *ReadTool) readImage(ctx context.Context, path, declaredMediaType string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("cannot read image %q: %w", path, err)
	}

	prepared, err := tools.PrepareImageForModel(ctx, raw, declaredMediaType)
	if err != nil {
		return "", fmt.Errorf("cannot read image %q: %w", path, err)
	}

	name := filepath.Base(path)
	artifact, artifactErr := tools.SaveToolImage(ctx, prepared.Data, prepared.MediaType, name)
	if artifactErr == nil {
		label := fmt.Sprintf("读取图片 · %dx%d", prepared.Width, prepared.Height)
		artifact.Label = label
		tools.AddArtifact(ctx, artifact)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "已读取图片：%s\n", path)
	fmt.Fprintf(&sb, "格式：%s · 尺寸：%dx%d · 大小：%s",
		prepared.MediaType, prepared.Width, prepared.Height, formatBytes(prepared.TransformedSize))
	if prepared.Resized || prepared.Compressed {
		fmt.Fprintf(&sb, "（原图 %dx%d / %s，已按模型预算压缩）",
			prepared.OriginalWidth, prepared.OriginalHeight, formatBytes(prepared.OriginalSize))
	}
	if prepared.Strategy != "" && prepared.Strategy != "original" {
		fmt.Fprintf(&sb, "\n压缩策略：%s", prepared.Strategy)
	}
	// 非视觉模型收不到回灌的图片：必须说清楚，否则模型会凭「已读取图片」
	// 编造画面内容。这是「不知道就承认」的硬要求，不是可选提示。
	if supported, known := tools.VisionFromContext(ctx); known && !supported {
		fmt.Fprintf(&sb, "\n注意：当前模型不支持图片输入，你看不到这张图的内容。"+
			"只能根据上面的大小/尺寸信息作答；涉及画面细节时请让用户改用支持视觉的模型，"+
			"或改用能输出文字的替代方式（例如 OCR/命令行工具）。")
	} else if artifactErr != nil {
		// 落盘失败不影响模型看图（回灌走的是产物路径），但必须说明，
		// 否则会话里没有缩略图、用户无法重看，而模型以为一切正常。
		fmt.Fprintf(&sb, "\n注意：图片未能保存为会话产物（%v），本会话中无法再次预览。", artifactErr)
	}
	return sb.String(), nil
}

// formatBytes 把字节数格式化为紧凑展示。
func formatBytes(size int) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

// WriteTool 全量原子写入文件
// Root 是工作区根目录：模型给的相对路径按它解析。
type WriteTool struct{ Root string }

func (t *WriteTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *WriteTool) CloneWithRoot(root string) any { return &WriteTool{Root: root} }

type WriteInput struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

func (t *WriteTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "write",
		Category:       "代码操作",
		DisplayTitle:   "write",
		Icon:           "file-plus",
		Description:    "全量写入文件内容。若目录不存在将自动创建；采用临时文件重命名实现原子写入。",
		ReadOnly:       false,
		Destructive:    true,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{"type": "string", "description": "写入的目标文件路径"},
				"content":   map[string]interface{}{"type": "string", "description": "要写入的完整文本内容"},
			},
			"required": []string{"file_path", "content"},
		},
	}
}

func (t *WriteTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input WriteInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid write input: %w", err)
	}
	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}
	input.FilePath = tools.ResolvePath(t.Root, input.FilePath)

	// 写前镜像：撤销依赖它还原到本轮开始前的状态（未配置 sink 时是空操作）。
	tools.CapturePreImage(ctx, input.FilePath)

	dir := filepath.Dir(input.FilePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory %q: %w", dir, err)
	}

	// 写入临时文件后原子重命名
	tmpFile, err := os.CreateTemp(dir, ".zcode-write-tmp-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName) // 若未重命名成功则自动清理

	if _, err := tmpFile.WriteString(input.Content); err != nil {
		tmpFile.Close()
		return "", fmt.Errorf("failed to write content to temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}

	if err := os.Rename(tmpName, input.FilePath); err != nil {
		return "", fmt.Errorf("failed to atomicaly rename %q to %q: %w", tmpName, input.FilePath, err)
	}

	// 本进程改写了这个文件：丢掉它的读取记录，下一次 read 必须重新落全文。
	// Edit 走的是同一个 WriteTool，因此不需要重复调用。
	tools.ForgetReadFileState(ctx, input.FilePath)

	return fmt.Sprintf("File successfully written to %s (%d bytes)", input.FilePath, len(input.Content)), nil
}

// EditTool 严格唯一匹配替换
// Root 是工作区根目录：模型给的相对路径按它解析。
type EditTool struct{ Root string }

func (t *EditTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *EditTool) CloneWithRoot(root string) any { return &EditTool{Root: root} }

type EditInput struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
}

func (t *EditTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "edit",
		Category:       "代码操作",
		DisplayTitle:   "edit",
		Icon:           "file-pen",
		Description:    "精确替换文件中的特定文本段落。old_string 必须在文件中全局唯一匹配，否则报错拒绝。",
		ReadOnly:       false,
		Destructive:    false,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path":   map[string]interface{}{"type": "string", "description": "目标文件路径"},
				"old_string":  map[string]interface{}{"type": "string", "description": "被替换的原文本（必须完全精确匹配）"},
				"new_string":  map[string]interface{}{"type": "string", "description": "替换后的新文本"},
				"replace_all": map[string]interface{}{"type": "boolean", "description": "是否替换所有出现的旧字符串，默认 false"},
			},
			"required": []string{"file_path", "old_string", "new_string"},
		},
	}
}

func (t *EditTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input EditInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid edit input: %w", err)
	}
	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}
	if input.OldString == "" {
		return "", fmt.Errorf("old_string cannot be empty")
	}
	if input.OldString == input.NewString {
		return "", fmt.Errorf("new_string is identical to old_string; no edit performed")
	}
	input.FilePath = tools.ResolvePath(t.Root, input.FilePath)

	contentBytes, err := os.ReadFile(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file %q for editing: %w", input.FilePath, err)
	}
	content := string(contentBytes)

	count := strings.Count(content, input.OldString)
	if count == 0 {
		return "", fmt.Errorf("old_string not found in %s; ensure exact character and whitespace match", input.FilePath)
	}
	if !input.ReplaceAll && count > 1 {
		return "", fmt.Errorf("old_string appears %d times in %s; edit requires uniqueness. Provide more surrounding context lines or set replace_all=true", count, input.FilePath)
	}

	var newContent string
	if input.ReplaceAll {
		newContent = strings.ReplaceAll(content, input.OldString, input.NewString)
	} else {
		newContent = strings.Replace(content, input.OldString, input.NewString, 1)
	}

	// 原子写入
	writeTool := &WriteTool{}
	writePayload, _ := json.Marshal(WriteInput{
		FilePath: input.FilePath,
		Content:  newContent,
	})
	if _, err := writeTool.Execute(ctx, writePayload); err != nil {
		return "", err
	}

	diffText, _ := diff.ComputeUnified(input.FilePath, input.FilePath, content, newContent, 2)
	return fmt.Sprintf("Successfully edited %s (replaced %d occurrence(s)):\n%s", input.FilePath, count, diffText), nil
}
