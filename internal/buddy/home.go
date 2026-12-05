package buddy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/skills"
)

// Home 是伙伴的账号隔离目录：身份、用户画像、overlay、自有技能与项目。
//
// 布局（docs/status/buddy-assistant-spec.md §4.3）：
//
//	<AppHome>/buddies/<buddyId>/
//	  SOUL.md                 身份正本
//	  memories/USER.md        用户画像
//	  system_prompt.md        用户维护的 overlay
//	  skills/<slug>/SKILL.md  伙伴自有技能
//	  workspace/              伙伴项目（文件工具的工作区）
type Home struct {
	ID        string
	Root      string
	Workspace string
}

const (
	SoulFileName     = "SOUL.md"
	OverlayFileName  = "system_prompt.md"
	userProfilePath  = "memories/USER.md"
	skillsDirName    = "skills"
	workspaceDirName = "workspace"

	maxSoulBytes    = 256 << 10
	maxProfileBytes = 64 << 10
	maxOverlayBytes = 64 << 10
)

// OpenHome 返回伙伴的 Home 描述（不创建任何文件）。
func OpenHome(buddyID string) *Home {
	root := filepath.Join(config.AppHome(), "buddies", safePathSegment(buddyID))
	return &Home{
		ID:        buddyID,
		Root:      root,
		Workspace: filepath.Join(root, workspaceDirName),
	}
}

// IsHomeWorkspace 报告某个目录是否位于伙伴 Home 区（buddies/<id>/workspace）。
//
// 伙伴项目是普通项目，但它同时是助手身份/记忆的家，不应被普通项目选择器
// （例如定时任务的项目归属）当成工作目标。调用方据此标注或过滤。
func IsHomeWorkspace(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	abs = filepath.Clean(abs)
	root, err := filepath.Abs(filepath.Join(config.AppHome(), "buddies"))
	if err != nil {
		root = filepath.Join(config.AppHome(), "buddies")
	}
	root = filepath.Clean(root)
	return abs == root || strings.HasPrefix(abs, root+string(filepath.Separator))
}

// safePathSegment 把 id 收敛成安全的路径段：拒绝 ..、分隔符与控制字符。
func safePathSegment(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return "buddy_unknown"
	}
	var b strings.Builder
	for _, r := range trimmed {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.', r == '@':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" || out == "." || out == ".." {
		return "buddy_unknown"
	}
	return out
}

// Ensure 初始化 Home（幂等；已存在的用户文件绝不覆盖）。
func (h *Home) Ensure(displayName string) error {
	for _, dir := range []string{
		h.Root,
		filepath.Join(h.Root, "memories"),
		filepath.Join(h.Root, skillsDirName),
		h.Workspace,
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("buddy home: create %s: %w", dir, err)
		}
	}
	if err := h.ensureFile(SoulFileName, defaultSoul(displayName), maxSoulBytes); err != nil {
		return err
	}
	if err := h.ensureFile(userProfilePath, "", maxProfileBytes); err != nil {
		return err
	}
	if err := h.ensureFile(OverlayFileName, "", maxOverlayBytes); err != nil {
		return err
	}
	return h.ensureWorkspaceTemplate()
}

// ensureFile 只在文件不存在时写入，避免覆盖用户已编辑的内容。
func (h *Home) ensureFile(rel, content string, max int) error {
	path := filepath.Join(h.Root, filepath.FromSlash(rel))
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("buddy home: stat %s: %w", path, err)
	}
	return h.WriteText(rel, content, max)
}

// Soul 读取身份正本。
func (h *Home) Soul() (string, error) { return h.ReadText(SoulFileName, maxSoulBytes) }

// UserProfile 读取用户画像。
func (h *Home) UserProfile() (string, error) { return h.ReadText(userProfilePath, maxProfileBytes) }

// Overlay 读取用户维护的 prompt overlay。
func (h *Home) Overlay() (string, error) { return h.ReadText(OverlayFileName, maxOverlayBytes) }

// WriteSoul 写入身份正本。
func (h *Home) WriteSoul(content string) error {
	return h.WriteText(SoulFileName, content, maxSoulBytes)
}

// WriteUserProfile 写入用户画像。
func (h *Home) WriteUserProfile(content string) error {
	return h.WriteText(userProfilePath, content, maxProfileBytes)
}

// WriteOverlay 写入 prompt overlay。
func (h *Home) WriteOverlay(content string) error {
	return h.WriteText(OverlayFileName, content, maxOverlayBytes)
}

// ReadText 读取 Home 内的文本槽；不存在返回空串。
func (h *Home) ReadText(rel string, max int) (string, error) {
	path, err := h.resolve(rel)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("buddy home: read %s: %w", rel, err)
	}
	if max > 0 && len(data) > max {
		data = data[:max]
	}
	return string(data), nil
}

// WriteText 原子写入 Home 内的文本槽（临时文件 + rename）。
func (h *Home) WriteText(rel, content string, max int) error {
	path, err := h.resolve(rel)
	if err != nil {
		return err
	}
	if max > 0 && len(content) > max {
		return fmt.Errorf("buddy home: %s exceeds %d bytes", rel, max)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("buddy home: create dir for %s: %w", rel, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0600); err != nil {
		return fmt.Errorf("buddy home: write %s: %w", rel, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("buddy home: rename %s: %w", rel, err)
	}
	return nil
}

// resolve 把相对路径收敛到 Home 内，拒绝符号链接与路径逃逸。
func (h *Home) resolve(rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
		return "", fmt.Errorf("buddy home: invalid path %q", rel)
	}
	full := filepath.Join(h.Root, clean)
	rootAbs, err := filepath.Abs(h.Root)
	if err != nil {
		return "", err
	}
	fullAbs, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if fullAbs != rootAbs && !strings.HasPrefix(fullAbs, rootAbs+string(filepath.Separator)) {
		return "", fmt.Errorf("buddy home: path escapes home: %q", rel)
	}
	return fullAbs, nil
}

// RemoveSkill 删除伙伴自有技能目录（只允许 skills/ 下一层）。
func (h *Home) RemoveSkill(slug string) error {
	clean := safePathSegment(slug)
	if clean == "" || clean == "buddy_unknown" {
		return fmt.Errorf("buddy home: invalid skill slug %q", slug)
	}
	dir, err := h.resolve(filepath.Join(skillsDirName, clean))
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// skillStateFileName 是伙伴自有技能的启停状态（与技能文件分开，模板升级不冲突）。
const skillStateFileName = "skills.state.json"

type skillState struct {
	Disabled []string `json:"disabled,omitempty"`
}

func (h *Home) readSkillState() skillState {
	var st skillState
	raw, err := h.ReadText(skillStateFileName, 64<<10)
	if err != nil || strings.TrimSpace(raw) == "" {
		return st
	}
	_ = json.Unmarshal([]byte(raw), &st)
	return st
}

// disabledSkillPaths 返回被停用技能的 SKILL.md 绝对路径（只保留磁盘上仍存在的）。
func (h *Home) disabledSkillPaths() []string {
	st := h.readSkillState()
	if len(st.Disabled) == 0 {
		return nil
	}
	out := make([]string, 0, len(st.Disabled))
	for _, slug := range st.Disabled {
		clean := safePathSegment(slug)
		path := filepath.Join(h.Root, skillsDirName, clean, "SKILL.md")
		if _, err := os.Stat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

// SetSkillEnabled 持久化伙伴技能的启停状态（下一轮生效）。
func (h *Home) SetSkillEnabled(slug string, enabled bool) error {
	clean := safePathSegment(slug)
	if clean == "" || clean == "buddy_unknown" {
		return fmt.Errorf("buddy home: invalid skill slug %q", slug)
	}
	if _, err := os.Stat(filepath.Join(h.Root, skillsDirName, clean, "SKILL.md")); err != nil {
		return fmt.Errorf("buddy home: skill %q not found", slug)
	}
	st := h.readSkillState()
	set := make(map[string]bool, len(st.Disabled))
	for _, s := range st.Disabled {
		set[s] = true
	}
	if enabled {
		delete(set, clean)
	} else {
		set[clean] = true
	}
	next := skillState{}
	for s := range set {
		next.Disabled = append(next.Disabled, s)
	}
	sort.Strings(next.Disabled)
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return h.WriteText(skillStateFileName, string(raw)+"\n", 64<<10)
}

// SkillRegistry 组装伙伴的技能面：全局的用户/插件/内置技能 + 伙伴自有 +
// 伙伴项目的项目级技能。返回注册表与格式化后的技能索引。
//
// 不共享全局注册表的原因见 skills.Registry.CloneFiltered：Enabled 是就地
// 可变字段，共享会让两个会话互相影响；全局里的项目级技能属于运行时当前
// 工作区，也不该混进伙伴。
func (h *Home) SkillRegistry(global *skills.Registry) (*skills.Registry, string) {
	reg := skills.NewRegistry()
	if global != nil {
		reg = global.CloneFiltered(func(s *skills.Skill) bool {
			return s != nil && s.Source.Scope() == "project"
		})
	}
	// 顺序即同名优先级：伙伴自有 > 伙伴项目 .cofellow > .agents。
	_, _ = reg.ScanDirectoryWithSource(filepath.Join(h.Root, skillsDirName), skills.SourceProjectCofellow)
	_, _ = reg.ScanDirectoryWithSource(filepath.Join(h.Workspace, ".cofellow", "skills"), skills.SourceProjectCofellow)
	_, _ = reg.ScanDirectoryWithSource(filepath.Join(h.Workspace, ".agents", "skills"), skills.SourceProjectAgents)
	// 伙伴自己的启停状态追加在全局禁用集合之上（不替换，见 Registry.DisablePaths）。
	reg.DisablePaths(h.disabledSkillPaths())
	return reg, reg.FormatSkillsPrompt()
}

// Revision 是身份与技能内容的指纹；变化表示下一轮要重建 runner。
func (h *Home) Revision(skillPrompt string) string {
	sum := sha256.New()
	for _, rel := range []string{SoulFileName, userProfilePath, OverlayFileName} {
		path := filepath.Join(h.Root, filepath.FromSlash(rel))
		_, _ = sum.Write([]byte(rel))
		if data, err := os.ReadFile(path); err == nil {
			_, _ = sum.Write(data)
		}
	}
	_, _ = sum.Write([]byte("\x00skills\x00"))
	_, _ = sum.Write([]byte(skillsDirFingerprint(filepath.Join(h.Root, skillsDirName))))
	_, _ = sum.Write([]byte("\x00prompt\x00"))
	_, _ = sum.Write([]byte(skillPrompt))
	return hex.EncodeToString(sum.Sum(nil))
}

// skillsDirFingerprint 对技能目录做稳定指纹（路径 + 大小 + 修改时间）。
// 只 stat 不读正文：技能目录监听已经保证文件变化会触发重扫。
func skillsDirFingerprint(dir string) string {
	type entry struct {
		path string
		size int64
		mod  int64
	}
	var entries []entry
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		entries = append(entries, entry{path: path, size: info.Size(), mod: info.ModTime().UnixNano()})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	sum := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(sum, "%s:%d:%d\n", e.path, e.size, e.mod)
	}
	return hex.EncodeToString(sum.Sum(nil))
}
