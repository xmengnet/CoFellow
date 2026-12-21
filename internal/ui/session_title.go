package ui

import (
	"strings"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// 会话标题的展示期清洗。
//
// 背景（2026-11-26 用户反馈「项目下面任务命名能不能不带前面的项目名称，有点丑」）：
// 新建任务时标题会拼成「<项目名> · <首条提问>」落盘（chat.go 的
// ensureSessionForSubmitContent），这样在「按项目」视图之外（搜索、自动化回投、
// Web 端）也能看出归属。但项目组内部已经由组头表明归属，再带一遍前缀就是冗余。
//
// Web 端早就是这么做的（web/src/lib/format.ts 的 cleanSessionTitle），
// 原生端一直缺失，于是同一个会话在两端显示不一致。
//
// 选择「展示期剥离」而不是「写入时不拼」：
//   - 历史会话已经带前缀，改写入逻辑不会让它们变干净；
//   - 项目改名后前缀会与新项目名对不上，展示期按「当前项目名」剥离更稳；
//   - 落盘数据不变，不会影响搜索索引、自动化归属这些按标题工作的路径。

// sessionTitleProjectName 返回会话当前归属项目的展示名；不归属项目时返回空串。
// 调用方需持有 app.mu（或处于主渲染单协程内）。
func (app *ChatApp) sessionTitleProjectName(meta session.SessionMeta) string {
	projectID := strings.TrimSpace(meta.ProjectID)
	if projectID == "" {
		return ""
	}
	if p := app.GetProject(projectID); p != nil && strings.TrimSpace(p.Name) != "" {
		return strings.TrimSpace(p.Name)
	}
	// 项目已不存在（孤儿）：标题里可能仍是旧项目名，但我们已经无从得知它叫什么，
	// 此时不剥离——保留原始标题比剥错前缀更安全。
	return ""
}

// displaySessionTitle 返回侧栏/顶栏/搜索里展示用的标题。
//
// 规则与 Web 的 cleanSessionTitle 一致：
//   - 去掉「<项目名> · 」前缀（仅当确实以它开头）；
//   - 剥完为空时回落到原标题，避免出现空白行。
func (app *ChatApp) displaySessionTitle(meta session.SessionMeta) string {
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		return locales.SessionTitleUntitled()
	}
	if name := app.sessionTitleProjectName(meta); name != "" {
		if stripped := stripProjectTitlePrefix(title, name); stripped != "" {
			return stripped
		}
	}
	return title
}

// stripProjectTitlePrefix 去掉标题里的「<项目名> · 」前缀；不是该前缀开头时原样返回。
func stripProjectTitlePrefix(title, projectName string) string {
	name := strings.TrimSpace(projectName)
	if name == "" {
		return title
	}
	prefix := name + " · "
	if !strings.HasPrefix(title, prefix) {
		return title
	}
	return strings.TrimSpace(strings.TrimPrefix(title, prefix))
}
