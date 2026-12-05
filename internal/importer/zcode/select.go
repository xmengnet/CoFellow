package zcode

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/memory/store"
)

// 本文件实现「按源项目分桶」的探测逻辑：把源库里的会话与记忆按工作区聚合，
// 供界面做二级勾选（项目 → 任务 / 记忆）。
//
// 分桶键的选择依据（实测 2026-11-19）：
//   - 会话侧的唯一稳定维度是 session.directory（346 条会话共 50 个目录，
//     project_id 与 directory 一一对应）；
//   - 记忆侧的目录名是 <slug>-<sha256(路径)[:16]>，最后一节 hash 与
//     store.ComputeProjectHash 完全一致，48/50 个会话目录能反查到同名记忆目录；
//   - 剩下 2 个是 ZCode 内部一次性工作区（draft / timestamp 目录），没有记忆。
//
// 因此用「会话目录 hash」作为桶键：会话按目录直接归桶，记忆按自己的目录名
// 归桶，两边自然对齐；没有记忆的目录也能作为纯会话桶出现。

// SessionItem 是一条可导入会话的摘要。
type SessionItem struct {
	ID    string
	Title string
	// UpdatedAt 用于界面排序与「最近活动」展示。
	UpdatedAt time.Time
	// Imported 表示该会话已在导入记录里，再次导入会被跳过。
	Imported bool
}

// ProjectBucket 是一个源项目下的可导入内容。
type ProjectBucket struct {
	// Key 是桶键：有记忆时用记忆目录名（<slug>-<hash>，可用性更好），
	// 否则用目录 hash。两种形态都能被 MemoryDirFor 反查回 hash。
	Key string
	// Name 是展示名：记忆目录去掉 -<hash> 后缀，没有记忆时取目录最后一级。
	Name string
	// Path 是源工作区绝对路径，已去掉尾部分隔符。
	Path     string
	Sessions []SessionItem
	// MemoryCount / MemoryKeys 只统计「还没导入过」的记忆。
	MemoryCount int
	MemoryKeys  []string
	// SessionCount 是该桶会话总数，Imported 是其中已导入的数量，
	// 供界面显示「12 个任务（已导入 3）」。
	SessionCount int
	Imported     int
}

// AvailableSessions 返回该桶里尚未导入的会话数。
func (b ProjectBucket) AvailableSessions() int {
	return b.SessionCount - b.Imported
}

// ImportSelection 描述用户在界面上实际勾选的范围。
//
// 语义只有一种：某个类别为 true 且白名单为空 = 全量；白名单非空 = 只导这些。
// 不使用「排除集」，避免「既勾了又排除了」的双重语义。
type ImportSelection struct {
	Memories   bool
	Sessions   bool
	SessionIDs []string
	MemoryKeys []string
}

// wantsSession 判断某会话是否在本次范围内。
func (sel ImportSelection) wantsSession(id string) bool {
	if len(sel.SessionIDs) == 0 {
		return true
	}
	for _, want := range sel.SessionIDs {
		if want == id {
			return true
		}
	}
	return false
}

// wantsMemory 判断某条记忆（"项目目录名/文件名"）是否在本次范围内。
func (sel ImportSelection) wantsMemory(key string) bool {
	if len(sel.MemoryKeys) == 0 {
		return true
	}
	for _, want := range sel.MemoryKeys {
		if want == key {
			return true
		}
	}
	return false
}

// normalizeSourcePath 归一化源工作区路径。
//
// ZCode 的 directory 列大量以 "/" 结尾（本机 346 条里 5 个目录带尾斜杠），
// 直接比较会让同一个项目分裂成两个桶。这里只做 Clean + 去尾分隔符，
// 不解析符号链接、不改大小写：hash 口径必须与 ZCode 一致（Linux 上区分大小写）。
func normalizeSourcePath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == string(filepath.Separator) {
		return cleaned
	}
	return strings.TrimRight(cleaned, string(filepath.Separator))
}

// bucketKeyForPath 返回某个工作区路径的桶键（hash 形态）。
func bucketKeyForPath(path string) string {
	if strings.TrimSpace(path) == "" {
		return "global"
	}
	return store.ComputeProjectHash(path)
}

// memoryDirKey 从记忆目录名里取出 hash 部分，作为对齐用的桶键。
//
// 目录名形如 "myclash-51f6f82d1addbfe1"；没有 hash 后缀的历史目录
// 直接整名返回，保证仍能分桶（只是无法与会话侧对齐）。
func memoryDirHash(dirName string) string {
	if idx := strings.LastIndex(dirName, "-"); idx > 0 && idx < len(dirName)-1 {
		candidate := dirName[idx+1:]
		if len(candidate) == 16 && isHex(candidate) {
			return candidate
		}
	}
	return dirName
}

// memoryDirSlug 去掉记忆目录名末尾的 -<hash>，得到展示用的项目名。
func memoryDirSlug(dirName string) string {
	if idx := strings.LastIndex(dirName, "-"); idx > 0 && idx < len(dirName)-1 {
		if candidate := dirName[idx+1:]; len(candidate) == 16 && isHex(candidate) {
			return dirName[:idx]
		}
	}
	return dirName
}

// isHex 判断字符串是否全为小写十六进制字符。
func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// displayNameForPath 从工作区路径推导展示名。
func displayNameForPath(path string) string {
	name := filepath.Base(path)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return path
	}
	return name
}

// buildBuckets 把会话行与记忆文件按工作区聚合成桶。
//
// 输入是两个独立的列表，输出保证：
//   - 同一个归一化路径只有一个桶；
//   - 有记忆的桶优先用记忆目录名做 Key/Name（用户更认得 slug）；
//   - 会话按 UpdatedAt 倒序，记忆按文件名排序（稳定，便于界面逐帧渲染）。
func buildBuckets(sessions []sqliteSessionRow, memories []memoryFile) []ProjectBucket {
	type bucketState struct {
		bucket    ProjectBucket
		hasMemDir bool
	}
	byKey := map[string]*bucketState{}

	// 1. 会话归桶：桶键是目录 hash。
	for _, row := range sessions {
		path := normalizeSourcePath(row.Directory)
		key := bucketKeyForPath(path)
		st, ok := byKey[key]
		if !ok {
			st = &bucketState{bucket: ProjectBucket{
				Key:  key,
				Name: displayNameForPath(path),
				Path: path,
			}}
			byKey[key] = st
		}
		st.bucket.SessionCount++
		if row.Imported {
			st.bucket.Imported++
		}
		st.bucket.Sessions = append(st.bucket.Sessions, SessionItem{
			ID:        row.ID,
			Title:     importedTitle(row.Title),
			UpdatedAt: timeFromMillis(row.UpdatedAt),
			Imported:  row.Imported,
		})
	}

	// 2. 记忆归桶：hash 对齐到已有会话桶，没有会话的目录也单独成桶。
	for _, mem := range memories {
		key := memoryDirHash(mem.ProjectDir)
		st, ok := byKey[key]
		if !ok {
			st = &bucketState{bucket: ProjectBucket{Key: mem.ProjectDir}}
			byKey[key] = st
		}
		// 记忆目录名比裸 hash 更可读，优先采用它做键与展示名。
		if !st.hasMemDir {
			st.hasMemDir = true
			st.bucket.Key = mem.ProjectDir
			st.bucket.Name = memoryDirSlug(mem.ProjectDir)
		}
		st.bucket.MemoryCount++
		st.bucket.MemoryKeys = append(st.bucket.MemoryKeys, mem.ProjectDir+"/"+mem.Filename)
	}

	out := make([]ProjectBucket, 0, len(byKey))
	for _, st := range byKey {
		b := st.bucket
		sort.Slice(b.Sessions, func(i, j int) bool {
			return b.Sessions[i].UpdatedAt.After(b.Sessions[j].UpdatedAt)
		})
		sort.Strings(b.MemoryKeys)
		out = append(out, b)
	}
	// 排序：先按会话数倒序（活跃项目在前），同数量按名字。
	sort.Slice(out, func(i, j int) bool {
		if out[i].SessionCount != out[j].SessionCount {
			return out[i].SessionCount > out[j].SessionCount
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// memoryDirForBucket 把桶键还原成源记忆目录名。
//
// 桶键可能是记忆目录名（<slug>-<hash>）或裸 hash：
//   - 前者直接可用；
//   - 后者需要回到 memories/projects 下按 hash 反查真实目录名。
func (imp *ZCodeImporter) memoryDirForBucket(key string) string {
	if key == "" {
		return ""
	}
	memRoot := filepath.Join(imp.zcodeBaseDir, filepath.FromSlash(memoryRelativeDir))
	entries, err := os.ReadDir(memRoot)
	if err != nil {
		return key
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if e.Name() == key {
			return key
		}
		if memoryDirHash(e.Name()) == key {
			return e.Name()
		}
	}
	return key
}
