package host

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"

	"liyp.cc/cofellow/internal/config"
)

// loginIO 让登录流程可测：输入、输出、密钥读取都可注入。
//
// reader 只建一次：每次 promptLine 都新建 bufio.Reader 会把管道里
// 后续几行一起吞进缓冲区，下一次读就永远等不到数据。
type loginIO struct {
	reader *bufio.Reader
	out    io.Writer
	// readSecret 读一行不回显的输入。传入同一个 reader 是为了让
	// 「管道/粘贴」场景能复用已缓冲的数据（见 readSecretFromTerminal）。
	readSecret func(prompt string, r *bufio.Reader) (string, error)
}

// newLoginIO 构造登录输入输出。
func newLoginIO(in io.Reader, out io.Writer, readSecret func(string, *bufio.Reader) (string, error)) loginIO {
	return loginIO{reader: bufio.NewReader(in), out: out, readSecret: readSecret}
}

// runLogin 是 `cofellow-acp --login` 的实现：在终端里配置供应商与 API Key。
//
// 为什么是终端流程而不是协议流程：CoFellow 是本地 Agent，没有账号体系，
// 「登录」的实质是把模型凭据写进本机配置。ACP 的 terminal 认证方式正好
// 对应这个语义——客户端另起一个交互进程，退出码 0 表示成功。
// Login 是 `--login` 的实现：在终端里配置供应商与 API Key。
func Login(in io.Reader, out io.Writer, readSecret func(string, *bufio.Reader) (string, error)) error {
	return runLogin(newLoginIO(in, out, readSecret))
}

func runLogin(lio loginIO) error {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		// 配置损坏时从默认值重建：登录的目的就是修好它。
		cfg = config.DefaultConfig()
	}

	fmt.Fprintln(lio.out, "CoFellow 登录")
	fmt.Fprintln(lio.out, "==============")
	if state, accounts := describeAuth(cfg); state != "" {
		fmt.Fprintf(lio.out, "当前状态：%s", state)
		if len(accounts) > 0 {
			fmt.Fprintf(lio.out, "（%s）", accounts[0])
		}
		fmt.Fprintln(lio.out)
	}
	fmt.Fprintln(lio.out)

	providers := loginProviders(cfg)
	if len(providers) == 0 {
		return fmt.Errorf("没有可用的供应商目录")
	}

	fmt.Fprintln(lio.out, "可用供应商：")
	for i, p := range providers {
		fmt.Fprintf(lio.out, "  %d) %s  %s\n", i+1, p.Name, p.BaseURL)
	}
	fmt.Fprintf(lio.out, "  0) 自定义（手填 Base URL）\n")

	choice, err := promptIndex(lio, fmt.Sprintf("选择供应商 [1-%d]: ", len(providers)), len(providers))
	if err != nil {
		return err
	}

	var provider config.ProviderConfig
	if choice == 0 {
		provider, err = promptCustomProvider(lio)
		if err != nil {
			return err
		}
	} else {
		provider = providers[choice-1]
	}

	// 本地端点（ollama 等）不需要密钥。
	if !isLocalEndpoint(provider.BaseURL) {
		key, kerr := lio.readSecret("API Key: ", lio.reader)
		if kerr != nil {
			return fmt.Errorf("读取 API Key 失败：%w", kerr)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return fmt.Errorf("API Key 不能为空")
		}
		provider.APIKey = key
	}

	models := provider.EnabledModels()
	if len(models) == 0 {
		return fmt.Errorf("供应商 %s 没有可用的对话模型", provider.Name)
	}
	modelIdx := 0
	if len(models) > 1 {
		fmt.Fprintln(lio.out, "\n可用模型：")
		for i, m := range models {
			fmt.Fprintf(lio.out, "  %d) %s\n", i+1, m.ID)
		}
		modelIdx, err = promptIndex(lio, fmt.Sprintf("选择模型 [1-%d]: ", len(models)), len(models))
		if err != nil {
			return err
		}
		modelIdx--
	}
	model := models[modelIdx]

	cfg.UpsertProvider(provider)
	cfg.Selection = config.Selection{
		ProviderID: provider.ID,
		ModelID:    model.ID,
	}
	if err := config.SaveConfig(cfg); err != nil {
		return fmt.Errorf("保存配置失败：%w", err)
	}

	fmt.Fprintf(lio.out, "\n✅ 已保存：%s / %s\n", provider.Name, model.ID)
	fmt.Fprintln(lio.out, "现在可以回到编辑器继续使用 CoFellow。")
	return nil
}

// loginProviders 返回可选的供应商：已配置的在前，内置目录补齐在后。
func loginProviders(cfg *config.AppConfig) []config.ProviderConfig {
	seen := make(map[string]bool, len(cfg.Providers))
	out := make([]config.ProviderConfig, 0, len(cfg.Providers))
	for _, p := range cfg.Providers {
		if p.Disabled || len(p.EnabledModels()) == 0 {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	for _, p := range config.DefaultProviders() {
		if seen[p.ID] || len(p.EnabledModels()) == 0 {
			continue
		}
		out = append(out, p)
	}
	return out
}

// promptCustomProvider 手填一个 OpenAI 兼容端点。
func promptCustomProvider(lio loginIO) (config.ProviderConfig, error) {
	baseURL, err := promptLine(lio, "Base URL（如 https://api.example.com/v1）: ")
	if err != nil {
		return config.ProviderConfig{}, err
	}
	if baseURL == "" {
		return config.ProviderConfig{}, fmt.Errorf("Base URL 不能为空")
	}
	modelID, err := promptLine(lio, "模型 ID（如 gpt-4o）: ")
	if err != nil {
		return config.ProviderConfig{}, err
	}
	if modelID == "" {
		return config.ProviderConfig{}, fmt.Errorf("模型 ID 不能为空")
	}
	name, err := promptLine(lio, "供应商名称（可留空）: ")
	if err != nil {
		return config.ProviderConfig{}, err
	}
	if name == "" {
		name = "自定义"
	}
	return config.ProviderConfig{
		ID:       "custom-" + sanitizeID(baseURL),
		Name:     name,
		BaseURL:  baseURL,
		Protocol: config.ProtocolOpenAI,
		Models:   []config.ModelSpec{{ID: modelID, SupportsTools: true}},
	}, nil
}

// promptIndex 读一个 0..max 的序号。空输入返回 1（第一个）。
func promptIndex(lio loginIO, prompt string, max int) (int, error) {
	line, err := promptLine(lio, prompt)
	if err != nil {
		return 0, err
	}
	if line == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 0 || n > max {
		return 0, fmt.Errorf("请输入 0-%d 之间的数字", max)
	}
	return n, nil
}

// promptLine 读一行并去掉首尾空白。
func promptLine(lio loginIO, prompt string) (string, error) {
	fmt.Fprint(lio.out, prompt)
	line, err := lio.reader.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// describeAuth 给登录界面用的当前状态描述。
func describeAuth(cfg *config.AppConfig) (string, []string) {
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		return "未配置模型", nil
	}
	label := resolved.ModelName
	if p, found := cfg.FindProvider(resolved.ProviderID); found && p.Name != "" {
		label = p.Name + " / " + resolved.ModelName
	}
	if strings.TrimSpace(resolved.APIKey) == "" && !isLocalEndpoint(resolved.BaseURL) {
		return "缺少 API Key", []string{label}
	}
	return "已配置", []string{label}
}

// isLocalEndpoint 判断端点是否在本机（本地模型不需要密钥）。
func isLocalEndpoint(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	for _, prefix := range []string{"http://localhost", "http://127.0.0.1", "http://[::1]", "http://0.0.0.0"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// sanitizeID 把 URL 收敛成可做供应商 ID 的片段。
func sanitizeID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		}
	}
	id := b.String()
	if len(id) > 40 {
		id = id[:40]
	}
	if id == "" {
		id = "endpoint"
	}
	return id
}

// ReadSecretFromTerminal 读一行不回显的输入（API Key）。
//
// 三种情况都要能跑：
//   - 真终端：term.ReadPassword 关回显；
//   - 管道/脚本：ReadPassword 会失败，退化为普通读取；
//   - 输入已被 bufio 缓冲（粘贴或管道一次写入多行）：直接读缓冲，
//     否则 ReadPassword 会等一个永远不会来的新输入。
func ReadSecretFromTerminal(prompt string, r *bufio.Reader) (string, error) {
	fmt.Fprint(os.Stdout, prompt)
	if r.Buffered() > 0 {
		line, err := r.ReadString('\n')
		fmt.Fprintln(os.Stdout)
		if err != nil && line == "" {
			return "", err
		}
		return strings.TrimSpace(line), nil
	}
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stdout)
	if err == nil {
		return string(b), nil
	}
	line, rerr := r.ReadString('\n')
	if rerr != nil && line == "" {
		return "", rerr
	}
	return strings.TrimSpace(line), nil
}
