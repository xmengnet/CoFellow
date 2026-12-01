package cc.liyp.cofellow.liveupdate

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/**
 * 常驻通知「停止本轮」：把点击转成 JS 事件，由根布局调用 client.interrupt。
 *
 * 前台服务保活的前提下 JS 仍在运行；若进程刚重启、JS 尚未就绪，
 * emitStopTurn 会静默忽略，用户回应用后仍能看到运行态并手动停止。
 */
class ResidentActionReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) {
    if (intent.action != ACTION_STOP_TURN) return
    val sessionId = intent.getStringExtra(EXTRA_SESSION_ID) ?: return
    LiveUpdateModule.emitStopTurn(sessionId)
  }
}
