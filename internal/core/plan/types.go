package plan

// PlanStatus 规划模式状态
type PlanStatus string

const (
	StatusNone          PlanStatus = "none"           // 普通执行模式
	StatusInPlanMode    PlanStatus = "in_plan_mode"   // 正在探索与设计方案
	StatusPendingReview PlanStatus = "pending_review" // 方案已提交等待用户审批
	StatusApproved      PlanStatus = "approved"       // 方案已获用户审批通过
	StatusRejected      PlanStatus = "rejected"       // 方案被用户驳回
)

// Approval 用户对方案的审批结果。
type Approval struct {
	Approved bool            `json:"approved"`
	Reason   string          `json:"reason,omitempty"`
	Grants   []AllowedPrompt `json:"grants,omitempty"`
}

// QuestionOption 单选/多选题的候选项
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Question 用户澄清问题结构体
type Question struct {
	Header      string           `json:"header"`                 // 紧凑标签，最多 12 字符
	Question    string           `json:"question"`               // 完整具体问题
	Options     []QuestionOption `json:"options"`                // 选项列表 (2-4 个选项)
	MultiSelect bool             `json:"multi_select,omitempty"` // 是否支持多选
}

// AllowedPrompt 方案执行所需的授权类别
type AllowedPrompt struct {
	Tool   string `json:"tool"`
	Prompt string `json:"prompt"`
}

// ExitPlanInput 退出规划模式输入
type ExitPlanInput struct {
	Plan           string          `json:"plan"`
	AllowedPrompts []AllowedPrompt `json:"allowed_prompts,omitempty"`
}

// AskQuestionsInput 提问输入
type AskQuestionsInput struct {
	Questions []Question `json:"questions"`
}
