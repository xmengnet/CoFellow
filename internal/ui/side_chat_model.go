package ui

import (
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// sideChatModelSelection 读取 child 会话当前生效的模型/思考档位/权限档位。
// 会话记录只在未加载过时读一次（填充 Side* 缓存）；后续渲染只读内存缓存，
// 避免老记录字段为空时每帧反复 LoadSession 深拷贝整份继承历史（review #2）。
func (app *ChatApp) sideChatModelSelection(data *SideChatTabData) (providerID, modelID, reasoning, permMode string) {
	if data == nil {
		return "", "", "", config.DefaultPermissionMode
	}
	providerID, modelID = data.SideModelProviderID, data.SideModelID
	reasoning = data.SideReasoningLevel
	permMode = data.SidePermissionMode

	if !data.SideModelMetaLoaded {
		if sess := app.loadSideChatSession(data.SessionID); sess != nil {
			if providerID == "" {
				providerID = sess.ProviderID
			}
			if modelID == "" {
				modelID = sess.ModelID
			}
			if reasoning == "" {
				reasoning = sess.ReasoningLevel
			}
			if permMode == "" {
				permMode = sess.PermissionMode
			}
		}
		if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
			if p, ok := cfg.FindProvider(providerID); ok {
				data.SideModelLogo = p.Logo
			}
		}
		data.SideModelMetaLoaded = true
	}

	app.mu.Lock()
	if providerID == "" {
		providerID = app.CurrentProviderID
	}
	if modelID == "" {
		modelID = app.CurrentModel
	}
	if reasoning == "" {
		reasoning = app.ThoughtLevel
	}
	if permMode == "" {
		permMode = app.PermissionMode
	}
	app.mu.Unlock()

	// 首次加载/兜底后的值写回缓存：下次渲染直接命中缓存，不再查库。
	data.SideModelProviderID, data.SideModelID = providerID, modelID
	data.SideReasoningLevel, data.SidePermissionMode = reasoning, permMode
	return providerID, modelID, reasoning, permMode
}

// loadSideChatSession 从 SessionStore 读 child 会话；不拿 app.mu 调 store，避免长 I/O 阻塞 UI。
func (app *ChatApp) loadSideChatSession(sessionID string) *session.Session {
	if sessionID == "" || app.SessionStore == nil {
		return nil
	}
	sess, err := app.SessionStore.LoadSession(sessionID)
	if err != nil || sess == nil {
		return nil
	}
	return sess
}

// applySideChatModelSelection 切换辅助对话 child 会话的模型与思考档位。
//
// 只写回 child 会话记录并同步界面缓存，不在这里热替换或预创建 Runner：
//   - Service.Submit 在每轮起跑前都会调 PrepareRunner（app.prepareRunner），
//     它会按会话记录里的 ProviderID/ModelID/ReasoningLevel 自动换客户端、档位和预算；
//   - 若在这里调 runnerFor 热替换，遇到 RunnerFactory 未接线或返回 nil 时会回退拿到
//     全局共享的 app.Runner 并改掉主对话模型；对新会话还会提前在 UI 线程扫目录/建 MCP。
func (app *ChatApp) applySideChatModelSelection(sessionID, providerID, modelID, reasoningLevel string) error {
	sessionID = strings.TrimSpace(sessionID)
	providerID = strings.TrimSpace(providerID)
	modelID = strings.TrimSpace(modelID)
	if sessionID == "" || providerID == "" || modelID == "" {
		return fmt.Errorf("session, provider and model are required")
	}
	if app.SessionStore == nil {
		return fmt.Errorf("session store is unavailable")
	}
	sess, err := app.SessionStore.LoadSession(sessionID)
	if err != nil || sess == nil {
		return fmt.Errorf("load side chat session %q: %w", sessionID, err)
	}

	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return fmt.Errorf("load config: %w", err)
	}
	if p, ok := cfg.FindProvider(providerID); ok {
		if m, ok := p.ModelByID(modelID); ok && !m.IsChatModel() {
			return fmt.Errorf("model %q is not a chat model", modelID)
		}
	}
	reasoningLevel = resolveReasoningLevelForModel(cfg, providerID, modelID, reasoningLevel)

	sess.ProviderID = providerID
	sess.ModelID = modelID
	sess.ReasoningLevel = reasoningLevel
	if err := app.SessionStore.SaveSession(sess); err != nil {
		return fmt.Errorf("save side chat model: %w", err)
	}

	// 同步已打开的该 child 页签缓存，界面立即反映新选择。
	for _, t := range app.SidePaneTabs {
		if d := sideChatTabData(t); d != nil && d.SessionID == sessionID {
			d.SideModelProviderID = providerID
			d.SideModelID = modelID
			d.SideReasoningLevel = reasoningLevel
			d.SideModelMetaLoaded = true
			for i := range cfg.Providers {
				if cfg.Providers[i].ID == providerID {
					d.SideModelLogo = cfg.Providers[i].Logo
					break
				}
			}
		}
	}

	app.mu.Lock()
	app.StatusMessage = locales.ShellModelSwitched(modelID)
	app.mu.Unlock()
	return nil
}

// applySideChatPermissionMode 切换辅助对话 child 会话的权限档位：
// 先落盘 child 会话记录，成功后热应用并同步所有打开的对应 tab 缓存（含 Yolo 确认弹窗路径），
// 不触碰主会话/全局档位；落盘失败返回错误，不热应用也不改缓存。
func (app *ChatApp) applySideChatPermissionMode(sessionID, mode string) error {
	mode = normalizePermissionMode(mode)
	if sessionID == "" {
		return fmt.Errorf("session id is required")
	}
	if app.SessionStore != nil {
		sess, err := app.SessionStore.LoadSession(sessionID)
		if err != nil || sess == nil {
			return fmt.Errorf("load side chat session %q: %w", sessionID, err)
		}
		sess.PermissionMode = mode
		if err := app.SessionStore.SaveSession(sess); err != nil {
			return fmt.Errorf("save side chat permission mode: %w", err)
		}
	}
	app.mu.Lock()
	onSessionChanged := app.OnSessionPermissionModeChanged
	app.mu.Unlock()
	if onSessionChanged != nil {
		onSessionChanged(sessionID, mode)
	}
	for _, t := range app.SidePaneTabs {
		if d := sideChatTabData(t); d != nil && d.SessionID == sessionID {
			d.SidePermissionMode = mode
			d.SideModelMetaLoaded = true
		}
	}
	return nil
}
