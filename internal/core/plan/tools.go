package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"liyp.cc/cofellow/internal/tools"
)

// EnterPlanModeTool 进入规划模式工具
//
// controller 与 registry 二选一：registry 存在时按 ctx 里的会话身份取该会话的
// Controller（多会话并行必须各自独立）；否则退回单实例（CLI/测试）。
type EnterPlanModeTool struct {
	controller *Controller
	registry   *Registry
}

func NewEnterPlanModeTool(ctrl *Controller) *EnterPlanModeTool {
	return &EnterPlanModeTool{controller: ctrl}
}

// NewEnterPlanModeToolWithRegistry 构造按会话解析的版本。
func NewEnterPlanModeToolWithRegistry(reg *Registry) *EnterPlanModeTool {
	return &EnterPlanModeTool{registry: reg}
}

// controllerFor 按执行期的会话身份解析 Controller。
func (t *EnterPlanModeTool) controllerFor(ctx context.Context) *Controller {
	if t.registry != nil {
		return t.registry.For(tools.SessionFromContext(ctx))
	}
	return t.controller
}

func (t *EnterPlanModeTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "EnterPlanMode",
		Category:       "工程规划",
		DisplayTitle:   "EnterPlanMode",
		Icon:           "compass",
		Description:    "主动进入计划模式。在面对复杂实现、架构变动或可能带来深远影响的修改前调用此工具，先进行探索和方案设计，待用户审批后再开始编写代码。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
	}
}

func (t *EnterPlanModeTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if err := t.controllerFor(ctx).EnterPlanMode(); err != nil {
		return "", err
	}
	return "Entered plan mode. Explore the codebase and formulate a comprehensive implementation plan. Do not edit files while in plan mode. When ready for user approval, call ExitPlanMode with your plan.", nil
}

// ExitPlanModeTool 退出规划模式并呈递方案工具
type ExitPlanModeTool struct {
	controller *Controller
	registry   *Registry
}

func NewExitPlanModeTool(ctrl *Controller) *ExitPlanModeTool {
	return &ExitPlanModeTool{controller: ctrl}
}

// NewExitPlanModeToolWithRegistry 构造按会话解析的版本。
func NewExitPlanModeToolWithRegistry(reg *Registry) *ExitPlanModeTool {
	return &ExitPlanModeTool{registry: reg}
}

func (t *ExitPlanModeTool) controllerFor(ctx context.Context) *Controller {
	if t.registry != nil {
		return t.registry.For(tools.SessionFromContext(ctx))
	}
	return t.controller
}

// planDirectoryFor 解析本次方案的落盘目录。
//
// 项目身份来自执行期 ctx（由 TurnLoop 注入），不信任模型入参：方案属于
// 哪个项目由执行者决定。拿不到项目根时（CLI / 无头用例）退回 Controller
// 配置的全局兜底目录，保持原有行为。
func (t *ExitPlanModeTool) planDirectoryFor(ctx context.Context, ctrl *Controller) string {
	if ctx != nil {
		if dir := ProjectPlanDir(tools.ProjectRootFromContext(ctx)); dir != "" {
			return dir
		}
	}
	return ctrl.PlanDirectory()
}

func (t *ExitPlanModeTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:                    "ExitPlanMode",
		Category:                "工程规划",
		DisplayTitle:            "ExitPlanMode",
		Icon:                    "check-circle",
		Description:             "完成方案制定并退出规划模式，将完整实现计划与权限申请提交给用户进行审查与审批。",
		ReadOnly:                false,
		RequiresUserInteraction: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"plan": map[string]interface{}{
					"type":        "string",
					"description": "呈递给用户审查的完整实现方案 Markdown 文本",
				},
				"allowed_prompts": map[string]interface{}{
					"type":        "array",
					"description": "实现该方案预计需要执行的外部命令或敏感操作权限类别",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"tool":   map[string]interface{}{"type": "string"},
							"prompt": map[string]interface{}{"type": "string"},
						},
						"required": []string{"tool", "prompt"},
					},
				},
			},
			"required": []string{"plan"},
		},
	}
}

func (t *ExitPlanModeTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input ExitPlanInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid ExitPlanMode input: %w", err)
	}

	ctrl := t.controllerFor(ctx)
	if err := ctrl.ExitPlanMode(input.Plan, input.AllowedPrompts); err != nil {
		return "", err
	}

	// 先落待审快照再等待：即使审批被取消或进程退出，方案仍然可追溯。
	// 待审文件（.pending.md）与已批准文件分开：压缩回注只认后者，
	// 被驳回的方案不会被误当成「用户已批准、继续做」塞回上下文。
	// 有项目身份时落到 <project>/.cofellow/plans，同一项目的多个会话共用目录；
	// 文件名仍按会话分（Controller 构造时已绑定身份），并行会话不会互相覆盖。
	planDir := t.planDirectoryFor(ctx, ctrl)
	pendingPath, _ := ctrl.SavePendingPlanSnapshotTo(planDir)

	approval, err := ctrl.AwaitApproval(ctx)
	if err != nil {
		return "", err
	}
	if approval.Declined {
		// 显式忽略（Esc / 忽略）：没有修改意见，不能逼模型凭空重写方案。
		// 工具结果先闭合再结束本轮，对齐原版 plan_exit_denied 的
		// turnControl.stopTurnAfterResult；计划模式回到制定态，用户下一轮可继续。
		ctrl.ReturnToPlanning()
		return "The plan was not approved by the user.", tools.ErrStopTurn
	}
	if !approval.Approved {
		// 带修改意见的驳回不是工具失败：模型应继续修改方案，所以返回正常文本。
		// 待审快照保留在原处，供事后追溯；下一次提交会覆盖它。
		ctrl.ReturnToPlanning()
		reason := strings.TrimSpace(approval.Reason)
		if reason == "" {
			reason = "用户未批准该方案"
		}
		return fmt.Sprintf("Plan rejected by user: %s\n\nRevise the plan based on this feedback, then call ExitPlanMode again.", reason), nil
	}

	// 批准后才写正式文件：文件存在 = 方案已获用户批准，供压缩回注判定。
	planPath, _ := ctrl.SavePlanSnapshotTo(planDir)
	if planPath != "" && pendingPath != "" && pendingPath != planPath {
		// 待审快照已升级为正式文件；删失败不影响方案本身。
		_ = os.Remove(pendingPath)
	}

	var sb strings.Builder
	sb.WriteString("Plan approved by user. Proceed with implementation.\n\n")
	sb.WriteString("<plan>\n")
	sb.WriteString(input.Plan)
	sb.WriteString("\n</plan>\n")
	if planPath != "" {
		sb.WriteString("\nPlan file: " + planPath + "\n")
	}
	if len(approval.Grants) > 0 {
		sb.WriteString("\nApproved operation grants:\n")
		for _, g := range approval.Grants {
			sb.WriteString(fmt.Sprintf("- [%s] %s\n", g.Tool, g.Prompt))
		}
	}

	return sb.String(), nil
}

// AskUserQuestionTool 澄清提问工具
type AskUserQuestionTool struct {
	controller *Controller
	registry   *Registry
}

func NewAskUserQuestionTool(ctrl *Controller) *AskUserQuestionTool {
	return &AskUserQuestionTool{controller: ctrl}
}

// NewAskUserQuestionToolWithRegistry 构造按会话解析的版本。
func NewAskUserQuestionToolWithRegistry(reg *Registry) *AskUserQuestionTool {
	return &AskUserQuestionTool{registry: reg}
}

func (t *AskUserQuestionTool) controllerFor(ctx context.Context) *Controller {
	if t.registry != nil {
		return t.registry.For(tools.SessionFromContext(ctx))
	}
	return t.controller
}

func (t *AskUserQuestionTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "AskUserQuestion",
		Category:     "工程规划",
		DisplayTitle: "AskUserQuestion",
		Icon:         "help-circle",
		Description:  "向用户发起结构化澄清选择题。仅在真正阻塞且无法根据现有代码与合理默认值做出的关键决策时调用。",
		ReadOnly:     true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"questions": map[string]interface{}{
					"type":        "array",
					"description": "提问列表 (1-4个问题)",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"header":       map[string]interface{}{"type": "string", "description": "简短分类标签 (<=12字符)"},
							"question":     map[string]interface{}{"type": "string", "description": "完整具体问题"},
							"multi_select": map[string]interface{}{"type": "boolean"},
							"options": map[string]interface{}{
								"type": "array",
								"items": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"label":       map[string]interface{}{"type": "string"},
										"description": map[string]interface{}{"type": "string"},
									},
									"required": []string{"label", "description"},
								},
							},
						},
						"required": []string{"header", "question", "options"},
					},
				},
			},
			"required": []string{"questions"},
		},
	}
}

func (t *AskUserQuestionTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input AskQuestionsInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid AskUserQuestion input: %w", err)
	}

	outcome, err := t.controllerFor(ctx).AskQuestionsOutcome(ctx, input.Questions)
	if err != nil {
		return "", err
	}
	if outcome.Declined {
		// 用户主动点了「忽略」：既不是作答也不是超时。模型必须知道用户看过问题、
		// 选择不指定方向，否则会把「没有答案」误读成「用户同意任意方案」。
		return "The user dismissed the question without answering. " +
			"Proceed using your best judgment, and state the assumption you made so the user can correct it.", nil
	}
	if outcome.AutoResolved {
		// 明确告诉模型这是「无人作答」，不是用户选择了空答案：
		// 模型应使用最佳判断继续，并把假设写出来供用户事后纠正。
		return "No answer was provided within the 5-minute window. The question was automatically dismissed. " +
			"Proceed using your best judgment and clearly state any assumptions you make.", nil
	}

	var sb strings.Builder
	sb.WriteString("User responses collected:\n")
	for q, a := range outcome.Answers {
		sb.WriteString(fmt.Sprintf("- Q: %s\n  A: %s\n", q, a))
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}
