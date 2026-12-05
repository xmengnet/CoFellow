// Command pluginmarket 导出 CoFellow 官方插件市场（静态站点）。
//
// 用法：
//
//	go run ./cmd/pluginmarket -out dist/plugin-marketplace \
//	    -base-url https://cofellow.your-domain.example
//
// 产物：
//
//	<out>/index.html                         市场首页
//	<out>/plugins/marketplace.json           客户端拉取的目录
//	<out>/plugins/pkgs/<name>-<version>.zip  插件包（含 SHA256 校验）
//
// 产物完全可复现：内容不变时重复构建得到相同 zip 与相同哈希，
// 因此可以直接把 <out> 同步到 GitHub Pages 仓库而不会产生无意义提交。
package main

import (
	"flag"
	"fmt"
	"os"

	"liyp.cc/cofellow/internal/plugin"
)

func main() {
	outDir := flag.String("out", "dist/plugin-marketplace", "输出目录（会作为静态站点根目录）")
	baseURL := flag.String("base-url", "https://cofellow.your-domain.example", "站点根地址，用于生成插件包的绝对下载地址")
	flag.Parse()

	if err := run(*outDir, *baseURL); err != nil {
		fmt.Fprintln(os.Stderr, "pluginmarket:", err)
		os.Exit(1)
	}
}

func run(outDir, baseURL string) error {
	catalog, err := plugin.BuildOfficialMarketplace(outDir, baseURL)
	if err != nil {
		return err
	}

	fmt.Printf("已生成 %s\n", outDir)
	fmt.Printf("  插件 %d 个，目录：%s/%s\n", len(catalog.Plugins), baseURL, plugin.CloudMarketplaceCatalogPath)
	for _, entry := range catalog.Plugins {
		fmt.Printf("  - %s v%s\n", entry.Name, entry.Version)
	}
	return nil
}
