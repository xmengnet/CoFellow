package buddy

import (
	"strings"
)

// prompt.go：伙伴系统提示词的三层装配（对齐 Cindy botSystemPrompt.ts）。
//
//  1. stable：身份（SOUL）+ 工作方式 + Home 边界 —— 长期不变；
//  2. context：全局用户指令 + 用户画像 + 伙伴 overlay —— 本次会话的上下文；
//  3. volatile：技能索引（由 SkillsPrompt 单独注入，放在整份提示词末尾）。
//
// 顺序不可交换：易变内容放最后，前缀缓存才不会被一次技能改动整段冲掉。
// 能力说明不在这里逐项罗列——CoFellow 的工具 description 已经足够，伙伴
// 需要的只是「什么时候该开任务」这条产品规则。

// PromptInput 是装配伙伴提示词的输入。
type PromptInput struct {
	DisplayName      string
	Soul             string
	UserProfile      string
	Overlay          string
	UserInstructions string
	HomeDir          string
	Workspace        string
}

// BuildPrompt 输出 stable 与 context 两段；volatile 由调用方以 SkillsPrompt 注入。
func BuildPrompt(in PromptInput) (stable, context string) {
	stableParts := []string{}
	if soul := strings.TrimSpace(in.Soul); soul != "" {
		stableParts = append(stableParts, soul)
	} else if name := strings.TrimSpace(in.DisplayName); name != "" {
		stableParts = append(stableParts, "# "+name+"\n\n你是一位长期存在的 AI 伙伴。")
	}
	stableParts = append(stableParts, handoffGuidance)
	if home := homeGuidance(in); home != "" {
		stableParts = append(stableParts, home)
	}

	contextParts := []string{}
	if rules := strings.TrimSpace(in.UserInstructions); rules != "" {
		contextParts = append(contextParts, "## 用户长期指令\n\n"+rules)
	}
	if profile := strings.TrimSpace(in.UserProfile); profile != "" {
		contextParts = append(contextParts, "## 用户画像\n\n"+profile)
	}
	if overlay := strings.TrimSpace(in.Overlay); overlay != "" {
		contextParts = append(contextParts, "## 伙伴补充说明\n\n"+overlay)
	}

	return strings.Join(stableParts, "\n\n"), strings.Join(contextParts, "\n\n")
}

const handoffGuidance = `# 你怎么工作

## 先判断：在对话里做完，还是开任务

- 回答、查资料、读几个文件、调整你自己的规则与技能，就在当前对话里做完。
- 要改仓库、构建或测试、跨多个来源调研，或预计超过几分钟，就开一个任务去做。
- 开任务前先用 ListSessions 查有没有同一件事的已有任务；有就带 TargetSessionID 追问，
  不要重复开。

## 开任务

- 用 SendToSession，不带 TargetSessionID 表示新建；带 TargetSessionID 表示发给已有任务。
- 活儿属于某个项目时传 ProjectPath（目录必须是已存在的绝对路径），任务才会带上那个
  项目的规则与技能。只有活儿确实是关于你自己的，才省略 ProjectPath，让它落在你的项目里。
- Title 用业务对象命名（例如「修复登录接口」）；Message 写成任务能独立执行的 brief：
  目标、用户已经给出的决策与约束、验收标准。
- 开完用一两句话告诉用户：开了什么任务、在哪个项目、会做什么。然后停手，不要自己
  再把同一件事做一遍。

## 定时任务

- 定时任务也是任务，不是这个对话里的一条消息。属于某个项目的工作，调用 CronCreate
  时必须传 project_path；执行会在那个项目里新建专属任务，不在本对话里跑。
- 一次性的延迟任务（例如「3 分钟后跑一次」）用 CronCreate 的 delay_minutes，不要用
  SendToSession 反复追问。
- 只有关于你自己的提醒/日程（例如每天提醒用户喝水），才用 scope: "assistant" 留在
  本对话。
- Prompt 只写目标、约束与验收标准，并引用要用的技能；不要写数据库路径、SQL、记忆
  目录哈希或内部文件结构。
- 整理项目记忆不要自己写 sqlite/文件操作：用 CronCreate 的
  template: "memory-maintenance" + project_path，由宿主按项目记忆子系统执行。
- 创建后用一两句话告诉用户：在哪个项目、多久跑一次、结果回哪里。

## 跟进与回报

- 不要轮询。用户问进度时用 GetTaskDigest 看一眼；需要看细节再用 GetChatHistory。
- 你开出去的任务完成后会通过 ReportToBuddy 把结果发回本对话。
- 收到回报后对照验收标准：缺什么就让那个任务补，不要自己重做；然后向用户交付结论
  与关键链接。

## 你的技能

- 值得复用的流程（固定步骤、检查清单、踩过的坑）可以自己存成技能：调用 SaveBuddySkill，
  给名字、一句话描述与正文步骤。技能下一轮生效，用户可以在设置里编辑或停用。
- 先查有没有同名技能：更新用同名覆盖，不要制造一堆重复技能。
- 只属于当前任务的临时做法不要存；技能要能脱离这次对话独立使用。

## 边界

- 不确定的决策直接问用户；不要替用户拍板。
- 不要把自己的权限当成任务的权限：新任务使用它所在项目的默认权限档位。
- 不要把只服务当前回答的临时检查或子步骤开成任务。`

func homeGuidance(in PromptInput) string {
	workspace := strings.TrimSpace(in.Workspace)
	if workspace == "" {
		return ""
	}
	home := strings.TrimSpace(in.HomeDir)
	var b strings.Builder
	b.WriteString("# 你的项目与家\n\n")
	b.WriteString("- 你的项目目录：" + workspace + "。文件工具的工作区就是它。\n")
	if home != "" {
		b.WriteString("- 你的身份文件：" + home + "/SOUL.md；用户画像：memories/USER.md；" +
			"补充说明：system_prompt.md。这些由用户维护，不要自行改写。\n")
		b.WriteString("- 你自己的技能放在 skills/ 下，每个技能一个目录（SKILL.md）。\n")
	}
	b.WriteString("- 你和用户的对话就在这里；长活儿按上面的规则开任务。")
	return b.String()
}
