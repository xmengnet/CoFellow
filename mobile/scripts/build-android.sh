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

# CNG 工程一旦生成就不会自动跟 app.json 变化：orientation 从 portrait 改成
# default 后，复用的 AndroidManifest 仍是 android:screenOrientation="portrait"，
# 平板横屏会被系统塞进中间一条竖屏窄列（2026-12 小米平板用户报障）。
# 每次构建前校验一次；不一致先重跑 prebuild（mods 会重写 manifest），
# 仍不一致就直接改属性兜底。
EXPECTED_ORIENTATION="$(node -p 'const o=require("./app.json").expo.orientation || "default"; o === "default" ? "unspecified" : o')"
MANIFEST="android/app/src/main/AndroidManifest.xml"
if ! grep -q "android:screenOrientation=\"${EXPECTED_ORIENTATION}\"" "$MANIFEST"; then
  echo "AndroidManifest 的 screenOrientation 与 app.json 不一致（期望 ${EXPECTED_ORIENTATION}），重新 prebuild…"
  npx expo prebuild -p android --no-install
  if ! grep -q "android:screenOrientation=\"${EXPECTED_ORIENTATION}\"" "$MANIFEST"; then
    echo "prebuild 未更新 screenOrientation，直接修正 AndroidManifest…"
    python3 - "$EXPECTED_ORIENTATION" <<'PY'
import re
import sys

path = "android/app/src/main/AndroidManifest.xml"
want = sys.argv[1]
source = open(path, encoding="utf-8").read()
patched = re.sub(r'android:screenOrientation="[^"]*"', f'android:screenOrientation="{want}"', source, count=1)
if patched == source:
    patched = re.sub(
        r'(<activity[^>]*android:name="\.MainActivity")',
        r'\1 android:screenOrientation="' + want + r'"',
        source,
        count=1,
    )
if patched == source:
    raise SystemExit("无法在 AndroidManifest 中写入 screenOrientation")
open(path, "w", encoding="utf-8").write(patched)
PY
  fi
fi

# 通知小图标只是资源文件：android/ 已存在时不会再跑 withNotificationIcon
# 插件，改了 assets/notification-icon.png 就会一直是旧的（超级岛头像画成
# 一块空白圆角方块），所以每次构建前同步一次。
mkdir -p android/app/src/main/res/drawable
cp -f assets/notification-icon.png android/app/src/main/res/drawable/ic_notification.png

# 应用图标（mipmap）同理：icon.png / adaptive-icon.png 改了不会自动进 android/。
./scripts/sync-android-icons.sh

# 原生模块（Live Updates）同理：withLiveUpdateModule 也只在 prebuild 时把
# native/live-update/*.kt 拷进 android 工程，复用 android/ 时改动不会生效。
mkdir -p android/app/src/main/java/cc/liyp/cofellow/liveupdate
cp -f native/live-update/*.kt android/app/src/main/java/cc/liyp/cofellow/liveupdate/

# release 签名材料：本地放 mobile/keystore.properties（已被 .gitignore 忽略），
# 这里拷进 android/ 供 withReleaseSigning 注入的 Gradle 脚本读取；CI 则直接
# 用 COFELLOW_ANDROID_* 环境变量。两者都没有时直接失败——不允许产出用
# debug key 签名的 release 包（那种包能装，但覆盖安装与升级链都不成立）。
if [ "$VARIANT" = "release" ]; then
  if [ -f "$ROOT/keystore.properties" ]; then
    cp -f "$ROOT/keystore.properties" "$ROOT/android/keystore.properties"
  fi
  if [ -z "${COFELLOW_ANDROID_STORE_FILE:-}" ] && [ ! -f "$ROOT/android/keystore.properties" ]; then
    echo "缺少 release 签名材料：" >&2
    echo "  - 本地：把 key.store / key.alias / key.storePassword / key.keyPassword" >&2
    echo "    写进 mobile/keystore.properties（格式见 ~/.keystores/README.md）；或" >&2
    echo "  - CI：设置 COFELLOW_ANDROID_STORE_FILE / _STORE_PASSWORD / _KEY_ALIAS / _KEY_PASSWORD。" >&2
    exit 1
  fi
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
