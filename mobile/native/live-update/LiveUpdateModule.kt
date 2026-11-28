package cc.liyp.cofellow.liveupdate

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import com.facebook.react.bridge.Promise
import com.facebook.react.bridge.ReactApplicationContext
import com.facebook.react.bridge.ReactContextBaseJavaModule
import com.facebook.react.bridge.ReactMethod

import cc.liyp.cofellow.MainActivity
import cc.liyp.cofellow.R

/**
 * Android 16 Live Updates（HyperOS 3 的超级岛/状态栏胶囊）通知。
 *
 * 为什么不用 Notifee：Notifee 9.1.8 没有暴露
 * setRequestPromotedOngoing / setShortCriticalText；这里直接用
 * android.app.Notification.Builder（compileSdk 36）发一条提升的常驻通知。
 * API < 36 时 show() 返回 false，JS 继续用 Notifee 普通常驻通知。
 *
 * 该通知只负责「上岛」的展示与点击导航；真正的前台服务/保活仍由 Notifee
 * 的 resident 通知承担，两者并存。
 */
class LiveUpdateModule(private val ctx: ReactApplicationContext) :
  ReactContextBaseJavaModule(ctx) {

  override fun getName(): String = "LiveUpdate"

  private val manager: NotificationManager
    get() = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

  private fun ensureChannel() {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
    manager.createNotificationChannel(
      NotificationChannel(CHANNEL_ID, "任务实况", NotificationManager.IMPORTANCE_LOW).apply {
        setShowBadge(false)
        setSound(null, null)
        enableVibration(false)
      },
    )
  }

  @ReactMethod
  fun isSupported(promise: Promise) {
    promise.resolve(Build.VERSION.SDK_INT >= 36)
  }

  @ReactMethod
  fun show(title: String, body: String, chip: String, sessionId: String, promise: Promise) {
    if (Build.VERSION.SDK_INT < 36) {
      promise.resolve(false)
      return
    }
    try {
      ensureChannel()
      val target = if (sessionId.isNotEmpty()) "cofellow://chat/$sessionId" else "cofellow://"
      val intent = Intent(ctx, MainActivity::class.java).apply {
        action = Intent.ACTION_VIEW
        data = Uri.parse(target)
        flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP
      }
      val pending = PendingIntent.getActivity(
        ctx,
        sessionId.hashCode(),
        intent,
        PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
      )

      @Suppress("DEPRECATION")
      val builder = Notification.Builder(ctx, CHANNEL_ID)
        .setSmallIcon(R.drawable.ic_notification)
        .setContentTitle(title)
        .setContentText(body)
        .setOngoing(true)
        .setOnlyAlertOnce(true)
        .setAutoCancel(false)
        .setCategory(Notification.CATEGORY_PROGRESS)
        .setShowWhen(true)
        .setContentIntent(pending)
        .setProgress(0, 0, true)
        .setRequestPromotedOngoing(true)
      if (chip.isNotEmpty()) {
        builder.setShortCriticalText(chip)
      }
      manager.notify(NOTIFICATION_ID, builder.build())
      promise.resolve(true)
    } catch (t: Throwable) {
      promise.reject("live_update_failed", t)
    }
  }

  @ReactMethod
  fun hide(promise: Promise) {
    try {
      manager.cancel(NOTIFICATION_ID)
      promise.resolve(true)
    } catch (t: Throwable) {
      promise.reject("live_update_hide_failed", t)
    }
  }

  companion object {
    private const val CHANNEL_ID = "live-update-v1"
    private const val NOTIFICATION_ID = 0xCF11
  }
}
