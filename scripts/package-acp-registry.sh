#!/usr/bin/env bash
# 生成 ACP Registry 条目：只含 cofellow-cli 的单二进制归档 + agent.json。
#
# ACP 入口是 `cofellow-cli acp`（同一二进制 + 子命令，与 opencode/gemini 等一致），
# 所以归档里放 cofellow-cli，清单里用 args: ["acp"] 启动。
#
# 为什么单独打包：注册表按平台下载归档、解出 cmd 指向的可执行文件。
# 整包（cofellow-bin-*.tar.gz）里塞了 cli/web/remote/gateway 四个二进制，
# 为装一个 ACP 入口下 100MB 既浪费带宽，也让 sha256 失去「校验这一个文件」的意义。
#
# 用法：
#   scripts/package-acp-registry.sh                 # 交叉编译全部平台，产物在 dist/acp-registry/
#   scripts/package-acp-registry.sh linux/amd64     # 只打一个平台（调试用）
#
# 环境变量：
#   VERSION     版本号（默认读 .env.local 或 0.1.2）
#   BASE_URL    归档的下载前缀，默认 GitHub Release 地址
#   OUTDIR      产物目录，默认 dist/acp-registry
#
# 产物：
#   $OUTDIR/cofellow-cli-<platform>.tar.gz|.zip
#   $OUTDIR/agent.json      ← 直接提交到 agentclientprotocol/registry 的 <id>/agent.json
#   $OUTDIR/icon.svg
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if [ -f .env.local ]; then
    # shellcheck disable=SC1091
    . ./.env.local
fi

VERSION="${VERSION:-0.1.2}"
OUTDIR="${OUTDIR:-dist/acp-registry}"
REPO_URL="${REPO_URL:-https://github.com/xmengnet/CoFellow}"
BASE_URL="${BASE_URL:-${REPO_URL}/releases/download/v${VERSION}}"

# 平台映射：Go 的 GOOS/GOARCH → 注册表的平台标识。
PLATFORMS=(
    "linux/amd64:linux-x86_64"
    "linux/arm64:linux-aarch64"
    "darwin/amd64:darwin-x86_64"
    "darwin/arm64:darwin-aarch64"
    "windows/amd64:windows-x86_64"
    "windows/arm64:windows-aarch64"
)
if [ $# -gt 0 ]; then
    want="$1"
    filtered=()
    for entry in "${PLATFORMS[@]}"; do
        case "$entry" in
            "$want":*) filtered+=("$entry") ;;
        esac
    done
    if [ ${#filtered[@]} -eq 0 ]; then
        echo "未知平台：$want（可选：linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64）" >&2
        exit 2
    fi
    PLATFORMS=("${filtered[@]}")
fi

# ldflags 与其它二进制同源：版本号只此一份。
LDFLAGS="$(VERSION="$VERSION" ./scripts/build.sh --print-ldflags)"

mkdir -p "$OUTDIR"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "▸ 版本 $VERSION，产物目录 $OUTDIR"

# 每个平台一段 JSON，最后拼进 distribution.binary。
binary_json=""
for entry in "${PLATFORMS[@]}"; do
    gopair="${entry%%:*}"       # linux/amd64
    platform="${entry##*:}"     # linux-x86_64
    goos="${gopair%%/*}"
    goarch="${gopair##*/}"

    ext=""
    if [ "$goos" = "windows" ]; then ext=".exe"; fi

    bin="$work/cofellow-cli${ext}"
    echo "▸ 编译 ${goos}/${goarch} → cofellow-cli${ext}"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
        go build -trimpath -ldflags "$LDFLAGS" -o "$bin" ./cmd/cli

    if [ "$goos" = "windows" ]; then
        archive="$OUTDIR/cofellow-cli-${platform}.zip"
        ( cd "$work" && zip -9 -q "$archive" "cofellow-cli${ext}" )
    else
        archive="$OUTDIR/cofellow-cli-${platform}.tar.gz"
        tar -czf "$archive" -C "$work" "cofellow-cli${ext}"
    fi

    sha="$(sha256sum "$archive" | awk '{print $1}')"
    name="$(basename "$archive")"
    echo "  → $name  sha256=$sha"

    if [ -n "$binary_json" ]; then binary_json+=","; fi
    binary_json+="
      \"${platform}\": {
        \"archive\": \"${BASE_URL}/${name}\",
        \"sha256\": \"${sha}\",
        \"cmd\": \"./cofellow-cli${ext}\",
        \"args\": [\"acp\"]
      }"
done

cat > "$OUTDIR/agent.json" <<EOF
{
  "id": "cofellow",
  "name": "CoFellow",
  "version": "${VERSION}",
  "description": "本地优先的 AI 编程助手：Go 单二进制、原生桌面端与终端客户端，支持记忆、技能、插件与多智能体协作。",
  "repository": "${REPO_URL}",
  "website": "${REPO_URL}",
  "authors": ["CoFellow"],
  "license": "MIT",
  "license_url": "${REPO_URL}/blob/main/LICENSE",
  "distribution": {
    "binary": {${binary_json}
    }
  }
}
EOF

cp packaging/acp-registry/icon.svg "$OUTDIR/icon.svg"

echo
echo "✅ 完成："
echo "   $OUTDIR/agent.json"
echo "   $OUTDIR/icon.svg"
echo "   $(ls -1 "$OUTDIR" | grep -c 'cofellow-cli-') 个平台归档"
echo
echo "提交到注册表：把 agent.json 与 icon.svg 放进 agentclientprotocol/registry 的 cofellow/ 目录。"
