# 跨会话消息来源规格 (Cross-Session Message Origin Spec)

> 状态：**已实施**（设计 2026-12-01，落地 2026-12-02；2026-12-09 复核更新）
> 范围：`internal/core/types`、`internal/session`、`internal/agent/service`、
> `internal/buddy`、`internal/ui`、`internal/webapi`
> 关联：[buddy-assistant-spec.md](../status/buddy-assistant-spec.md)、
> [message-stream-rendering-spec.md](../ui/message-stream-rendering-spec.md)、
> [kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md)。
>
> 参考实现：Cindy（`~/VSCode/cindy`，完整检出）与 Orca（`~/VSCode/orca`）。
> 本文的「来源卡」形态取自 Orca 的消息分类思路，来源数据的落库与 wire 前缀取自 Cindy，
> 两者的具体证据见 §6。

---

## 0. 问题

伙伴（或任何会话）通过 `SendToSession` 把消息投递到另一个会话，目标会话的时间线里
**这条消息与用户亲手输入完全无法区分**：

- 派活时 `Submission.Origin = "buddy:<id>"`，回传时 `Origin = "buddy-report"`；
- 但 `Origin` 只活在 `Submission → SessionSeat → 队列项` 这段内存里，
  **从未写进 `types.ModelMessage`**，也从未落库；
- UI 的 `hydrateMessagesLocked` 与 `onSubmissionStarted` 只看 `Role`，
  于是造出一条普通右对齐用户气泡。

结果：目标会话的使用者看到「自己」给了一个自己没写过的任务；伙伴主会话看到
`[来自任务 sess_x]` 硬拼在正文里的一坨文字，同样像自己在自言自语。

同时还有一个数据污染问题：`ReportToBuddy` 把来源标记拼进 `Content`，
模型读到的正文与用户看到的正文是同一份，两端都无法各自表达自己的语义。

---

## 1. 目标与非目标

### 1.1 目标

| 能力 | 验收标准 |
| --- | --- |
| 消息级来源 | 每条来自其他会话/伙伴的消息都带结构化来源，随消息落盘，重启后仍在 |
| 一眼可辨 | 目标会话里这类消息**不再渲染成右对齐用户气泡**，改为左对齐来源卡 |
| 可追溯 | 来源卡显示发送方身份（伙伴名/任务标题），并能跳回来源会话 |
| 正文干净 | 用户可见正文不含 `[来自任务 xxx]` 之类宿主文案；模型仍能知道来源 |
| 多端一致 | 桌面 / Web / 手机读到同一份来源数据；不渲染特殊样式的端至少不退化 |
| 向后兼容 | 旧会话无来源字段，读取时按「本机用户输入」处理，不迁移历史 |

### 1.2 非目标

- **不新增消息角色**：不引入 `RoleAgentMessage` 之类的新 `RoleType`，
  来源是 `ModelMessage` 上的**正交字段**，不改变角色语义与工具闭合规则（铁律 2）。
- **不新增长期等待/轮询协议**：CoFellow 当前是「任务侧 `ReportToBuddy` 回投」，
  本文不改这个形态（Orca 的 `check --wait` + 唤醒是另一件事，见 §7）。
- **不改 `SendToSession` 的工具签名**：来源由宿主注入，模型不能指定（沿用现状）。
- **不做多发送方合并**：一条消息一个来源。Orca 的 `senders[]` 数组形态
  （一次通知携带多条邮件）对当前单伙伴模型是过度设计。

---

## 2. 数据契约

### 2.1 `types.MessageOrigin`

新增到 `internal/core/types/types.go`，与 `ModelMessage` 同包：

```go
// MessageOrigin 是「这条 user 消息不是我敲的」的结构化来源。
//
// 它正交于 Role：带来源的消息仍然是 RoleUser（模型侧就是一条用户输入），
// 但 UI 不再把它渲染成右对齐用户气泡。Nil 表示本机用户亲手输入。
//
// 该字段只服务展示、追溯与 wire 前缀，**不是权限判据**：
// 来源不能放宽也不能收紧权限档位，跨会话写操作与普通操作同样受审。
type MessageOrigin struct {
	// Kind 是来源类别，取值见下方常量。未知值按用户输入处理（向前兼容）。
	Kind string `json:"kind"`
	// SessionID 是发送方会话；为空表示来源会话已不可考（例如已删除）。
	SessionID string `json:"sessionId,omitempty"`
	// SessionTitle 是发送时的标题快照。来源会话被改名或删除后，标签仍可读。
	SessionTitle string `json:"sessionTitle,omitempty"`
	// BuddyID / BuddyName 是来源会话所属伙伴；空表示来源不是伙伴会话。
	BuddyID   string `json:"buddyId,omitempty"`
	BuddyName string `json:"buddyName,omitempty"`
}

const (
	// OriginKindBuddyDispatch：伙伴向其他会话派活或插话。
	OriginKindBuddyDispatch = "buddy_dispatch"
	// OriginKindBuddyReport：委派任务向伙伴主会话回报结果。
	OriginKindBuddyReport = "buddy_report"
)
```

`ModelMessage` 追加一个字段（位置放在 `DisplayText` 之后）：

```go
	// Origin 标记这条 user 消息由其他会话注入。Nil 表示本机用户输入。
	// 旧数据为空 → 读取时视为用户输入，不做迁移。
	Origin *MessageOrigin `json:"origin,omitempty"`
```

**为什么用指针而不是值**：`omitempty` 对结构体值不生效，值类型会让每条消息
都多出一段 `"origin":{}`；指针让「没有来源」在 JSON 里就是字段缺席，
与 `Synthetic` 的布尔口径一致但更省字节。

### 2.2 为什么不用 `Synthetic`

`Synthetic` 已经承担了另一个语义：**宿主注入、UI 完全不渲染**（视觉模型图片回灌、
动态上下文公告、记忆增量提醒）。跨会话消息正相反——它必须被用户看到。
两者混用会导致「要么看不见，要么分不清」。所以新增正交字段，不复用布尔位。

### 2.3 为什么不用 `TaskType`

`TaskType = "buddy_task"` 是**会话级**标记，用于侧栏分组与筛选。
一条会话里可能有用户自己发的消息，也可能先后有多个伙伴派来的消息，
会话级字段无法表达「这一条是谁发的」。

---

## 3. 写入侧：谁负责盖章

**唯一盖章点：宿主层，不是模型。**

| 场景 | 盖章位置 | Kind | 其余字段 |
| --- | --- | --- | --- |
| 伙伴派活（新建任务） | `buddy/ops.go` `SendToSession` create 分支 | `buddy_dispatch` | SessionID=伙伴 canonical，Title=伙伴名，BuddyID/Name |
| 伙伴向已有任务发消息 | 同上，jump 分支 | `buddy_dispatch` | 同上 |
| 委派任务回报 | `buddy/ops.go` `Report` | `buddy_report` | SessionID=委派任务，Title=任务标题，BuddyID/Name |

`Submission` 增加一个字段承载它（`agent/service/submit.go` 与 `agent/session/seat.go` 同步）：

```go
	// Origin 是本条提交的结构化来源；Nil 表示本机用户输入。
	// 由宿主在调用 Submit 前填写，模型与远端客户端都不能设置。
	Origin *types.MessageOrigin
```

**保留现有字符串 `Origin string`**：它承载的是**通道**语义（`desktop`/`web`/`mobile`/
`bot:telegram`/`automation`/`offpeak`），`submit.go:488` 的 `Origin == "web"` 判定
依赖它，且它与「谁发的」是两件事。为避免两个 `Origin` 混淆，**字符串字段改名为
`Channel`**（机械重命名，5 处调用点：`automation_runner.go`、`submit.go`、
`handlers_session.go`、`ui/chat.go`、`ui/side_chat.go`），新字段使用 `Origin`。

落地时先加新字段、改调用点、最后删旧名，保证 `CGO_ENABLED=0 go build ./...` 步步可过。

### 3.1 落库路径

`submit.go` 在「用户消息起跑时进历史」处（现 `submit.go:508`）把来源写进
`types.ModelMessage`：

```go
sess.Messages = append(sess.Messages, types.ModelMessage{
	Role:        types.RoleUser,
	Content:     content,
	DisplayText: display,
	Synthetic:   rec.in.Synthetic,
	Origin:      rec.in.Origin,   // 新增这一行
	CreatedAt:   time.Now(),
})
```

SQLite 侧新增一列，沿用现有的「只加不删」迁移列表
（`internal/session/sqlite_store.go` 的 `colMigrations`）：

```go
"ALTER TABLE messages ADD COLUMN origin_json TEXT NOT NULL DEFAULT ''",
```

序列化时为空串即不落 JSON，读取时解析失败按无来源处理（宽容读，
与 Orca 对未知 `from` 的处理一致）。**不做数据回填**：历史消息的来源在当初
就没记录，事后猜测会比没有更糟。

### 3.2 幂等追加不受影响

`submit.go` 现有逻辑按内容比较跳过重复追加（`lastIsSame`）。来源不参与比较：
同一条消息被重投时，内容相同即视为同一轮，不因为来源字段不同而重复落盘。

---

## 4. 模型侧：wire-only 前缀（替换硬拼正文）

### 4.1 现状问题

`ops.go:38-40` 把回报要求拼进新建任务的 `Content`：

```go
Content: types.NewTextContent(message + reportRequestSuffix)
```

`ops.go:409-424` 把 `[来自任务 <id>]` 拼进回报正文。这两段都会同时被
模型读到、被 UI 显示（`DisplayText` 为空时回落到 `Content`）。

### 4.2 新形态

**用户可见正文 = 原始 message**；**模型可见正文 = 前缀 + 原始 message**。

在 `agent/session` 起跑组装 history 处（`loop.go:1300` 附近的 `needAppend` 分支，
以及 `seat` 已把用户消息写进 `historyBefore` 的路径）统一前置：

```go
func wireUserContent(text string, origin *types.MessageOrigin) string {
	if origin == nil {
		return text
	}
	return "[消息来源] " + origin.WireNote() + "\n" + text
}
```

`WireNote()` 的文案（照 Cindy 的口径，只陈述事实，不做权限暗示）：

| Kind | 文案 |
| --- | --- |
| `buddy_dispatch` | `本条由伙伴（buddy_id: <id>）通过任务（session_id: <sid>）发送，代表用户向本任务派活。` |
| `buddy_report` | `本条由任务（session_id: <sid>）回报给开启它的伙伴对话。` |

**关键约束**（对齐 Cindy `messageSourceNote.ts` 的设计声明）：

1. 前缀只在**派发那一刻**加，**不进** `Content`、`DisplayText`、落库正文、
   系统提示词，也不进标题派生（`DeriveTitle`）。
2. 每条投递路径只加一次：立即起跑、排队后起跑、打断后续发，都在同一个函数里做。
3. 前缀是事实陈述，不是授权。Cindy 的教训写得很明确（2026-10-23 incident）：
   把用户的话说成"background"会让模型拒绝执行转达的请求；把伙伴的话说得比事实更权威
   同样有害。

### 4.3 `reportRequestSuffix` 的新位置

回报要求（「完成后请调用 ReportToBuddy…」）**不再拼进 `Content`**，改为：
写入伙伴任务会话的 **`Session.Instructions` 式尾部公告**，或等价地由
`ReportToBuddy` 工具描述 + 任务会话的 overlay prompt 承担。

推荐落法：`buddy.Service` 在 `SendToSession` create 后，把这段要求作为
该会话 `RunnerOverlay` 的一部分（下一轮生效，与技能注入同一机制），
`Content` 只存用户/伙伴原话。

这样 `DisplayText` 也不必再承受「显示原文但与 Content 不一致」的额外职责。

---

## 5. UI 侧：来源卡

### 5.1 渲染分支

`internal/ui/conversation.go` 的 `renderConversationRow` 在 `RoleUser` 分支前插入一条：

```go
if m.Role == types.RoleUser && m.Origin != nil {
	app.renderOriginMessageRow(c, tk, m, contentWidth)
	return
}
```

`renderOriginMessageRow` 的形态（**左对齐卡片**，不是右对齐气泡）：

```text
┌──────────────────────────────────────────────┐
│ [伙伴头像]  小满 · 由伙伴派来的任务            │  ← 头部，可点击跳转
├──────────────────────────────────────────────┤
│ <消息正文，Markdown 渲染>                      │
└──────────────────────────────────────────────┘
```

要点：

1. **左对齐**：用户自己的话在右，别人发来的在左——这是最省认知成本的一条线索，
   比任何文字标签都直接。
2. **头像 + 名称**：`display.AgentAvatar`（伙伴头像家族，见 `internal/buddy/avatar.go`
   与手机端 `agent-avatar.tsx`），来源是普通任务时退化为通用会话图标 + 任务标题。
3. **可点击跳转**：点击头部切到来源会话（桌面走 `activateSession`，Web 走路由）。
   来源会话已删除时不可点击，只显示标题快照。
4. **正文可选中、可复制**，但不提供「编辑 / 重发」——那两件事对别人的话没有意义。
   现有 `canEditUserMessage` 必须排除带来源的消息。
5. **不进复制文本**：头部不计入 `copyText`，与 Cindy 的 `MessageSourceLabels` 一致。

### 5.2 两条渲染路径都要覆盖

| 路径 | 位置 | 处理 |
| --- | --- | --- |
| 历史回填 | `internal/ui/message_actions.go:96` `hydrateMessagesLocked` | 从 `m.Origin` 复制到 `ChatMessageItem.Origin` |
| 实时起跑 | `internal/ui/service_adapters.go:95` `onSubmissionStarted` | 从 `sub.Origin` 复制；`sub.Synthetic` 分支不变 |

`ChatMessageItem` 新增字段：

```go
	// Origin 是这条消息的结构化来源；Nil 表示本机用户输入。
	// 与 types.ModelMessage.Origin 同源，只由两条渲染路径从内核复制，不从 UI 侧猜。
	Origin *types.MessageOrigin
```

**跨会话派活时用户可能不在目标会话**：`onSubmissionStarted` 现有逻辑只在
「是当前会话」时往 `app.Messages` 里塞行（`Synthetic` 分支已有这个判断，
普通分支没有）。实施时必须补上同样的会话守卫，否则在会话 A 里派活到会话 B，
气泡会串到 A 的对话流里。这是本次改动**顺带修掉的一个既有缺陷**。

### 5.3 多端

| 端 | 第一批 | 说明 |
| --- | --- | --- |
| 桌面（mygo） | 完整来源卡 | 本文的主要目标 |
| Web | 读同一字段，渲染左对齐卡片 + 徽标 | 复用 `web/src/features/Chat` 的消息行组件 |
| 手机 RN | 读同一字段，**至少渲染左对齐 + 名称** | 屏幕窄，卡片样式可简化 |

**降级策略**：任一端还没有专用样式时，消息仍必须**左对齐**且**不显示编辑/重发**——
这两条是「不是我发的」的最低表达，不需要新组件就能做到。

---

## 6. 参考实现的证据与取舍

### 6.1 Cindy：气泡 + 气泡外来源标签

| 机制 | 位置 |
| --- | --- |
| 来源结构 `{kind:'session', senderSessionId, senderSessionTitle, senderBotId, senderBotName}` | `apps/desktop/src/main/maker-ipc/sessionControlService.ts:573-597` |
| 写入 `message.agent_meta.origin` 随消息落库 | `apps/desktop/src/main/maker-ipc/register.ts:13036`、`localDb/schema.ts:955` |
| UI 徽标（气泡上方、可跳转、不进复制文本） | `renderer/components/chat/AutomationOriginBadge.tsx:106-250`、`UserMessage.tsx:1570-1580` |
| 模型侧 `[消息来源]` 只在派发那刻前置，不进正文/落库/系统提示 | `main/maker-ipc/messageSourceNote.ts:1-14`（文件头即设计声明） |
| 宿主盖章、模型不可指定来源 | `register.ts:19057-19066` |

**优点**：改动最小，与 CoFellow 的「普通会话 + 受控提交」形态同构，几乎一对一可搬。
**缺点**：气泡仍在，第一眼还是像自己说的；标签在气泡外侧，长消息时容易被忽略。

### 6.2 Orca：Agent 消息卡，不用用户气泡

| 机制 | 位置 |
| --- | --- |
| `from` 缺席即「是你本人」 | `src/shared/agent-session/journal/agent-session-message-source.ts` 文件头 |
| 发送方含 relation（worker/coordinator）、bot、host、头像 | 同上 `AgentMessageSender` |
| 落库只存 `{kind:'user'\|'agent'}` | `native-chat/.../structured-agent-session-mutation-plans.ts:117-125` |
| UI 是独立卡片，带 Started/Handed off/Task/Follow-up 角色词 | `renderer/.../NativeChatAgentMessageCard.tsx` `kindWord()` |
| 投递协议 mailbox + dispatch + `check --wait` 唤醒 | `skill-guides/orchestration.md:104-120` |

**优点**：结构上就不可能混淆；角色词直接表达「这是派活不是聊天」。
**缺点**：新增消息类型要贯穿消息模型 → 事件 → 落库 → 三端渲染，改动面最大；
多发送方数组、mailbox 那套对当前单伙伴 + `ReportToBuddy` 是过度设计。

### 6.3 本规格的取舍

- 取 Cindy 的**来源随消息落库**与 **wire-only 前缀**（数据契约与模型侧）；
- 取 Orca 的**不同消息用不同渲染**（UI 侧左对齐卡片）；
- 不取 Orca 的 `senders[]`、mailbox、`check --wait`（留作将来多智能体编排时的备选）。

---

## 7. 遗留问题（本规格不解决，仅记录）

1. **报告回传仍是单向推送**：任务回报后伙伴是否真的继续工作，宿主无感知。
   Orca 用 `worker_done` 结算 Task、`escalation` 带 stopReason 区分 lost/exited；
   CoFellow 目前没有对应概念（相关讨论见
   [cofellow-taskoutput-list-hides-error] 的记忆条目与
   [subagent-management-spec.md](subagent-management-spec.md)）。
2. **没有「来源消息已被撤回/更新」的语义**：Cindy 有 `pluginReply` 之类的后续链接，
   CoFellow 只有一次性回报。
3. **群聊/多伙伴**：若将来支持一个会话被多个伙伴派活，`Origin` 仍是单值即可
   （一条消息一个发送方），无需改成数组。

---

## 8. 实施清单

按顺序，每步独立可编译可测：

| # | 改动 | 文件 | 验证 |
| --- | --- | --- | --- |
| 1 | 加 `types.MessageOrigin` 与 `ModelMessage.Origin` | `core/types/types.go` | `go build ./...` |
| 2 | SQLite 加列 + 序列化/反序列化 | `session/sqlite_store.go` | `TestSessionStore_OriginRoundTrip` |
| 3 | `Submission`/`seat` 加字段，`Origin string` 改名 `Channel` | `agent/service/submit.go`、`agent/session/seat.go` + 5 处调用点 | 现有测试全绿 |
| 4 | 落库时把来源写进 `ModelMessage` | `agent/service/submit.go` | `TestSubmit_PersistsMessageOrigin` |
| 5 | 伙伴侧盖章 | `buddy/ops.go`（`SendToSession` / `Report`） | `TestSendToSession_StampsOrigin`、`TestReport_StampsOrigin` |
| 6 | 回报要求移出 `Content`，改走 overlay | `buddy/ops.go`、`buddy/service.go` | `TestDelegationBriefNotInContent` |
| 7 | wire 前缀 | `agent/session`（起跑组装处） | `TestWireUserContent_PrefixesOnce`、`TestContentUnchangedForDisplay` |
| 8 | UI 历史回填带来源 | `ui/message_actions.go` | `TestHydrate_CarriesOrigin` |
| 9 | UI 实时起跑带来源 + **会话守卫** | `ui/service_adapters.go` | `TestOnSubmissionStarted_OtherSessionDoesNotLeak` |
| 10 | 来源卡渲染 | `ui/conversation.go`、新增 `ui/origin_message.go` | 截图测试（`conversation_*_snapshot_test.go` 同款） |
| 11 | 编辑/重发排除带来源消息 | `ui/message_actions.go` `canEditUserMessage` | `TestCanEditUserMessage_FalseForOrigin` |
| 12 | Web 渲染 | `web/src/features/Chat` | 手动验收 |
| 13 | 手机 RN 降级渲染 | `mobile/src/chat` | 手动验收 |

门禁：`CGO_ENABLED=0 go build ./...`、`go vet ./...`、`go test ./test/arch/ -v`、
`CGO_ENABLED=1 go test -race ./...`。

---

## 9. 验收场景

1. 伙伴在会话 P 里派活到会话 T：T 里出现**左对齐来源卡**「小满 · 由伙伴派来的任务」，
   点头部跳到 P；正文是伙伴原话，**不含** `[来自任务 xxx]` 也不含回报要求文案。
2. 同一操作时用户正看着会话 A：A 的对话流**不出现**任何新行（会话守卫）。
3. 任务 T 回报：伙伴主会话 P 里出现**左对齐来源卡**「任务「修复登录」· 回报结果」，
   点头部跳到 T。
4. 重启 CoFellow 后重新打开 T 与 P：两张卡样式与跳转都还在（落库生效）。
5. 模型请求里能看到 `[消息来源] …` 前缀，且**同一轮只有一次**；
   `omitempty` 生效，普通用户消息的 JSON 里没有 `origin` 键。
6. 带来源消息的右键菜单**没有**「编辑」「重发」，但有「复制」。
7. 打开一个 2026-12-01 之前的旧会话：所有消息按用户输入渲染，无报错（无迁移）。
