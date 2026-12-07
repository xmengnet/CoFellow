# 部署相关参数：默认留空，不把任何人的服务器地址编进产物。
# 本机自用可以把它们放进 .env.local（已被 .gitignore 忽略），
# 也可以在命令行覆盖：make app GATEWAY_URL=wss://your-domain.example/agent
-include .env.local

GATEWAY_URL ?=
VERSION ?= 0.1.0
# 手机端构建参数：VARIANT 是 debug/release，ABI 留空打双架构，
# 也可只打单架构（arm64-v8a 真机 / x86_64 模拟器），见 mobile/scripts/build-android.sh
MOBILE_VARIANT ?= release
MOBILE_ABI ?=
# 云端插件市场：产物是可直接发布的静态站点（目录 + 插件包 + 首页）。
# MARKETPLACE_URL 是必填的站点根地址（生成插件包绝对下载地址用）。
MARKETPLACE_URL ?=
MARKETPLACE_OUT ?= dist/plugin-marketplace

LDFLAGS := -s -w -X 'liyp.cc/cofellow/internal/buildinfo.Version=$(VERSION)' -X 'liyp.cc/cofellow/internal/buildinfo.GatewayURL=$(GATEWAY_URL)'

.PHONY: help app dev gateway gateway-pkg remote cli web mobile-rn build test clean catalog marketplace doc-links

help:
	@echo "可用目标:"
	@echo "  make app          构建桌面端 (go tool mygo build，输出至 build/)"
	@echo "  make dev          启动桌面端开发模式 (go tool mygo dev)"
	@echo "  make gateway      构建中继网关 (输出至 dist/cofellow-gateway)"
	@echo "  make gateway-pkg  打包网关 deb/rpm (调用 scripts/package-gateway.sh)"
	@echo "  make remote       构建无头远程宿主机端 (输出至 dist/cofellow-remote)"
	@echo "  make cli          构建 CLI 客户端 (输出至 dist/cofellow-cli)"
	@echo "  make web          构建 Web 端 (输出至 dist/cofellow-web)"
	@echo "  make mobile-rn       构建 React Native APK（默认 release 双架构）"
	@echo "  make build        验证全仓库 Go 包编译 (CGO_ENABLED=0)"
	@echo "  make test         运行全量测试 (-race，需要 CGO_ENABLED=1)"
	@echo "  make doc-links    检查文档相对链接是否可达"
	@echo "  make catalog      从 models.dev 重新生成模型能力目录快照"
	@echo "  make marketplace  生成云端插件市场静态站点（dist/plugin-marketplace）"
	@echo "  make clean        清理 build/ 和 dist/ 构建产物"
	@echo ""
	@echo "可选变量 (可命令行覆盖):"
	@echo "  GATEWAY_URL=$(GATEWAY_URL)"
	@echo "  VERSION=$(VERSION)"
	@echo "  MOBILE_VARIANT=$(MOBILE_VARIANT) MOBILE_ABI=$(MOBILE_ABI)"
	@echo "  MARKETPLACE_URL=$(MARKETPLACE_URL) MARKETPLACE_OUT=$(MARKETPLACE_OUT)"
	@echo "示例: make app GATEWAY_URL=wss://your-domain.com/agent VERSION=0.2.0"
	@echo "      make mobile-rn MOBILE_ABI=arm64-v8a   # 只打真机架构"

app:
	MYGO_LDFLAGS="$(LDFLAGS)" go tool mygo build

dev:
	MYGO_LDFLAGS="$(LDFLAGS)" go tool mygo dev

gateway:
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o dist/cofellow-gateway ./cmd/gateway

gateway-pkg:
	VERSION="$(VERSION)" GATEWAY_URL="$(GATEWAY_URL)" ./scripts/package-gateway.sh

remote:
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o dist/cofellow-remote ./cmd/remote

cli:
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o dist/cofellow-cli ./cmd/cli

web:
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o dist/cofellow-web ./cmd/web

# 手机端（React Native）：出 APK，默认 release 双架构。
# VARIANT/ABI 可覆盖：make mobile-rn MOBILE_ABI=arm64-v8a 只打真机架构。
# JDK 21 与 Android SDK 由脚本内部固定，见 mobile/scripts/build-android.sh。
mobile-rn:
	cd mobile && ./scripts/build-android.sh "$(MOBILE_VARIANT)" "$(MOBILE_ABI)"

build:
	CGO_ENABLED=0 go build ./...

test:
	# 与 AGENTS.md 门禁一致：-race 需要 CGO（铁律 1 只约束构建产物，不约束测试）
	CGO_ENABLED=1 go test -race ./...

clean:
	rm -rf build dist

# 重新生成模型能力目录快照（内部 modelcatalog 包的内嵌数据源）。
#
# 产物 pkg/modelcatalog/catalog.json.gz 要提交进仓库：运行时完全离线，
# 构建不依赖网络。只在需要跟进 models.dev 新模型时手动跑一次，
# 并让快照的 diff 进入代码评审（档位结论的变化应当在评审里看得见）。
catalog:
	node scripts/gen-model-catalog.mjs

# 文档重组前后各跑一次：断链会以非零退出码失败。
doc-links:
	node scripts/check-doc-links.mjs

# 生成云端插件市场静态站点：目录、插件包（确定性 zip + SHA256）与首页。
# 产物在 dist/plugin-marketplace，可直接同步到 GitHub Pages 仓库。
marketplace:
	CGO_ENABLED=0 go run ./cmd/pluginmarket -out "$(MARKETPLACE_OUT)" -base-url "$(MARKETPLACE_URL)"
