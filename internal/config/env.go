package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	AppName        = "CoFellow"
	DefaultDirName = ".cofellow"
)

// AppVersion 由构建期 ldflags 注入（scripts/build.sh），默认值用于
// `go build ./...` 等不带注入的裸编译。
//
// 为什么是 var 而不是 const：此前它是硬编码 const，与 buildinfo.Version
// 互不相干——`make app VERSION=0.2.0` 后界面底栏与 HTTP User-Agent 仍显示
// 旧的 v0.1.0。改成 var 才能被 -X 覆盖，与 buildinfo 同源。
var AppVersion = "0.1.2"

// UserAgent 是所有对外 HTTP 请求使用的 User-Agent。
//
// 背景（用户报障「请求会话的 UA 是 go 默认的，需要改成我们自己的」）：
// 此前只有插件图标下载显式设了 UA，模型请求与模型列表拉取都没设，
// Go 的 net/http 会发 `Go-http-client/1.1`——既暴露实现语言，
// 也让服务端无法按客户端做统计或限流。
//
// 格式沿用大多数 CLI 的惯例：`<产品>/<版本>`。
// 不附加操作系统等指纹信息，避免不必要的用户可识别信息外泄。
func UserAgent() string {
	return AppName + "/" + AppVersion
}

var (
	mu      sync.RWMutex
	appHome string
)

// AppHome 获取当前应用专属的用户数据根目录
// 默认位于 ~/.cofellow，支持通过环境变量 COFELLOW_HOME 自定义重定向 (方便隔离测试)
func AppHome() string {
	mu.RLock()
	if appHome != "" {
		defer mu.RUnlock()
		return appHome
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if appHome != "" {
		return appHome
	}

	if env := os.Getenv("COFELLOW_HOME"); env != "" {
		appHome = filepath.Clean(env)
		return appHome
	}

	userHome, err := os.UserHomeDir()
	if err != nil {
		userHome = os.TempDir()
	}
	appHome = filepath.Join(userHome, DefaultDirName)
	return appHome
}

// SetCustomAppHome 覆盖应用根目录路径（主要用于集成测试环境隔离）
func SetCustomAppHome(dir string) {
	mu.Lock()
	defer mu.Unlock()
	appHome = filepath.Clean(dir)
}

// ResetAppHome 重置为默认路径
func ResetAppHome() {
	mu.Lock()
	defer mu.Unlock()
	appHome = ""
}

// SessionsDir 获取会话持久化存储目录
func SessionsDir() string {
	return filepath.Join(AppHome(), "sessions")
}

// ArtifactsDir 返回会话级产物目录（~/.cofellow/artifacts/<sessionID>）。
//
// 工具产出的截图/生成文件默认落在这里：它属于应用数据目录，能被
// Web/手机端的受控接口读取，也不会因为工作区切换而失联。
// sessionID 会做一次文件名净化，避免「..」之类的路径逃逸。
func ArtifactsDir(sessionID string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, sessionID)
	if safe == "" || safe == "." || safe == ".." {
		safe = "default"
	}
	return filepath.Join(AppHome(), "artifacts", safe)
}

// VisualizationsDir 返回会话级交互视图目录
// （~/.cofellow/artifacts/<sessionID>/visualizations）。
//
// 与工具产物同源：模型写出的 HTML 片段落在这里，桌面端按会话读取并渲染；
// 不写进工作区，避免污染项目，也不受工作区切换影响。
func VisualizationsDir(sessionID string) string {
	return filepath.Join(ArtifactsDir(sessionID), "visualizations")
}

// EnsureVisualizationsDir 创建并返回会话级交互视图目录。
//
// 只有创建成功后才把目录告诉模型；失败时调用方应省略 Interactive views，
// 不能让模型往一个不存在的目录写文件。
func EnsureVisualizationsDir(sessionID string) (string, error) {
	dir := VisualizationsDir(sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// SessionsDBPath 获取 SQLite 会话数据库路径（~/.cofellow/db.sqlite）
func SessionsDBPath() string {
	return filepath.Join(AppHome(), "db.sqlite")
}

// DBPath 获取应用主 SQLite 数据库路径（~/.cofellow/db.sqlite）
func DBPath() string {
	return SessionsDBPath()
}

// KnowledgeDBPath 获取知识库 SQLite 数据库路径（~/.cofellow/knowledge.db）。
// P0 单库存储元数据、分块与 FTS 索引；规模上来后可拆为 per-base 索引。
func KnowledgeDBPath() string {
	return filepath.Join(AppHome(), "knowledge.db")
}

// MemoriesDir 获取记忆持久化根目录
func MemoriesDir() string {
	return filepath.Join(AppHome(), "memories")
}

// ProjectMemoryDir 获取指定项目在专属目录下的记忆路径
func ProjectMemoryDir(projectHash string) string {
	return filepath.Join(MemoriesDir(), "projects", projectHash, "memory")
}

// DefaultWorkspaceDir 获取独立任务的默认内部工作区目录（~/.cofellow/workspace）。
// 新建未绑定项目的独立任务使用该目录，隔离外部启动环境。
func DefaultWorkspaceDir() string {
	return filepath.Join(AppHome(), "workspace")
}

// EnsureDefaultWorkspaceDir 确保默认内部工作区目录存在并返回其路径。
func EnsureDefaultWorkspaceDir() string {
	dir := DefaultWorkspaceDir()
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// NewTaskWorkspaceDir 为单条独立任务在内部工作区下生成专属子文件夹（~/.cofellow/workspace/task-YYYYMMDD-HHMMSS）。
// 避免多条任务共享同一个根目录导致工具执行时文件互相污染。
func NewTaskWorkspaceDir() string {
	base := EnsureDefaultWorkspaceDir()
	now := time.Now()
	name := fmt.Sprintf("task-%s", now.Format("20060102-150405"))
	dir := filepath.Join(base, name)
	if _, err := os.Stat(dir); err == nil {
		dir = filepath.Join(base, fmt.Sprintf("task-%s-%d", now.Format("20060102-150405"), now.Nanosecond()/1e6))
	}
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// EnsureDirectories 保证基础数据子目录已被创建
func EnsureDirectories() error {
	dirs := []string{
		AppHome(),
		MemoriesDir(),
		DefaultWorkspaceDir(),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}
	return nil
}

// 测试进程防护：go test 二进制如果在没有显式设置 AppHome 的情况下走到写盘路径，
// 就会把测试夹具数据写进用户真实的 ~/.cofellow（曾实际发生过一次：ui 包的
// AddProject → SaveProjects 覆盖了真实的 projects.json，表现为「项目全丢了」）。
//
// 这里不阻止读取（读取真实数据做只读断言是合理的），只让**写入**在未隔离时失败，
// 测试会立刻报错而不是悄悄破坏用户数据。

// GuardedWrite 在测试环境里只允许写临时目录，拒绝写用户真实数据目录。
// 生产环境（非测试二进制）直接执行。
//
// 为什么不能只判断「AppHome 被覆盖过」：ui 包的 TestMain 会 SetCustomAppHome，
// 这只能证明**那个进程**隔离了；一旦某个测试在没有 TestMain 的进程里跑
// （例如单独 go test 某个文件、或测试文件被临时移走后重新编译），
// 判断就失效。真正的判据是**目标路径本身是否在系统临时目录下**。
func GuardedWrite(what string, write func() error) error {
	if !runningUnderGoTest() {
		return write()
	}
	if !appHomeInTempDir() {
		return fmt.Errorf("refusing to write %s under go test outside a temp directory (%s): "+
			"call config.SetCustomAppHome(t.TempDir()) in the test (this protects the user's real data)",
			what, AppHome())
	}
	return write()
}

// appHomeInTempDir 判断当前 AppHome 是否落在系统临时目录内。
// os.MkdirTemp("") 与 t.TempDir() 都建在 TempDir 下，因此这是可靠判据。
func appHomeInTempDir() bool {
	// 未显式设置时 AppHome() 会返回 ~/.cofellow，必然不在临时目录内。
	home := AppHome()
	tempRoot, err := filepath.Abs(os.TempDir())
	if err != nil {
		return false
	}
	cleanHome, err := filepath.Abs(home)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(tempRoot, cleanHome)
	if err != nil {
		return false
	}
	// Rel 返回以 ".." 开头的路径说明不在 tempRoot 之内。
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// AppHomeIsIsolated 报告当前 AppHome 是否被显式覆盖（测试隔离的标志）。
func AppHomeIsIsolated() bool {
	mu.RLock()
	defer mu.RUnlock()
	return appHome != ""
}

// RunningUnderTest 报告当前进程是否是 go test 构建的二进制。
// 给「会拉起外部程序」的界面入口做保护：测试里不要真的弹出文件管理器。
func RunningUnderTest() bool { return runningUnderGoTest() }

// runningUnderGoTest 判断当前进程是否是 go test 构建的二进制。
// flag 包在测试二进制里注册了 -test.* 参数，据此判断而不引入 testing 依赖。
func runningUnderGoTest() bool {
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "-test.") || strings.HasPrefix(arg, "--test.") {
			return true
		}
	}
	return strings.HasSuffix(os.Args[0], ".test") ||
		strings.Contains(os.Args[0], "/_test/")
}
