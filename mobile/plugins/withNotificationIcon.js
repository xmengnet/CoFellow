// 把 assets/notification-icon.png 复制成 Android 通知小图标。
//
// 状态栏小图标必须是单色透明图；用应用彩色图标当 smallIcon 时，部分 ROM 会
// 直接不显示状态栏图标。图标源文件由 ImageMagick 从项目 logo 生成（白色剪影），
// 这里保证 prebuild 后仍然存在于 res/drawable。

const { withDangerousMod } = require('expo/config-plugins');
const fs = require('fs');
const path = require('path');

module.exports = function withNotificationIcon(config) {
  return withDangerousMod(config, [
    'android',
    async (cfg) => {
      const src = path.join(cfg.modRequest.projectRoot, 'assets/notification-icon.png');
      const dest = path.join(
        cfg.modRequest.platformProjectRoot,
        'app/src/main/res/drawable/ic_notification.png',
      );
      if (fs.existsSync(src)) {
        fs.mkdirSync(path.dirname(dest), { recursive: true });
        fs.copyFileSync(src, dest);
      }
      return cfg;
    },
  ]);
};
