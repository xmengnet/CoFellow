// Release 签名：把 android/app/build.gradle 的 release 变体从 debug key
// 换成真正的 release keystore，并在缺少签名材料时让构建失败。
//
// 为什么必须做成 config plugin：android/ 是 `expo prebuild` 生成的（CNG，
// 已被 .gitignore 忽略），手改 build.gradle 会在下次 prebuild 时被覆盖。
//
// 签名材料来源（按优先级）：
//   1. 环境变量 COFELLOW_ANDROID_STORE_FILE / _STORE_PASSWORD / _KEY_ALIAS /
//      _KEY_PASSWORD —— CI 用，值来自仓库 secrets；
//   2. android/keystore.properties —— 本地用，格式见 ~/.keystores/README.md
//      （key.store / key.alias / key.storePassword / key.keyPassword）。
//
// 两者都没有时，`assembleRelease` 会因「Keystore file not set for signing
// config release」直接失败。这是刻意的：不允许产出用 debug key 签名的
// release 包——那种包能装，但升级链、应用市场与「同签名覆盖安装」全都不成立。

const { withAppBuildGradle } = require('expo/config-plugins');

// 读取签名材料的 Gradle 脚本，插在 android { } 之前。
const PREAMBLE = `
// CoFellow: release 签名材料（见 plugins/withReleaseSigning.js）。
def cofellowKeystoreProps = new Properties()
def cofellowKeystorePropsFile = rootProject.file("keystore.properties")
if (cofellowKeystorePropsFile.exists()) {
    cofellowKeystorePropsFile.withInputStream { cofellowKeystoreProps.load(it) }
}
def cofellowSigning = [
    storeFile: System.getenv("COFELLOW_ANDROID_STORE_FILE") ?: cofellowKeystoreProps.getProperty("key.store"),
    storePassword: System.getenv("COFELLOW_ANDROID_STORE_PASSWORD") ?: cofellowKeystoreProps.getProperty("key.storePassword"),
    keyAlias: System.getenv("COFELLOW_ANDROID_KEY_ALIAS") ?: cofellowKeystoreProps.getProperty("key.alias"),
    keyPassword: System.getenv("COFELLOW_ANDROID_KEY_PASSWORD") ?: cofellowKeystoreProps.getProperty("key.keyPassword"),
]
`;

// 只在材料齐全时才填字段：缺材料时 signingConfigs.release 保持空，
// assembleRelease 会明确报错，而不是悄悄回落到 debug key。
const RELEASE_SIGNING = `        release {
            if (cofellowSigning.storeFile) {
                storeFile file(cofellowSigning.storeFile)
                storePassword cofellowSigning.storePassword
                keyAlias cofellowSigning.keyAlias
                keyPassword cofellowSigning.keyPassword
            }
        }
`;

module.exports = function withReleaseSigning(config) {
  return withAppBuildGradle(config, (cfg) => {
    let src = cfg.modResults.contents;
    // 幂等：prebuild 可能被重复执行，已经打过补丁就跳过。
    if (src.includes('cofellowSigning')) {
      return cfg;
    }

    if (!src.includes('\nandroid {')) {
      throw new Error('withReleaseSigning: 找不到 android { 块，无法注入签名脚本');
    }
    src = src.replace('\nandroid {', `${PREAMBLE}\nandroid {`);

    const signingConfigsAt = src.indexOf('signingConfigs {');
    if (signingConfigsAt < 0) {
      throw new Error('withReleaseSigning: 找不到 signingConfigs 块');
    }
    const afterSigningConfigsOpen = src.indexOf('\n', signingConfigsAt) + 1;
    src =
      src.slice(0, afterSigningConfigsOpen) +
      RELEASE_SIGNING +
      src.slice(afterSigningConfigsOpen);

    // release 变体改用 release 签名。按位置替换而不是正则：buildTypes 里
    // debug 与 release 各有一行 signingConfig，正则很容易改错那一个。
    const buildTypesAt = src.indexOf('buildTypes {');
    const releaseAt = buildTypesAt < 0 ? -1 : src.indexOf('release {', buildTypesAt);
    const debugSigning = 'signingConfig signingConfigs.debug';
    const signingAt = releaseAt < 0 ? -1 : src.indexOf(debugSigning, releaseAt);
    if (signingAt < 0) {
      throw new Error('withReleaseSigning: 找不到 release 变体的 signingConfig 行');
    }
    src =
      src.slice(0, signingAt) +
      'signingConfig signingConfigs.release' +
      src.slice(signingAt + debugSigning.length);

    cfg.modResults.contents = src;
    return cfg;
  });
};
