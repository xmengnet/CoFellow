package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// GitHub 仓库源安装：git-subdir / git url / 相对市场仓库根目录。
//
// 这两类来源在 Claude 生态里占多数（Claude 官方目录 314 个条目里 98 个 git-subdir、
// 55 个相对路径）。原版 ZCode 用 git clone + sparse checkout，这里不依赖本机 git：
// 直接抓 codeload 的 tar.gz，在内存里解出目标子目录，再原子激活到 cache 目录。

// codeloadTarballURL 把仓库地址 + ref 转成 GitHub 归档下载地址。
func codeloadTarballURL(repo, ref string) string {
	if ref == "" {
		ref = "HEAD"
	}
	return fmt.Sprintf("https://codeload.github.com/%s/tar.gz/%s", repo, ref)
}

// downloadTarball 下载仓库归档（限制 200MB，避免异常仓拉爆内存）。
func downloadTarball(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载归档失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载归档失败: HTTP %d (%s)", resp.StatusCode, url)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 200<<20))
}

// extractSubdir 从仓库 tar.gz 中提取 subPath 目录到 destDir。
// subPath 为空表示取归档根（去掉 GitHub 自动加的 "<repo>-<ref>/" 前缀层）。
func extractSubdir(tarGz []byte, subPath, destDir string) error {
	gzr, err := gzip.NewReader(bytes.NewReader(tarGz))
	if err != nil {
		return err
	}
	defer gzr.Close()

	prefix := strings.TrimPrefix(strings.TrimPrefix(subPath, "./"), "/")
	destClean := filepath.Clean(destDir)

	// 归档顶层目录名（GitHub 生成形如 repo-ref/）。
	// 注意：第一个条目可能是 pax_global_header（typeflag 'g'），不是目录，
	// 必须从第一个带 "/" 的真实条目里取顶层名。
	var topLevel string
	tr := tar.NewReader(gzr)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		name := header.Name
		if header.Typeflag == tar.TypeXGlobalHeader || name == "pax_global_header" {
			continue
		}
		if topLevel == "" {
			idx := strings.IndexByte(name, '/')
			if idx <= 0 {
				continue
			}
			topLevel = name[:idx]
		}
		rel := strings.TrimPrefix(name, topLevel+"/")
		if prefix != "" {
			if !strings.HasPrefix(rel, prefix+"/") && rel != prefix {
				continue
			}
			rel = strings.TrimPrefix(rel, prefix)
			rel = strings.TrimPrefix(rel, "/")
		}
		if rel == "" {
			continue
		}

		target := filepath.Join(destDir, rel)
		clean := filepath.Clean(target)
		if !strings.HasPrefix(clean, destClean+string(filepath.Separator)) && clean != destClean {
			return fmt.Errorf("非法的归档路径: %s", name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(clean, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, header.FileInfo().Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			_ = out.Close()
		}
	}
	return nil
}

// installFromRepoSubdir 从 GitHub 仓库的指定子目录安装插件。
func installFromRepoSubdir(
	ctx context.Context,
	repo, ref, subPath, destDir string,
	progress func(string),
) error {
	progress(fmt.Sprintf("正在下载 %s …", repo))
	archive, err := downloadTarball(ctx, codeloadTarballURL(repo, ref))
	if err != nil {
		return err
	}

	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(parent, ".tmp-repo-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	progress("正在解出插件目录 …")
	if err := extractSubdir(archive, subPath, tmpDir); err != nil {
		return err
	}
	if _, _, err := FindManifestFile(tmpDir); err != nil {
		// 部分仓库把插件放在更深的子目录里，尝试在子目录内再找一层
		if nested, ok := findNestedPluginRoot(tmpDir); ok {
			return activateDirectory(nested, destDir)
		}
		return fmt.Errorf("仓库 %s 的 %s 下没有可识别的插件清单", repo, subPath)
	}
	return activateDirectory(tmpDir, destDir)
}

// activateDirectory 把已解包目录原子替换到目标位置。
func activateDirectory(srcDir, destDir string) error {
	if err := os.RemoveAll(destDir); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		return err
	}
	return os.Rename(srcDir, destDir)
}

// findNestedPluginRoot 在解包目录里向下最多两层寻找含清单的目录。
func findNestedPluginRoot(root string) (string, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(root, entry.Name())
		if _, _, err := FindManifestFile(candidate); err == nil {
			return candidate, true
		}
		nested, err := os.ReadDir(candidate)
		if err != nil {
			continue
		}
		for _, inner := range nested {
			if !inner.IsDir() {
				continue
			}
			greater := filepath.Join(candidate, inner.Name())
			if _, _, err := FindManifestFile(greater); err == nil {
				return greater, true
			}
		}
	}
	return "", false
}
