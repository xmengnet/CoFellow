// 固定 Android 原生工具链版本，避免每次 prebuild 后被 Expo 的默认值带走。
//
// 为什么需要：Expo 58 的 `expo-root-project` 插件用 `extra.setIfNotExist(...)`
// 读取这几个版本，默认 ndk 27.1 / buildTools 37.0.0。这机器上装的是
// NDK 27.0.12077973 与 build-tools 36.0.0——不固定的话，Gradle 会去
// 自动下载 27.1 的 NDK（约 1GB），在代理网络下要等很久。
//
// 机制：在 android/build.gradle 开头写一个 `ext { ... }` 块。
// 插件的 setIfNotExist 看到已存在就不覆盖，于是我们赢。
//
// 只在需要用已装版本时改这里；如果将来换机/升级 SDK，改 pin 值即可。

const { withProjectBuildGradle } = require('expo/config-plugins');

const MARKER = '// @cofellow-pinned-android-sdk';

const PINNED = {
  ndkVersion: '27.0.12077973',
  buildToolsVersion: '36.0.0',
};

module.exports = function withPinnedAndroidSdk(config) {
  return withProjectBuildGradle(config, (cfg) => {
    if (cfg.modResults.language !== 'groovy') return cfg;
    const contents = cfg.modResults.contents;
    if (contents.includes(MARKER)) return cfg;

    const ext = Object.entries(PINNED)
      .map(([k, v]) => `  ${k} = "${v}"`)
      .join('\n');

    cfg.modResults.contents = `${MARKER}\n// 由 plugins/withPinnedAndroidSdk.js 写入；改值请改那个文件。\next {\n${ext}\n}\n\n${contents}`;
    return cfg;
  });
};
