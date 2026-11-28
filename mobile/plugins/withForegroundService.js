// 给 Notifee 的前台服务补上 foregroundServiceType。
//
// Android 14+ 要求 startForeground 时声明类型；Notifee 的 AAR 没有带类型，
// 必须在应用 manifest 里覆盖同一个 service。我们做的是「手机 ↔ 桌面」的长连接，
// 用 connectedDevice（对应 FOREGROUND_SERVICE_CONNECTED_DEVICE 普通权限）。

const { withAndroidManifest } = require('expo/config-plugins');

const SERVICE_NAME = 'app.notifee.core.ForegroundService';
const SERVICE_TYPE = 'connectedDevice';

module.exports = function withForegroundService(config) {
  return withAndroidManifest(config, (cfg) => {
    const manifest = cfg.modResults.manifest;
    const application = manifest.application?.[0];
    if (!application) return cfg;

    const services = application.service || [];
    const existing = services.find((s) => s.$?.['android:name'] === SERVICE_NAME);
    if (existing) {
      existing.$['android:foregroundServiceType'] = SERVICE_TYPE;
      existing.$['tools:replace'] = 'android:foregroundServiceType';
    } else {
      services.push({
        $: {
          'android:name': SERVICE_NAME,
          'android:foregroundServiceType': SERVICE_TYPE,
          'tools:replace': 'android:foregroundServiceType',
        },
      });
    }
    application.service = services;
    return cfg;
  });
};
