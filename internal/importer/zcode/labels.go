package zcode

import (
	"os"
	"path/filepath"
	"strings"
)

// 本文件提供「源项目记忆目录名 → 可读项目名」的反查，供设置页展示本机记忆时使用。
//
// 记忆目录名是 <slug>-<sha256(工作区路径)[:16]>，slug 是 ZCode 当初给该项目起的
// 名字。CoFellow 从 ZCode 导入记忆时只搬了目录、没有登记项目，因此这些记忆在
// 「设置 → 记忆」里一度只剩裸哈希（2026-11-26 报障）。名称的拆分规则属于本包
// （见 select.go 的 memoryDirSlug / memoryDirHash），UI 侧不再重复实现一份。

// ProjectNamesByHash 返回 源项目哈希 → 可读项目名。
//
// 两个来源合并，先源记忆目录、后导入记录：
//   - 源记忆目录名本身就是 slug-hash，覆盖「ZCode 里还留着」的项目；
//   - 导入记录键是 slug-hash/文件名，覆盖「ZCode 侧已删除但导入过」的项目。
//
// 都是尽力而为：目录不存在、记录损坏都只返回空，不让设置页因为读不到源数据报错。
func ProjectNamesByHash(zcodeDir string) map[string]string {
	imp := NewZCodeImporter(zcodeDir)
	out := map[string]string{}
	imp.collectMemoryDirNames(out)
	for hash, slug := range imp.importedMemoryNames() {
		if _, ok := out[hash]; !ok {
			out[hash] = slug
		}
	}
	return out
}

// collectMemoryDirNames 把源记忆目录名里的 slug 写进 out。
//
// 只看目录名，不读文件内容：这里要的是名字，扫一遍 100+ 条记忆的正文没有意义。
func (imp *ZCodeImporter) collectMemoryDirNames(out map[string]string) {
	memRoot := filepath.Join(imp.zcodeBaseDir, "cli", "memories", "projects")
	entries, err := os.ReadDir(memRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		hash := memoryDirHash(name)
		if slug := memoryDirSlug(name); slug != "" && slug != hash {
			out[hash] = slug
		}
	}
}

// importedMemoryNames 读取导入记录键里的 slug。
func (imp *ZCodeImporter) importedMemoryNames() map[string]string {
	rec := loadImportRecord()
	out := make(map[string]string, len(rec.Memories))
	for key := range rec.Memories {
		dir, _, ok := strings.Cut(key, "/")
		if !ok {
			continue
		}
		hash := memoryDirHash(dir)
		slug := memoryDirSlug(dir)
		if slug == "" || slug == hash {
			continue
		}
		if _, seen := out[hash]; !seen {
			out[hash] = slug
		}
	}
	return out
}
