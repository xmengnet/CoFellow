package ui

// session_title_gen.go：桌面端「首轮标题模型命名」的触发与写回。
//
// 生成逻辑（提示词、清洗、模型解析）已下沉到 internal/sessiontitle，
// 桌面端与 webapi（手机/Web 宿主）共用同一套实现，避免两端口径漂移。
//
// 几条硬约束（生成实现见 sessiontitle 包）：
//   - 模型跟随会话当前选择（provider/model），辅助调用降到底档并限制输出预算；
//   - 写回走 Store.UpdateGeneratedTitle 的 CAS：用户已手动重命名（custom）或
//     标题已被别处改过时放弃，绝不覆盖；
//   - 请求不挂 TurnSink（WithoutTurnSink），否则标题请求的流事件会串进正在
//     执行的首轮气泡。

import (
	"strings"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/sessiontitle"
)

// titleGenerator 是标题生成的可替换入口（测试注入桩；生产走 sessiontitle.Generate）。
var titleGenerator = sessiontitle.Generate

// maybeStartSessionTitleGeneration 在首轮提交落盘后异步生成会话标题。
// 调用方需持有 app.mu（ensureSessionForSubmitContent 的成功分支）。
//
// prefix 是标题的项目前缀（"<项目名> · "）：生成值只替换前缀之后的正文，
// 与既有「项目内任务标题带前缀」的落盘格式保持一致。
func (app *ChatApp) maybeStartSessionTitleGeneration(sess *session.Session, seed, prefix string) {
	if sess == nil || app.SessionStore == nil || !app.TitleGenerationEnabled {
		return
	}
	if !sessiontitle.ShouldGenerate(seed) {
		return
	}
	normalized := sessiontitle.NormalizeSeed(seed)

	// 只把纯数据带进 goroutine：Session 指针可能被后续保存改写。
	sessionID := sess.ID
	expectedTitle := sess.Title
	providerID := sess.ProviderID
	modelID := sess.ModelID
	reasoningLevel := sess.ReasoningLevel

	// 先取出生成函数再进 goroutine：测试替换的全局入口不能被并发读取。
	generate := titleGenerator
	go func() {
		title := generate(providerID, modelID, reasoningLevel, normalized)
		if title == "" {
			return
		}
		if prefix != "" {
			title = prefix + title
		}
		app.applyGeneratedSessionTitle(sessionID, expectedTitle, title)
	}()
}

// applyGeneratedSessionTitle 把模型标题写回存储与当前界面。
//
// 写回整体放到 UI 线程（dispatchUI）执行：CAS 与界面其它「整份会话保存」在同一
// 线程串行，避免刚写回的新标题被一次携带旧内存标题的保存盖回去。CAS 失败
// （用户已重命名 / 标题已变化）时静默放弃。
func (app *ChatApp) applyGeneratedSessionTitle(sessionID, expectedTitle, title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return
	}
	app.dispatchUI(func() {
		if app.SessionStore == nil {
			return
		}
		ok, err := app.SessionStore.UpdateGeneratedTitle(sessionID, expectedTitle, title)
		if err != nil || !ok {
			return
		}
		app.mu.Lock()
		if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
			app.CurrentSession.Title = title
			app.CurrentSession.TitleSource = session.TitleSourceGenerated
		}
		app.mu.Unlock()
	})
}
