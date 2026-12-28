#!/usr/bin/env bash
# 纯 Go 单二进制（CLI / Web / Remote / Gateway）的唯一编译入口。
#
# 为什么要有这个脚本：以前同一批二进制有三种编法——
#   - Makefile 里一套 LDFLAGS（没有 -trimpath）；
#   - scripts/package-gateway.sh 里又一套（有 -trimpath，版本注入不同）；
#   - .github/workflows/release.yml 里内联一段 go build 循环（漏了 GatewayURL）。
# 三份拷贝必然漂移：本地 `make web` 的产物和发版的产物并不一致。
# 现在全部收敛到这里，Makefile、打包脚本与 CI 都调用它，ldflags 只此一份。
#
# 桌面 GUI 不走这里：它由 `go tool mygo build` 产出 .app/deb/rpm，
# 但 ldflags 仍复用本脚本的 --print-ldflags，保证版本/网关注入同源。
#
# 用法：
#   scripts/build.sh [all|cli|web|remote|gateway|acp] ...
#   scripts/build.sh all                       # 当前平台一次出全部
#   scripts/build.sh gateway                   # 只出网关
#   scripts/build.sh --print-ldflags           # 只打印 ldflags（供 mygo 复用）
#
# 环境变量（均可命令行/环境覆盖，先读仓库根 .env.local）：
#   VERSION       版本号，注入 buildinfo.Version 与 config.AppVersion，默认 0.1.2
#   GATEWAY_URL   网关地址，仅非空时注入；留空 = 不自建网关
#   GOOS/GOARCH   目标平台，默认取 go env（交叉编译时显式传）
#   OUTDIR        产物目录，默认 dist
#
# 产物：$OUTDIR/cofellow-<name>[.exe]

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# 本机部署参数（域名、版本）放 .env.local，不进公开仓库。
#
# 优先级：显式环境变量 > .env.local > 内置默认。
# 必须在 source 前记住「调用方是否显式传了这个变量」（用 +x 判断，
# 区分「设为空」和「未设置」），否则 .env.local 会把命令行 / Makefile / CI
# 显式传入的值覆盖掉——`GATEWAY_URL="" ./build.sh` 想留空反而被写成域名。
_env_version_set=${VERSION+x}; _env_version=${VERSION-}
_env_gw_set=${GATEWAY_URL+x}; _env_gw=${GATEWAY_URL-}
if [ -f .env.local ]; then
    # shellcheck disable=SC1091
    . ./.env.local
fi
if [ -n "$_env_version_set" ]; then VERSION="$_env_version"; fi
if [ -n "$_env_gw_set" ]; then GATEWAY_URL="$_env_gw"; fi

VERSION="${VERSION:-0.1.2}"
GATEWAY_URL="${GATEWAY_URL:-}"
GOOS="${GOOS:-$(go env GOOS)}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
OUTDIR="${OUTDIR:-dist}"

# ldflags 的唯一来源（注意：-trimpath 是 go build 的 flag，不能写进 -ldflags，
# 它在 build_one 里单独传；mygo 那条路径由 mygo 自己处理）。
#
# 注入两个版本字段，是因为它们此前是两份互不相干的来源：
#   buildinfo.Version 供 --version / 更新检查；
#   config.AppVersion 供 UI 底栏与 HTTP User-Agent。
# 不一起注入，`make app VERSION=0.2.0` 后界面仍显示 v0.1.0。
ldflags=""
ldflags+="-s -w"
ldflags+=" -X 'liyp.cc/cofellow/internal/buildinfo.Version=${VERSION}'"
ldflags+=" -X 'liyp.cc/cofellow/internal/config.AppVersion=${VERSION}'"
if [ -n "$GATEWAY_URL" ]; then
    ldflags+=" -X 'liyp.cc/cofellow/internal/buildinfo.GatewayURL=${GATEWAY_URL}'"
fi

# --print-ldflags：给 Makefile 复用同一套注入，不产出任何文件。
if [ "${1:-}" = "--print-ldflags" ]; then
    printf '%s\n' "$ldflags"
    exit 0
fi

targets=("$@")
if [ ${#targets[@]} -eq 0 ]; then
    targets=(all)
fi
# all 展开为全部纯 Go 二进制。
if [ "${targets[0]}" = "all" ]; then
    targets=(cli web remote gateway acp)
fi

ext=""
[ "$GOOS" = "windows" ] && ext=".exe"

mkdir -p "$OUTDIR"

build_one() {
    local name="$1"
    local out="$OUTDIR/cofellow-${name}${ext}"
    echo "▸ 编译 ${GOOS}/${GOARCH} cofellow-${name} → ${out}"
    CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
        go build -trimpath -ldflags "$ldflags" -o "$out" "./cmd/${name}"
}

for t in "${targets[@]}"; do
    case "$t" in
        cli|web|remote|gateway|acp) build_one "$t" ;;
        *)
            echo "未知目标：$t（可选：all cli web remote gateway acp）" >&2
            exit 2
            ;;
    esac
done

echo ""
echo "✅ 完成，产物在 ${OUTDIR}："
for t in "${targets[@]}"; do
    f="${OUTDIR}/cofellow-${t}${ext}"
    [ -f "$f" ] && echo "  $(du -h "$f" | cut -f1)	$f"
done
