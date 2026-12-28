# 部署相关参数：默认留空，不把任何人的服务器地址编进产物。
# 本机自用可以把它们放进 .env.local（已被 .gitignore 忽略），
# 也可以在命令行覆盖：make app GATEWAY_URL=wss://your-domain.example/agent
-include .env.local

GATEWAY_URL ?=
VERSION ?= 0.1.2
# 手机端构建参数：VARIANT 是 debug/release，ABI 留空打双架构，
# 也可只打单架构（arm64-v8a 真机 / x86_64 模拟器），见 mobile/scripts/build-android.sh
MOBILE_VARIANT ?= release
MOBILE_ABI ?=
# 云端插件市场：产物是可直接发布的静态站点（目录 + 插件包 + 首页）。
# MARKETPLACE_URL 是必填的站点根地址（生成插件包绝对下载地址用）。
MARKETPLACE_URL ?=
MARKETPLACE_OUT ?= dist/plugin-marketplace

# 纯 Go 单二进制的编译、ldflags 与版本注入全部收在 scripts/build.sh，
# 这里不再保存第二份 LDFLAGS（此前 Makefile / package-gateway.sh / release.yml
# 各存一份，必然漂移）。build.sh 会把 VERSION 同时注入 buildinfo.Version
# 与 config.AppVersion，并透传 GATEWAY_URL。
BUILD := VERSION='$(VERSION)' GATEWAY_URL='$(GATEWAY_URL)' ./scripts/build.sh
# 桌面 GUI 由 go tool mygo build 产出，但复用同一套 ldflags，避免版本/网关两处不同源。
MYGO_LDFLAGS := $(shell VERSION='$(VERSION)' GATEWAY_URL='$(GATEWAY_URL)' ./scripts/build.sh --print-ldflags)

.PHONY: help app dev web-build dist gateway gateway-pkg remote cli cli-run acp acp-registry install-cli web mobile-rn build test test-ui-nofont clean catalog marketplace doc-links

help:
	@echo "可用目标:"
	@echo "  make app          构建桌面端 (先构建 Web 前端，再 go tool mygo build → build/)"
	@echo "  make dev          启动桌面端开发模式 (go tool mygo dev)"
	@echo "  make dist         构建全部纯 Go 单二进制到 dist/ (cli/web/remote/gateway)"
	@echo "  make web-build    只构建 Web 前端产物 (web/ → internal/webstatic/static/)"
	@echo "  make gateway      构建中继网关 (输出至 dist/cofellow-gateway)"
	@echo "  make gateway-pkg  打包网关 deb/arch (复用 dist/cofellow-gateway, 产物 dist/gateway/)"
	@echo "  make remote       构建无头远程宿主机端 (输出至 dist/cofellow-remote)"
	@echo "  make cli          构建终端客户端 / TUI (输出至 dist/cofellow-cli)"
	@echo "  make acp          构建 ACP 适配入口 (输出至 dist/cofellow-acp，供编辑器驱动)"
	@echo "  make acp-registry 生成 ACP Registry 条目 (单二进制归档 + agent.json，输出至 dist/acp-registry/)"
	@echo "  make cli-run      构建并立刻运行终端客户端"
	@echo "  make install-cli  安装到 ~/.local/bin/cofellow-cli（无需 root）"
	@echo "  make web          构建 Web 端 (先构建前端，再打包 cmd/web → dist/cofellow-web)"
	@echo "  make mobile-rn       构建 React Native APK（默认 release 双架构）"
	@echo "  make build        验证全仓库 Go 包编译 (CGO_ENABLED=0)"
	@echo "  make test         运行全量测试 (-race，需要 CGO_ENABLED=1)"
	@echo "  make test-ui-nofont  在无字体环境跑桌面 UI 套件（复现 CI 渲染条件）"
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
# bun run build」的旧前端 —— 改了 web/src 却看不到变化，最难排查的一类问题。
#
# 只改 Go 代码时可以在命令行跳过，省掉约 30 秒：
#   make app WEB_SKIP=1
#
# 包管理器用 bun（web/ 与 mobile/ 各一份 bun.lock，见各 package.json）。
# 提前检查 node_modules 而不是让 bun 报错：缺失时的原生报错看不出是
# 「该在哪个目录装依赖」。
web-build:
ifeq ($(WEB_SKIP),)
	@test -d web/node_modules || { \
		echo "⚠️  web/node_modules 不存在，先在 web/ 装依赖：cd web && bun install"; \
		exit 1; }
	@echo "▸ 构建 Web 前端 (web/ → internal/webstatic/static/)"
	@cd web && bun run build
else
	@echo "▸ 跳过 Web 前端构建 (WEB_SKIP=1)"
endif

# 桌面端：mygo 负责打包（.app/deb/rpm/tar.gz），但版本号与 ldflags 必须和纯 Go
# 二进制同源。-version 让 mygo.json 的版本、产物命名与本进程内嵌版本一致。
app: web-build
	MYGO_LDFLAGS="$(MYGO_LDFLAGS)" go tool mygo build -version '$(VERSION)'

dev:
	MYGO_LDFLAGS="$(MYGO_LDFLAGS)" go tool mygo dev

# 当前平台一次出全部纯 Go 单二进制（cli/web/remote/gateway）。
# 与 .github/workflows/release.yml 走同一条 scripts/build.sh，产物一致。
dist: web-build
	$(BUILD) all

gateway:
	$(BUILD) gateway

# 打包网关 deb/arch：复用 make gateway 产出的 dist/cofellow-gateway，
# 不让脚本再编一份（旧写法会让同一二进制出现两个落点）。
gateway-pkg: gateway
	VERSION='$(VERSION)' GATEWAY_URL='$(GATEWAY_URL)' ./scripts/package-gateway.sh

remote: web-build
	$(BUILD) remote

# 终端客户端（TUI）：纯静态 Go，零运行时依赖（不需要 GTK/WebKit）。
#
# 安装名固定为 cofellow-cli，与 GUI 的 /opt/cofellow/cofellow 分开，
# 避免两者抢 PATH。详见 docs/kernel/tui-and-distribution.md。
#
# build.sh 默认对 cli 注入 GatewayURL；这是无害的（CLI 不使用它），
# 且保证与其它二进制同一套 ldflags，不再维护第二份。
cli:
	$(BUILD) cli

# ACP 入口：编辑器（Zed 等）把它当子进程启动，通过 stdio 上的 JSON-RPC 驱动。
# 与 GUI 完全分开：不抢单实例锁，stdout 只写协议帧。
acp:
	$(BUILD) acp

# ACP Registry 条目：交叉编译全部平台的 cofellow-acp 单二进制归档，
# 并生成可直接提交到 agentclientprotocol/registry 的 agent.json。
acp-registry:
	VERSION='$(VERSION)' ./scripts/package-acp-registry.sh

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
	$(BUILD) web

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

# 在「没有字体」的环境里跑桌面 UI 套件。
#
# CI runner 与开发机的字体集不同：mygo 在 Linux 上走 fontconfig，字体缺失时
# 行高、换行与渐变遮罩的表现都会变，凡是按像素或行数断言的用例就只在干净
# 环境上暴露（表现是「本机全绿、CI 红」）。这条目标同时隔离两件事——
# 空 fontconfig（没有字体）与空 HOME（读不到本机 ~/.zcode 的插件目录）——
# 精确复现 CI 的渲染与宿主条件，8 分钟级跑完，比推一次 CI 等 12 分钟快。
#
# 假 HOME 与 TMPDIR 都落在 /var/tmp（磁盘）而不是 /tmp（多数机器上是 tmpfs）：
# 套件会建库建目录吃掉上 GB，跑在 tmpfs 上容易撞 ENOSPC，把正常用例拖成
# 「build failed」。每次开跑先清空上一轮的 HOME，免得残留被当本机状态读进去；
# 清之前先 chmod，因为有的用例会把 go 的模块缓存写进去（只读权限删不掉）。
test-ui-nofont:
	@chmod -R u+w /var/tmp/cofellow-fc/home 2>/dev/null || true
	@rm -rf /var/tmp/cofellow-fc/home /var/tmp/cofellow-test
	@mkdir -p /var/tmp/cofellow-fc/home /var/tmp/cofellow-test
	@echo '<?xml version="1.0"?><fontconfig><cachedir>/var/tmp/cofellow-fc/cache</cachedir></fontconfig>' \
		> /var/tmp/cofellow-fc/fonts.conf
	TMPDIR=/var/tmp/cofellow-test \
	HOME=/var/tmp/cofellow-fc/home \
	FONTCONFIG_FILE=/var/tmp/cofellow-fc/fonts.conf \
	GOPATH="$$(go env GOPATH)" GOMODCACHE="$$(go env GOMODCACHE)" GOCACHE="$$(go env GOCACHE)" \
		CGO_ENABLED=1 go test -race -timeout 30m ./internal/ui/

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
