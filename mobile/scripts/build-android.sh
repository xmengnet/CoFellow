#!/usr/bin/env bash
# 构建 Android APK（debug 或 release），可选只打进一个 ABI。
#
#   ./scripts/build-android.sh                  # debug APK（arm64 + x86_64）
#   ./scripts/build-android.sh release          # release APK（双 ABI，模拟器/真机通用）
#   ./scripts/build-android.sh release arm64-v8a  # release APK，只含真机 ABI（更小）
#   ./scripts/build-android.sh release x86_64     # release APK，只含模拟器 ABI
#
# 为什么把 JAVA_HOME / ANDROID_HOME 写死在脚本里而不是靠环境变量：
# 这台机器默认 JDK 是 27，而 AGP 只支持到 21 —— 用 27 会在
# 「Cannot use this JDK」处失败。SDK 同理：不在 PATH 里时 Gradle 找不到。
# 这两个都是"每次换终端就会忘"的坑，收进脚本比写进文档可靠。

set -euo pipefail

VARIANT="${1:-debug}"
ABI="${2:-}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

export JAVA_HOME="${JAVA_HOME:-/usr/lib/jvm/java-21-openjdk}"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Android/Sdk}"
export ANDROID_SDK_ROOT="$ANDROID_HOME"

if [ ! -d "$ANDROID_HOME" ]; then
  echo "找不到 Android SDK：$ANDROID_HOME" >&2
  exit 1
fi
if [ ! -x "$JAVA_HOME/bin/java" ]; then
  echo "找不到 JDK 21：$JAVA_HOME" >&2
  exit 1
fi
echo "JAVA_HOME=$JAVA_HOME"
echo "ANDROID_HOME=$ANDROID_HOME"

# 首次构建时生成 android/（CNG）；之后复用，除非显式重跑 prebuild。
if [ ! -d android ]; then
  npx expo prebuild -p android
fi

cd android
TASK="assemble$(tr '[:lower:]' '[:upper:]' <<< "${VARIANT:0:1}")${VARIANT:1}"
if [ -n "$ABI" ]; then
  echo "ABI=$ABI（只打这一种架构）"
  ./gradlew "$TASK" "-PreactNativeArchitectures=$ABI"
else
  ./gradlew "$TASK"
fi

# 复制到 mobile/dist/，路径稳定、好交付（dist/ 在 .gitignore 里）。
mkdir -p "$ROOT/dist"
SUFFIX=""
if [ -n "$ABI" ]; then
  SUFFIX="-$ABI"
fi
for apk in "$ROOT/android/app/build/outputs/apk/$VARIANT/"*.apk; do
  [ -f "$apk" ] || continue
  cp -f "$apk" "$ROOT/dist/cofellow-rn-$VARIANT-$(date +%Y%m%d-%H%M)$SUFFIX.apk"
done
ls -lh "$ROOT/dist" | tail -3
