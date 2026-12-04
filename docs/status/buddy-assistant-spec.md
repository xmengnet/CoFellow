# Buddy 助手规范（V2 对齐版）：伙伴 = 普通项目 + 主会话 + 受控跨会话工具

> 日期：2026-11-30 ｜ 范围：`internal/buddy`、`internal/agent`、`internal/webapi`、`cmd/*`
> 状态：**Phase 1–2 已落地；Phase 3 的持久幂等表已落地（2026-11-30）**；
> IM adapter 已拍板暂缓（单用户场景由三端 + 通知覆盖），仅项目模板升级按需推进。
>
> 参考实现：Cindy 上游 `59acc54c`（`~/VSCode/cindy`，完整检出）。
> 关联：[kernel-ui-decoupling-spec.md](../kernel/kernel-ui-decoupling-spec.md)、
> [gateway-multi-device-spec.md](../kernel/gateway-multi-device-spec.md)、
> [subagent-management-spec.md](../kernel/subagent-management-spec.md)。
>
> 本文取代 2026-11-25 的初版设计。初版基于 Cindy `29c07be3` 的只读快照，
> 当时缺 `packages/` 与 `apps/desktop/src/`；本次对照的是完整仓库，
> Cindy 的伙伴运行时已演进到 V2（甚至更远），初版中三处判断因此需要修正，见 §2.5。

---

## 0. 结论

**伙伴不是一个新功能模块，而是「一个普通项目 + 一条普通会话 + 一份身份文件」，
外加一层受控的跨会话工具。** 这是 Cindy V2 最重要的设计结论，也是本规范的立足点。

Cindy 在 2026-11-08 把伙伴升级为 V2，明确删除了 V1 的专用后台任务引擎、
伙伴待办、自动跟进、例行任务引擎与委派执行器。升级后：

- 每个伙伴从创建起就有一个自己的**普通 Cindy 项目**（`<ownerRoot>/bots/<botId>/workspace`，
  一个 Git 仓库，侧栏显示为 `Teammate <名字>`）；
- 伙伴和用户聊天的那条对话，是**普通 session**，只是被 `bot_session_links`
  标成该伙伴的 `canonical`；
- 伙伴给"项目"发任务，靠的是普通会话工具 `send_to_session`：不带
  `target_session_id` 就新建一个**普通任务**，带 `project_path` / `working_dir` /
  `use_worktree` 决定它落在哪个项目、哪个目录；
- 任务做完把结果发回来，也是任务自己调用 `send_to_session`，**宿主不做自动回传编排**。

CoFellow 的 `AgentService`（`internal/agent/service`）已经是"普通会话 + 受控提交"
的统一入口，所以这套形态可以**几乎一对一地搬**：伙伴 = 一个会话覆盖层（overlay）
+ 一个工具集合 + 一套 Home 文件，不新增第二套轮次编排。

```text
                 ┌──────────────────────────────────────┐
 桌面 / Web / IM →│ BuddyService（领域层，internal/buddy） │
                 │  · Profile / canonical 绑定 / 生命周期  │
                 │  · Home 文件（SOUL / USER / overlay）  │
                 │  · RunnerOverlay（prompt / skills / 工具）│
                 └───────────────┬──────────────────────┘
                                 │ 只调用现成入口
                 ┌───────────────▼──────────────────────┐
                 │ AgentService（现有内核，不新增编排）     │
                 │ Submit / Interrupt / Steer / Snapshot │
                 └───────────────┬──────────────────────┘
                                 │
                     ┌───────────▼───────────┐
                     │ SessionSeat / TurnLoop │
                     └───────────────────────┘
```

---

## 1. 目标与非目标

### 1.1 目标

| 能力 | 验收标准 |
| --- | --- |
| 长期主助手 | 一个伙伴只有一个 `canonical` Session，重启后仍指向它 |
| 独立身份 | 名字、头像、简介、人格（SOUL）、用户画像（USER）、prompt overlay 落盘可编辑 |
| 独立项目 | 伙伴自带一个 workspace 目录，注册为普通项目；规则/技能/记忆都在它里面 |
| 独立记忆 | 伙伴的记忆与普通项目记忆分开，按 workspace 隔离，互不串味 |
| 独立技能 | 伙伴 Home 下的 `skills/` 只挂给它自己；改动下一轮生效 |
| 开普通任务 | 伙伴能新建 Session（指定项目/目录/标题），任务出现在任务列表 |
| 发消息/追问 | 能给已有 Session 发消息；目标忙时排队 |
| 查看进度 | 有界摘要，不阻塞、不轮询 |
| 结果回报 | 任务完成后把结果回投给伙伴；重复回报不产生两条消息 |
| 权限 | 伙伴不绕过权限档位；跨会话写操作和普通操作一样受审 |
| 管理接口 | Web API 可创建/查询/发消息/改身份/删除，便于桌面与手机共用 |

### 1.2 非目标（第一版明确不做）

- **不做伙伴专用后台任务引擎**：长任务就是普通 Session。
- **不做宿主自动回传**：回报由任务侧的受控工具发出，宿主只记录归属。
- **不做 IM 渠道**（飞书 / Telegram / 微信）：留接口，不接 provider。
- **不做群聊 / 话题专线 / 云端伙伴 / 语音模式**：这些依赖 Cindy 的账号与多设备底座。
- **不做多引擎（claude-code / codex / pi）**：CoFellow 只有自己的 TurnLoop。
- **不做跨电脑任务**：`deviceId::sessionId`、远程 worktree 都不做。
- **不做模型候选链 fallback**：沿用 CoFellow 现有模型选择与会话级模型。
- **不做伙伴创建伙伴**：避免递归（Cindy 有此能力，但依赖其授权体系）。
- **不做 profile 版本表与运行时快照表**：用 runner revision 重建替代（见 §4.6）。
- **不做伙伴市场 / 导入导出 / 学习复盘**。

---

## 2. Cindy V2 事实（源码级）

以下结论来自 `~/VSCode/cindy`（`59acc54c`），不是仅凭帮助文档。

### 2.1 数据模型

`apps/desktop/src/main/localDb/schema.ts:405-483`：

- `bot_profiles`：`displayName`、`description`、`avatar`、`avatarColor`、`status`
  （`active|paused|error|archived|deleting`）、`hiddenAt`（只影响显示，隐藏仍在跑）、
  `pinnedAt`（只影响排序）、`attentionReason/AttentionAt`、`currentVersion`、
  `canonicalSessionId`（`ON DELETE SET NULL`，仅是兼容镜像）。
- `bot_profile_versions`：能力/身份变更的不可变快照，只存 `identitySource` 与
  `capabilitiesJson`，不复制凭证。
- `bot_session_links`：**权威关系表**。`role ∈ canonical|history|delegation|group|channel|thread|routine`；
  `uniq_bot_session_links_session`（一个 Session 全局只属于一个伙伴）、
  `uniq_bot_session_links_canonical_per_bot`（每伙伴只有一条 canonical，partial unique index）。
  `routeKey` 记渠道专线；`archivedAt` 表示链接结束。
- `bot_runtime_snapshots`：每次会话启动前的能力解析快照（`prepared|applied|degraded|failed`），
  只存脱敏的 stage/error，不存 prompt 与用户内容。
- `bot_lifecycle_events`：生命周期审计。

### 2.2 伙伴 Home 与项目

`apps/desktop/src/main/maker-ipc/botProfileFolder.ts:1-70`：

```text
<ownerRoot>/bots/<botId>/
  SOUL.md                     # 身份正本（人格、角色、关系）
  memories/USER.md            # 用户画像
  system_prompt.md            # 用户维护的 overlay，不取代核心协议
  skills/<slug>/SKILL.md      # 伙伴自有技能
  workspace/                  # V2 的伙伴项目（Git 仓库）
  .cindy/settings/            # 宿主维护的配置（不进入可写目录）
```

文件是**当前值**，`bot_profile_versions` 行是**冻结快照**：正在跑的一轮用旧版本，
下一轮才换新身份。这是有意的语义，不是缺陷。

关键边界：`memories/`、`skills/` 只通过类型化宿主工具维护；普通文件工具只写
`workspace/`；Home 根部不进 `writableDirs`；所有写入先写临时文件再 rename。

### 2.3 伙伴项目模板

`botProjectTemplate.ts:199`（`teammateTemplateFiles`，模板版本 11）会写：
`CLAUDE.md` → `@AGENTS.md`、`AGENTS.md`、`.cindy/settings/README.md`、
`.cindy/memory/README.md`、`.agents/skills/hand-off/SKILL.md`。

`AGENTS.md` 的第一条规则就是**"在这里聊天，活儿去任务里干"**：

- 快事留在对话里（回答、查资料、读几个文件、改本项目的规则与技能）；
- 长活儿开任务（改仓库、构建测试、跨多个来源的调研、超过几分钟的事）；
- **任务要开在活儿所属的项目里，不要开在伙伴自己的项目里**，这样任务才能带上
  那个项目的构建/测试/PR 规矩；
- 为一个活儿开出的任务自己做完，不再转手。

`hand-off` 技能（`:230` 起）是模型看到的操作手册，标准文本分四段：
`Start a task` / `Report back` / `Scheduled work` / `While it runs`，并留
`## Your own rules` 段给用户与伙伴自己追加，模板升级时只替换标准段、保留自有段。

### 2.4 跨会话工具面：`send_to_session`

`packages/lizi-mcps/src/xdt-helper/send_to_session.ts:237` 起，注册在 `cindy_helper`
MCP 的 `handoff` 类目，经 `call_tool` 调用。核心语义只有两条：

- **带 `target_session_id`**：投给已有任务（jump），目标忙时进入输入队列；
- **不带 `target_session_id`**：新建一个**用户侧栏可见的普通任务**（create），
  立刻跑一轮。

create 分支的完整参数（这是"给项目发任务"的全部表达力）：

| 参数 | 语义 |
| --- | --- |
| `project_path` | 从 `list_projects` 选一个已有项目；`null` 明确不绑项目；省略继承来源 |
| `working_dir` | 执行目录（绝对路径，可为子目录或已有 worktree） |
| `use_worktree` | 预建独立 git worktree 并作为工作目录；失败报 `WORKTREE_UNAVAILABLE`，不静默降级 |
| `title` | 任务标题，缺省用消息首行 |
| `message` | 任务收到的原文；本机/同账号任务会附来源 session_id 供 `get_chat_history` 读背景 |
| `agent_kind` / `model` / `effort` / `fast` | 目标引擎、模型、思考档位；缺省继承发起者 |
| `device` / `provider_device_id` | 任务落在哪台电脑、模型走哪台供应商 |

工具 description 里明确禁止的用法：**不要拿它承接只服务当前对话的临时检查、
复核或子步骤**，那类内部步骤优先用当前引擎的原生 subagent。

配套工具（同一 `cindy_helper`，约 100 个，分 `control`/`history`/`bots`/`settings`/
`skills` 等类目）：`list_sessions`、`get_chat_history`、`search_chat_history`、
`get_task_digest`、`steer_session`、`interrupt_worker`、`archive_sessions`、
`rename_sessions`、`get_current_session_id`、`list_agents`、`create_teammate`、
`list_projects`、`schedule_create` 等。

### 2.5 回报、归属与生命周期

- **回报不是宿主编排**：`cindy-bots-runtime.md` §7 红线原文——"宿主不替任务回传结果，
  也不设轮询或互相唤醒循环；回传是对方任务自己发出的一条普通消息（2026-11-09）"。
  brief 里要求任务做完用 `send_to_session` 发回来源会话。
- **归属记账**：`botTaskResponsibility.ts` 在伙伴目录下维护
  `task-responsibility.v1.json`，记录 `{responsible, created, updatedAt}`，
  只记"谁开的"，不从对话文本推断；跨进程加锁、原子写、有容量上限。
- **生命周期**：`botLifecycleService.ts`——`pause` 关闭该伙伴所有 linked session；
  `resume` 不重建历史；`restart` 只重建 canonical 运行时；`delete` 先 pause、
  再停运行、再删 profile（项目是否一起删由用户选择）；所有操作按 `botId` 加锁。

### 2.6 Prompt 三层

`botSystemPrompt.ts:1-30`：

1. **stable**：身份（SOUL）+ 交付纪律 + **按实际挂载的 toolset 逐块注入**的能力说明；
2. **context**：会话上下文、用户画像、项目上下文；
3. **volatile**：技能索引、记忆快照（放最后，保护前缀缓存）。

V2 的关键分支在 `:247`：`projectMode` 时 stable 层**只留身份 + 项目位置就提前返回**，
不再讲能力——因为伙伴此时就是一个普通项目任务，怎么干活由项目 `AGENTS.md`
和技能决定。这一点直接解释了为什么 hand-off 规则写在项目模板里而不是提示词里。

### 2.7 对初版 spec 的三处修正

| 初版判断（2026-11-25） | 实际情况（2026-11-30） |
| --- | --- |
| 记忆/技能全局切换是必须先修的底层缺口 | 记忆已按 `projectRoot` 分桶（`Runtime.memoryClientsFor`）；只要把伙伴 workspace 设为会话的 `ProjectRoot`，隔离自动成立 |
| 自动化缺"回报到会话"，要新增 `ReportToBuddy` 字段 | 已有 `sessionForAutomation`：按"执行会话 → `OriginSessionID`（校验未归档+工作区一致）→ 新建"回投；`CronCreate` 的 `OriginSessionID` 从 ctx 取，模型伪造不了 |
| 伙伴应该有专用会话工具面与专用任务 | V2 已删除专用任务引擎；伙伴开的就是普通任务，只是记"由谁开的" |

仍然成立、必须在 CoFellow 补的：TurnID 不同源、幂等只在内存、技能提示词全局单份、
每会话工具面没有注入口子、压缩后 system 提示词被冻进投影导致身份热更只能重建 runner。

---

## 3. CoFellow 现状与差距

### 3.1 可直接复用

| Go 现有 | 位置 | 对伙伴的用途 |
| --- | --- | --- |
| `Service.Submit` / `Interrupt` / `Steer` | `internal/agent/service/submit.go:73`、`:386`、`:399` | 发消息、停止、插话 |
| `Service.CreateSession` | `internal/agent/service/session_ops.go:31` | 新建普通任务 |
| `Service.Snapshot` | `internal/agent/service/service.go:165` | 会话快照 + 待处理交互（摘要来源） |
| `Service.Retry` / `TruncateAt` | `submit.go:461`、`session_ops.go:90` | 重试 / 编辑回退 |
| `RespondPermission` / `RespondQuestions` / `RespondPlanApproval` | `service.go:246` 起 | 交互路由 |
| `SessionSeat` 队列 / 取消 | `internal/agent/session/seat.go` | 同一会话串行、busy 排队 |
| 每会话 runner + 按项目根绑记忆 | `internal/agent/runtime.go:1968` | 伙伴 runner 的落点 |
| `Registry.For(workspace)` | `internal/tools/tool.go:153` | 每轮工具根隔离 |
| `skills.Registry.ScanDirectory` | `internal/skills/registry.go:211` | 伙伴自有技能扫描 |
| 自动化 `OriginSessionID` 回投 | `internal/agent/automation_runner.go:148` | 定时任务回伙伴会话 |
| SQLite 同库迁移范式 | `internal/automation/store.go:28` | 伙伴表 |
| `project.Store` | `internal/project/project.go` | 把伙伴 workspace 注册成普通项目 |

### 3.2 仍缺的底层口子（本规范负责补）

1. **TurnID 不同源**：`Seat` 生成 `sess:turn_<ns>`（`seat.go:349`），
   `TurnLoop.resetUsage` 另生成 `turn_<ns>`（`loop.go:501`），事件用后者。
   目前全仓库无人消费 `SubmitResult.TurnID`，但回报/回执关联需要它。
   **修法**：`Seat.ExecuteTurn` 把 turnID 注入 ctx，`TurnLoop` 优先采用。
2. **每会话工具面没有注入口子**：`TurnLoop` 只有一个 `registry` 字段，
   每轮只做 `Registry.For(workspacePath)`。**修法**：`Registry.With(tools...)` +
   `Runtime` 上的 `SessionOverlay` 提供者。
3. **按会话技能没有口子**：`NewSessionRunner` 的 `SkillsPrompt` 取全局
   `SkillReg`。**修法**：overlay 带 `SkillsPromptOverride` 与替换 `Skill` 工具。
4. **身份热更**：压缩后 `ActiveContext[0]` 是 RoleSystem 摘要，原 system 提示词被
   `CompactWithSummary` 的 prefix 冻进投影（`core/context/compact.go:315`）。
   **修法**：overlay 带 `Revision`，变了就重建 runner（下一轮边界生效），不替换 history。
5. **幂等只在内存**（`submit.go:161`、`:518`）：第一版不接 IM，可以先不补；
   接渠道前必须补持久表。

### 3.3 能力对照

| Cindy | CoFellow 现状 | 本规范 |
| --- | --- | --- |
| `bot_profiles` | 无 | 新增 `buddy_profiles` |
| `bot_session_links` | Session 只有 ProjectID/GroupID | 新增 `buddy_session_links`（权威关系） |
| canonical Session | 无 | 新增，`role='canonical'` |
| 伙伴项目 | 无 | `<AppHome>/buddies/<id>/workspace` + 注册为普通项目 |
| `SOUL.md` / `USER.md` | 无 | 新增并按 stable/context 注入 |
| system_prompt overlay | 只有全局 `~/.cofellow/AGENTS.md` | 新增伙伴级 overlay，叠加在全局之后 |
| 三层 prompt | `composeSystemPrompt` 简单拼接 | 新增 `internal/buddy/prompt` |
| `send_to_session` | 无 | `SendToSession` 工具 |
| `list_sessions` / `get_chat_history` | 有 Store，无工具 | `ListSessions` / `GetChatHistory` |
| `get_task_digest` | 有 Snapshot，无摘要 | `GetTaskDigest`（≤2KB） |
| `steer_session` / `stop_session_turn` | 有 `Steer` / `Interrupt` | 直接包成工具 |
| `report back` | 无 | `ReportToBuddy` 工具（只挂 delegation 会话） |
| `create_teammate` | 无 | **不做**（避免递归；用管理接口创建） |
| 群聊 / IM / 云端 / 多引擎 | 无 | 不做 |

---

## 4. 目标设计

### 4.1 分层与依赖方向

| 层 | 所有者 | 职责 |
| --- | --- | --- |
| 伙伴领域 | `internal/buddy` | Profile、Home 文件、canonical 绑定、生命周期 |
| 伙伴装配 | `internal/buddy`（prompt/tools 同包） | 三层 prompt、工具面、runner overlay |
| 宿主接线 | `cmd/app`、`cmd/web`、`internal/webapi` | 创建服务、注册 overlay 提供者、HTTP |
| 执行内核 | `internal/agent/service` | 轮次编排、队列、取消、落盘、事件 |
| 会话存储 | `internal/session` | 会话与消息持久化 |

依赖方向（硬约束）：

```text
cmd/* / internal/webapi        internal/buddy
        │                          │
        ▼                          ▼
   internal/agent ──────────► internal/agent/service
        │                          │
        └──────► internal/session ◄┘
```

- `internal/buddy` 可以导入 `agent/service`、`session`、`tools`、`skills`、`config`；
- **`internal/agent` 不得导入 `internal/buddy`**：内核只认一个
  `SessionOverlay` 结构（定义在 `internal/agent/overlay.go`），由宿主注入。
- `internal/buddy` 不得导入 `internal/ui`。

### 4.2 数据模型

与现有 `db.sqlite` 同库，迁移只加不删（`internal/buddy/store.go`）：

```sql
CREATE TABLE IF NOT EXISTS buddy_profiles (
  id                   TEXT PRIMARY KEY,
  display_name         TEXT NOT NULL,
  description          TEXT NOT NULL DEFAULT '',
  avatar               TEXT NOT NULL DEFAULT '🤖',
  status               TEXT NOT NULL DEFAULT 'active',   -- active|paused|archived
  hidden_at            INTEGER,
  pinned_at            INTEGER,
  current_version      INTEGER NOT NULL DEFAULT 1,
  canonical_session_id TEXT,                              -- 兼容镜像，权威在 links
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS buddy_session_links (
  id              TEXT PRIMARY KEY,
  buddy_id        TEXT NOT NULL REFERENCES buddy_profiles(id) ON DELETE CASCADE,
  session_id      TEXT NOT NULL,
  role            TEXT NOT NULL,                          -- canonical|delegation
  profile_version INTEGER NOT NULL DEFAULT 1,
  created_at      INTEGER NOT NULL,
  archived_at     INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_buddy_session_links_session
  ON buddy_session_links(session_id);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_buddy_session_links_canonical
  ON buddy_session_links(buddy_id) WHERE role = 'canonical';
```

与 Cindy 的差异：

- 不建 `bot_profile_versions` 与 `bot_runtime_snapshots`：第一版用 runner
  `Revision`（SOUL/USER/overlay/技能索引的哈希）代替版本快照，变了重建 runner；
  审计需求出现时再加表。
- 不建 `bot_lifecycle_events`：删除/暂停的审计先进普通日志。
- 不把伙伴字段塞进 `Session`；`Session.TaskType` 只加一个值
  `buddy_task`（delegation 任务），canonical 会话保持普通任务，避免改通用实体语义。

### 4.3 伙伴 Home

```text
<AppHome>/buddies/<buddyId>/
  SOUL.md                    # 身份正本；用户可编辑，Agent 不得自行改写
  memories/USER.md           # 用户画像
  system_prompt.md           # 用户 overlay
  skills/<slug>/SKILL.md     # 伙伴自有技能（只挂给它自己）
  workspace/                 # 伙伴项目（普通目录；可注册为普通项目）
  meta.json                  # 创建时间、模板版本等宿主元数据（可选）
```

规则：

- 所有路径经 `filepath.Clean` + 前缀校验，拒绝 `..` 与符号链接逃逸；
- 写入一律"临时文件 + rename"；
- 每个文本槽有大小上限（SOUL 256KB、USER 64KB、overlay 64KB、单个 SKILL 1MB）；
- 文件缺失/损坏一律回落到空值，不阻塞伙伴启动；
- 普通文件工具的工作区是 `workspace/`，**碰不到** Home 根部。

### 4.4 伙伴项目与 canonical 会话

创建伙伴时（`BuddyService.Create`）：

1. 生成 `buddy_<nanotime>` 形式的 id（`..`/分隔符净化后进路径）；
2. 初始化 Home（SOUL 默认文本、USER 空、overlay 空、`skills/`、`workspace/`）；
3. 写 `workspace/AGENTS.md`（**"在这里聊天，活儿去任务里干"** 的最小版）与
   `.agents/skills/hand-off/SKILL.md`（开任务/回报/查进度/定时四段）；
4. 把 `workspace/` 注册为普通项目（`project.Store.CreateProject`，名称 = 伙伴名；
   已存在同路径项目则复用其 ID）；
5. 创建 canonical Session：`WorkspacePath = <home>/workspace`、
   `ProjectRoot = <home>/workspace`、`Title = 伙伴名`、
   `ProjectID = <projectID>`，然后 `SaveSession` 落盘；
6. 写 `buddy_session_links(role='canonical')` + `buddy_profiles.canonical_session_id`。

为什么 `ProjectRoot = workspace` 就够了：`NewSessionRunner` 用
`projectRootForSession` 取记忆库键（`runtime.go:2069`），记忆按
`config.ProjectMemoryDir(hash)` 分桶；技能扫描也按 `ProjectRoot`/工作区。
伙伴记忆与普通项目记忆天然隔离，不需要另造存储。

**canonical 唯一性不变量**：

- 权威是 `buddy_session_links` 的 partial unique index；
- `buddy_profiles.canonical_session_id` 只是镜像/快速读，任何写入先改 link 再同步镜像；
- `EnsureCanonical` 在一个 `buddyID` 锁内完成"查 link → 缺就建"；
- Session 被删除时，link 由 `ReconcileMissingSessions` 清理（启动时与读取时兜底）。

### 4.5 Prompt 三层

`internal/buddy/prompt.go`：

```go
type Input struct {
    DisplayName string
    Soul        string          // SOUL.md
    UserProfile string          // memories/USER.md
    Overlay     string          // system_prompt.md
    HomeDir     string
    Workspace   string
    SkillIndex  []SkillEntry    // 技能索引（volatile）
    CanCreate   bool            // 第一版恒 false
}

func Build(in Input) (stable, context, volatile string)
```

顺序与内容：

1. **stable**：SOUL（身份正本）→ 交付纪律 → `Home` 说明（workspace 可写、
   `memories/`/`skills/` 走受控入口）→ **跨任务交接规则**（V2 版）：
   - 能在当前对话收口的事不要开任务；
   - 超过几分钟、要改仓库/构建测试/跨来源调研，开任务；
   - 开任务前先 `ListSessions` 查是否已有同一件事的任务；
   - 任务要开在活儿所属的项目里（`ProjectPath`），不要默认开在伙伴项目；
   - 说清楚验收标准，并要求任务做完用 `ReportToBuddy` 发回；
   - 开完任务用一两句话告诉用户开了什么、在哪个项目，然后停手。
2. **context**：项目上下文（全局 `~/.cofellow/AGENTS.md` 由宿主照常追加）
   → 用户画像 → 伙伴级 overlay。
3. **volatile**：技能索引（由 `SkillsPrompt` 单独注入，放提示词末尾）。

`projectMode` 的取舍：Cindy V2 在伙伴自己的项目里只用身份 + 项目位置。
CoFellow 第一版不区分 projectMode，稳定层始终带交接规则——因为伙伴的
canonical 会话也是"在伙伴项目里"，但用户的心智仍是"这是伙伴，不是普通任务"。
等伙伴项目里的 AGENTS.md 足够承载规则后，再考虑按 Cindy 的方式裁剪。

### 4.6 Runner 装配（overlay）

`internal/agent/overlay.go`：

```go
// SessionOverlay 是宿主给某个会话附加的运行时覆盖层（伙伴 / 委派任务 / 未来角色）。
type SessionOverlay struct {
    // Revision 变化表示身份/技能/提示词变了：下一轮重建 runner。
    Revision string
    // SystemPromptOverride 非空时整体替换基础系统提示词（伙伴 canonical）。
    SystemPromptOverride string
    // SystemPromptExtra 非空时追加到基础提示词之后（委派任务）。
    SystemPromptExtra string
    // SkillsPromptOverride 非空时替换技能索引。
    SkillsPromptOverride string
    // Tools 追加/覆盖到该会话工具面（同名覆盖）。
    Tools []tools.Tool
}

type SessionOverlayProvider func(sessionID string) (SessionOverlay, bool)
```

`Runtime.SetSessionOverlayProvider(fn)` 注入；
`NewSessionRunner` 在构造 opts 前调用它：

- `Tools` 非空 → `r.Registry.With(overlay.Tools...)`，作为该 runner 的 registry；
- `SystemPromptOverride` 非空 → `opts.SystemPrompt = ...`；否则 `SystemPromptExtra` 追加；
- `SkillsPromptOverride` 非空 → `opts.SkillsPrompt = ...`；
- 缓存键仍是 `sessionID + toolRoot`，另存 `runnerOverlayRev[key]`；
  revision 变了就**新建并替换**（旧 runner 由 GC 回收）。
  替换发生在 `runTurnOnce` 取 runner 的时刻，seat 已保证同一会话串行，
  因此不会打断正在跑的一轮——这正是"下一轮生效"。

伙伴 resolver 由 `BuddyService` 提供：

- canonical 会话 → 完整 overlay（prompt / skills / buddy 工具 / 自带 SkillTool）；
- delegation 会话 → 轻量 overlay（追加"完成后 ReportToBuddy"的说明 +
  只挂 `ReportToBuddy`）；
- 其他会话 → 不返回。

### 4.7 工具面

`internal/buddy/tools.go`，只挂在伙伴 canonical runner（delegation 只挂
`ReportToBuddy`）。所有写工具 `ReadOnly=false`，走正常权限档位。

| 工具 | 入参 | 作用 | 只读 |
| --- | --- | --- | --- |
| `SendToSession` | `TargetSessionID`、`Message`、`Title`、`ProjectPath`、`WorkingDir` | 发消息或新建普通任务 | 否 |
| `ListSessions` | `Archived`、`ProjectPath`、`Limit`、`Query` | 列任务（有界） | 是 |
| `GetChatHistory` | `SessionID`、`Limit`、`Roles` | 读历史（截断） | 是 |
| `GetTaskDigest` | `SessionID` | 状态/最近往来/待处理交互/用量（≤2KB） | 是 |
| `GetCurrentSession` | — | 当前 sessionID / buddyID / workspace | 是 |
| `ListBuddies` | — | 伙伴列表 + canonicalSessionID | 是 |
| `SteerSession` | `TargetSessionID`、`Message` | 运行中插话 | 否 |
| `StopSessionTurn` | `TargetSessionID` | 停止当前轮 | 否 |
| `ReportToBuddy` | `Summary`、`Artifacts` | 回报（目标由宿主注入，模型不可伪造） | 否 |

`SendToSession` 的 Go 语义（对齐 Cindy）：

```go
type sendToSessionInput struct {
    TargetSessionID string `json:"target_session_id,omitempty"`
    Message         string `json:"message"`
    Title           string `json:"title,omitempty"`
    ProjectPath     string `json:"project_path,omitempty"`
    WorkingDir      string `json:"working_dir,omitempty"`
}
```

- **jump**：校验目标存在且未归档 → `Service.Submit(Delivery=Queue)`；
  目标忙时排队；返回 `TurnID` / `Queued`。
- **create**：
  1. 解析 workspace：`WorkingDir` > `ProjectPath` > 伙伴 Home 的 `workspace`；
     必须是已存在的绝对目录（不存在就报错，不静默创建，避免"发到错地方"）；
  2. 解析 projectID：按路径在 `project.Store` 里找已注册项目；找不到则不绑项目
     （与 Cindy "隐藏、未登记或归属不明确时拒绝"相反：CoFellow 第一版允许
     不绑项目的普通任务，但会在回执里注明）；
  3. `Service.CreateSession`（标题缺省用消息首行派生）；
  4. 把新会话标记为 `TaskType = buddy_task`、`ProjectRoot = workspace`；
  5. 写 `buddy_session_links(role='delegation')`；
  6. `Service.Submit` 首条消息；
  7. 回执：`targetSessionId`、`title`、`wakeKind`（created/queued）、`projectNote`。
- **Brief 注入**：create 时在消息末尾附加一段**提示词提示**（不是安全边界）：
  `完成后用 ReportToBuddy 把结果发回本对话（buddy 会话 <id>）`。
- **禁止模型指定**：`IdempotencyKey`、来源、buddyID 都不在入参里；由工具实例/ctx 提供。

`ReportToBuddy`：

```go
type reportToBuddyInput struct {
    Summary   string   `json:"summary"`
    Artifacts []string `json:"artifacts,omitempty"`
}
```

- 工具实例里持有 `buddyID` 与 `canonicalSessionID`（来自 delegation link），
  模型只能提供正文；
- 等价于 `Service.Submit` 到伙伴 canonical 会话，`Origin="buddy-report"`，
  `Delivery=Queue`，`IdempotencyKey="report:<taskSessionID>:<hash(summary)>"`；
- 回报正文包一层来源标记（`[来自任务 <id>]`），便于伙伴识别与 UI 渲染。

`GetTaskDigest` 的输出必须有界（建议 ≤2KB）：

```json
{
  "sessionId": "sess_x",
  "title": "修复登录",
  "taskType": "buddy_task",
  "archived": false,
  "updatedAt": "...",
  "lastUser": "…",
  "lastAssistant": "…",
  "pendingInteractions": [{"kind": "permission", "requestId": "req_1"}],
  "usage": {"totalTokens": 1234}
}
```

不返回完整工具输出、不返回 base64、不返回用户绝对路径（workspace 可返回）。

### 4.8 回报流程（端到端）

1. 用户对伙伴说"帮我把 X 项目的登录问题修了"；
2. 伙伴调 `SendToSession`（不带 target，`ProjectPath=X`），工具新建普通任务并提交；
3. 伙伴回复"已开任务 <标题>，在 X 项目"；
4. 任务里模型看到 brief 末尾的回报要求，完成后调 `ReportToBuddy`；
5. 伙伴 canonical 会话收到一条带来源标记的消息；伙伴核对验收标准，
   必要时让该任务补做，最后向用户交付；
6. 同一次回报在进程内重试（同一 summary）不会产生两条消息（幂等键）；
7. 伙伴不轮询；用户问进度时用 `GetTaskDigest`。

### 4.9 生命周期

| 操作 | 语义 |
| --- | --- |
| `Create` | Home + 项目 + canonical 会话 + link，全部在 `buddyID` 锁内 |
| `Pause` | 状态置 `paused`；对 canonical 与全部 delegation 会话 `Interrupt`（正在跑的先停），不删历史 |
| `Resume` | 状态置 `active`；不重建会话 |
| `Delete` | 先 `Pause`，再删 links 与 profile；**保留 Home、workspace 与项目条目**（用户数据不静默删除），返回保留路径；canonical 会话归档而非删除 |
| `EnsureCanonical` | 读 link；缺失时在锁内新建并写镜像；会话已删则重建 |

所有生命周期操作按 `buddyID` 加锁（`sync.Map` of mutex），删除中拒绝新消息。

### 4.10 权限与安全

- 伙伴会话使用同一套 `permission.Service`，不新增旁路；`SendToSession` /
  `ReportToBuddy` / `SteerSession` / `StopSessionTurn` 都是写操作，走当前档位。
- 新建任务**不继承**伙伴的权限档位：用项目默认或全局基线（`CreateSession`
  本身不写权限字段，落盘为空即继承）。这一点与 Cindy 一致。
- `ReportToBuddy` 的目标会话由工具实例注入，模型无法指定别的伙伴。
- `SendToSession` 的目标 session 必须存在且未归档；delegation 任务不允许再开任务
  （工具面里没有 `SendToSession`）。
- 伙伴 Home 根部不进入可写目录；文件工具只能写 workspace。
- 日志不写 prompt 正文与附件内容；摘要只写长度与错误码。

### 4.11 Web API

最小面（`internal/webapi/handlers_buddies.go`）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/buddies` | 列表（含 canonicalSessionID、状态、最近活跃） |
| GET | `/api/buddies/avatar-presets` | 创建页预设头像清单 `{presets:[{token,shape,color}], default, count}`；真源是 `internal/buddy/avatar.go` 的 `AvatarPresets()`，手机端只搬数据不复制数组 |
| POST | `/api/buddies` | 创建 `{name, description, avatar, avatarImagePath?, avatarCrop?, providerId?, modelId?, reasoningLevel?}`；自定义头像由桌面按 `avatarCrop` 裁成 PNG data URL；模型为空跟随全局 |
| GET | `/api/buddies/{id}` | 详情（含 Home 路径与文件内容摘要） |
| PATCH | `/api/buddies/{id}` | 改名/简介/头像/状态 |
| DELETE | `/api/buddies/{id}` | 删除（保留 Home，返回路径） |
| POST | `/api/buddies/{id}/messages` | `{text}` 发给 canonical 会话 |
| POST | `/api/buddies/{id}/interrupt` | 停止当前轮 |
| GET | `/api/buddies/{id}/files` | 读 SOUL / USER / overlay |
| PUT | `/api/buddies/{id}/files` | 写 SOUL / USER / overlay（带 revision 冲突检查） |

鉴权沿用现有形态：默认只监听回环；对外走 gateway 的 capability + 设备批准
（`internal/gateway`、`internal/remote`），不在这里重复实现。

---

## 5. 分阶段实施

### Phase 1（已实现，2026-11-30）

> 落地位置：`internal/buddy/{store,home,prompt,template,service,ops,tools}.go`、
> `internal/agent/overlay.go`、`internal/agent/runtime.go`（NewSessionRunner 覆盖层）、
> `internal/agent/session/executor.go` + `internal/core/loop/loop.go`（TurnID 同源）、
> `internal/skills/registry.go`（CloneFiltered）、`internal/session/buddy_task.go`、
> `internal/webapi/{handlers_buddies.go,server.go,routes.go}`、`cmd/app/main.go`。
> 测试：`internal/buddy/service_test.go`、`internal/agent/service/service_test.go`
> （`TestSubmitResultTurnIDMatchesEvent`）。

1. `internal/tools`：`Registry.With(tools ...Tool) *Registry`。
2. `internal/agent`：
   - `overlay.go`：`SessionOverlay` + `SetSessionOverlayProvider`；
   - `NewSessionRunner` 应用 overlay、按 revision 重建；
   - TurnID 同源：`Seat.ExecuteTurn` 注入 ctx，`TurnLoop.resetUsage` 优先采用。
3. `internal/buddy`：
   - `store.go`：两张表 + CRUD + 唯一约束；
   - `home.go`：Home 初始化、SOUL/USER/overlay 读写、路径边界、原子写；
   - `prompt.go`：三层装配；
   - `service.go`：Create / EnsureCanonical / Send / Interrupt / Pause / Resume /
     Delete / RunnerOverlay；
   - `tools.go`：上述九个工具；
   - `template.go`：workspace 的 AGENTS.md + hand-off 技能。
4. `internal/webapi`：`/api/buddies` 端点；`Mounted` 增加 Buddies。
5. `cmd/app`、`cmd/web`：装配 BuddyService、注册 overlay provider。
6. 测试：
   - `TestCreateBuddyProvisionsHomeAndCanonical`
   - `TestCanonicalUniquenessAndRestart`
   - `TestSendToSessionCreatesOrdinaryTask`
   - `TestSendToSessionQueuesWhenBusy`
   - `TestReportToBuddyIsIdempotent`
   - `TestBuddyDeleteKeepsHome`
   - `TestBuddyPromptLayers`
   - `TestOverlayRebuildsOnRevisionChange`
   - `TestSubmitResultTurnIDMatchesEvent`
   - `TestBuddyMemoryIsolatedFromOtherProject`

### Phase 2（桌面入口已实现，2026-11-30）

- **已完成**：侧栏「伙伴」区（头像/名字/暂停态/最近活跃，点击打开主会话）；
  **2026-12-01 视觉升级**：桌面改为 60px 两行卡（40px 动态 `display.AgentAvatar`
  + 名称/描述/运行中/未读/暂停状态 + 选中竖条），手机端用 `react-native-svg`
  在 `mobile/src/chat/agent-avatar.tsx` 复刻同一套 12 造型/7 色与呼吸、眨眼、
  思考气泡动画；两端的头像 token 与几何同源；
  「+」创建伙伴（名字 + 简介）；伙伴身份编辑（SOUL / 用户画像 / overlay，
  下一轮生效）；暂停/恢复/删除（删除二次确认，保留 Home 与工作区）；
  任务行「由伙伴 X 开启」来源标记；伙伴主会话从普通任务列表剔除（不重复出现）；
  `SaveBuddySkill` / `DeleteBuddySkill` 工具（slug 收敛、正文上限、下一轮生效）；
  伙伴设置里的技能列表（启停 + 删除，状态落在 `skills.state.json`，下一轮生效）；
  Web 侧栏「伙伴」区与创建入口（主会话同样从 Web 任务列表剔除）；
  手机 RN 列表「伙伴」横条（点击进主会话、`+` 创建，主会话从任务列表剔除）；
  **手机端伙伴管理（2026-11-30 补齐）**：长按伙伴卡片弹出菜单——暂停/恢复、
  编辑身份、删除（二次确认，说明主会话归档、Home 与工作区保留）；
  身份编辑弹层按「身份 / 用户画像 / 补充说明」三槽切换，只提交改动过的字段。
  **默认伙伴与创建页（2026-11-30 补齐，对齐 Cindy）**：
  `BuddyService.EnsureDefault` 在首次列出时播种一个「小满」（`agent:12:1` 预设头像），
  用 `buddy_meta.default_seeded` 做墓碑——用户删掉后不再复活；已有伙伴时只补墓碑。
  创建弹窗改为「头像 + 名字 + 简介 + 模型」：头像用 LobeHub 程序化 AgentAvatar
  （12 个预设 `agent:<shape>:<color>`），模型可单独指定（写入 canonical 会话的
  ProviderID/ModelID/ReasoningLevel）或跟随全局；模型为空即跟随全局。
  侧栏「伙伴 / 项目 / 任务」三个分区的 +、折叠全部等快捷操作改为**悬停才显示**。
  落地位置：`internal/ui/buddies.go`、`chat.go`/`shell_view.go` 接线、
  `internal/buddy/avatar.go`、`internal/buddy/service.go`（EnsureDefault + 模型入参）、
  `internal/buddy/store.go`（`buddy_meta`）、`cmd/app/main.go` 注入 `BuddyService`、
  `web/src/features/Sidebar/BuddySection.tsx`、
  `mobile/src/chat/buddies.ts`、`mobile/src/chat/buddy-identity-sheet.tsx`、
  `mobile/src/api/client.ts`、`mobile/src/store/app.ts` 与 `mobile/app/index.tsx`，
  测试 `internal/ui/buddies_ui_test.go`、`internal/ui/sidebar_state_test.go`、
  `internal/buddy/{service,avatar}_test.go`、
  `mobile/src/chat/buddies.test.ts`（菜单动作、增量补丁、预设头像回落）。
  **手机端创建页补齐头像与模型（2026-12-01）**：桌面新增
  `GET /api/buddies/avatar-presets`（下发 `AvatarPresets()` 的 token/shape/color
  与 `DefaultAvatar`），手机端 `mobile/src/chat/buddy-create-sheet.tsx` 用它渲染
  12 个预设网格 + 内嵌模型/思考档位选择（`ModelPicker` 从 `model-sheet.tsx`
  抽出，聊天页的 `ModelSheet` 复用同一份）。为什么不由手机端自己拼预设数组：
  那份「12 造型 × 7 色循环」只在 `avatar.go` 里定义一次，复制一份必然与桌面漂移。
  头像留空即让桌面落默认头像，模型三件套要么一起发要么都不发
  （`buildBuddyCreateInput` 在 `mobile/src/chat/buddies.ts` 里做折算与单测）。
  **自定义头像与圆形裁剪（2026-12-04）**：创建页头像行末尾新增「+」——
  桌面用系统图片选择器（`mygo.Dialog.Open` + `image/*`）选图，随后在
  `internal/ui/buddy_avatar_crop.go` 的圆形视口里拖拽/滚轮缩放裁剪；
  手机端 `mobile/src/chat/buddy-avatar-crop.tsx` 用同一套「圆心 + 半径」
  归一化裁剪框，原图先走已有的 `/api/attachments` 上传，创建时只回传
  `avatarImagePath` + `avatarCrop`。桌面 `buddy.RenderAvatarDataURL`
  （`internal/buddy/avatar_image.go`）统一裁成 256×256 PNG data URL 存进
  `Profile.Avatar`：三端都按 `data:image/*` 分支渲染静态圆形头像，预设
  `agent:<shape>:<color>` 仍走矢量动效；服务端只接受附件目录内的路径，
  避免把任意本地文件编码进 Profile。没有自定义头像数据时，Web 侧栏
  对 `data:` 头像用 `<img>`、`agent:` 预设回落机器人图标。
- 待做：`create_teammate`（第一版明确不做）。

### Phase 3（按需）

- **定时任务归属（2026-11-30 修正，取代「复用 OriginSessionID」）**：
  原实现把 `OriginSessionID` 直接当执行会话，导致伙伴对话里创建的定时任务
  在小满主会话里执行、且没有项目归属。现在按显式 `ExecutionScope` 路由：
  - `project`：在目标项目新建/复用「自动化 · 标题」专属任务，结果不写回助手对话；
  - `assistant`：只用于助手自己的提醒/日程，才复用主会话；
  - `session`：普通项目会话内创建的旧行为。
  `CronCreate` 增加 `project_path` / `scope` / `template`；助手会话里创建任务
  必须显式二选一，未登记项目直接拒绝。目标项目的权限/模型从项目 `Execution`
  取，不再继承助手会话的 yolo。旧数据里「助手会话 + 无项目 + SessionID 即
  OriginSessionID」会在下一次调度时明确失败并提示补项目，不会继续写回对话。
  项目任务完成后，宿主向创建它的助手会话追加一条 assistant 报告（标题、
  项目、执行会话、结果摘要），不额外跑模型；助手会话正在执行用户轮次时跳过，
  避免并发覆盖。后台（定时/闲时）runner 仍应用会话覆盖层；`assistant` scope
  下伙伴的定时轮次保持伙伴提示词（`agent.overlay.applySessionOverlay`）。
- **项目记忆整理模板（2026-11-30）**：`CronCreate` 增加
  `template: "memory-maintenance"` + `project_path`。执行器
  `internal/agent/automation_memory.go` 直接列目标项目最近会话 → 经
  `MemoryExtractor` 提炼 → `MemoryStore` 写项目记忆库并维护 `MEMORY.md`，
  不读取 `db.sqlite`、不直接改写记忆文件。`CronCreate` 同时拒绝 prompt 里
  出现应用数据库/记忆目录路径，把这类需求指回模板。
- **伙伴交接技能补齐 `Scheduled work` 段**：`internal/buddy/template.go` 的
  workspace AGENTS.md 与 `.agents/skills/hand-off/SKILL.md` 现在明确：
  定时任务也要传 `project_path`；只有助手自己的提醒用 `scope: "assistant"`；
  prompt 不写 SQL/数据库路径/记忆目录；记忆整理用模板。
- **持久幂等表（已落地，2026-11-30）**：`db.sqlite` 新增
  `submission_idempotency`（`session_id, key → submission_id, turn_id, created_at`，
  7 天 TTL，写入时顺带清理过期行）。`agent/service` 在进程内 map miss 后查持久层，
  命中返回 `SubmitResult.Duplicate` / `TurnDone.Duplicate` 且不再起跑；
  起跑后补写 `turn_id`，准入失败或排队取消则回滚未起跑记录。
  落地位置：`internal/session/idempotency.go`（含建表）、
  `internal/agent/service/idempotency.go`（可选接口）、`submit.go`
  （admit 双检 / start 补写 / forget 回滚）；测试
  `internal/session/idempotency_test.go`（往返 + 过期清理）、
  `internal/agent/service/idempotency_test.go`（跨重启重投、排队取消回滚）。
  SQLite 会话库自动被服务层探测，桌面/Web/CLI 无需额外接线；
  JSON/内存存储退化为进程内去重。
- **IM adapter（暂缓，2026-11-30 拍板跳过）**：单用户场景已由桌面 / 手机端 + 通知覆盖，
  IM 只是重复入口；持久幂等已就绪，将来要接只需加 adapter，不动内核与伙伴领域层。
- 伙伴项目模板升级（标准段 + `## Your own rules` 分层）。

---

## 6. 验收清单（合并前）

- `go build ./...`、`go vet ./...` 通过（2026-11-30 已验证）。
- `go test ./internal/buddy/... ./internal/agent/... ./internal/webapi/...` 通过；
  `-race` 下跑 buddy 与 service 包（需 `CGO_ENABLED=1`，见团队约定）。
  全量 `go test ./...` 仅 `internal/terminal` 的一个 PTY 用例在高负载下偶发超时，单跑通过。
- 新增测试见 §5 Phase 1 的落地位置（buddy 包 10 条 + TurnID 同源 1 条）。
- 端到端（手工，隔离 `COFELLOW_HOME`）：
  1. `POST /api/buddies` 创建伙伴 → 主会话与伙伴项目已创建（已冒烟验证）；
  2. `POST /api/buddies/{id}/messages` 发"帮我在 X 项目改个东西"；
  3. 伙伴调用 `SendToSession` → 任务列表出现新任务，带 `buddy_task`（单测覆盖）；
  4. 任务完成后 `ReportToBuddy` → 伙伴会话收到一条带来源标记的消息（单测覆盖）；
  5. 重复回报不产生第二条（单测覆盖）；
  6. 改 `SOUL.md` 后下一轮回答体现新身份，历史不丢；
  7. 删除伙伴后 Home 目录仍在，任务按选择保留/归档。

---

## 7. 明确不做

1. 不让伙伴成为 Session 的唯一写者：普通会话仍由 `AgentService` 写。
2. 不复刻 Cindy V1 的 delegation 执行器：用普通 Session + `ReportToBuddy`。
3. 不让模型指定任务归属 / IdempotencyKey / 凭据。
4. 不让伙伴改写 SOUL / system_prompt：只允许用户或显式设置操作。
5. 不在未鉴权的网络上暴露伙伴 API。
6. 不做伙伴创建伙伴（第一版）。
7. 不做跨电脑/多引擎/群聊/IM/云端。

---

## 8. 风险与待确认

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| runner 重建打断正在跑的轮 | 回答错乱 | 只在 `runTurnOnce` 取 runner 时重建，seat 已串行；重建不触碰历史 |
| 压缩把 system 冻进投影 | 改 SOUL 不生效 | 走 runner 重建；不替换 history |
| 伙伴会话出现在普通任务列表 | 观感混 | canonical 标题 = 伙伴名；Phase 2 加来源标记与分区 |
| `SendToSession` 权限放大 | 伙伴用高权限开任务 | 新任务不继承伙伴权限档位 |
| 回报靠模型自觉 | 任务不回报 | brief 注入要求 + `GetTaskDigest` 兜底；后续可加"任务完成但未回报"提醒 |
| 并发删伙伴时新消息落地 | 数据悬空 | `buddyID` 锁 + 删除中拒绝新消息 |

**已拍板的默认值（2026-11-30）**：

1. 第一版先用 Web API 验证，桌面 mygo UI 入口放 Phase 2。
2. 伙伴记忆复用 `memories/projects/<hash>`（按伙伴 workspace 分桶，隔离已成立），
   不再另建一套 `<home>/memories` 存储。
3. 删除伙伴保留 Home 与 workspace（用户数据不静默删除），返回路径；
   项目条目也保留，用户可在项目列表里自行移除。
4. 回报用 `ReportToBuddy` 受控工具（而非任务侧通用 `SendToSession`）：
   CoFellow 的跨会话工具只挂在伙伴会话上，委派任务只拿到目标已注入的回报工具，
   这比 Cindy 全量挂载更小；语义仍是「任务自己发回」，不是宿主自动编排。

---

## 9. Cindy 源码索引

| 主题 | 文件 | 关注点 |
| --- | --- | --- |
| 数据模型 | `apps/desktop/src/main/localDb/schema.ts:405-483` | 四张表、partial unique index |
| 伙伴 Home | `apps/desktop/src/main/maker-ipc/botProfileFolder.ts` | 槽位、原子写、可写边界 |
| 项目模板 | `apps/desktop/src/main/maker-ipc/botProjectTemplate.ts` | AGENTS.md、hand-off 技能、标准段分层 |
| 跨会话工具 | `packages/lizi-mcps/src/xdt-helper/send_to_session.ts` | jump/create 语义与全部参数 |
| 工具注册 | `packages/lizi-mcps/src/lizi_xdtHelperMcpServer.ts:916` | `cindy_helper` 类目与授权 |
| Prompt 三层 | `apps/desktop/src/main/maker-ipc/botSystemPrompt.ts` | stable/context/volatile、projectMode 提前返回 |
| 归属记账 | `apps/desktop/src/main/maker-ipc/botTaskResponsibility.ts` | `task-responsibility.v1.json` |
| 生命周期 | `apps/desktop/src/main/maker-ipc/botLifecycleService.ts` | pause/resume/restart/delete 顺序 |
| 产品契约 | `docs/product-rules/cindy-bots-runtime.md` | V2 决策、回报红线、验收最低集 |
| 群聊（不做） | `docs/product-rules/bot-group-chat.md` | 群专线与分工，仅供理解边界 |
| 能力台账 | `docs/product-rules/teammate-capability-ledger.md` | 伙伴专属工具的历史与裁决 |
