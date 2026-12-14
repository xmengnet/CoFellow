# 运行时主链规范：工具事件 / 交互提问 / 工作区绑定

> 日期：2026-11-18 ｜ 范围：`apps/zcode-go` ｜ 关联：[ui-shell-spec.md](../ui/ui-shell-spec.md)
>
> 本文记录三条「Agent 主链」行为的唯一所有者、接口与验收场景。
> 改动这三处行为前先改本文，再改实现。

---

## 1. 工具执行事件（Tool Lifecycle Events）

### 1.1 问题

改造前工具卡只在整轮结束后从历史回填，全部标记 `completed`。一个多步轮次里用户只能看到
`Thinking...`，无法判断 Agent 正在读文件、跑命令还是已经卡住。

### 1.2 状态所有者与接口

| 层 | 所有者 | 接口 |
| --- | --- | --- |
| 执行层 | `core/loop` | `ToolLoopOptions.OnToolStart / OnToolEnd`，事件类型 `loop.ToolEvent{Step, CallID, Name, Input, Output, Err, DurationMs}` |
| 运行时 | `agent.Runtime` | `StreamCallbacks.OnToolStart / OnToolEnd`（类型别名 `agent.ToolEvent`） |
| UI 状态 | `ui.ChatApp` | `AppendToolStart(callID, name, input)` / `AppendToolEnd(callID, name, output, failed)`，写入当前 `activeAssistMsg.Tools` |

事件时序（一条 ToolCall）：

```
模型返回 ToolCalls
  → OnToolStart（全部调用先广播，UI 置 Running）
  → scheduler.ExecuteCalls（只读并发 / 写串行，语义不变）
  → OnToolEnd（逐条结算 Success / Failed，带输出与耗时）
  → 结果注入历史
```

约束：

- 事件只做广播，**不参与调度**：不允许在回调里阻塞执行协程。
- 回调来自执行协程，UI 侧必须经 `Dispatcher` 切回 UI 线程（`AppendTool*` 内部已处理）。
- 轮末历史回填必须按 `ToolCallID` **合并**而不是追加，否则会重复出卡；回填不能把已经标记
  `Failed` 的卡覆盖成 `Success`。

### 1.3 验收

- `internal/core/loop/tool_events_test.go`：start/end 顺序、数量、输出与错误标记；纯文本轮次不产生事件。
- `internal/ui/tool_events_test.go`：Running → Completed/Failed 原地结算；重复 start 幂等；end 无 start 兜底。
- `internal/ui/tool_events_integration_test.go`：loop → 回调 → ChatApp 全链路，轮末只有一张卡。

---

## 2. 交互提问（AskUserQuestion）

### 2.1 问题

旧实现在没有 resolver 时**自动选第一个选项**并立即返回，模型拿到的是伪造回答，
UI 上的提问卡只是装饰。

### 2.2 规则

`plan.Controller.AskQuestions(ctx, questions)`：

1. 设置了 `answerResolver`（CLI / 自动化）：同步取答案，不阻塞；
2. 否则：把问题挂到 `pendingQuestions` → 触发 `notify()` 让 UI 画出卡片 → **阻塞**等待
   `SubmitAnswers` 或 `ctx` 取消；
3. 唤醒后清空 `pendingQuestions` 并再次 `notify()`（卡片消失）；
4. `ctx` 取消必须解除阻塞并返回错误，不能把执行协程挂死。

`ChatApp` 在会话初始化时通过 `PlanCtrl.SetNotify(func(){ app.RefreshFromAgent() })`
把问题挂起/撤销同步到 UI；用户点「Submit Answers」调用 `SubmitAnswers`，提交后清空
`SelectedAnswers`，避免下一轮提问复用旧答案。

多题与排队展示规则（见 [ui-shell-spec.md](../ui/ui-shell-spec.md) §18）：

5. 同一批 `questions` 在交互坞中逐题展示，只渲染当前 `QuestionFlow.Index` 指向的题目；
   非最后一题通过「下一题」推进，最后一题才显示「提交答案」。
6. `QuestionFlow.RequestID` 必须与 `CurrentAskRequestID` 一致；新请求到达时题号归零并清空
   上一批 `SelectedAnswers`。同一请求内切题保留已选答案。
7. 同一 `Controller` 上并发到达的多个 `AskQuestions` 调用通过内部令牌串行排队，
   当前提问完成或 `ctx` 取消后才挂出下一批问题，绝不覆盖前一个等待者的通道；
   且单次请求内部仍是一次阻塞等待、一次提交。

### 2.3 验收

- `internal/core/plan/plan_test.go`：阻塞到提交、返回真实选择、ctx 取消可解除、resolver 路径仍同步、并发多次 `AskQuestions` 串行排队不覆盖。
- 提问工具测试通过协程投递答案，验证 `AskUserQuestionTool` 端到端拿到用户选择。

---

## 3. 工作区绑定（Workspace Binding）

### 3.1 问题

项目与会话都带 `WorkspacePath`，但运行时只在启动时绑定一次 `"."`。切换项目只改界面标签：
`bash` 没有 `WorkDir`，`read/write/edit` 用进程 cwd 解析相对路径，系统提示词里写的还是 `"."`。

### 3.2 所有权：会话作用域（P1–P4 已落地）

**正式会话**的工作区在创建时固定，执行参数由 `SessionScope` / 每会话
`TurnRunner` 持有，不随其他会话的创建或切换变化：

| 状态 | 归属 |
| --- | --- |
| 执行目录 / 项目根 | `sessionScope.WorkspacePath` / `ProjectRoot`（runnerKey = session + workspace） |
| 工具根 | 每轮 `TurnLoop` 用 runner 自己的 `WorkspacePath` 走 `Registry.For` 克隆 |
| 系统提示词 Working Directory / 项目 AGENTS.md | `sessionScope` 快照（`buildSessionScope`） |
| 技能清单 / hooks | 每会话按自己的项目装配（`skillsPromptFor` / `hooksConfigFor`） |
| 插件工具 / MCP 工具 | 插件按「执行目录+会话」注入（`pluginTargets`）；MCP 工具绑定会话自己的 `mcpPoolKey`，目录存 `mcpDiscovered`（默认 session isolation） |
| 记忆库 | 按 `ProjectRoot` 哈希，每会话独立 Retriever/Extractor |
| 子代理 | 从父轮 ctx 继承 `WorkspacePath`/`ProjectRoot`，独立执行 |

`Runtime.SetWorkspaceFor(executionDir, projectRoot)` 仍存在，但只服务**UI 全局态与
草稿路径**（设置页作用域、`/` 菜单、记忆页、主 TurnLoop）。它**不再**改写已创建
会话的 runner，也不再因为有会话在跑而跳过（P4）。

约束：

- 切会话只切显示与会话级模型/权限；执行参数不重绑。
- worktree 分支/切换工作区产生新的 runnerKey => 新 scope，旧 scope 不动。
- 相对路径解析规则集中在 `tools.ResolvePath(root, p)`，工具不各自实现。
- 记忆总开关关闭时 `MemStore` 仍跟随当前活动项目（设置页浏览/导入需要），
  但每会话 runner 不持有 Retriever/Extractor；`Runtime.SetMemoryEnabled` 是唯一热切换入口。

### 3.3 验收

- `internal/tools/paths_test.go`：相对路径拼接、绝对路径直通、空 root 保持历史行为。
- `internal/agent/workspace_test.go`：切换后 `bash pwd` 落到新工作区、相对写入不泄漏到旧目录、
  记忆库哈希切换、空路径报错。

---

## 4. 计划模式的生命周期（会话级）

计划模式的**开关意图**存在配置（`permission.planEnabled`），**运行态**由
`plan.Controller` 承担，属于会话级状态。两者与权限档位互相独立（见
[settings-spec.md](../config/settings-spec.md) §7）。

| 触发 | 行为 |
| --- | --- |
| 面板勾选「计划」 | `setPlanEnabled(true)` → 写盘 → `EnterPlanMode` |
| 取消勾选 / 点 Plan marker | `setPlanEnabled(false)` → 写盘 → `LeavePlanMode`，卡片消失 |
| 切换会话 / 新建任务 | `resetPlanStateLocked` → `LeavePlanMode`；**`planEnabled` 与档位都不重置**（都是配置事实） |
| 提交并被批准 | `ApprovePlan` → 授予工具权限、退出闸门；**不改档位、不改 `planEnabled`** |
| 提问等待中离开 | `LeavePlanMode` 投递空答案解除阻塞，避免执行协程挂到轮次结束 |

**批准后必须能继续执行**：闸门只看 `plan.Controller` 状态与 `permission.planEnabled`，
不看权限档位。批准前 `IsInPlanMode()` 为真 → 非只读工具被闸门拒绝；
批准后为假 → 同一工具按基础档位（`build` 走 Ask、`guarded` 危险才 Ask、`yolo` 直接放行）判定。

### 4.1 计划审批卡的显示条件

计划审批卡只在 `status == pending_review` 时渲染（需要用户批准/反馈/忽略）。
不能再按 `IsInPlanMode() || planContent != ""` 判断：驳回后 `ExitPlanMode`
工具会调用 `ReturnToPlanning()` 把状态扳回 `in_plan_mode`，旧闸门会让卡片以
「制定中」常驻。

计划正文的持续可见性由「查看计划」侧栏/入口承担；审批卡消失不代表方案丢失。
审批卡的交互对齐原版 ElicitationDialog：批准选项 + 反馈输入行 + 忽略/提交；
- 提交时无反馈 = 批准；
- 提交时有反馈 = 驳回并携带 reason，模型继续修订；
- 忽略 / Esc = decline，工具结果闭合后本轮停止（`tools.ErrStopTurn`）。

**不渲染空方案态**：刚切到计划模式、模型还没产出方案时，卡片里只剩一句
「正在探索代码并制定方案…」的占位文案——它不承载任何用户可见事实，却占掉顶部
一整条高度，切来切去还会反复闪现。该文案已从组件中删除，调用方也不渲染整张卡片。

顶栏「查看计划」胶囊同样只在**确实产出了方案**时出现，避免两处重复提示。

## 5. 已知缺口（不在本次范围）

- 执行层已接入 `core/permission`（Runtime 构造权限服务，loop 在执行前判定并可阻塞审批），
  但 Composer 的档位选择尚未同步到 `config.permission.mode`，交互式审批 broker 也还没接到 UI。
- 历史会话恢复仍只还原文本，工具卡与推理内容未回填。
- 未配置 API Key 时 `model.NewProvider` 静默退回本地引导回复，"测试连接"会假成功。
