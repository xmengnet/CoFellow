package cc.liyp.cofellow.liveupdate

import android.app.NotificationManager
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import androidx.core.content.ContextCompat

/**
 * 前台保活服务：这条通知既是 startForeground 的凭证，也是超级岛的载体。
 *
 * 之所以不用 Notifee 的 asForegroundService：Notifee 9.1.8 不暴露
 * setRequestPromotedOngoing / setShortCriticalText，只能另发一条提升通知，
 * 于是通知栏出现两条、且 HyperOS 不会把非前台服务的那条上岛。
 */
class ResidentService : Service() {

  override fun onBind(intent: Intent?): IBinder? = null

  override fun onCreate() {
    super.onCreate()
    running = true
  }

  override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
    ensureResidentChannel(this)
    val notification = buildResidentNotification(this, ResidentStateHolder.state)
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
      startForeground(
        RESIDENT_NOTIFICATION_ID,
        notification,
        ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE,
      )
    } else {
      startForeground(RESIDENT_NOTIFICATION_ID, notification)
    }
    // JS 有变化会再次 publish；进程被杀后没有 JS 续订，不假装还在工作。
    return START_NOT_STICKY
  }

  override fun onDestroy() {
    running = false
    super.onDestroy()
  }

  companion object {
    @Volatile
    var running = false
      private set

    /**
     * JS 每次状态变化调用：服务已起时用 notify 同一 ID 原地刷新，
     * 避免在后台反复 startForegroundService 触发 Android 12+ 的后台启动限制。
     */
    fun publish(ctx: Context, state: ResidentState) {
      ResidentStateHolder.state = state
      if (!running) {
        ContextCompat.startForegroundService(ctx, Intent(ctx, ResidentService::class.java))
        return
      }
      val manager = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
      manager.notify(RESIDENT_NOTIFICATION_ID, buildResidentNotification(ctx, state))
    }

    fun stop(ctx: Context) {
      ctx.stopService(Intent(ctx, ResidentService::class.java))
      val manager = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
      manager.cancel(RESIDENT_NOTIFICATION_ID)
    }
  }
}
