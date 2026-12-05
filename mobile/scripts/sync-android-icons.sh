#!/usr/bin/env bash
# sync-android-icons.sh：把 assets/ 里的应用图标同步进已存在的 android/ 工程。
#
# 为什么要这个脚本：Expo 的 CNG（prebuild）只在首次生成 android/ 时跑；
# 之后复用 android/ 目录，改了 assets/icon.png 或 adaptive-icon.png 都不会
# 反映到 mipmap 里，装到手机上还是旧图标。build-android.sh 每次构建前调用这里。
#
# 依赖：rsvg-convert（矢量渲染）与 ImageMagick（缩放/合成）。
# 缺工具时直接报错，不静默跳过——否则会以为图标换了、实际还是旧的。

set -euo pipefail

cd "$(dirname "$0")/.."

if [ ! -d android ]; then
  echo "sync-android-icons: android/ 不存在，跳过（prebuild 会自己生成图标）"
  exit 0
fi

for tool in rsvg-convert magick; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "sync-android-icons: 缺少 $tool，无法同步图标" >&2
    exit 1
  fi
done

RES=android/app/src/main/res
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# 源图：adaptive-icon.png 是居中的前景层（内容占 66%），icon.png 是满铺方形。
magick assets/icon.png -resize 1024x1024 "$TMP/square.png"
magick assets/adaptive-icon.png -resize 1024x1024 -background none -gravity center \
  -extent 1024x1024 "$TMP/foreground.png"
# 圆形版：方形图标套圆形遮罩。
magick "$TMP/square.png" \
  \( -size 1024x1024 xc:none -fill white -draw "circle 512,512 512,0" \) \
  -alpha off -compose CopyOpacity -composite "$TMP/round.png"

for d in mdpi hdpi xhdpi xxhdpi xxxhdpi; do
  dir="$RES/mipmap-$d"
  [ -d "$dir" ] || continue
  case "$d" in
    mdpi) s=48; f=108 ;;
    hdpi) s=72; f=162 ;;
    xhdpi) s=96; f=216 ;;
    xxhdpi) s=144; f=324 ;;
    xxxhdpi) s=192; f=432 ;;
  esac
  magick "$TMP/square.png" -resize "${s}x${s}" -define webp:lossless=true "$dir/ic_launcher.webp"
  magick "$TMP/round.png" -resize "${s}x${s}" -define webp:lossless=true "$dir/ic_launcher_round.webp"
  magick "$TMP/foreground.png" -resize "${f}x${f}" -define webp:lossless=true "$dir/ic_launcher_foreground.webp"
done

echo "sync-android-icons: 已同步 mipmap 图标"
