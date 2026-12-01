// 前台服务与通知动作的 manifest 声明。
//
// 1) Notifee 的 FGS 服务类型覆盖：CoFellow 已不用它的前台服务，但 Notifee
//    内部仍声明了这个 service；补上类型可避免任何遗留路径在 Android 14+ 崩。
// 2) CoFellow 自己的 ResidentService：常驻通知与超级岛由它承载，
//    类型 connectedDevice（手机 ↔ 桌面长连接）。
// 3) ResidentActionReceiver：「停止本轮」动作的广播接收器。

const { withAndroidManifest } = require('expo/config-plugins');

const NOTIFEE_SERVICE = 'app.notifee.core.ForegroundService';
const RESIDENT_SERVICE = 'cc.liyp.cofellow.liveupdate.ResidentService';
const RESIDENT_RECEIVER = 'cc.liyp.cofellow.liveupdate.ResidentActionReceiver';
const SERVICE_TYPE = 'connectedDevice';

function upsertService(services, name, attributes) {
  const existing = services.find((s) => s.$?.['android:name'] === name);
  if (existing) {
    Object.assign(existing.$, attributes);
    return;
  }
  services.push({ $: { 'android:name': name, ...attributes } });
}

function upsertReceiver(receivers, name, attributes) {
  const existing = receivers.find((r) => r.$?.['android:name'] === name);
  if (existing) {
    Object.assign(existing.$, attributes);
    return;
  }
  receivers.push({ $: { 'android:name': name, ...attributes } });
}

module.exports = function withForegroundService(config) {
  return withAndroidManifest(config, (cfg) => {
    const manifest = cfg.modResults.manifest;
    const application = manifest.application?.[0];
    if (!application) return cfg;

    const services = application.service || [];
    upsertService(services, NOTIFEE_SERVICE, {
      'android:foregroundServiceType': SERVICE_TYPE,
      'tools:replace': 'android:foregroundServiceType',
    });
    upsertService(services, RESIDENT_SERVICE, {
      'android:foregroundServiceType': SERVICE_TYPE,
      'android:exported': 'false',
    });
    application.service = services;

    const receivers = application.receiver || [];
    upsertReceiver(receivers, RESIDENT_RECEIVER, {
      'android:exported': 'false',
    });
    application.receiver = receivers;

    return cfg;
  });
};
