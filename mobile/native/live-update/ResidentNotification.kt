package cc.liyp.cofellow.liveupdate

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat

import cc.liyp.cofellow.MainActivity
import cc.liyp.cofellow.R

/**
 * 常驻通知的唯一状态源。
 *
 * 2026-12-01：常驻通知、前台服务通知、超级岛（Android 16 Live Updates）
 * 合并成同一条通知。此前的实现让 Notifee 发 FGS 通知、原生模块另发一条
 * 提升通知，通知栏会出现两条；而 HyperOS 只把前台服务的那条当作可提升
 * 对象，所以岛也一直不出现。参考 zcode-remote-app 的做法：一条通知既是
 * startForeground 的凭证，也携带 PROMOTED_ONGOING / shortCriticalText。
 */
data class ResidentState(
  val title: String,
  val body: String,
  /** 超级岛胶囊短文本；空串表示不上岛（空闲）。 */
  val chip: String,
  /** 点击通知进入的会话；空串表示回任务列表。 */
  val sessionId: String,
  /** 是否显示「停止本轮」动作。 */
  val canStop: Boolean,
)

/** 模块写状态，服务与动作接收器读状态；都在同一进程内。 */
object ResidentStateHolder {
  @Volatile
  var state: ResidentState = ResidentState(
    title = "CoFellow",
    body = "已连接",
    chip = "",
    sessionId = "",
    canStop = false,
  )
}

const val RESIDENT_CHANNEL_ID = "live-update-v1"
const val RESIDENT_NOTIFICATION_ID = 0xCF11
const val ACTION_STOP_TURN = "cc.liyp.cofellow.action.STOP_TURN"
const val EXTRA_SESSION_ID = "sessionId"
const val EVENT_STOP_TURN = "cofellow:stopTurn"

/** 渠道重要性创建后不可改：LOW（无声、不弹横幅）是常驻状态通知的正确档位。 */
fun ensureResidentChannel(ctx: Context) {
  if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
  val manager = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
  manager.createNotificationChannel(
    NotificationChannel(
      RESIDENT_CHANNEL_ID,
      "任务状态",
      NotificationManager.IMPORTANCE_LOW,
    ).apply {
      setShowBadge(false)
      setSound(null, null)
      enableVibration(false)
    },
  )
}

/**
 * 通知头图（彩色应用图标）的位图缓存。
 *
 * 只设置 smallIcon 时，HyperOS 超级岛会把小图标当遮罩画在浅色圆底上；旧版
 * 小图标是一块实心圆角方块（从图标深色底板误提取的剪影），岛头像就显示成
 * 「浅蓝圆底 + 深色方块」。补上 largeIcon 后：大通知展示彩色图标，岛的展开
 * 形态也有可用的头图。位图按图标尺寸缓存，状态刷新不会反复解码。
 */
private var cachedAppIcon: Bitmap? = null

private fun appIconBitmap(ctx: Context): Bitmap? {
  cachedAppIcon?.let { return it }
  return try {
    val drawable = ctx.packageManager.getApplicationIcon(ctx.packageName)
    val side = (96 * ctx.resources.displayMetrics.density).toInt().coerceIn(96, 512)
    val bitmap = Bitmap.createBitmap(side, side, Bitmap.Config.ARGB_8888)
    val canvas = Canvas(bitmap)
    drawable.setBounds(0, 0, side, side)
    drawable.draw(canvas)
    cachedAppIcon = bitmap
    bitmap
  } catch (_: Throwable) {
    null
  }
}

/**
 * 构建唯一的那条常驻通知。
 *
 * 提升请求与胶囊短文本在 API < 36 只写入无害 extras（NotificationCompat
 * 的行为），不需要版本门；旧系统照常显示普通常驻通知。
 */
fun buildResidentNotification(ctx: Context, state: ResidentState): Notification {
  val openIntent = Intent(ctx, MainActivity::class.java).apply {
    action = Intent.ACTION_VIEW
    flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP
    if (state.sessionId.isNotEmpty()) {
      // 与 Notifee 的点击导航一致：深链直接进对应会话，回前台由 expo-router 处理。
      data = Uri.parse("cofellow://chat/${Uri.encode(state.sessionId)}")
    }
  }
  val contentIntent = PendingIntent.getActivity(
    ctx,
    state.sessionId.hashCode(),
    openIntent,
    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
  )

  val builder = NotificationCompat.Builder(ctx, RESIDENT_CHANNEL_ID)
    .setSmallIcon(R.drawable.ic_notification)
    .setLargeIcon(appIconBitmap(ctx))
    .setContentTitle(state.title)
    .setContentText(state.body)
    .setOngoing(true)
    .setOnlyAlertOnce(true)
    .setAutoCancel(false)
    .setCategory(Notification.CATEGORY_SERVICE)
    .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
    .setShowWhen(true)
    .setContentIntent(contentIntent)

  if (state.canStop) {
    val stopIntent = PendingIntent.getBroadcast(
      ctx,
      1,
      Intent(ctx, ResidentActionReceiver::class.java).apply {
        action = ACTION_STOP_TURN
        putExtra(EXTRA_SESSION_ID, state.sessionId)
      },
      PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
    )
    builder.addAction(
      NotificationCompat.Action.Builder(null, "停止本轮", stopIntent).build(),
    )
  }

  // 上岛集合与 resident.ts 的 chip 一致：工作中 / 等输入 / 已完成 / 发送失败 / 重连中。
  if (state.chip.isNotEmpty()) {
    builder.setRequestPromotedOngoing(true)
    builder.setShortCriticalText(state.chip)
  }
  return builder.build()
}
