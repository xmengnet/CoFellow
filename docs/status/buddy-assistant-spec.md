# Buddy 助手规范：对齐 Cindy Buddy，构建 ZCode Go 的个人智能助手

> 日期：2026-11-25 ｜ 范围：`apps/zcode-go` ｜ 状态：**设计规范，未实现**
>
> 参考实现：Cindy 上游 `29c07be3`（临时只读检出，见 §2）。
> 关联：[kernel-ui-decoupling-spec.md](../kernel/kernel-ui-decoupling-spec.md)、
> [gateway-multi-device-spec.md](../kernel/gateway-multi-device-spec.md)、
> [subagent-management-spec.md](../kernel/subagent-management-spec.md)、
> [agent-orchestration-parity-spec.md](../kernel/agent-orchestration-parity-spec.md)。

---

## 0. 结论

我们要做的不是“另一个聊天窗口”，而是**长期存在、拥有独立身份/记忆/技能/工作区，
并能把长任务交给普通 Session、跟进结果的主助手**。

Cindy 的 Buddy（代码中叫 `Bot` / `Companion`）证明了这套形态成立，其核心不是
“助手能操纵所有会话”，而是下面四件事：

1. **一个 Buddy 一个 canonical Session**：Buddy 的对话是普通会话，只是被 `bot_profiles`
   绑定为唯一主会话；所有渠道私聊进入同一个主会话。
2. **Buddy 通过受控工具操作系统**：`cindy_helper` 暴露 history / control / handoff 三类工具，
   其中最有价值的是 `send_to_session`：既能给已有 Session 发消息，也能新建普通 Session。
3. **长任务不进 Buddy 上下文**：Buddy 把工作交给普通任务，任务回报结果；Buddy 只做
   派发、跟进、验收与对用户交付。
4. **身份、记忆、技能落盘在 Buddy 自己的 Home**：`SOUL.md`、`USER.md`、`system_prompt.md`、
   `memories/`、`skills/` 与 `workspace/` 都是可读、可迁移、可版本化的文件。

一个重要的反例：Cindy 在 2026-11-08 把 Buddy 升级为 V2，明确**取消了专用后台任务
（V1 的 `start_session_task` / `check_session_task` / `wait_task`）**，改成“一个普通项目 +
一个普通任务 + 一个身份”。`bot_delegations` 表仍在，但只作为旧记录只读保留。
所以 Go 版不应照抄“Buddy 专用任务引擎”，而应照抄“普通 Session + 受控创建/发消息 +
回报”的组合。证据：Cindy `docs/product-rules/cindy-bots-runtime.md:21-25`、`:873-898`。

因此，ZCode Go 的实现方向应是：

```text
                    ┌─────────────────────────────┐
  桌面 / Web / IM → │ BuddyService（主助手编排）    │
                    │  · Buddy 注册表 / 主会话绑定   │
                    │  · 跨任务工具面（受控）        │
                    │  · 回报 / 跟进 / 自动化       │
                    └──────────────┬──────────────┘
                                   │ 只调用现成入口
                    ┌──────────────▼──────────────┐
                    │ AgentService（现有内核）      │
                    │  Submit / Interrupt / Snapshot│
                    │  Subscribe / Respond*         │
                    └──────────────┬──────────────┘
                                   │
                        ┌──────────▼──────────┐
                        │ SessionSeat / TurnLoop│
                        └─────────────────────┘
```

**不新增第二套轮次编排**：Buddy 只是一个 Adapter + 领域层，所有执行仍走 `AgentService`。

---

## 1. 目标与非目标

### 1.1 目标

| 能力 | 验收标准 |
| --- | --- |
| 长期主助手 | 一个 Buddy 只有一个 `canonical` Session，重启后仍指向同一主会话 |
| 独立身份 | 每个 Buddy 有名字、头像、简介、人格（SOUL）与用户画像（USER） |
| 独立记忆 | 每个 Buddy 一份长期记忆，和普通任务的项目记忆分开 |
| 独立技能 | 每个 Buddy 一份自己的 Skill 目录，可对话内保存、编辑、启停、删除 |
| 开普通任务 | Buddy 能新建 Session（指定项目、标题、模型/权限），并出现在任务列表 |
| 发消息/追问 | Buddy 能给已有 Session 发消息，支持 busy 时排队 |
| 查看进度 | Buddy 能读任务摘要（不阻塞、不轮询），必要时读完整历史 |
| 结果回报 | 任务完成后把结果回投创建它的 Buddy；用户能在 Buddy 对话看到一次 |
| 自动化 | Buddy 能创建绑定自己会话的定时任务，结果回流到 Buddy |
| 渠道 | 桌面/Web 先做；IM 渠道作为 adapter，私聊进入同一主会话 |
| 权限 | Buddy 不绕过权限档位；跨 Session 操作和普通操作一样受审 |

### 1.2 非目标（第一版明确不做）

- **不在 Go 版做 Buddy 专用“后台任务引擎”**：Cindy 自己在 V2 已删除 V1 delegation 执行器；
  这里只保留普通 Session + 受控的 `SendToSession`。
- **不让 Buddy 成为“所有 Session 的唯一所有者”**：普通 Session 依旧独立存在、独立归档、独立删除。
- **不复刻 Cindy V1 的 `bot_delegations` 执行器**：长任务就是普通 Session；旧委派表
  在 Cindy 只保留旧记录与协调读取，不再作为新派活的执行机制。
- **不把 Buddy 变成“万能 shell”**：Buddy 不能拿别的 Session 的凭据、不能越权看别的项目记忆。
- **不在第一版做 Buddy 群聊 / 多人共享**：先做单用户单 Buddy + 多 Buddy 消息。
- **不做云同步 / 多设备主电脑迁移**：这些依赖账号、云端与设备链路，ZCode Go 当前没有。

---

## 2. Cindy 实现事实（源码级）

以下结论来自 Cindy `apps/desktop/src` 与 `packages/maker-core`，不是仅凭帮助文档。

> 证据来源说明：本地 `/home/user/VSCode/cindy` 是浅克隆的 PR 评审包，缺少
> `packages/` 与 `apps/desktop/src/`；本次在 `/tmp` 做了只读的临时完整检出，
> 基线 commit 为 `29c07be31b0b707100d0cbd9f6d00b47009237ec`。未改动用户仓库。

### 2.1 数据模型

`bot_profiles`：Buddy 的权威记录。

- `displayName`、`description`、`avatar`、`avatarColor`、`status`。
- `hiddenAt` 只影响侧栏显示，**隐藏的 Buddy 仍在运行、仍可被寻址**。
- `pinnedAt` 只影响排序，**不改变 canonical Session 的归属**。
- `currentVersion` + `bot_profile_versions`：每次能力/身份变更生成不可变快照，用于
  运行绑定、审计与回滚。版本表只存 `identitySource`、`capabilitiesJson`，不复制凭证。
  证据：Cindy `apps/desktop/src/main/localDb/schema.ts:397-446`。
- `canonicalSessionId`：指向 `sessions`，`ON DELETE SET NULL`；但它是**兼容镜像**，
  权威关系在 `bot_session_links` 的 `role='canonical'`。Cindy 源码明确写着
  “bot_profiles.canonical_session_id column is retained only as a compatibility mirror”。
  证据：`schema.ts:417-419`；`apps/desktop/src/main/localDb/ipc/bots.ts:806`。

`bot_session_links`：Buddy 与 Session 的关系表。

- 每个 Session 全局唯一（`uniq_bot_session_links_session`）。
- 每个 Buddy 只能有一个 `role='canonical'`（partial unique index）。
- 其他 role：`history`、`delegation`、`group`、`channel`、`thread`、`routine`。
- `routeKey` 记录渠道专线（如 `group:<groupId>`、`dm-thread:<session>:<clientId>`）。
- `archivedAt` 表示该链接已结束，但 Session 本身可能还在。
  证据：Cindy `schema.ts:448-478`。

`bot_runtime_snapshots`：每次 Session 启动前的运行时解析快照。

- `configuredJson` / `resolvedJson`：配置了什么、实际解析到什么（Skill/MCP/toolset）。
- `status`：`prepared | applied | degraded | failed`。
- `failureJson` 只存脱敏后的 stage/error，不保存 prompt 或用户内容。
- 还记录 `agentKind`、`workingDir`、`memoryScopeKey`：同一 Buddy 换 harness/项目时
  也能审计“这一轮到底用了什么”。
  证据：Cindy `schema.ts:480-514`。

### 2.2 目录与身份

Buddy 的 Home（每个 Buddy 一个）：

```text
<userData>/bots/<botId>/
  SOUL.md                # 身份正本（人格、角色、关系）
  memories/USER.md       # 用户画像（Hermes 同路径）
  system_prompt.md       # 用户维护的 overlay，不替换 SOUL / 宿主协议
  memories/              # V1 记忆目录；V2 后项目内 .cindy/memory/
  skills/                # Buddy 自有技能
  workspace/             # 默认可写工作区
  .cindy/settings/       # 宿主维护的配置（profile.json、imessage.json 等）
```

证据：Cindy `apps/desktop/src/main/maker-ipc/botProfileFolder.ts:33-41`（Home 固定槽）、
`botProjectMemory.ts:27-33`（`workspace/` 位置）、`botSystemPrompt.ts:237` 起的
`buildBotStableTier` / `buildHomeGuidance`、`botProfileRuntime.ts:69-96`
（`skillMode`/`mcpMode`/`toolsetMode` 与 `memoryRefs` 的解析结果）。

关键边界：

- `memories/` 与 `skills/` **通过类型化宿主工具维护**；普通文件工具只写 `workspace/`。
- `SOUL.md` / `system_prompt.md` 用户可编辑，但 Agent **不应自行改写**；
  日常积累进记忆与技能。
- 宿主配置文件不允许 Agent 直接修改。
- 远端会话不拿到本机 `homeDir` 路径，避免把本机路径写进远端 prompt。

### 2.3 系统提示词装配

Cindy 采用三层分离，顺序固定：

1. **stable**：身份（SOUL）、交付纪律、按“实际挂载能力”逐块注入的能力说明。
2. **context**：本次会话上下文、项目上下文、用户画像。
3. **volatile**：Skill 索引、记忆快照等易变内容，放最后以保护前缀缓存。

能力说明是**按实际工具面注入**的：没挂 docs 就不讲文档工具，没挂 memory 就不讲记忆。
这解决的是“工具挂上了但模型不知道自己有”的问题，而不是让模型全量盘点工具。

证据：Cindy `apps/desktop/src/main/maker-ipc/botSystemPrompt.ts:1-30`（三层说明）、
`:237`（`buildBotStableTier` 的稳定层装配）。

`TASK_AND_TEAMMATE_GUIDANCE` 的核心规则：

- 能在当前对话收口的工作，不要开任务。
- 需要独立持续执行、隔离工作区或并行交付时，才用 `send_to_session` 新建普通任务。
- 新任务出现在用户任务列表，不唤醒任何 Buddy。
- 需要结果时，请任务用 `send_to_session` 发回；Buddy 用 `get_task_digest` 查看进度，
  **不轮询**。
- 开任务不等于交付完成；收到回报后核对验收要求，再以 Buddy 身份交付。

证据：Cindy `botSystemPrompt.ts:135-154`。

### 2.4 跨任务工具面（`cindy_helper`）

这是 Buddy 能“处理会话事情”的真实机制，全部是受控工具，而不是直接写数据库：

| 类别 | 工具（Cindy） | 作用 |
| --- | --- | --- |
| history | `list_sessions`、`get_chat_history`、`search_chat_history` | 看有哪些任务、读历史、搜历史 |
| control | `steer_session`、`stop_session_turn`、`set_session_runtime`、`rename_sessions`、`archive_sessions`、标签/项目工具 | 操作已有任务 |
| handoff | `send_to_session` | 给已有任务发话，或新建普通任务 |
| summary | `get_task_digest` | 读任务摘要（有界输出，不阻塞） |
| identity | `get_current_session_id` | 知道自己是谁、当前会话 ID、项目路径 |
| automation | `schedule_create` / `schedule_update` | 建普通自动化，可绑定当前会话回报 |
| teammate | `list_agents` | 发现其他 Buddy 及其主会话 `session_id` |
| capability | `get_teammate_state`、`find_teammate_capabilities`、`set_teammate_capability` | 读/改自己的能力 |

`send_to_session` 的语义（最关键）：

- **带 `target_session_id`**：给已有 Session 发消息；目标忙时排队。
- **省略 `target_session_id`**：新建普通 Session；可带 `title`、`project_path`、`working_dir`、
  模型/权限等执行参数。
- 新建的任务是**普通 Cindy 任务**，不是 Buddy 专用后台任务；出现在主任务列表。
- 结果回传不是宿主自动编排，而是**在交代里请任务做完用 `send_to_session` 发回**；
  宿主只在消息上盖来源标记。

`get_task_digest` 是“看一眼现在到哪了”，不是等待；Buddy 不应循环轮询。

证据：Cindy `apps/desktop/src/main/maker-ipc/botProjectTemplate.ts:256-303`
（`hand-off` Skill 的“开任务 / 回报 / 定时 / 查进度”全文）。

### 2.5 主会话与渠道

- 桌面私聊、手机、Telegram/飞书/企微/钉钉/Discord 私聊都进入同一个 `canonical` Session。
- 群聊/话题会生成独立隐藏 Session，通过 `bot_session_links.role=group|channel|thread` 关联。
- 渠道会话**不隔离 Buddy 的文件与记忆**；群权限跟随该执行的权限档。
- 一个 bot 凭据只能连接一个地方（Settings IM bots 或某个 Buddy），避免双消费。

### 2.6 生命周期

- `pause`：把 Buddy 置为 paused，关闭它的所有 linked Session（`maker.closeSession`），
  外部工作停止；历史、记忆、文件保留。
- `resume`：恢复 active；不重建历史。
- `restart`：只重建 canonical runtime，保留产品任务与全部数据。
- `remove`：永久删除，先 pause、再关闭 Session、再删除 profile；任务历史是否保留由宿主决定。
- 所有生命周期操作按 `botId` 加锁，防止并发消息在删除中途落地。

证据：Cindy `apps/desktop/src/main/maker-ipc/botLifecycleService.ts:149-225`。
注意 `pause` 是**关闭 Session**（`closeBotSessions`），不是只把状态改成 paused 后
让执行继续；这和“取消一轮”不同。

---

## 3. ZCode Go 现状与差距

### 3.1 可直接复用的能力

| Go 现有 | 位置 | 对 Buddy 的用途 |
| --- | --- | --- |
| `AgentService` 命令/事件入口 | `internal/agent/service/` | Buddy 与普通 Session 的唯一执行入口 |
| `Submit` / `Interrupt` / `Steer` | `submit.go` | 发消息、停止、运行中插话 |
| `Snapshot` / `Subscribe` | `service.go`、`events.go` | 会话快照、增量事件 |
| `CreateSession` | `session_ops.go` | 新建普通任务 |
| `Retry` / `TruncateAt` | `submit.go`、`session_ops.go` | 任务重试 / 编辑回退 |
| `RespondPermission` / `RespondQuestions` / `RespondPlanApproval` | `service.go` | 交互路由 |
| `SessionSeat` 队列 / 取消 | `internal/agent/session/` | 同一会话串行、busy 排队 |
| Session SQLite 存储 | `internal/session/` | 会话、消息、用量 |
| `Automation.Scheduler` | `internal/automation/` | 定时任务（但缺“回报到会话”） |
| `Subagent` 工具族 | `internal/core/subagent/` | 同轮子代理；**不是普通 Session 委派** |
| Skills / Memory / MCP | `internal/skills`、`internal/memory`、`internal/plugin` | Buddy 能力来源 |

### 3.2 必须先补的底层缺口

这些不是 Buddy 层能绕过的，必须在接入前修：

1. **`TurnID` 不同源**
   - `SubmitResult.TurnID` 来自 `SessionSeat`（`sessionID:turn_...`）。
   - `turn.started` / `turn.finished` 的 `TurnID` 来自 `TurnLoop`（`turn_...`）。
   - Buddy 需要“我的任务 A 的这一轮”可关联，否则回报/进度会错位。
   - 解决：让 seat 生成 turnID 并注入 runner/ctx，或统一改为只以事件为准并在
     `SubmitResult` 里返回同一个值。

2. **幂等只存在内存**
   - `service.idem` 在收尾后删除；进程重启或完成后的平台重投会再执行一轮。
   - Buddy 的 IM 渠道必须持久化 `(provider, messageID) -> idempotency`，
     并让 `IdempotencyKey` 在 TTL 内跨重启生效。

3. **工作区/记忆是 Runtime 单实例**
   - `SetWorkspace` 改共享工具根、所有 runner、`MemStore`、技能、插件投影。
   - 普通任务按轮用 `Registry.For` 隔离工具根，但记忆/技能提示词仍是全局切换。
   - Buddy 要多项目、多任务并行时，必须按 `workspaceKey` 隔离记忆与技能；
     至少先保证 **Buddy 自己的会话不与普通项目会话串记忆**。
   - 证据：`internal/agent/runtime.go:1112-1142`（每会话 runner 仍取全局
     `Retriever`/`Extractor` 与共享 `MemStore`）、`:599-681`（`SetWorkspace` 全局重绑）。

4. **权限授权的所有者**
   - `SessionSeat.grants` 实际未被权限判定使用；真正权威是
     `permission.Service.sessionAllow/grantedTools`。
   - Buddy 的“本会话始终允许”必须和普通 Session 一样按 `SessionID` 隔离，
     且删除 Buddy 时显式 `RevokeSession`。
   - 证据：`internal/agent/session/seat.go:298-320`（只有测试调用）、
     `internal/core/permission/permission.go:257-258`、`:407-421`。

5. **Web 无鉴权**
   - 默认回环，但 `--host 0.0.0.0` 后没有 token/配对，CORS `*`。
   - Buddy 如果暴露 HTTP（Web UI / IM callback），必须先有鉴权和设备配对。
   - 短期：只允许本机回环 / Unix socket；远程走独立网关。
   - 证据：`internal/web/server.go:186-198`（只设 CORS，无鉴权中间件）。

6. **Snapshot 不含运行中 parts、无分页**
   - 断线超过 512 条事件只能整份快照。
   - Buddy 的 `get_task_digest` 需要稳定摘要，不应依赖完整快照。

### 3.3 Go 与 Cindy 的能力对照

| Cindy | ZCode Go 现状 | 结论 |
| --- | --- | --- |
| `bot_profiles` | 无 | 新增 `buddy` 领域表 |
| `bot_session_links` | Session 只有 `ProjectID`/`GroupID` | 新增 buddy 关联表，不塞进 Session |
| canonical Session | 无 | 新增 `buddy.canonicalSessionId` |
| Buddy Home（文件） | Memory 按项目 hash；技能按工作区扫描 | 新增 `~/.cofellow/buddies/<id>/` |
| `SOUL.md` / `USER.md` | 无 | 新增并按 stable/context 注入 |
| `system_prompt.md` overlay | 有用户指令 `~/.cofellow/AGENTS.md`（全局） | 新增 Buddy 级 overlay，叠加在全局指令后 |
| 三层 prompt | `composeSystemPrompt` 简单拼接 | 扩展为 stable/context/volatile |
| 能力说明按工具注入 | 无 | 新增 `BuddyPromptBuilder` |
| `send_to_session` | 只有 `Subagent.Agent`（同轮） | 新增跨 Session 工具，调 `AgentService` |
| `list_sessions` / `get_chat_history` | 有 `SessionStore.ListSessions`，无工具 | 新增只读工具 |
| `get_task_digest` | 有 `Snapshot`，无摘要工具 | 新增有界摘要 |
| `steer_session` / `stop_session_turn` | 有 `Service.Steer` / `Interrupt` | 直接包成工具 |
| `rename_sessions` / `archive_sessions` | Session 有 Title/Pinned/Archived，但无工具 | 新增领域工具 |
| `schedule_create(bindToCurrentSession)` | `CronCreate` 有 `OriginSessionID`，结果写 Automation | 新增 `BuddyID`/`TargetSessionID` 与回投 |
| `list_agents` | 有 `SubagentManager.ListSpecs`（是角色，不是 Buddy） | 新增 Buddy 列表 |
| 渠道 adapter | 无 | 新增 `internal/buddy/channel` |
| 云主电脑迁移 | 无 | 不做 |

---

## 4. ZCode Go 目标设计

### 4.1 分层与所有者

| 层 | 所有者 | 职责 |
| --- | --- | --- |
| Buddy 领域 | `internal/buddy` | Buddy 注册表、Home 文件、canonical 绑定、生命周期 |
| Buddy 编排 | `internal/buddy/service` | 创建 Buddy、开任务、发消息、摘要、回报、自动化绑定 |
| Buddy adapter | `cmd/app`、`cmd/web`、`internal/web`、未来 IM | 只做输入翻译与展示投影 |
| 执行内核 | `internal/agent/service` | 轮次编排、队列、取消、落盘、事件 |
| Session 存储 | `internal/session` | 会话与消息持久化 |

依赖方向：

```text
cmd/* / internal/web / internal/buddy/channel
        ↓
internal/buddy/service  →  internal/agent/service
        ↓                        ↓
internal/buddy/store     internal/agent/session
```

`internal/buddy` 不得导入 `internal/ui`；`internal/agent` 不得导入 `internal/buddy`。

现有 Go 入口的证据：

- `Submit` / `Interrupt` / `Steer`：`internal/agent/service/submit.go:73`、`:303`、`:316`。
- `Snapshot` / `Subscribe`：`internal/agent/service/service.go:138`、`:109`。
- `CreateSession`：`internal/agent/service/session_ops.go:31`。
- `RespondPermission` / `RespondQuestions` / `RespondPlanApproval`：
  `internal/agent/service/service.go:218`、`:229`、`:244`。
- 每会话 seat 与队列：`internal/agent/session/seat.go:75`、`:135`。

### 4.2 数据模型

新增 SQLite 表（与现有 `db.sqlite` 同库，迁移只加不删）：

```sql
CREATE TABLE buddy_profiles (
  id                 TEXT PRIMARY KEY,
  display_name       TEXT NOT NULL,
  description        TEXT NOT NULL DEFAULT '',
  avatar             TEXT NOT NULL DEFAULT '🤖',
  status             TEXT NOT NULL DEFAULT 'active',
  hidden_at          INTEGER,
  pinned_at          INTEGER,
  attention_reason   TEXT,
  attention_at       INTEGER,
  current_version    INTEGER NOT NULL DEFAULT 1,
  canonical_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL
);

CREATE TABLE buddy_profile_versions (
  id                 TEXT PRIMARY KEY,
  buddy_id           TEXT NOT NULL REFERENCES buddy_profiles(id) ON DELETE CASCADE,
  version            INTEGER NOT NULL,
  identity_source    TEXT NOT NULL DEFAULT '',
  capabilities_json  TEXT NOT NULL DEFAULT '{}',
  created_at         INTEGER NOT NULL,
  UNIQUE (buddy_id, version)
);

CREATE TABLE buddy_session_links (
  id                 TEXT PRIMARY KEY,
  buddy_id           TEXT NOT NULL REFERENCES buddy_profiles(id) ON DELETE CASCADE,
  session_id         TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  role               TEXT NOT NULL,
  route_key          TEXT,
  profile_version    INTEGER NOT NULL DEFAULT 1,
  created_at         INTEGER NOT NULL,
  archived_at        INTEGER
);
CREATE UNIQUE INDEX uniq_buddy_session_links_session ON buddy_session_links(session_id);
CREATE UNIQUE INDEX uniq_buddy_session_links_canonical
  ON buddy_session_links(buddy_id) WHERE role = 'canonical';

CREATE TABLE buddy_runtime_snapshots (
  id                 TEXT PRIMARY KEY,
  buddy_id           TEXT NOT NULL REFERENCES buddy_profiles(id) ON DELETE CASCADE,
  session_id         TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  profile_version    INTEGER NOT NULL,
  agent_kind         TEXT NOT NULL DEFAULT 'native',
  working_dir        TEXT NOT NULL DEFAULT '',
  memory_scope_key   TEXT,
  configured_json    TEXT NOT NULL DEFAULT '{}',
  resolved_json      TEXT NOT NULL DEFAULT '{}',
  status             TEXT NOT NULL,
  prepared_at        INTEGER NOT NULL DEFAULT 0,
  applied_at         INTEGER,
  failed_at          INTEGER,
  failure_json       TEXT
);
```

**不把 Buddy 字段塞进 `Session`**：Session 是通用实体，Buddy 是外部领域。
`canonicalSessionId` 与 `role` 都在关联表，删除 Session 时 `SET NULL` / `CASCADE`
的行为明确。`buddy_session_links` 里的 partial unique index 是**唯一权威**；
`buddy_profiles.canonical_session_id` 只作为兼容镜像/快速读，不在它上面做写入判定。

### 4.3 Buddy Home 目录

```text
~/.cofellow/buddies/<buddyId>/
  SOUL.md
  memories/USER.md
  system_prompt.md
  memories/
  skills/
  workspace/
  .cindy/
    settings/
    template.json
```

规则：

- `SOUL.md` 是身份正本；`memories/USER.md` 是用户画像；`system_prompt.md` 是用户 overlay。
- `SOUL.md` / `system_prompt.md` 只允许用户或显式设置操作修改，**Agent 不得自行改写**。
- `memories/` / `skills/` 只通过 Buddy 的专用工具维护；普通 `write/edit` 只能写
  `workspace/` 与显式挂载的项目目录。
- 所有路径操作走 `realpath` + 边界校验，拒绝符号链接逃逸。
- Home 不进任何 Git 仓库；`workspace/` 可以是独立普通项目（需用户显式创建）。

与 Cindy 的一个差异：Cindy 的 Buddy Home 顶层是 `memories/USER.md`，而不是 `USER.md`；
Go 版沿用这个路径，避免“用户画像”和普通记忆文件混淆。

### 4.4 身份与 Prompt 装配

新增 `internal/buddy/prompt`，输出三段：

```go
type PromptInput struct {
    DisplayName   string
    Soul          string
    UserProfile   string
    Overlay       string
    Capabilities  CapabilitySignals
    SkillIndex    []SkillIndexEntry
    MemorySnapshot string
    HomeDir       string
    ProjectMode   bool
}

type CapabilitySignals struct {
    Toolsets          []string
    MemoryEnabled     bool
    SessionControl    bool
    TaskHandoff       bool
    Automation        bool
    OwnSkills         bool
    TeammateMessaging bool
}
```

输出顺序：

1. `Stable`：SOUL（身份）+ 交付纪律 + 按信号逐块注入的能力说明。
2. `Context`：项目上下文 / 链接项目 / 用户画像 / Buddy 级 system_prompt overlay。
3. `Volatile`：技能索引 + 记忆快照（放最后，保护前缀缓存）。

第一版至少实现：

- `TaskAndHandoff`：开任务 / 发消息 / 回报 / `get_task_digest` 规则。
- `Memory`：何时记、记成陈述句、不记流水账。
- `OwnSkills`：何时存 Skill、先查重、用户可编辑。
- `Home`：`workspace/` 可写，`memories/`/`skills/` 走专用工具。

Go 的接入方式：`internal/core/loop/loop.go:784-788` 在每轮装配系统提示词
（`AssembleSystemPromptWithSkills(SystemPrompt, WorkspacePath, SkillsPrompt, recalled)`）。
Buddy 不需要改 loop；只要给该 Buddy 的 runner 设置：

- `SystemPrompt` = Buddy 的 stable + context（不含 volatile）。
- `SkillsPrompt` = Buddy 的 skill index（volatile）。
- `Retriever` = Buddy 记忆检索器；`Extractor` = Buddy 记忆提炼器。

这样复用现有“系统提示词 + 技能 + 记忆”装配链，而不是另造一套 prompt 拼接。

#### 4.4.1 系统提示词热更新边界（必须显式处理）

现有 `TurnLoop` 有一个关键行为：只要历史第一条已经是 `system`，后续轮次就
**不再重新装配**提示词（`internal/core/loop/loop.go:782-797`）。这对普通任务没问题，
但对 Buddy 不行：用户改 `SOUL.md` / `system_prompt.md`、Buddy 改自己的技能，
下一轮必须生效。

可选方案（按推荐顺序）：

1. **Runner epoch 重建**（照抄 Cindy 的 `runtimeEpochChanged` 思路）：
   Buddy 的 `profileVersion` / 技能目录 / 记忆开关任一变化时，标记该 canonical
   Session 的 runner 需要重建；下一轮开始前丢弃旧 `TurnLoop`，用新的 `SystemPrompt`
   与 `SkillsPrompt` 构造。会话历史保留，只是重建执行器。
2. **system message 替换**：在每轮入口比较 `history[0]` 的 system 文本与当前
   期望值；不一致则整条替换。这样不需要重建 runner，但会改变前缀缓存命中率。
3. **新开一个“能重读身份”的隐藏 Session**：不推荐，会割裂 Buddy 的连续对话。

第一版建议方案 1：把“身份/技能变更”作为**下一轮**边界，而不是当前轮中途换人；
这与 Cindy 的 `reconcileBotProfileFolder` 语义一致（`apps/desktop/src/main/localDb/ipc/bots.ts:826-860`）。

验收：改 `SOUL.md` 后，正在跑的一轮仍用旧身份；结束后下一轮回复体现新身份，
且历史不丢。

不在第一版实现：

- 文档工具说明（Go 版没有 Cindy 的 `cindy_docs` 同等工具面）。
- 群聊协作说明。
- Buddy 创建 Buddy（先禁止，避免递归）。

### 4.5 Buddy 注册与生命周期

`internal/buddy/store`：

```go
type Profile struct {
    ID          string
    DisplayName string
    Description string
    Avatar      string
    Status      Status
    HiddenAt    *time.Time
    PinnedAt    *time.Time
    Version     int
    CanonicalSessionID string
}

type Store interface {
    Create(ctx, profile) (*Profile, error)
    Get(ctx, id) (*Profile, error)
    List(ctx, query) ([]Profile, error)
    Update(ctx, patch) (*Profile, error)
    Delete(ctx, id) error
}
```

`internal/buddy/service`：

```go
type Service struct {
    store     Store
    sessions  *agent.Service
    files     HomeStore
    schedules ScheduleBinder
}

func (s *Service) EnsureCanonical(ctx, buddyID) (*session.Session, error)
func (s *Service) Send(ctx, buddyID, content) (SubmitResult, error)
func (s *Service) Interrupt(ctx, buddyID) error
func (s *Service) Pause(ctx, buddyID) error
func (s *Service) Resume(ctx, buddyID) error
func (s *Service) Delete(ctx, buddyID, opts) error
```

生命周期不变量：

- 同一 Buddy 的 canonical Session 只能有一个；唯一索引 + 事务内 reconcile。
- 权威是 `buddy_session_links` 的 `role='canonical'`；`Profile.CanonicalSessionID`
  只从它派生/同步，任何写入都先改 link 再更新 profile 镜像。
- 删除 Session 时 link 级联删除；删除 Buddy 时 link 级联删除。
- `pause` 先置状态再关闭 linked Session；`resume` 不重建历史。
- `delete` 先 pause，再取消运行、关闭 Session、删除 Home，最后删 profile；
  任一步失败保留可重试状态。
- 所有写操作按 `buddyID` 加锁；删除中拒绝新消息。

**版本与身份的就地更新规则**（Cindy 的关键做法）：

- 用户改 `SOUL.md`、或 Buddy 用文件工具改了 Home 里的身份时，**不就地覆盖当前版本**，
  而是派生出新 `profileVersion`（`reconcileBotProfileFolder`）。
- 正在跑的任务继续用旧版本；**下一轮**才换到新版本。这样不会让一个跑到一半的任务
  中途换身份。
- 派生失败不阻断开任务：最坏这一轮用旧身份，下一轮再收。
  证据：Cindy `apps/desktop/src/main/localDb/ipc/bots.ts:826-860`。

### 4.6 跨 Session 工具面

新增 `internal/buddy/tools`，注册到 **Buddy 的 Session runner**，不是全局所有 Session。

| 工具 | 实现 | 权限 |
| --- | --- | --- |
| `ListSessions` | `SessionStore.ListSessions` + 过滤 | 只读 |
| `GetChatHistory` | `SessionStore.LoadSession` + 分页/roles | 只读 |
| `SearchChatHistory` | 现有搜索索引 | 只读 |
| `GetTaskDigest` | 新增摘要器（状态 / 标题 / 最近 assistant / 待处理交互） | 只读 |
| `GetCurrentSession` | 从 ctx 读 sessionID + buddyID | 只读 |
| `ListBuddies` | `BuddyStore.List` + canonical sessionID | 只读 |
| `SendToSession` | `AgentService.Submit`（target 或 create） | 写；需权限 |
| `SteerSession` | `AgentService.Steer` | 写 |
| `StopSessionTurn` | `AgentService.Interrupt` | 写 |
| `RenameSessions` | `SessionStore.Update` | 写 |
| `ArchiveSessions` | `SessionStore.Update` | 写 |
| `ScheduleCreate` | `Automation.Scheduler.Create` + binder | 写 |

`SendToSession` 的 Go 语义：

```go
type SendToSessionInput struct {
    TargetSessionID string `json:"target_session_id,omitempty"`
    Title           string `json:"title,omitempty"`
    ProjectPath     string `json:"project_path,omitempty"`
    WorkingDir      string `json:"working_dir,omitempty"`
    Message         string `json:"message"`
    Delivery        string `json:"delivery,omitempty"`
}
```

- `TargetSessionID` 非空：校验存在、未归档、未删除；调 `Submit`；
  目标忙时按 `Delivery` 排队（默认 queue）。
- 为空：调 `CreateSession` 再 `Submit`；新 Session 的 `Origin` 设为 `buddy:<buddyID>`，
  并在 `buddy_session_links` 写一条 `role='delegation'` 的关联（用于 UI 溯源）。
  **不要复用 `Session.ParentSessionID`**：它表示 fork 来源，会让侧栏分支树把 Buddy
  派生的任务误当成对话分支。
- 禁止模型指定 `IdempotencyKey`；由 adapter 根据 `buddyID + toolCallID` 生成。
- 新建 Session 必须指定 `WorkspacePath`：优先 `project_path`，否则 Buddy Home 的
  `workspace/`；不允许落到进程 cwd。
- 目标 Session 不属于当前用户可见范围时拒绝，不靠“猜”。

`GetTaskDigest` 的输出必须有界（建议 ≤ 2KB）：

```json
{
  "sessionId": "sess_x",
  "title": "修复登录",
  "status": "running",
  "updatedAt": "...",
  "lastUser": "…",
  "lastAssistant": "…",
  "pendingInteractions": [{"kind":"permission","requestId":"req_1"}],
  "recentTools": [{"name":"bash","state":"completed"}],
  "usage": {"totalTokens": 1234}
}
```

不返回完整工具输出、不返回 base64、不返回路径。

### 4.7 回报（Report Back）

第一版**不做宿主自动回传编排**，照搬 Cindy 的“任务自己发回”语义，但加一个显式的
Go 机制避免纯靠 prompt：

1. `SendToSession` 新建任务时，在消息末尾附加结构化 trailer：

```text
<buddy-report-to session="<buddy canonical session id>" />
```

这是**提示词提示**，不是安全边界；模型可以忽略，所以还要有第 2 条。

2. 新增 `ReportToBuddyTool`（只对 Buddy 派生的任务 Session 注册）：

```go
type ReportToBuddyInput struct {
    BuddyID   string // 由 ctx 注入，模型不可伪造
    SessionID string // 必须等于当前 Session
    Summary   string
    Artifacts []string
}
```

它等价于 `AgentService.Submit` 到 Buddy 的主会话，`Origin="task:<sessionID>"`，
`Delivery=Queue`，`IdempotencyKey="report:<sessionID>:<turnID>"`。

`BuddyID` 必须从 `tools.ContextWithBuddy(ctx, ...)` 读取，不能作为模型入参；
否则任务可以把结果写进任意 Buddy。`SessionID` 也必须与当前 ctx 的 session 比对。

3. 任务完成时，**不**由宿主自动把全文写进 Buddy；只在 Buddy 对话追加一条
   “结果已回投”的引用卡（如果 `ReportToBuddy` 没被调用，Buddy 仍可用
   `GetTaskDigest` 查看）。

这是**与 Cindy 的有意偏离**：Cindy 在 2026-11-09 明确删除了
`notify_when_done` / `report_task_delivery`，坚持“prompt 和技能能做到的事不做成工具”
（`docs/product-rules/cindy-bots-runtime.md:895`）。Go 版保留 prompt 语义，同时加一个
受控工具作为可测试、可重试的兜底；它不是宿主自动编排，也不改变“谁开任务、谁决定是否
要结果”的产品语义。

### 4.8 自动化与 Buddy

现有 `Automation` 已有：

- `OriginSessionID`：创建任务的会话。
- `SessionID`：任务自己的执行会话。

证据：`internal/automation/types.go` 的 `Automation` / `CreateOptions` 字段。

新增字段：

```go
type Automation struct {
    BuddyID         string `json:"buddy_id,omitempty"`
    TargetSessionID string `json:"target_session_id,omitempty"`
    ReportToBuddy   bool   `json:"report_to_buddy,omitempty"`
    SilentWhenIdle  bool   `json:"silent_when_idle,omitempty"`
}
```

规则：

- `CronCreate` 从 ctx 捕获 `BuddyID` 与 `OriginSessionID`；模型不能伪造。
- `ReportToBuddy=true` 时，执行结果通过 `buddy.Service.Send` 写回 `TargetSessionID`；
  `TargetSessionID` 空则回 `OriginSessionID`。
- 结果写入是**追加 assistant 消息 + `turn.finished` 事件**，不是覆盖 `LastOutput`。
- 回投使用 `Queue`，不打断 Buddy 正在进行的对话。
- `SilentWhenIdle=true` 时，没有变化不回报；第一版可只做“失败/待处理交互才回报”。
- `TargetSessionID` 必须由宿主从当前 Buddy 上下文解析，不能由模型随意指定；
  若 Buddy 被 pause/archive，回投跳过并记录原因（参考 Cindy：暂停/归档伙伴的项目自动化
  运行时记为“跳过”，`docs/product-rules/cindy-bots-runtime.md:26`）。

### 4.9 渠道 adapter

第一版只做 Web SSE / 本地 Web UI；IM 作为后续。

**Web 第一版的边界**：`/api/buddies` 与 Buddy SSE 只允许回环访问（127.0.0.1 / ::1 /
Unix socket）；`--host 0.0.0.0` 时必须先有 Bearer token 与设备配对，否则拒绝启动 Buddy 路由。
这直接对应现有 `cmd/web` 的缺口：默认回环，但没有鉴权中间件，CORS 仍是 `*`
（`internal/web/server.go:141-158`、`:186-198`）。

IM adapter 的统一契约：

```go
type Inbound struct {
    Provider      string
    BotID         string
    ChatID        string
    ThreadID      string
    ProviderUser  string
    MessageID     string
    Text          string
    Attachments   []AttachmentRef
    MentionedBot  bool
}
```

规则：

- `(provider, botID, providerUser, chatID, threadID) -> buddyID/canonicalSessionID`
  持久化绑定表；一个 bot 凭据只能属于一个 Buddy 或 Settings IM，不能双活。
- `(provider, messageID) -> IdempotencyKey` 持久化；先查重再打断。
- 私聊只接受绑定的 owner；群聊需 @，群任务独立 Session（`role=group|channel|thread`）。
- 出站订阅 `TurnEvent`：`text.delta` 合并、`turn.finished` 发最终态、
  `permission.asked` / `question.asked` 发交互卡片；`requestId` 回传。
- 附件先下载到临时目录再转 `ContentBlock`；大小上限与 `internal/ui/attachments.go` 同源。
- 超时（建议 5 分钟）按拒绝收尾并回写卡片状态。

**第一版先不做 IM**：`internal/buddy/channel` 只留接口与 fake，等 Stage 5 再接真实 provider。
- `(provider, messageID) -> IdempotencyKey` 持久化；先查重再打断。
- 私聊只接受绑定的 owner；群聊需 @，群任务独立 Session（`role=group|channel|thread`）。
- 出站订阅 `TurnEvent`：`text.delta` 合并、`turn.finished` 发最终态、
  `permission.asked` / `question.asked` 发交互卡片；`requestId` 回传。
- 附件先下载到临时目录再转 `ContentBlock`；大小上限与 `internal/ui/attachments.go` 同源。
- 超时（建议 5 分钟）按拒绝收尾并回写卡片状态。

### 4.10 权限与安全

- Buddy 的 Session 使用和普通 Session 同一套 `permission.Service`，不新增旁路。
- `SendToSession` / `SteerSession` / `StopSessionTurn` / `Rename` / `Archive` 都是写操作，
  走当前 Session 的权限档；`send_to_session` 新建任务时，新任务使用目标项目的默认权限
  或显式 `permission_mode`，不能继承 Buddy 的更高权限。
- Buddy 默认不授予 `yolo`；创建时默认 `build` 或 `guarded`。
- IM Bot 默认只允许“回答提问/查看”，审批权需显式开启；群聊默认 `auto-review`，
  Full access 必须用户确认。
- 不把模型 Key、渠道 Secret 写入 Buddy Home 或 prompt；只存 `credentialRef`。
- 所有跨 Session 工具在返回值里脱敏路径与凭据；日志不写 prompt 正文。

---

## 5. 分阶段实施

### Stage 0：内核前置修复（必须先做）

1. 统一 `TurnID`：`SubmitResult.TurnID == turn.started.TurnID`，并加回归测试。
2. 幂等持久化：新增 `idempotency_records(session_id, key, turn_id, created_at)`，
   TTL 至少覆盖平台重投窗口；`service.admit` 先查表。
3. 权限授权唯一所有者：明确 `permission.Service` 为唯一权威，删除未使用的 seat grants
   或接入它；删除 Buddy 时 `RevokeSession`。
4. 工作区隔离最低版本：`MemStore`、SkillsPrompt 按 `workspaceKey` 取，不再由
   `SetWorkspace` 改全局。

当前证据：

- `TurnID` 的两个生成点：`internal/core/loop/loop.go:338` 与
  `internal/agent/session/seat.go:348`。
- 内存幂等：`internal/agent/service/submit.go:109-127`、`:409-423`。
- 授权权威：`internal/core/permission/permission.go:139-182`、`:407-421`。
- 全局记忆切换：`internal/agent/runtime.go:599-681`。

验收：

- `TestSubmitResultTurnIDMatchesEvent`
- `TestIdempotencySurvivesRestart`
- `TestBuddyDeleteRevokesSessionGrants`
- `TestParallelWorkspacesDoNotShareMemory`

### Stage 1：Buddy 领域与主会话

1. `internal/buddy/store`：SQLite 表 + 迁移 + CRUD。
2. `internal/buddy/home`：Home 初始化、SOUL/USER/system_prompt 读写、边界校验。
3. `internal/buddy/service`：`EnsureCanonical`、`Send`、`Interrupt`、`Pause`、`Resume`。
4. `cmd/app` / `cmd/web` 暴露 `/api/buddies`（或本地 IPC），先支持单 Buddy。

验收：

- 创建 Buddy 自动生成 canonical Session。
- 重启后仍指向同一 Session。
- pause 关闭 Session，resume 不重建历史。

这一阶段的 UI 最小面：

- 左侧栏新增 `Buddies` 区，位于项目/任务列表之上；每行显示头像、名字、未读点、
  运行中转圈；隐藏的 Buddy 收进 `Hidden (N)`。
- Buddy 聊天页复用现有 `Session` 对话视图，但顶栏显示 Buddy 身份（头像/名字/设置）；
  不显示普通任务的“选择项目”入口，除非 Buddy 处于项目模式。
- 设置页最小字段：名字、头像、简介、人格（SOUL）、用户画像（USER）、模型、权限档、
  记忆开关、技能列表。
- Buddy 派生的任务在任务列表里带 Buddy 头像/来源标记（`role='delegation'`），
  但不是“子任务树”的 fork。

### Stage 2：跨 Session 工具与回报

1. `internal/buddy/tools`：`SendToSession`、`GetTaskDigest`、`ListSessions`、
   `GetChatHistory`、`GetCurrentSession`。
2. `ReportToBuddyTool`：只注册给 Buddy 派生任务。
3. Prompt 注入 `TaskAndHandoff` + `Home` + `Memory`。

验收：

- Buddy 开任务后，任务出现在任务列表。
- 任务完成调用 `ReportToBuddy`，Buddy 对话收到一次结果。
- 同一 `report` 重投不产生两条消息。
- `GetTaskDigest` 不阻塞、不返回敏感字段。

端到端场景（必须可重复运行）：

1. 在 Buddy 里说“帮我修一下 X”；Buddy 调 `SendToSession` 新建任务，回复只说“开了任务”。
2. 切到任务页，确认该任务带着 Buddy 来源标记。
3. 任务里让 Agent 调 `ReportToBuddy`，Buddy 页收到一条引用卡，且只收一次。
4. 再从 Buddy 用 `GetTaskDigest` 查同一任务，能看到状态与最近回复，不阻塞。
5. 目标 Session 正在运行时再 `SendToSession`，消息按 queue 排队，不打断。

### Stage 3：记忆与技能

1. `internal/buddy/memory`：按 BuddyID 分桶，复用 `MemoryStore`，不依赖全局 `Runtime.MemStore`。
2. `internal/buddy/skill`：`skills/` 扫描、启停、保存、删除；对话内 `SaveBuddySkill` 工具。
3. Prompt volatile 段注入技能索引与记忆快照。

验收：

- Buddy A 的记忆不出现在 Buddy B 或普通任务。
- 用户编辑 `SOUL.md` 后下一轮生效。
- 关闭记忆后不读不写，但文件保留。

端到端场景：

1. 在 Buddy A 里说“以后代码注释用中文”；新开会话确认它能召回，Buddy B 不能。
2. 用编辑器改 Buddy A 的 `SOUL.md`；当前正在跑的一轮仍用旧身份，下一轮回复体现新身份。
3. 关闭 A 的记忆开关，再重启；它不再读旧记忆，但 `memories/` 文件仍在。
4. 让它保存一个 Skill；设置页能看到、能编辑、能禁用；禁用后下一轮不再挂载。

### Stage 4：自动化与 Web

1. `Automation` 新字段 + `BuddyScheduleBinder`。
2. `CronCreate` 支持 `report_to_buddy` / `target_session_id`。
3. Web API：`/api/buddies`、`/api/buddies/{id}/events`、`/api/buddies/{id}/tasks`。

验收：

- 定时任务结果回到创建它的 Buddy 会话。
- Buddy 正在对话时，结果按 Queue 追加，不打断。
- Web 断线重连能恢复 Buddy 主会话快照。

端到端场景：

1. 在 Buddy 里说“每天早上 9 点汇总一次”；创建后读回名称、时间、目标会话。
2. 触发一次执行；结果以 assistant 消息追加到 Buddy 主会话，带来源标记。
3. Buddy 同时正在跑另一轮时，结果不会打断当前轮，而是排队。
4. 关闭 Buddy 后，定时任务不再向它回投；恢复后继续。

### Stage 5：IM 渠道

先做一个 provider（飞书或 Telegram），再做第二个。

- 绑定表、凭据托管、webhook/long-poll、出站卡片、群聊 @、重投去重。
- 群聊生成独立 Session，不混进 Buddy 私聊。

验收：

- 私聊进入 canonical Session。
- 群聊 @ 触发独立 Session。
- 平台重投不重复执行。
- 权限卡按 `requestId` 回投。

---

## 6. 代码落点建议

新增目录：

```text
apps/zcode-go/internal/buddy/
  store/            # SQLite + 模型
  home/             # 文件布局、边界校验、模板
  prompt/           # 三层 prompt 装配
  service/          # 编排
  tools/            # 跨 Session 工具
  memory/           # Buddy 记忆
  skill/            # Buddy 技能
  channel/          # IM adapter（后续）
```

改动点：

- `internal/agent/service`：统一 TurnID、持久幂等、暴露 `TurnDigest`。
- `internal/session`：新增 buddy 关联表迁移；不要改 Session 语义。
- `internal/agent/runtime.go`：按 workspaceKey 取 MemStore/SkillsPrompt；新增
  `NewBuddyRunner`（注入 Buddy 工具面）。该 runner 的 `SystemPrompt` 来自
  `internal/buddy/prompt`，`SkillsPrompt` 来自 Buddy 技能目录，`Retriever`/`Extractor`
  来自 Buddy 记忆库；**不要复用 `Runtime.MemStore`**。
- `internal/automation`：新增 `BuddyID`/`TargetSessionID`/`ReportToBuddy`。
- `internal/web`：新增 `/api/buddies`；鉴权前置。
- `cmd/app`/`cmd/web`：装配 `buddy.Service`。

---

## 7. 明确不做

1. **不让 Buddy 变成 Session 的唯一写者**：普通 Session 仍由 `AgentService` 写。
2. **不复刻 Cindy V1 `bot_delegations` 后台任务执行器**：用普通 Session + 回报工具。
3. **不让模型指定任务归属 / IdempotencyKey / 凭据**：这些由 ctx 与 adapter 注入。
4. **不让 Buddy 改写 SOUL / system_prompt**：只允许用户或显式设置操作。
5. **不让 Buddy 读取别的用户的 Home / 记忆 / 凭据**：单用户单租户先做。
6. **不把 IM 凭据写进 prompt 或日志**。
7. **不在未鉴权的 Web 上暴露 Buddy API**。

---

## 8. 风险与待确认

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| TurnID 不同源 | 回报关联错位 | Stage 0 统一 |
| 记忆仍全局切换 | Buddy 与普通任务串记忆 | Stage 0 按 workspaceKey 隔离 |
| `send_to_session` 权限放大 | Buddy 用高权限开任务 | 新任务不继承 Buddy 权限，显式默认 |
| 回报靠模型自觉 | 任务完成后不回报 | `ReportToBuddyTool` + `get_task_digest` 兜底 |
| 幂等不持久 | 平台重投重复执行 | 持久幂等表 |
| Web 无鉴权 | 本机服务被网页攻击 | 仅回环；对外走网关 |
| 频道双活 | 两个实例抢同一 bot | 绑定唯一 + lease |

**待用户确认**：

1. 第一版 Buddy 是仅桌面/Web，还是同时要 IM？
2. 默认权限档：`build` 还是 `guarded`？
3. 是否允许 Buddy 自动创建其他 Buddy？（建议第一版禁止）
4. 任务回报是否要“自动回投”还是“任务自己调用 `ReportToBuddy`”？（建议后者，
   与 Cindy 语义一致，且可测试）
5. `ReportToBuddy` 是 Cindy 明确删掉的工具类型；Go 版是否接受这一处偏离？

---

## 9. 验收清单（合并前）

- `go build ./...`、`go vet ./...` 通过。
- `go test ./internal/buddy/... ./internal/agent/... ./internal/session/...` 通过。
- 新增测试覆盖：
  - Buddy 创建/暂停/恢复/删除。
  - canonical 唯一性与重启恢复。
  - `SendToSession` 新建/续发/目标忙排队。
  - 回报幂等与来源标记。
  - 记忆隔离（Buddy A/B、普通任务）。
  - 权限不放大（Buddy build → 新任务 build，不继承 yolo）。
- 文档：本 spec 与 `PROGRESS.md` 同步状态；API 变化更新 `web-api-master-blueprint.md`。

---

## 10. Cindy 源码阅读索引

如果后续实现时想回到 Cindy 对照，优先读这些文件。路径相对 Cindy 仓库根；
本地 `/home/user/VSCode/cindy` 不完整，需要完整 clone/checkout。

| 主题 | 文件 | 关注点 |
| --- | --- | --- |
| Buddy 数据模型 | `apps/desktop/src/main/localDb/schema.ts` | `bot_profiles`、`bot_profile_versions`、`bot_session_links`、`bot_runtime_snapshots` |
| Buddy 生命周期 | `apps/desktop/src/main/maker-ipc/botLifecycleService.ts` | pause / resume / restart / remove 的关闭顺序、加锁 |
| canonical 解析 | `apps/desktop/src/main/maker-ipc/botCanonicalSessionRegistry.ts`、`botCanonicalSessionEnsure.ts` | 唯一 canonical、镜像修复、冲突处理 |
| 运行时装配 | `apps/desktop/src/main/maker-ipc/botProfileRuntime.ts` | profile version、Skill/MCP/toolset 解析、`memoryRefs`、`runtimeEpoch` |
| Prompt 三层 | `apps/desktop/src/main/maker-ipc/botSystemPrompt.ts` | stable / context / volatile、按能力注入、`buildHomeGuidance` |
| 伙伴核心 Skill | `apps/desktop/src/main/maker-ipc/teammateGuide.ts` | 预加载的核心说明、按需 `read_teammate_skill` |
| 项目模板 | `apps/desktop/src/main/maker-ipc/botProjectTemplate.ts` | AGENTS.md、`.cindy/memory/README.md`、`hand-off` Skill |
| 任务归属 | `apps/desktop/src/main/maker-ipc/botTaskCreation.ts`、`botTaskResponsibility.ts` | “由谁开的”、不授予权限、只用于来源标记 |
| 记忆服务 | `apps/desktop/src/main/maker-ipc/botMemoryService.ts` | 类型化读写、版本冲突、刷新合并 |
| 记忆位置 | `apps/desktop/src/main/maker-ipc/botProjectMemory.ts` | V2 项目内 `.cindy/memory/`、V1 兼容、链接拒绝 |
| 能力设置 | `apps/desktop/src/main/maker-ipc/botCapabilityService.ts` | Skill/MCP/toolset 三态（inherit/allowlist）、家目录工具 |
| 模型链 | `apps/desktop/src/main/maker-host/bot-model-chain-settings-store.ts` | 多候选、Auto 跟随、显式 override |
| 产品规则 | `docs/product-rules/cindy-bots-runtime.md` | V2 决策、为什么删除 V1 delegation、默认回报 |
| 渠道 | `apps/desktop/src/main/im/feishu/`、`telegram/`、`shared/orchestrator.ts` | 入站、出站、群/话题专线；Stage 5 再读 |
