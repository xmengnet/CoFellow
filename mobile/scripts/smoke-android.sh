#!/usr/bin/env bash
# 在模拟器/真机上跑一遍 M1 冒烟：安装 → 启动 → 截图。
#
#   ./scripts/smoke-android.sh [apk]
#
# 只做「能装、能启动、截到图」这三件事；配对与业务验证看 docs/status/
# mobile-rn-2026-11-29.md §8 的验收步骤（需要桌面在线，不适合脚本硬编码）。

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
APK="${1:-$ROOT/android/app/build/outputs/apk/release/app-release.apk}"
OUT="${OUT:-/tmp/cofellow-rn}"
mkdir -p "$OUT"

if [ ! -f "$APK" ]; then
  echo "找不到 APK：$APK（先跑 scripts/build-android.sh release）" >&2
  exit 1
fi

echo "安装 $APK"
adb install -r "$APK"

echo "清日志并启动"
adb logcat -c || true
adb shell am force-stop cc.liyp.cofellow
adb shell am start -n cc.liyp.cofellow/.MainActivity

sleep 4
adb exec-out screencap -p > "$OUT/launch.png"
echo "截图：$OUT/launch.png"

echo "最近的崩溃/错误日志："
adb logcat -d -t 200 | grep -E "FATAL|AndroidRuntime|ReactNativeJS.*(Error|error)" | tail -20 || true
