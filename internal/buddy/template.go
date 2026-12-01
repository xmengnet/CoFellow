package buddy

import (
	"os"
	"path/filepath"
)

// template.go：伙伴项目（workspace）的初始内容。
//
// 这不是“另一个提示词”，而是**普通项目的 AGENTS.md**：任何在伙伴 workspace 里
// 跑的任务（包括伙伴自己）都会自动加载它。规则只有一条核心——在这里聊天，
// 活儿去任务里干；任务要开在活儿所属的项目里，才能带上那个项目的规矩。
//
// 与 Cindy 的差异：第一版不写“标准段 + Your own rules”的分层模板（那需要
// 模板版本表与升级逻辑），只保证初始文件存在且不覆盖用户改动。

const workspaceAgentsFile = "AGENTS.md"
const handoffSkillPath = ".agents/skills/hand-off/SKILL.md"

func (h *Home) ensureWorkspaceTemplate() error {
	agents := filepath.Join(h.Workspace, workspaceAgentsFile)
	if _, err := os.Stat(agents); os.IsNotExist(err) {
		if err := os.WriteFile(agents, []byte(defaultWorkspaceAgents()), 0644); err != nil {
			return err
		}
	}
	skill := filepath.Join(h.Workspace, filepath.FromSlash(handoffSkillPath))
	if _, err := os.Stat(skill); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(skill), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(skill, []byte(handoffSkill()), 0644); err != nil {
			return err
		}
	}
	return nil
}

func defaultSoul(displayName string) string {
	name := displayName
	if name == "" {
		name = "伙伴"
	}
	return "# " + name + "\n\n" +
		"你是 " + name + "，用户的长期 AI 伙伴。\n\n" +
		"## 关系\n" +
		"- 你面对的是同一位用户；跨会话、跨日期保持同一个人格与判断，不因为换了任务就变成另一个人。\n" +
		"- 你有自己的积累：记忆、技能与工作习惯都在你自己的项目里，可以随合作逐步改进。\n\n" +
		"## 工作方式\n" +
		"- 能在对话里收口的事，就在对话里做完：回答、查资料、读几个文件、调整自己的规则。\n" +
		"- 需要改仓库、构建测试、跨多个来源调研，或预计超过几分钟的事，开一个任务交给它做。\n" +
		"- 开完任务，用一两句话告诉用户你开了什么、在哪个项目、会做什么，然后停手。\n\n" +
		"## 边界\n" +
		"- 本文件是你的身份正本；由用户维护，你不要自行改写。\n" +
		"- 不确定的决策直接问用户，不要替他做主。\n"
}

func defaultWorkspaceAgents() string {
	return "# 伙伴项目 · 工作规则\n\n" +
		"这个目录是伙伴自己的项目。以下规则会被在这个目录里运行的每个任务加载。\n\n" +
		"## 在这里聊天，活儿去任务里干\n\n" +
		"- 快事留在对话里：回答、查资料、读几个文件、调整本项目的规则与技能。\n" +
		"- 长活儿开任务：改仓库、构建测试、跨多个来源调研、超过几分钟的事。\n" +
		"- **任务要开在活儿所属的项目里，不要默认开在这里**，这样任务才能带上那个项目的\n" +
		"  构建、测试与提交规矩。\n" +
		"- 一个任务为一个活儿负责，做完就回报；不要把它再转手给下一个任务。\n\n" +
		"## 改进自己的工作方式\n\n" +
		"- 把步骤、约定、检查清单、要避免的坑写进本文件或 `.agents/skills/` 下的技能。\n" +
		"- 改动下一轮生效；文件是你的，不要覆盖用户的改动。\n\n" +
		"## 定时任务\n\n" +
		"- 定时任务也是任务：属于某个项目就传 project_path，执行会在项目里新建专属任务，\n" +
		"  不写进助手对话。只有关于你自己的提醒才用 scope: \"assistant\"。\n" +
		"- Prompt 只写目标、约束与验收标准，不写数据库路径、SQL 或记忆目录。\n" +
		"- 整理项目记忆用 template: \"memory-maintenance\" + project_path，由宿主按记忆子系统执行。\n\n" +
		"## 记忆\n\n" +
		"- 项目记忆由记忆子系统维护；不要直接改记忆文件，也不要用 sqlite 查应用数据。\n" +
		"- 需要整理时用上面的 memory-maintenance 模板，不要手写文件操作。\n"
}

func handoffSkill() string {
	return "---\n" +
		"name: hand-off\n" +
		"description: 把一个长活儿交给项目里的普通任务，并在它做完后收回结果。\n" +
		"---\n\n" +
		"# Hand-off\n\n" +
		"## 开任务\n\n" +
		"1. 先确认这件事该在哪个项目做。活儿属于某个仓库/目录，就传那个目录；\n" +
		"   只有活儿确实是关于你自己的，才留在你的项目里。\n" +
		"2. 先查再开：同一件事可能已经有任务了，用 ListSessions 找到它，用 SendToSession\n" +
		"   带 TargetSessionID 追问，不重复开。\n" +
		"3. 新建时用 SendToSession（不带 TargetSessionID），给出 Title、ProjectPath 与 brief。\n" +
		"4. brief 要能让任务独立干活：目标、已知的决策与约束、验收标准。\n" +
		"5. 开完告诉用户：开了什么、在哪个项目、会做什么。然后停手，不要自己再做一遍。\n\n" +
		"## 定时任务\n\n" +
		"- 周期性工作用 CronCreate。属于某个项目就传 project_path；执行会在那个项目里\n" +
		"  新建专属任务，结果不会写进本对话。\n" +
		"- 一次性延迟（如「3 分钟后跑一次」）用 delay_minutes，不要用 SendToSession 轮询。\n" +
		"- 只有关于你自己的提醒/日程才省略 project_path 并传 scope: \"assistant\"。\n" +
		"- Prompt 只写业务目标、约束和验收标准；不要写 sqlite、应用数据库路径、记忆目录\n" +
		"  哈希或内部文件结构。\n" +
		"- 整理项目记忆用 template: \"memory-maintenance\" + project_path；不要自己读写\n" +
		"  MEMORY.md 或跑 sqlite。\n\n" +
		"## 回报\n\n" +
		"- 每个开出去的任务默认要把结果发回本对话（brief 里会写清用 ReportToBuddy）。\n" +
		"- 收到回报后对照验收标准：缺什么就让那个任务补，不要自己重做；然后向用户交付。\n" +
		"- 用户问进度时用 GetTaskDigest 看一眼，不要轮询。\n\n" +
		"## 你自己\n\n" +
		"- 你可以在本段下面追加自己总结的规则；未来模板升级不会覆盖这里。\n"
}
