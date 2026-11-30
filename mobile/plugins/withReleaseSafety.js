// Release 构建安全设置：关闭 R8 minify，并预置 Notifee/WorkManager 的 keep 规则。
//
// 背景（2026-11-30）：release APK 在启动时崩溃——
// androidx.startup WorkManagerInitializer 反射创建 Room 生成的
// WorkDatabase_Impl 时类已被 R8 裁掉（Notifee 依赖 WorkManager）。
// 当前阶段优先保证可安装可启动：先关闭 minify；keep 规则留着，
// 等 APK 瘦身专项再打开 R8 并逐项验证。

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
`;

module.exports = function withReleaseSafety(config) {
  config = withGradleProperties(config, (cfg) => {
    const props = cfg.modResults;
    const key = 'android.enableMinifyInReleaseBuilds';
    const existing = props.find((p) => p.type === 'property' && p.key === key);
    if (existing) {
      existing.value = 'false';
    } else {
      props.push({ type: 'property', key, value: 'false' });
    }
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
      }
      return cfg;
    },
  ]);
};
