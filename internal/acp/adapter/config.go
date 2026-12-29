package adapter

import (
	"context"
	"encoding/json"
	"strings"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/permission"
)

// modeChoices 是权限档位在 ACP 里的展示。
//
// 与桌面端下拉一致：guarded 是默认档，yolo 全放行。
var modeChoices = []acp.SessionMode{
	{ID: string(permission.ModeGuarded), Name: "Guarded", Description: "危险操作前询问"},
	{ID: string(permission.ModeBuild), Name: "Build", Description: "允许写文件与执行命令"},
	{ID: string(permission.ModeEdit), Name: "Edit", Description: "允许改文件，命令仍需确认"},
	{ID: string(permission.ModeYolo), Name: "Yolo", Description: "全部放行，不再询问"},
}

// 配置项 ID。
const (
	configIDModel        = "model"
	configIDMode         = "mode"
	configIDPlan         = "plan"
	configIDThoughtLevel = "thought_level"
)

// reasoningLabels 是思考档位的展示名。
//
// 档位取值来自供应商真实声明（none/minimal/low/medium/high/xhigh/max…），
// 这里只给常见档位配中文名，未知档位原样显示——不能因为不认识就丢掉，
// 那会让用户没法选到模型真正支持的档位。
var reasoningLabels = map[string]string{
	"none":    "关闭",
	"minimal": "最少",
	"low":     "低",
	"medium":  "中",
	"high":    "高",
	"xhigh":   "很高",
	"max":     "最高",
}

func reasoningLabel(level string) string {
	if label, ok := reasoningLabels[level]; ok {
		return label
	}
	return level
}

func (a *Agent) currentMode(sessionID string) string {
	if a.cfg.SessionMode != nil {
		if m := strings.TrimSpace(a.cfg.SessionMode(sessionID)); m != "" {
			return m
		}
	}
	return string(permission.ModeGuarded)
}

// currentModel 返回会话当前模型；会话没有显式选择时回落到全局默认。
//
// 为什么不能直接回落到模型列表第一项：运行时用的是全局 selection，
// 列表第一项只是「碰巧排在最前」的另一个模型——界面显示 A、请求发给 B。
func (a *Agent) currentModel(sessionID string) (providerID, modelID, reasoning string) {
	if a.cfg.SessionModel != nil {
		providerID, modelID, reasoning = a.cfg.SessionModel(sessionID)
	}
	if providerID == "" || modelID == "" {
		if a.cfg.DefaultModel != nil {
			providerID, modelID, reasoning = a.cfg.DefaultModel()
		}
	}
	return providerID, modelID, reasoning
}

func (a *Agent) modeState(st *sessionState) *acp.SessionModeState {
	return &acp.SessionModeState{
		CurrentModeID:  a.currentMode(st.id),
		AvailableModes: modeChoices,
	}
}

// configOptions 生成会话配置项。
//
// 规范明确 configOptions 优先于 modes（modes 未来会移除），所以两者都发：
// 新客户端读 configOptions，老客户端读 modes。
func (a *Agent) configOptions(st *sessionState) []acp.ConfigOption {
	opts := make([]acp.ConfigOption, 0, 3)

	if a.cfg.Models != nil {
		choices := a.cfg.Models()
		if len(choices) > 0 {
			values := make([]acp.ConfigOptionValue, 0, len(choices))
			for _, c := range choices {
				values = append(values, acp.ConfigOptionValue{Value: c.Value, Name: c.Name, Description: c.Desc})
			}
			current := ""
			if provider, model, _ := a.currentModel(st.id); provider != "" && model != "" {
				current = provider + "/" + model
			}
			if current == "" {
				current = values[0].Value
			}
			opts = append(opts, acp.ConfigOption{
				ID:           configIDModel,
				Name:         "模型",
				Category:     acp.CategoryModel,
				Type:         acp.ConfigTypeSelect,
				CurrentValue: current,
				Options:      values,
			})
		}
	}

	modeValues := make([]acp.ConfigOptionValue, 0, len(modeChoices))
	for _, m := range modeChoices {
		modeValues = append(modeValues, acp.ConfigOptionValue{Value: m.ID, Name: m.Name, Description: m.Description})
	}
	// 思考档位：只在当前模型真的支持调档时出现。
	// 不可思考 / 仅开关的模型不暴露这一项，免得用户选了没反应。
	if a.cfg.ReasoningLevels != nil {
		levels := a.cfg.ReasoningLevels(st.id)
		if len(levels) > 0 {
			// 首项是「默认」：会话没显式选档位时不能谎报成最低档
			// （显示「关闭」会让用户以为思考被关了）。
			values := make([]acp.ConfigOptionValue, 0, len(levels)+1)
			values = append(values, acp.ConfigOptionValue{Value: "", Name: "默认（跟随模型）"})
			for _, lv := range levels {
				values = append(values, acp.ConfigOptionValue{Value: lv, Name: reasoningLabel(lv)})
			}
			current := ""
			if _, _, reasoning := a.currentModel(st.id); reasoning != "" {
				current = reasoning
			}
			opts = append(opts, acp.ConfigOption{
				ID:           configIDThoughtLevel,
				Name:         "思考档位",
				Description:  "模型推理的深度，越高越慢但更严谨",
				Category:     acp.CategoryThoughtLevel,
				Type:         acp.ConfigTypeSelect,
				CurrentValue: current,
				Options:      values,
			})
		}
	}

	opts = append(opts, acp.ConfigOption{
		ID:           configIDMode,
		Name:         "权限档位",
		Description:  "控制工具调用前的审批强度",
		Category:     acp.CategoryMode,
		Type:         acp.ConfigTypeSelect,
		CurrentValue: a.currentMode(st.id),
		Options:      modeValues,
	})

	// 计划模式：开启后模型会先出方案、等用户批准。
	// 批准走 elicitation 表单，所以客户端不支持表单时**不暴露**这一项——
	// 否则用户开了计划模式，模型提交方案后整轮会挂死等一个来不了的批准。
	if a.supportsBooleanConfig() && a.supportsElicitation() && a.cfg.SessionPlanEnabled != nil {
		opts = append(opts, acp.ConfigOption{
			ID:           configIDPlan,
			Name:         "计划模式",
			Description:  "只读探索并先给出方案，批准后才动手",
			Category:     acp.CategoryMode,
			Type:         acp.ConfigTypeBoolean,
			CurrentValue: a.cfg.SessionPlanEnabled(st.id),
		})
	}

	return opts
}

// supportsBooleanConfig 判断客户端是否声明了 boolean 配置项能力。
func (a *Agent) supportsBooleanConfig() bool {
	return a.supports(func(c acp.ClientCapabilities) bool {
		return c.Session != nil && c.Session.ConfigOptions != nil && c.Session.ConfigOptions.Boolean != nil
	})
}

func (a *Agent) handleSetMode(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SetModeRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	st := a.session(req.SessionID)
	if st == nil {
		return nil, acp.ErrSessionNotFound(req.SessionID)
	}
	if !validMode(req.ModeID) {
		return nil, acp.ErrInvalidParams("未知模式：" + req.ModeID)
	}
	if a.cfg.SetMode == nil {
		return nil, acp.ErrMethodNotFound("session/set_mode")
	}
	a.cfg.SetMode(st.id, req.ModeID)
	a.sendUpdate(st, acp.NewCurrentModeUpdate(req.ModeID))
	a.sendUpdate(st, acp.NewConfigOptionUpdate(a.configOptions(st)))
	return map[string]any{}, nil
}

func (a *Agent) handleSetConfigOption(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SetConfigOptionRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	st := a.session(req.SessionID)
	if st == nil {
		return nil, acp.ErrSessionNotFound(req.SessionID)
	}

	switch req.ConfigID {
	case configIDModel:
		value, _ := req.Value.(string)
		provider, model, ok := strings.Cut(value, "/")
		if !ok || provider == "" || model == "" {
			return nil, acp.ErrInvalidParams("model 取值必须是 provider/model")
		}
		reasoning := ""
		if a.cfg.SessionModel != nil {
			_, _, reasoning = a.cfg.SessionModel(st.id)
		}
		if a.cfg.SetModel == nil {
			return nil, acp.ErrMethodNotFound("session/set_config_option(model)")
		}
		a.cfg.SetModel(st.id, provider, model, reasoning)

	case configIDMode:
		value, _ := req.Value.(string)
		if !validMode(value) {
			return nil, acp.ErrInvalidParams("未知模式：" + value)
		}
		if a.cfg.SetMode == nil {
			return nil, acp.ErrMethodNotFound("session/set_config_option(mode)")
		}
		a.cfg.SetMode(st.id, value)
		a.sendUpdate(st, acp.NewCurrentModeUpdate(value))

	case configIDThoughtLevel:
		value, _ := req.Value.(string)
		if a.cfg.ReasoningLevels == nil {
			return nil, acp.ErrMethodNotFound("session/set_config_option(thought_level)")
		}
		levels := a.cfg.ReasoningLevels(st.id)
		// 空串 = 跟随模型默认，永远合法。
		valid := value == ""
		for _, lv := range levels {
			if lv == value {
				valid = true
				break
			}
		}
		if !valid {
			return nil, acp.ErrInvalidParams("当前模型不支持该思考档位：" + value)
		}
		if a.cfg.SetModel == nil {
			return nil, acp.ErrMethodNotFound("session/set_config_option(thought_level)")
		}
		// 会话还没显式选模型时用全局默认：否则新会话改档位会被
		// 「会话还没有选定模型」挡回去，用户以为改了其实没生效。
		provider, model, _ := a.currentModel(st.id)
		if provider == "" || model == "" {
			return nil, acp.ErrInvalidParams("会话还没有选定模型，无法设置思考档位")
		}
		a.cfg.SetModel(st.id, provider, model, value)

	case configIDPlan:
		enabled, ok := req.Value.(bool)
		if !ok {
			return nil, acp.ErrInvalidParams("plan 取值必须是布尔")
		}
		if a.cfg.SetPlanEnabled == nil {
			return nil, acp.ErrMethodNotFound("session/set_config_option(plan)")
		}
		a.cfg.SetPlanEnabled(st.id, enabled)

	default:
		return nil, acp.ErrInvalidParams("未知配置项：" + req.ConfigID)
	}

	opts := a.configOptions(st)
	a.sendUpdate(st, acp.NewConfigOptionUpdate(opts))
	return acp.SetConfigOptionResponse{ConfigOptions: opts}, nil
}

func validMode(mode string) bool {
	for _, m := range modeChoices {
		if m.ID == mode {
			return true
		}
	}
	return false
}
