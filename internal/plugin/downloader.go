package plugin

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Downloader 纯 Go 插件下载与安全解包器
type Downloader struct {
	client  *http.Client
	timeout time.Duration
}

// NewDownloader 创建下载器实例（自动支持系统代理环境变量）
func NewDownloader(timeout time.Duration) *Downloader {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
	}
	return &Downloader{
		client: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
		timeout: timeout,
	}
}

// DownloadToTemp 下载远端 URL 数据到临时文件，并可选校验 SHA256
func (d *Downloader) DownloadToTemp(ctx context.Context, url string, expectedSha256 string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("create download request failed: %w", err)
	}

	resp, err := d.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download from %s failed: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned non-200 status: %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "cofellow-plugin-dl-*")
	if err != nil {
		return "", fmt.Errorf("create temp file failed: %w", err)
	}
	tmpPath := tmpFile.Name()

	hasher := sha256.New()
	writer := io.MultiWriter(tmpFile, hasher)

	if _, err := io.Copy(writer, resp.Body); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("copy stream failed: %w", err)
	}
	_ = tmpFile.Close()

	if expectedSha256 != "" {
		actualHash := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(actualHash, expectedSha256) {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("sha256 mismatch: expected %s, got %s", expectedSha256, actualHash)
		}
	}

	return tmpPath, nil
}

// ExtractZipAndActivate 解包 Zip 文件并原子激活到目标目录
func ExtractZipAndActivate(zipFilePath, targetDir string) error {
	parent := filepath.Dir(targetDir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}

	tmpExtractDir, err := os.MkdirTemp(parent, ".tmp-extract-*")
	if err != nil {
		return fmt.Errorf("create temp extract dir failed: %w", err)
	}
	defer func() {
		// 若未成功激活，清理临时解压目录
		if _, err := os.Stat(tmpExtractDir); err == nil {
			_ = os.RemoveAll(tmpExtractDir)
		}
	}()

	if err := Unzip(zipFilePath, tmpExtractDir); err != nil {
		return fmt.Errorf("extract zip failed: %w", err)
	}

	// 针对部分压缩包多包了一层顶层文件夹的情况进行提升 (flatten)
	finalDir := tmpExtractDir
	entries, err := os.ReadDir(tmpExtractDir)
	if err == nil && len(entries) == 1 && entries[0].IsDir() {
		subDir := filepath.Join(tmpExtractDir, entries[0].Name())
		if _, _, err := FindManifestFile(subDir); err == nil {
			finalDir = subDir
		}
	}

	// 验证解压后是否存在有效的清单定义
	if _, _, err := FindManifestFile(finalDir); err != nil {
		return fmt.Errorf("extracted directory does not contain a valid plugin manifest: %w", err)
	}

	// 原子替换到目标目录
	if err := os.RemoveAll(targetDir); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove existing target dir failed: %w", err)
	}

	if finalDir != tmpExtractDir {
		if err := os.Rename(finalDir, targetDir); err != nil {
			return fmt.Errorf("rename to target dir failed: %w", err)
		}
	} else {
		if err := os.Rename(tmpExtractDir, targetDir); err != nil {
			return fmt.Errorf("rename to target dir failed: %w", err)
		}
	}

	return nil
}

// Unzip 纯 Go 安全解压 zip 归档（防止 Zip Slip 路径遍历攻击）
func Unzip(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	destClean := filepath.Clean(destDir)

	for _, f := range r.File {
		// 消除 Zip Slip 攻击漏洞
		targetPath := filepath.Join(destDir, f.Name)
		cleanTarget := filepath.Clean(targetPath)
		if !strings.HasPrefix(cleanTarget, destClean+string(filepath.Separator)) && cleanTarget != destClean {
			return fmt.Errorf("illegal zip entry path: %s", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(cleanTarget, f.Mode()); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(cleanTarget), 0755); err != nil {
			return err
		}

		outFile, err := os.OpenFile(cleanTarget, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			_ = outFile.Close()
			return err
		}

		_, err = io.Copy(outFile, rc)
		_ = rc.Close()
		_ = outFile.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// UntarGz 纯 Go 安全解压 tar.gz 归档（防止 Tar Slip 路径遍历）
func UntarGz(tarGzData []byte, destDir string) error {
	destClean := filepath.Clean(destDir)
	gzr, err := gzip.NewReader(bytes.NewReader(tarGzData))
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		targetPath := filepath.Join(destDir, header.Name)
		cleanTarget := filepath.Clean(targetPath)
		if !strings.HasPrefix(cleanTarget, destClean+string(filepath.Separator)) && cleanTarget != destClean {
			return fmt.Errorf("illegal tar entry path: %s", header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(cleanTarget, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(cleanTarget), 0755); err != nil {
				return err
			}
			outFile, err := os.OpenFile(cleanTarget, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, header.FileInfo().Mode())
			if err != nil {
				return err
			}
			if _, err := io.Copy(outFile, tr); err != nil {
				_ = outFile.Close()
				return err
			}
			_ = outFile.Close()
		}
	}
	return nil
}
