// 只编 arm64-v8a 与 x86_64 两个 ABI。
//
// 默认四个 ABI（含 32 位 armv7/x86）会让每个 C++ 模块（reanimated/worklets/
// screens）各编四遍，首包构建时间几乎翻倍，APK 也大一截。
// 目标设备：真机 arm64（现在市面上的 Android 手机全是）+ 模拟器 x86_64。
//
// 机制：RN/Expo 的 app/build.gradle 用 `reactNativeArchitectures` 属性做
// abiFilters，改 gradle.properties 即可；用 withGradleProperties 保证
// prebuild 后仍然生效。

const { withGradleProperties } = require('expo/config-plugins');

const ARCHS = 'arm64-v8a,x86_64';

module.exports = function withAbiFilters(config) {
  return withGradleProperties(config, (cfg) => {
    const props = cfg.modResults;
    const existing = props.find(
      (p) => p.type === 'property' && p.key === 'reactNativeArchitectures',
    );
    if (existing) {
      existing.value = ARCHS;
    } else {
      props.push({ type: 'property', key: 'reactNativeArchitectures', value: ARCHS });
    }
    return cfg;
  });
};
