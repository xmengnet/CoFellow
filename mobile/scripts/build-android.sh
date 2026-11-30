#!/usr/bin/env bash
# 构建 Android APK（debug 或 release）。
#
#   ./scripts/build-android.sh            # debug APK
#   ./scripts/build-android.sh release    # release APK（未配签名则用 debug key）
#
# 为什么把 JAVA_HOME / ANDROID_HOME 写死在脚本里而不是靠环境变量：
# 这台机器默认 JDK 是 27，而 AGP 只支持到 21 —— 用 27 会在
# 「Cannot use this JDK」处失败。SDK 同理：不在 PATH 里时 Gradle 找不到。
# 这两个都是"每次换终端就会忘"的坑，收进脚本比写进文档可靠。

set -euo pipefail

VARIANT="${1:-debug}"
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
./gradlew "assemble$(tr '[:lower:]' '[:upper:]' <<< "${VARIANT:0:1}")${VARIANT:1}"

# 复制到 mobile/dist/，路径稳定、好交付（dist/ 在 .gitignore 里）。
mkdir -p "$ROOT/dist"
for apk in "$ROOT/android/app/build/outputs/apk/$VARIANT/"*.apk; do
  [ -f "$apk" ] || continue
  cp -f "$apk" "$ROOT/dist/cofellow-rn-$VARIANT-$(date +%Y%m%d-%H%M).apk"
done
ls -la "$ROOT/dist" | tail -3
