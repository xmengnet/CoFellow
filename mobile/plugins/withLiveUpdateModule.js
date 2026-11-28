// 把 Live Updates 原生模块注入 Android 工程。
//
// 为什么不做成独立 Expo module：这个模块只有两个方法、只服务当前宿主，
// 用 prebuild 插件把 Kotlin 源码拷进 app 并手动注册 ReactPackage 更直接，
// 也不用维护一个本地 npm 包。
//
// 注意：MainApplication.kt 的 getPackages() 是 Expo 模板生成的；插件只做
// 幂等插入，prebuild 重生成后仍会生效。

const { withDangerousMod } = require('expo/config-plugins');
const fs = require('fs');
const path = require('path');

const SOURCE_DIR = 'native/live-update';
const TARGET_DIR = 'app/src/main/java/cc/liyp/cofellow/liveupdate';
const MAIN_APPLICATION = 'app/src/main/java/cc/liyp/cofellow/MainApplication.kt';
const REGISTER = 'add(cc.liyp.cofellow.liveupdate.LiveUpdatePackage())';

module.exports = function withLiveUpdateModule(config) {
  return withDangerousMod(config, [
    'android',
    async (cfg) => {
      const root = cfg.modRequest.projectRoot;
      const platformRoot = cfg.modRequest.platformProjectRoot;

      // 1) 复制 Kotlin 源码
      const srcDir = path.join(root, SOURCE_DIR);
      const destDir = path.join(platformRoot, TARGET_DIR);
      if (fs.existsSync(srcDir)) {
        fs.mkdirSync(destDir, { recursive: true });
        for (const name of fs.readdirSync(srcDir)) {
          if (!name.endsWith('.kt')) continue;
          fs.copyFileSync(path.join(srcDir, name), path.join(destDir, name));
        }
      }

      // 2) 在 getPackages() 里注册（幂等）
      const mainPath = path.join(platformRoot, MAIN_APPLICATION);
      if (fs.existsSync(mainPath)) {
        let source = fs.readFileSync(mainPath, 'utf8');
        if (!source.includes('LiveUpdatePackage')) {
          if (source.includes('// add(MyReactNativePackage())')) {
            source = source.replace('// add(MyReactNativePackage())', REGISTER);
          } else {
            source = source.replace(
              'PackageList(this).packages.apply {',
              `PackageList(this).packages.apply {\n          ${REGISTER}`,
            );
          }
          fs.writeFileSync(mainPath, source);
        }
      }
      return cfg;
    },
  ]);
};
