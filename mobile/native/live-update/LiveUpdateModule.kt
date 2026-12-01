package cc.liyp.cofellow.liveupdate

import com.facebook.react.bridge.Promise
import com.facebook.react.bridge.ReactApplicationContext
import com.facebook.react.bridge.ReactContextBaseJavaModule
import com.facebook.react.bridge.ReactMethod

import java.lang.ref.WeakReference

/**
 * 常驻通知 / 超级岛的 JS 桥。
 *
 * 2026-12-01 起不再「另发一条提升通知」：show() 更新 ResidentState 后
 * 由 ResidentService 用同一条前台服务通知承载状态、提升请求与胶囊短文本。
 * 这样通知栏只有一条，HyperOS 也能正常把它渲染成超级岛。
 *
 * 与 zcode-remote-app 的实现对齐（只借思路，未拷代码）。
 */
class LiveUpdateModule(private val ctx: ReactApplicationContext) :
  ReactContextBaseJavaModule(ctx) {

  init {
    activeContext = WeakReference(ctx)
  }

  override fun getName(): String = "LiveUpdate"

  @ReactMethod
  fun show(
    title: String,
    body: String,
    chip: String,
    sessionId: String,
    canStop: Boolean,
    promise: Promise,
  ) {
    try {
      ensureResidentChannel(ctx)
      ResidentService.publish(
        ctx,
        ResidentState(
          title = title,
          body = body,
          chip = chip,
          sessionId = sessionId,
          canStop = canStop,
        ),
      )
      promise.resolve(true)
    } catch (t: Throwable) {
      promise.reject("resident_show_failed", t)
    }
  }

  @ReactMethod
  fun hide(promise: Promise) {
    try {
      ResidentService.stop(ctx)
      promise.resolve(true)
    } catch (t: Throwable) {
      promise.reject("resident_hide_failed", t)
    }
  }

  companion object {
    /**
     * 动作接收器要发 JS 事件，但它是系统创建的，拿不到模块实例；
     * 用弱引用指回当前的 ReactApplicationContext，进程/实例消失后自然失效。
     */
    @Volatile
    private var activeContext: WeakReference<ReactApplicationContext>? = null

    fun emitStopTurn(sessionId: String) {
      try {
        activeContext?.get()?.emitDeviceEvent(EVENT_STOP_TURN, sessionId)
      } catch (_: Throwable) {
        // JS 未就绪（例如进程刚被重建）：忽略，用户回应用后仍可手动停止。
      }
    }
  }
}
