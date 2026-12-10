package themepalette

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed themes/*.json
var builtinFS embed.FS

// Builtin 返回内嵌主题，按 appearance 分组内 order 排序（同 order 按 id）。
//
// 内嵌数据编译期就固定，解析失败属于程序错误，直接 panic 比让设置页
// 静默少几个主题更容易在开发期被发现。
func Builtin() []*Theme {
	entries, err := builtinFS.ReadDir("themes")
	if err != nil {
		panic(fmt.Sprintf("themepalette: 读取内嵌主题失败：%v", err))
	}
	themes := make([]*Theme, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := builtinFS.ReadFile("themes/" + entry.Name())
		if err != nil {
			panic(fmt.Sprintf("themepalette: 读取内嵌主题 %s 失败：%v", entry.Name(), err))
		}
		t, err := Parse(data)
		if err != nil {
			panic(fmt.Sprintf("themepalette: 内嵌主题 %s 非法：%v", entry.Name(), err))
		}
		themes = append(themes, t)
	}
	Sort(themes)
	return themes
}

// Sort 按 appearance、order、id 排序，让设置页的主题网格顺序稳定。
func Sort(themes []*Theme) {
	sort.SliceStable(themes, func(i, j int) bool {
		a, b := themes[i], themes[j]
		if a.Appearance != b.Appearance {
			return a.Appearance == AppearanceLight
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.ID < b.ID
	})
}

// LoadFile 读取一份主题文件。
func LoadFile(path string) (*Theme, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s：%w", filepath.Base(path), err)
	}
	return t, nil
}

// DirResult 是一次目录扫描的结果：成功解析的主题与逐文件错误。
//
// 坏文件不阻断好文件：用户手写 JSON 时拼错一个逗号，设置页应该照常
// 列出其余主题，同时把错误摊在界面上让人能修。
type DirResult struct {
	Themes []*Theme
	Errors map[string]error // 文件名 -> 解析错误
}

// LoadDir 扫描目录下的 *.json 主题文件；目录不存在时返回空结果。
func LoadDir(dir string) DirResult {
	result := DirResult{Errors: map[string]error{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return result
		}
		result.Errors[dir] = err
		return result
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		t, err := LoadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			result.Errors[entry.Name()] = err
			continue
		}
		result.Themes = append(result.Themes, t)
	}
	Sort(result.Themes)
	return result
}
