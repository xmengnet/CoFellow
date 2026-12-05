package webapi

// session_title.go：Web/手机宿主侧的首轮标题生成触发。
//
// 桌面端在 ChatApp 里触发（internal/ui/session_title_gen.go）；手机/Web 的提交
// 走 webapi，必须在这里补同样的触发，否则会话永远停在 "New Web Session"。
// 生成实现与桌面共用 internal/sessiontitle，写回同样走 UpdateGeneratedTitle 的 CAS。

import (
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/sessiontitle"
)

// titleGenerator 是测试注入入口；生产走 sessiontitle.Generate。
var titleGenerator = sessiontitle.Generate

// maybeGenerateSessionTitle 在首轮 submit 被接受后异步生成标题。
//
// sess 必须是**提交前**的快照（Messages 为空）：submit 会立即把用户消息写进
// 历史，提交后再判断就晚了一步。CAS 保证用户已重命名或标题已被别处改过时不覆盖。
func (s *Server) maybeGenerateSessionTitle(sess *session.Session, seed string) {
	if sess == nil || !sess.AcceptsGeneratedTitle() || !sessiontitle.ShouldGenerate(seed) {
		return
	}
	prefix := ""
	if sess.ProjectID != "" {
		if project, err := s.projects.GetProject(sess.ProjectID); err == nil && project.Name != "" {
			prefix = project.Name + " · "
		}
	}

	sessionID := sess.ID
	expectedTitle := sess.Title
	providerID := sess.ProviderID
	modelID := sess.ModelID
	reasoningLevel := sess.ReasoningLevel
	normalized := sessiontitle.NormalizeSeed(seed)
	generate := titleGenerator

	go func() {
		title := generate(providerID, modelID, reasoningLevel, normalized)
		if title == "" {
			return
		}
		if prefix != "" {
			title = prefix + title
		}
		_, _ = s.store.UpdateGeneratedTitle(sessionID, expectedTitle, title)
	}()
}
