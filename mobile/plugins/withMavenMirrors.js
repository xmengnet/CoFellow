// 给 Gradle 加国内镜像（阿里云），放在 google()/mavenCentral() **之前**。
//
// 为什么需要：这台机器出网走代理，直连 dl.google.com 一个 1MB 的 AAR 要 4 秒、
// 大依赖更慢；同样的文件经阿里云镜像 0.3 秒。首次构建要拉几百个产物，
// 差距就是"几十分钟"和"几分钟"。
//
// 保留 google()/mavenCentral()/jitpack 作为兜底：镜像缺什么就回落到原源，
// 不会因为镜像不全而构建失败。
//
// 机制：直接改写 `expo prebuild` 生成的 android/build.gradle 里的两个
// repositories 块；用固定标记幂等，重复 prebuild 不会叠加。

const { withProjectBuildGradle } = require('expo/config-plugins');

const MARKER = '// @cofellow-maven-mirrors';

const MIRRORS = `    maven { url 'https://maven.aliyun.com/repository/gradle-plugin' }
    maven { url 'https://maven.aliyun.com/repository/google' }
    maven { url 'https://maven.aliyun.com/repository/public' }
`;

module.exports = function withMavenMirrors(config) {
  return withProjectBuildGradle(config, (cfg) => {
    if (cfg.modResults.language !== 'groovy') return cfg;
    let contents = cfg.modResults.contents;
    if (contents.includes(MARKER)) return cfg;

    // buildscript 与 allprojects 的 repositories 都是模板里固定的形状；
    // 找不到就不动（宁可不加速，也不要破坏构建）。
    const buildscriptBlock = `  repositories {
    google()
    mavenCentral()
  }`;
    const allprojectsBlock = `  repositories {
    google()
    mavenCentral()
    maven { url 'https://www.jitpack.io' }
  }`;

    if (!contents.includes(buildscriptBlock) || !contents.includes(allprojectsBlock)) {
      return cfg;
    }

    contents = contents.replace(
      buildscriptBlock,
      `${MARKER}\n  repositories {\n${MIRRORS}    google()\n    mavenCentral()\n  }`,
    );
    contents = contents.replace(
      allprojectsBlock,
      `${MARKER}\n  repositories {\n${MIRRORS}    google()\n    mavenCentral()\n    maven { url 'https://www.jitpack.io' }\n  }`,
    );

    cfg.modResults.contents = contents;
    return cfg;
  });
};
