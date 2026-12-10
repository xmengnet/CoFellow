#!/usr/bin/env bash
# 把 cofellow-gateway 打成 deb 与 Arch Linux 包（.pkg.tar.zst）。
#
# 用 nfpm 而不是手写 deb 目录 / makepkg：
#   - nfpm 一个配置同时产出 deb 与 Arch 包，两者内容（二进制、systemd 单元、
#     凭据模板、安装脚本）保持同源，不会因为两份手写脚本而漂移；
#   - 不需要 dpkg-deb（Debian 专属）也不需要 Arch 环境（makepkg 只能在 Arch 上跑），
#     因此在任何有 Go 的机器上都能出包。
#
# 用法：
#   scripts/package-gateway.sh              # 当前架构，版本取 buildinfo 默认
#   VERSION=1.2.3 scripts/package-gateway.sh
#   GOARCH=arm64 scripts/package-gateway.sh # 交叉编译
#
# 部署相关变量（都可用环境变量覆盖）：
#   GATEWAY_URL  网关的桌面控制端点；留空则不注入，客户端显示「未配置」
#   MAINTAINER   包维护者，写入 deb/rpm 元数据
#
# 仓库根若有 .env.local，会先被 source（该文件已被 .gitignore 忽略）。
#
# 产物：dist/gateway/
#   cofellow-gateway_<ver>_<arch>.deb
#   cofellow-gateway-<ver>-1-<arch>.pkg.tar.zst

set -euo pipefail

cd "$(dirname "$0")/.."

# 本机部署参数（域名、维护者）放在 .env.local，不进公开仓库。
if [ -f .env.local ]; then
    # shellcheck disable=SC1091
    . ./.env.local
fi

VERSION="${VERSION:-0.1.0}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
GOOS="${GOOS:-linux}"
DIST="dist/gateway"

# 网关地址在编译期注入：它是部署事实，不该来自运行时配置
# （详见 internal/buildinfo/buildinfo.go 的注释）。留空表示未部署网关。
GATEWAY_URL="${GATEWAY_URL:-}"
# 包元数据里的维护者；公开仓库不给个人邮箱，部署方自行覆盖。
MAINTAINER="${MAINTAINER:-CoFellow contributors <contributors@users.noreply.github.com>}"

if ! command -v nfpm >/dev/null 2>&1; then
    echo "❌ 需要 nfpm：go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest" >&2
    exit 1
fi

echo "▸ 版本 $VERSION  架构 $GOOS/$GOARCH  网关 $GATEWAY_URL"

mkdir -p "$DIST"

# 二进制不在这里再编一份：复用 scripts/build.sh（唯一编译入口）。
# GOARCH/GOOS/VERSION/GATEWAY_URL 通过环境变量透传，交叉编译也由它处理。
# Go 构建有缓存：`make gateway-pkg` 会先跑 `make gateway`，这里再调一次只命中缓存，
# 但能保证二进制一定与当前版本/架构一致，不再出现两个落点。
echo "▸ 编译网关（scripts/build.sh gateway）…"
VERSION="$VERSION" GATEWAY_URL="$GATEWAY_URL" GOOS="$GOOS" GOARCH="$GOARCH" \
    ./scripts/build.sh gateway

BIN="dist/cofellow-gateway"
echo "▸ 产物大小：$(du -h "$BIN" | cut -f1)"

export VERSION GOARCH MAINTAINER

echo "▸ 打 deb…"
nfpm package -f packaging/gateway/nfpm.yaml -p deb -t "$DIST"

echo "▸ 打 Arch 包…"
nfpm package -f packaging/gateway/nfpm.yaml -p archlinux -t "$DIST"

# go_arch_to_pkgname 把 Go 的 GOARCH 映射成 Arch 包惯用的架构名。
#
# 两者对同一架构用不同拼写（amd64 vs x86_64、arm64 vs aarch64），
# 而 nfpm 产出 Arch 包时用的是后者——提示里给错名字会让用户复制粘贴失败。
go_arch_to_pkgname() {
    case "$1" in
        amd64) echo "x86_64" ;;
        arm64) echo "aarch64" ;;
        arm)   echo "armv7h" ;;
        386)   echo "i686" ;;
        *)     echo "$1" ;;
    esac
}

echo ""
echo "✅ 完成，产物在 $DIST："
ls -lh "$DIST" | grep -E '\.deb$|\.pkg\.tar\.zst$' || true
echo ""
# Arch 与 Debian 对同一架构用不同名字（x86_64 vs amd64），
# 因此安装提示要按实际产物文件名给出，不能统一用 GOARCH。
ARCH_PKG_NAME="$(go_arch_to_pkgname "$GOARCH")"

echo "安装："
echo "  Debian/Ubuntu: sudo dpkg -i $DIST/cofellow-gateway_${VERSION}_${GOARCH}.deb"
echo "  Arch:          sudo pacman -U $DIST/cofellow-gateway-${VERSION}-1-${ARCH_PKG_NAME}.pkg.tar.zst"
echo ""
echo "安装后直接 systemctl enable --now cofellow-gateway 即可，无需任何凭据。"
