package agent

import (
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/project"
)

// NewProjectTargetResolvers 把项目存储适配成 CronCreate 需要的目标解析器。
//
// 解析结果携带目标项目的默认权限与模型：项目任务必须按目标项目的档位执行，
// 不能继承创建它的助手会话（否则助手 yolo 会把跨项目后台任务提权）。
// globalPermission 在项目没有显式 execution 配置时兜底。
func NewProjectTargetResolvers(
	store project.Store,
	globalPermission func() string,
) (
	byPath func(path string) (*automation.ProjectTarget, bool),
	byID func(projectID string) (*automation.ProjectTarget, bool),
) {
	if store == nil {
		return nil, nil
	}
	targetOf := func(item *project.ProjectItem) *automation.ProjectTarget {
		if item == nil || strings.TrimSpace(item.ID) == "" {
			return nil
		}
		target := &automation.ProjectTarget{
			ID:   strings.TrimSpace(item.ID),
			Path: strings.TrimSpace(item.Path),
		}
		if item.Execution != nil {
			target.PermissionMode = strings.TrimSpace(item.Execution.PermissionMode)
			if strings.TrimSpace(item.Execution.ProviderID) != "" && strings.TrimSpace(item.Execution.ModelID) != "" {
				target.Model = &automation.ModelSelection{
					ProviderID:     strings.TrimSpace(item.Execution.ProviderID),
					ModelID:        strings.TrimSpace(item.Execution.ModelID),
					ReasoningLevel: strings.TrimSpace(item.Execution.ReasoningLevel),
				}
			}
		}
		if target.PermissionMode == "" && globalPermission != nil {
			target.PermissionMode = globalPermission()
		}
		return target
	}

	byPath = func(path string) (*automation.ProjectTarget, bool) {
		path = strings.TrimSpace(path)
		if path == "" {
			return nil, false
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}
		abs = filepath.Clean(abs)
		list, err := store.ListProjects()
		if err != nil {
			return nil, false
		}
		for _, item := range list {
			if item == nil || strings.TrimSpace(item.Path) == "" {
				continue
			}
			itemAbs, err := filepath.Abs(item.Path)
			if err != nil {
				itemAbs = item.Path
			}
			if filepath.Clean(itemAbs) == abs {
				return targetOf(item), true
			}
		}
		return nil, false
	}

	byID = func(projectID string) (*automation.ProjectTarget, bool) {
		projectID = strings.TrimSpace(projectID)
		if projectID == "" {
			return nil, false
		}
		item, err := store.GetProject(projectID)
		if err != nil || item == nil {
			return nil, false
		}
		target := targetOf(item)
		return target, target != nil
	}

	return byPath, byID
}

// SetAutomationProjectResolvers 注入 CronCreate 的项目目标解析器。
//
// 幂等：桌面启动时已注入，随后挂载 Web/远控时 Mount 可能再次调用；
// 只接受第一次写入，避免运行期替换解析器与工具读取产生竞态。
func (r *Runtime) SetAutomationProjectResolvers(
	byPath func(path string) (*automation.ProjectTarget, bool),
	byID func(projectID string) (*automation.ProjectTarget, bool),
) {
	if r == nil || r.automationCtx == nil {
		return
	}
	r.automationCfgMu.Lock()
	defer r.automationCfgMu.Unlock()
	if r.automationProjectSet {
		return
	}
	r.automationCtx.ResolveProjectPath = byPath
	r.automationCtx.ResolveProjectID = byID
	r.automationProjectSet = true
}

// SetAssistantSessionResolver 注入「某个会话是不是助手主会话」的判定。
//
// 工具用它强制助手会话里的定时任务显式选择 project 或 assistant scope，
// 避免再出现「不归属项目、直接在助手对话里执行」的任务。幂等，理由同上。
func (r *Runtime) SetAssistantSessionResolver(fn func(sessionID string) bool) {
	if r == nil || r.automationCtx == nil {
		return
	}
	r.automationCfgMu.Lock()
	defer r.automationCfgMu.Unlock()
	if r.automationAssistantSet {
		return
	}
	r.automationCtx.IsAssistantSession = fn
	r.automationAssistantSet = true
}
