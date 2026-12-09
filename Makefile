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

.PHONY: help app dev web-build gateway gateway-pkg remote cli cli-run install-cli web mobile-rn build test clean catalog marketplace doc-links

help:
	@echo "可用目标:"
	@echo "  make app          构建桌面端 (先构建 Web 前端，再 go tool mygo build → build/)"
	@echo "  make dev          启动桌面端开发模式 (go tool mygo dev)"
	@echo "  make web-build    只构建 Web 前端产物 (web/ → internal/webstatic/static/)"
	@echo "  make gateway      构建中继网关 (输出至 dist/cofellow-gateway)"
	@echo "  make gateway-pkg  打包网关 deb/rpm (调用 scripts/package-gateway.sh)"
	@echo "  make remote       构建无头远程宿主机端 (输出至 dist/cofellow-remote)"
	@echo "  make cli          构建终端客户端 / TUI (输出至 dist/cofellow-cli)"
	@echo "  make cli-run      构建并立刻运行终端客户端"
	@echo "  make install-cli  安装到 ~/.local/bin/cofellow-cli（无需 root）"
	@echo "  make web          构建 Web 端 (先构建前端，再打包 cmd/web → dist/cofellow-web)"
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

# 前端产物构建：web/ → internal/webstatic/static/，随后被 //go:embed 编进二进制。
#
# 为什么必须是 app/web/remote 的前置依赖：三者都经 internal/webapi 链到
# internal/webstatic，而 embed 只认构建那一刻目录里已有的文件。以前没有人
# 把这一步挂进 Makefile，于是 `make app` 会静默打进「上一次谁手动跑过
# npm run build」的旧前端 —— 改了 web/src 却看不到变化，最难排查的一类问题。
#
# 只改 Go 代码时可以在命令行跳过，省掉约 40 秒：
#   make app WEB_SKIP=1
#
# 提前检查 node_modules 而不是让 npm 报错：缺失时的原生报错看不出是
# 「该在哪个目录装依赖」。
web-build:
ifeq ($(WEB_SKIP),)
	@test -d web/node_modules || { \
		echo "⚠️  web/node_modules 不存在，先在 web/ 装依赖：cd web && npm install"; \
		exit 1; }
	@echo "▸ 构建 Web 前端 (web/ → internal/webstatic/static/)"
	@cd web && npm run build
else
	@echo "▸ 跳过 Web 前端构建 (WEB_SKIP=1)"
endif

app: web-build
	MYGO_LDFLAGS="$(LDFLAGS)" go tool mygo build

dev:
	MYGO_LDFLAGS="$(LDFLAGS)" go tool mygo dev

gateway:
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o dist/cofellow-gateway ./cmd/gateway

gateway-pkg:
	VERSION="$(VERSION)" GATEWAY_URL="$(GATEWAY_URL)" ./scripts/package-gateway.sh

remote: web-build
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o dist/cofellow-remote ./cmd/remote

# 终端客户端（TUI）：纯静态 Go，零运行时依赖（不需要 GTK/WebKit）。
#
# 安装名固定为 cofellow-cli，与 GUI 的 /opt/cofellow/cofellow 分开，
# 避免两者抢 PATH。详见 docs/kernel/tui-and-distribution.md。
#
# 不注入 GATEWAY_URL：那是远程控制与手机配对用的，CLI 链不到那条路径，
# 把部署地址编进终端客户端只是噪音。
CLI_LDFLAGS := -s -w -X 'liyp.cc/cofellow/internal/buildinfo.Version=$(VERSION)'

cli:
	@mkdir -p dist
	CGO_ENABLED=0 go build -ldflags="$(CLI_LDFLAGS)" -o dist/cofellow-cli ./cmd/cli
	@echo "▸ 产物：dist/cofellow-cli ($(shell du -h dist/cofellow-cli | cut -f1))"
	@echo "▸ 直接运行：./dist/cofellow-cli    装到 PATH：make install-cli"

# 构建并立刻进入 TUI。传 ARGS 可附加参数，例如 make cli-run ARGS="-c"。
cli-run: cli
	@./dist/cofellow-cli $(ARGS)

# 安装到用户目录，不需要 root。
# 装在 ~/.local/bin 而不是 /usr/bin：与 GUI 的 /opt/cofellow/ 完全分开，
# 卸载时只需删一个文件。
install-cli: cli
	@mkdir -p $(HOME)/.local/bin
	@install -m 0755 dist/cofellow-cli $(HOME)/.local/bin/cofellow-cli
	@echo "▸ 已安装：$(HOME)/.local/bin/cofellow-cli"
	@case ":$$PATH:" in *":$(HOME)/.local/bin:"*) ;; *)
		echo "⚠️  $(HOME)/.local/bin 不在 PATH 里，加到 shell 配置后再直接敲 cofellow-cli";; esac

web: web-build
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
