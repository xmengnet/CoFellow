package logging

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ExportTo 把日志目录里保留期内的按天 JSONL 打包成一个 zip，返回 zip 的绝对路径。
//
// destDir 为空时优先写 ~/Downloads（不存在则写家目录）；导出的是已经脱敏过
// 的日志原文，不再二次处理。文件名带时间戳，避免覆盖上一次导出。
func ExportTo(destDir string) (string, error) {
	logDir := Dir()
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return "", fmt.Errorf("读取日志目录 %s: %w", logDir, err)
	}

	var files []string
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, fileSuffix) {
			continue
		}
		files = append(files, filepath.Join(logDir, name))
	}
	if len(files) == 0 {
		return "", fmt.Errorf("日志目录 %s 里没有可导出的日志", logDir)
	}
	sort.Strings(files)

	if destDir == "" {
		destDir, err = defaultExportDir()
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("创建导出目录 %s: %w", destDir, err)
	}

	target := filepath.Join(destDir, "cofellow-logs-"+time.Now().Format("20060102-150405")+".zip")
	out, err := os.Create(target)
	if err != nil {
		return "", fmt.Errorf("创建导出文件: %w", err)
	}

	// 失败路径统一清理半成品，不留下一个打不开的 zip。
	cleanup := func(cause error) (string, error) {
		_ = out.Close()
		_ = os.Remove(target)
		return "", cause
	}

	zw := zip.NewWriter(out)
	for _, path := range files {
		if err := addToZip(zw, path); err != nil {
			_ = zw.Close()
			return cleanup(err)
		}
	}
	if err := zw.Close(); err != nil {
		return cleanup(fmt.Errorf("写入 zip: %w", err))
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(target)
		return "", fmt.Errorf("关闭导出文件: %w", err)
	}

	New("logging").Info("logs.exported", "Logs exported", Fields{
		Status: "completed",
		Context: map[string]any{
			"path":  target,
			"files": len(files),
		},
	})
	return target, nil
}

func defaultExportDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("定位用户目录: %w", err)
	}
	downloads := filepath.Join(home, "Downloads")
	if fi, err := os.Stat(downloads); err == nil && fi.IsDir() {
		return downloads, nil
	}
	return home, nil
}

func addToZip(zw *zip.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开 %s: %w", path, err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("读取 %s 信息: %w", path, err)
	}
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return fmt.Errorf("创建 %s 条目: %w", path, err)
	}
	header.Name = fi.Name()
	header.Method = zip.Deflate
	w, err := zw.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("写入 %s 条目: %w", path, err)
	}
	if _, err := io.Copy(w, f); err != nil {
		return fmt.Errorf("压缩 %s: %w", path, err)
	}
	return nil
}
