// 把 assets/notification-icon.png 复制成 Android 通知小图标。
//
// 状态栏小图标必须是单色透明图；用应用彩色图标当 smallIcon 时，部分 ROM 会
// 直接不显示状态栏图标。图标源文件由 ImageMagick 从 assets/icon.png 提取
// 亮色 logo 剪影（白色 + 透明背景）：
//
//   magick assets/icon.png -alpha off -colorspace gray -threshold 42% \
//     -fill white -opaque white -transparent black -trim +repage \
//     -resize 84x84 -background none -gravity center -extent 96x96 \
//     PNG32:assets/notification-icon.png
//
// 注意阈值 42% 是拿整张 icon.png 的亮度分层定的：深色底板（深蓝）被剔除，
// 浅蓝气泡描边、绿星与两个小圆点留下。不要直接把 icon.png 缩小当剪影——
// 那样只会得到一块实心圆角方块，超级岛会把这块方块当成头像画出来。
//
// 这里保证 prebuild 后仍然存在于 res/drawable；已存在的 android/ 不再 prebuild
// 时，由 scripts/build-android.sh 负责同步这一个资源（见该脚本）。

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
