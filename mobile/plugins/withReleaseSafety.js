// Release 构建瘦身设置：开启 R8 minify 与资源收缩，并保留反射入口。
//
// 背景（2026-11-30）：release APK 在启动时崩溃——
// androidx.startup WorkManagerInitializer 反射创建 Room 生成的
// WorkDatabase_Impl 时类已被 R8 裁掉（Notifee 依赖 WorkManager）。
// 当时先关闭 minify 保证可安装；现在把 keep 规则补齐后重新开启，
// 同时开启 shrinkResources，去掉未被引用的资源。
//
// 依赖自带的 consumer rules（react-native、expo、notifee、screens、
// reanimated、worklets、gesture-handler、svg）由 AGP 自动合并；这里只补
// 反射创建、且没有 consumer rules 覆盖的入口。

const { withDangerousMod, withGradleProperties } = require('expo/config-plugins');
const fs = require('fs');
const path = require('path');

const RULES = `
# CoFellow: Notifee -> WorkManager -> Room（R8 反射创建 WorkDatabase_Impl）
-keep class androidx.work.** { *; }
-keep class androidx.room.** { *; }
-keep class * extends androidx.room.RoomDatabase { *; }
-keepnames class androidx.work.impl.WorkDatabase_Impl
-keepnames class androidx.work.impl.WorkDatabase
-keep class androidx.startup.** { *; }
-keep class app.notifee.** { *; }
-dontwarn androidx.work.**

# CoFellow: Android 16 超级岛原生模块由 PackageList 直接注册，
# 方法名通过 React Native bridge 反射调用。
-keep class cc.liyp.cofellow.liveupdate.** { *; }
`;

function setProperty(props, key, value) {
  const existing = props.find((p) => p.type === 'property' && p.key === key);
  if (existing) {
    existing.value = value;
  } else {
    props.push({ type: 'property', key, value });
  }
}

module.exports = function withReleaseSafety(config) {
  config = withGradleProperties(config, (cfg) => {
    const props = cfg.modResults;
    // R8：裁剪/优化 Java/Kotlin 代码。
    setProperty(props, 'android.enableMinifyInReleaseBuilds', 'true');
    // 资源收缩：去掉未被引用的 drawable/layout/string。
    setProperty(props, 'android.enableShrinkResourcesInReleaseBuilds', 'true');
    return cfg;
  });

  return withDangerousMod(config, [
    'android',
    async (cfg) => {
      const file = path.join(cfg.modRequest.platformProjectRoot, 'app/proguard-rules.pro');
      if (fs.existsSync(file)) {
        let source = fs.readFileSync(file, 'utf8');
        if (!source.includes('CoFellow: Notifee -> WorkManager')) {
          source += RULES;
          fs.writeFileSync(file, source);
        }
        // 旧版本插件只写过 Notifee 规则；这里补上超级岛模块的 keep。
        if (!source.includes('cc.liyp.cofellow.liveupdate')) {
          source += '\n# CoFellow: Android 16 超级岛原生模块\n-keep class cc.liyp.cofellow.liveupdate.** { *; }\n';
          fs.writeFileSync(file, source);
        }      }
      return cfg;
    },
  ]);
};
