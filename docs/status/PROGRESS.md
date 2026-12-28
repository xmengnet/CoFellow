# CoFellow 研发进度与架构记录

> **HTML artifacts / Gen UI / WebView（2026-12-19 收尾）**：桌面端已完成
> 侧栏 HTML 预览、`::visualize` 内联展开（单实例 WebView、内容几何测高、
> 240–10000px、收起/切会话销毁）、可视化目录与每轮引导、文件摘要/预览卡片去重、
> 主题注入、SVG WebView 预览（纯 Go 回退）、浏览器 chromedp / WebView 双后端
> 与设置门控。内联测高对齐原版 `observeContentSize`：测 body 内容几何，
> 不测 `document.documentElement.scrollHeight`（后者包含视口高度，会越撑越大）。
> 去重：完整 `::visualize` 引用不再出 HTML 卡片/文件摘要；SVG 不再出「相关文件」
> 卡片；轮末图片只汇总 `browser` 截图（`read` 图片留在工具卡）。
> 安全：`Untrusted` + ContentRules 断网 + CSP + 权限/弹窗/下载/导航拦截；
> artifact/SVG 用 ephemeral session，浏览器用持久 session。
> 内存：一个 WebView 约 130MB RSS；切源码/切 Tab/收面板/收起内联时销毁。
> 已知限制：WebView 单 tab、无整页截图、无 `browser_eval`、无下载/弹窗；
> 移动端/Web 端本期不做。详见
> [html-preview-and-gen-ui-spec.md](../ui/html-preview-and-gen-ui-spec.md)、
> [preview-render-backends-spec.md](../ui/preview-render-backends-spec.md)、
> [browser-backend-plan.md](../kernel/browser-backend-plan.md)。

> **Buddy 个人智能助手（伙伴）**：对齐 Cindy V2 的规范见
> [buddy-assistant-spec.md](buddy-assistant-spec.md)。状态：**Phase 1 + 三端入口已落地**——
> `internal/buddy`（Profile/Home/canonical 会话/生命周期）、跨会话工具
> （SendToSession / GetTaskDigest / ReportToBuddy 等）、会话覆盖层、TurnID 同源；
> 桌面侧栏「伙伴」区、创建与身份编辑、任务来源标记、`/api/buddies` 管理接口、
> Web 与手机端伙伴入口；**持久幂等表已落地（跨重启的平台重投去重）**；
> **手机端伙伴管理已补**（长按菜单：暂停/恢复、编辑身份、删除）。
> **默认伙伴 + 创建页已补（2026-11-30）**：首次启动播种「小满」（删除不复活）；
> 创建弹窗可选 LobeHub 预设头像与伙伴专属模型；侧栏三个分区的快捷操作改为悬停显示。
> **手机端创建页补齐头像与模型（2026-12-01）**：新增
> `GET /api/buddies/avatar-presets`（下发 `AvatarPresets()` 与默认头像），
> 手机端建伙伴弹层可挑预设头像、可指定伙伴专属模型与思考档位；预设清单只由
> 桌面维护一次，手机端不复制数组。
> **IM Bot 接入（2026-12-09 落地 TG）**：`internal/im` 是一个窄腰适配层，只做
> 「平台事件 → `service.Submission`」与「`TurnEvent` → 平台消息」，业务全部走
> `internal/agent/service` 这唯一入口——适配器拿到的 Service 与桌面/远控是同一份
> 会话世界，**不另起 Agent、不另写 `~/.cofellow`**。
> 已落地：确定性路由键（私聊含用户、群聊不含发送者）+ `session_routes` 持久绑定；
> 群聊必须 @ 才响应（UTF-16 码元区间取交集）；`IdempotencyKey = telegram:<update_id>`
> 落在既有 `submission_idempotency` 表上，平台重投只起跑一次且**去重先于打断**；
> `getUpdates` offset 刻意只放内存（它是平台侧永久 ack，落盘会永久跳过离线期消息）；
> 出站 1.2s 节流 edit、按 rune 边界分段、审批/提问/方案内联键盘 + `callback_query`
> 答复、5 分钟超时按拒绝收口、`AllowApproval` 默认关闭（IM 内不给本机命令授权）；
> token 编在 URL 路径里，所有错误统一过 `redactErr`。
> 宿主：`cmd/app` 与 `cmd/remote` 均已接线，`bots` 段随 `WatchConfig` 热更重启，
> 未配置平台时零副作用。
> 未做：飞书 webhook adapter、附件入站、定时任务主动回推；出站投递目标仅存内存
> （进程重启后桌面发起的轮次不推送到 IM，理由见 `telegram_out.go` 包注释）。
> 伙伴 = 普通项目 + 主会话 + 受控跨会话工具，执行仍走 `AgentService`。

> **定位**：脱离重型 Electron 框架，基于纯 Go 语言（`CGO_ENABLED=0`）自研的现代化 GPU 自绘 AI 智能结对编程助理与自动化 Agent 引擎。
>
> **能力对齐状态**：本页记录的是已落地的基础架构。与原版 ZCode 编排层的差距、实施顺序与验收场景见
> [agent-orchestration-parity-spec.md](../kernel/agent-orchestration-parity-spec.md)。权限审批链（内核 + UI 审批卡 +
> Desktop 接线）、Plan 只读闸门、中断闭合、待办工具与子代理权限继承已落地。
>
> **自动化（2026-11-27 更新）**：后端语义已追平原版——SQLite 权威存储、owner 租约、5 段 cron +
> 结构化 `ScheduleRule`、`runId` 台账与幂等结算、misfire 跳过、派发退避重试、20 条全局上限、
> 工作区/模型/权限快照固化、归档联动暂停、执行轮工具隔离、闲时任务 SQLite 队列与自动消费、
> Web CRUD/立即运行/历史/重排、CLI 子命令均已实施并通过单测 + `-race`。
> **原生 UI（2026-11-27 第二轮）**已完成：列表卡片 + 编辑页（调度三形态 / 指令 / 权限）+ 运行历史 +
> 状态筛选 + 闲时任务页；旧的「新建弹窗」两条入口已删除。
> **Web 管理页（2026-12-09 复核）**：`web/src/features/Automations/index.tsx` 已有列表 +
> 状态排序 + 启停 + 删除 + 新建弹窗 + 错误横幅；仍缺编辑页与运行历史。任务模板与
> 结构化调度日志也仍未做。
> 自动化能力的唯一进度索引是 [automation-parity-spec.md](../kernel/automation-parity-spec.md) §10。
>
> **自动化归属修正（2026-11-30）**：`CronCreate` 增加 `project_path` / `scope` /
> `template`；项目任务在目标项目新建专属执行会话，助手主会话只接受显式的
> `scope: "assistant"` 提醒；目标权限/模型按项目 `Execution` 取，不再继承助手
> 会话的 yolo。内置 `memory-maintenance` 模板经 MemoryExtractor/MemoryStore
> 整理项目记忆，不碰 `db.sqlite` 或记忆文件。旧「助手会话 + 无项目」任务下一次
> 调度会明确失败并提示补项目。落地：`internal/automation/{tools,types,store}.go`、
> `internal/agent/{automation_runner,automation_memory,automation_targets}.go`、
> `internal/ui/automation_*`、`internal/webapi/handlers_automation.go`。
>
> 生命周期 Hooks（`internal/core/hooks`）、模型总结式压缩（`newModelSummarizer`）与
> CLI 交互审批器（`cmd/cli` 处理 permission/question/plan.approval 事件）均已落地；
> 旧版此处「仍待实施」的写法已过时（2026-11-30 复核）。
>
> **斜杠命令已收拢为单一目录（2026-12-07）**：`internal/command` 取代三处硬编码
> （桌面 `builtinSlashCommands`、CLI 的 `/xxx` switch、Web 命令常量），
> 并以 `Surfaces` 表达端能力差异；新增自定义命令 `commands/*.md`。
> 详见 [slash-command-catalog.md](../kernel/slash-command-catalog.md)。

---

## 2026-12-11 局域网 release APK 一直重连：Android 禁明文 HTTP

> **现象**：手机切到局域网地址后一直「连接中断，正在重连」，随后自动回退网关；
> 地址列表里局域网从未成功过，网关显示可用。

**根因**：Expo/RN 的 **release manifest 没有 `usesCleartextTraffic`**（debug 模板自带
`true`），Android 9+ 默认禁明文 HTTP；局域网是 `http://ip:5735`，所有请求（包括
`/api/health` 探活）在系统层直接被拒。网关是 HTTPS，所以只有网关能用。
对比 `merged_manifest/release` 与 `debug` 的 `<application>` 已确认。

**修复**
- `mobile/app.json` 增加 `expo-build-properties` 的 `android.usesCleartextTraffic: true`
  （prebuild 时写入 manifest；局域网是用户自建的 HTTP 桌面，这是产品前提）。
- 当前 `android/` 是生成物、构建脚本复用时不重跑 prebuild，手工同步了 manifest
  属性；重新 prebuild 会得到同样结果。
- 手动切地址改为「**先探活再切**」：连不上就 Alert 并保留原连接，不再先切过去
  再等 failover；切换成功时记录 `lastOkAt`，列表不再出现「当前使用 · 尚未连接过」。
- 地址标签改用记录里的 `kind`（198.18.x 这类代理/VPN 网段不再误标成网关）。
- `applyConnection` 重置 failover 冷却，手动切换后的首次失败可立即回退。

**验证**：release merged manifest 含 `android:usesCleartextTraffic="true"`；
mobile `tsc --noEmit` + vitest 569；桌面本机 `curl http://<桌面局域网 IP>:5735/api/health`
返回 200，`/api/system.remote.lan` 正常。

## 2026-12-10 手机端连接记录：一台桌面多条地址 + 自动选路

> **问题**：网关链接与局域网链接共用同一个配对码，但手机端只存一条 Target；
> 扫一次换一条，出门/回家都要重新扫码，且切地址后离线缓存/草稿也换了分区。

**手机端（`mobile/`）**
- 存储升级为 v2 配对记录：`PairingRecord { capability, endpoints[], activeBase }`；
  `storage/secure.ts` 读旧版单条链接时自动迁移（`api/pairing.ts` 是纯逻辑，
  含合并/淘汰/探活选路单测）。
- 只有配对码相同才合并地址（同一网关域名后面可能是另一台电脑）；不同配对码
  视为换电脑。地址上限 6 条，优先淘汰「最久未成功」的。
- 自动选路：启动先试上次地址，失败后并发探活全部地址（局域网优先）；心跳连续
  失败触发 `tryFailover`（20s 冷却）；回前台/连上后 `preferLAN` 在局域网可达时
  切回局域网（运行中的轮次不主动打断）。切换只重建 Client，不重新配对、不换缓存分区。
- `cacheScope` 改为只认 capability 的不可逆哈希：网关/局域网共用离线历史与草稿。
- 设置页新增「连接地址」：列出全部地址、最近成功时间，可点选切换；
  「添加连接地址」复用扫码页 `?mode=add`。

**桌面端（`internal/webapi` + `internal/remotehost`）**
- `/api/system` 增加 `remote` 块：`{gateway, lan[], lanEnabled}`，**只回 origin**，
  不回配对码（该响应会被手机离线缓存落盘）。手机每次 `loadSystem()` 自动补全
  另一条路：扫任意一个码就够，DHCP 换 IP 也能经网关自愈。

**验证**：`mobile` vitest 566 条、`tsc --noEmit`；`go test ./internal/webapi/ ./internal/remotehost/`；
真机需按「在家/出门/断网」三种场景验收（手机包与桌面都要用本次改动重编）。

### 2026-12-10 手机端新建 worktree 会话

> **问题**：桌面草稿有「在新 worktree 中运行」，手机端没有；`POST /api/sessions`
> 也不认识 worktree 参数——远程只能把任务跑在项目主目录里。

- **共用创建流程**：`internal/worktree` 新增 `CreateManaged` / `CreationLog`；
  桌面 `CreateDraftWorktree` 改为调它，Web/手机走同一条分配、清理与卡片文案。
- **会话 API**：`POST /api/sessions` 接受 `{worktree, worktreeRef}`。必须绑定
  带路径的项目；先在项目仓库创建受管 worktree，再建会话，落盘
  `WorkspacePath=worktree`、`ProjectRoot=源仓库`、`WorktreeRoot` 与 `WorktreeLog`。
  非 Git 项目返回 400 且不留下空会话（有 git fixture 测试）。
- **能力标记**：`/api/system` 增加 `features: ["worktree"]`。旧桌面会静默忽略
  worktree 参数并创建普通会话，手机无法从响应区分，所以入口必须靠这个标记。
- **手机端**：草稿选中 Git 项目后出现 worktree 胶囊；git 探测失败/旧桌面不显示。
  首次发送带 5 分钟超时（git 检出同步完成），失败回填草稿与附件。
  会话列表沿用现有 `worktreeRoot` 图标标记。

**验证**：`go test ./internal/worktree/ ./internal/webapi/`（新增 git fixture）、
`go test ./internal/ui -run Worktree`；mobile `tsc --noEmit` + vitest 567 条。

### 2026-12-28 分支继承 worktree 放置 + fork 到新 worktree

> **问题**：在 worktree 任务里点「分支」，子会话只复制了 `WorkspacePath/ProjectID`，
> 漏掉 `ProjectRoot`——内核按 worktree 目录推导项目身份，记忆库 hash 与父会话不同，
> 分支会话看到一份空白记忆；侧栏 worktree 图标也消失。原版默认 fork 是
> conversation-only copy，完整继承 `projectID/ownerProjectPath/directory/path`。

- **默认 fork 继承放置**：`ForkSession`（SQLite 生产路径、JSON fallback、webapi 空会话
  分支）与 `ForkSideChatSession` 补齐 `ProjectRoot/WorktreeRoot/KnowledgeBaseIDs`（深拷贝）；
  `WorktreeLog` 不继承（创建日志属于父会话，原版默认 fork 不产生创建卡）。
  JSON 版同时补齐 `ProviderID/ModelID/ReasoningLevel/PermissionMode/PlanEnabled`。
- **fork 到新 worktree**（对齐原版 `forkAssistant.targetCwd` / `forkToWorktree`）：
  `worktree.CreateOptions.CarryChanges` + `CreateManagedWithOptions` 把父目录的
  已暂存/未暂存改动与未跟踪文件带到新 worktree；`session.ForkPlacement` +
  `ForkSessionWithPlacement` 覆盖子会话放置；桌面分支按钮改为下拉
  （在当前目录分叉 / 在新 worktree 中分叉），`POST /api/sessions/{id}/fork`
  接受 `{worktree:true}`。新 worktree 从父任务执行目录检出（父任务本身可能在
  另一个 worktree 中），项目身份仍是源仓库。

**验证**：`go test ./internal/session/ ./internal/worktree/ ./internal/webapi/`
（新增 `ForkSessionWithPlacement`、`CreateManagedWithOptions`、webapi worktree fork
三条用例）、`go test ./internal/ui/`（分支下拉交互）。

## 2026-12-05 ~ 12-09 汇总：语音、知识库、压缩、记忆与终端 TUI

> 本节补记此前缺失的五天，按主题归并（原始提交见 `git log --since=2026-12-05`）。
> 每条的详细设计与踩坑在被链接的规格文档里，这里只记「做了什么、落在哪、怎么验」。

### 语音输入与模型类型

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **语音输入** | 新增 `internal/voice`（`recorder.go` 用 kolo-audio 三平台纯 Go 采集、`transcribe.go` 走 `kind=transcription` 模型），composer 加麦克风钮、设置页加「语音」分区（麦克风设备选择 + 实时电平测试、语音模型可手填） | `internal/voice` 测试、`internal/ui/settings_voice_mic_test.go` |
| **模型类型筛选** | 拉取模型列表带 `kind=all` 并识别 image/video/embedding/transcription 用途，设置页按类型标签筛选（全部/对话/嵌入/语音） | `internal/ui` 模型设置测试 |
| **依赖对齐** | 删除 mygo 的本地 `replace`，改用官方 v0.11.1；mygo span 越界崩溃的修复补丁存档在 `patches/mygo/`（**未应用**） | `go build ./...` |

### 知识库（P0/P1）与管理面

内核与桌面 UI 见下文 `2026-12-04 知识库 P0` 三节（含 P1 嵌入混合检索与实现审计）；这几天新增的是**对外入口**：

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **HTTP 管理面** | `internal/webapi/handlers_knowledge.go`：库 CRUD、导入、检索、重建索引；手机端据此补上设置页与检索面板（此前知识库只在桌面可用） | `handlers_knowledge_test.go` |
| **正文引用角标** | 服务端联网 `annotations` → 码点区间 → 桌面/手机正文渲染角标 | `internal/ui/knowledge_cite_test.go` |
| **参数上移** | 嵌入/分块/检索默认值移到「设置 → 知识库」作为全局默认，每库可覆盖 | `internal/ui/settings_knowledge_test.go` |

### 上下文压缩重做（对齐原版）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **分组口径** | 按 assistant 工具批次起始分组（原按 user 分组，会被每轮末尾的 synthetic 公告吃掉）；二次压缩吸收旧摘要，避免层层套娃 | `internal/core/context/compact_test.go` |
| **Microcompact 重写** | 默认关闭、独立阈值、按批次整组保留最近 5 组、工具白名单、跳过错误与媒体、修复孤儿 tool 结果 | `internal/core/context/microcompact` 相关测试 |
| **压缩后不失忆** | Read 对未变更文件短路（对齐 `ReadFileState`）；压缩后补回最近读过的文件并作废去重记录；子代理继承父级预算与摘要器。此前一条 280 步子代理把同一文件读了 11 次 | `read_image_turn_test.go`、`internal/core/loop` 压缩测试 |
| **`/compact` 参数透传** | 自定义指令真正传到摘要模型（此前命令目录声明了参数却丢弃） | `internal/agent/service/compact_roundtrip_test.go` |

### 记忆与伙伴

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **Dream 整理链路** | `internal/memory/dream`：分批合并 + 锁 + 定时；单次全量会爆 token，必须分批 | `dream_test.go`、`batch_test.go` |
| **写时消解** | 提炼改为 ADD/UPDATE/NOOP 三态消解，防止记忆无限增长 | `internal/memory/extraction/upsert_test.go` |
| **两步式召回** | Manifest 清单 + 模型精选；索引超限压缩 | `internal/memory/recall` |
| **伙伴增强** | 常驻画像 `USER.md`、注入预算、孤儿 Home 清理、`Remember` 服务端工具、吉祥物头像与图片生成 | `internal/buddy/*_test.go` |
| **辅助调用口径** | `internal/model/auxiliary.go` + `loop.AuxiliaryModel`：内部短任务（记忆提炼/整理/标题）取模型声明的最弱思考档、输出上限 5000、失败必留日志并回退启发式 | `internal/model/auxiliary_test.go`、`internal/memory/dream` 测试 |

### 工具与图像链路

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **read 读图** | `read` 支持图片：识别 → 压缩 → 落盘 → 回灌 → 摘要五环节；三条预算（base64 5MB / 解码 3.75MB / 25k token）与 **7 级压缩阶梯**，20MB 与 6000 万像素上限，WebP 不转码 | `internal/tools/image_prepare_test.go`、`read_image_turn_test.go` |
| **视觉能力自知** | 模型可感知自身是否具备视觉能力；非视觉模型如实声明「看不到图」，而不是拿到一段坏掉的 base64 | `Test...VisionEnabled` |
| **MCP 图片** | MCP 工具结果里的图片不再被静默丢弃：200KB 内联上限、魔数优先、失败降级 | `internal/tools/mcp/image_test.go` |
| **浏览器工具** | 默认 headless 并空闲回收；正文反推文件预览卡 | `internal/tools/builtin/browser_test.go` |

### 终端 TUI 与远端

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **TUI M1 + M2** | `internal/tui` 内联差量渲染器落地：M1 最小可用界面，M2 审批/提问/方案浮层、`/ $ @` 补全、bracketed paste、Markdown/diff 着色。终端且非 `COFELLOW_NO_TUI` 时默认进入，见 [tui-and-distribution.md](../kernel/tui-and-distribution.md) | `internal/tui` 各包测试、`cmd/cli/tui_bridge*_test.go` |
| **CLI 修复** | `--help` 不再被当成提示词、Ctrl+C 中断、子命令、去掉整轮 180s 硬超时；`make cli/cli-run/install-cli` | `cmd/cli/args_test.go` |
| **提示音自播** | 此前只把 `Silent` 传给系统通知，是否发声取决于通知守护进程；改为 CoFellow 自己播放内置音效 | `sounds_test.go` |
| **网关地址可视化** | 设置页可填网关地址、即时生效、一键恢复默认；`https://host` 落盘为 `wss://host/agent` | `internal/remotehost/gateway_test.go`、`internal/ui/remote_gateway_*_test.go` |
| **手机端宽屏** | 解锁旋转、`shortest >= 600dp` 判平板、列表/聊天/设置不再铺满、平板双栏与底弹层按内容宽度居中 | `mobile/src/ui/breakpoints.test.ts` |
| **跨端选中提问** | 桌面选中正文可在辅助对话里提问；手机端正文长按可选中 | `internal/ui` 选中相关测试 |

### 其他

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **模型级请求覆盖** | 自定义 Headers/Body + 服务端内置工具（DeepSeek 联网）：合并语义、保护键、`web_search_call` 解析 | `internal/config/custom_request_test.go`、`internal/model` 测试 |
| **斜杠命令单一目录** | `internal/command` 取代三处硬编码，`Surfaces` 表达端差异，新增 `commands/*.md` | `internal/command` 测试 |
| **分支/worktree 修复** | worktree 里分支列表恒为空（refs 要跟随 `commondir`）；切分支被本地改动挡住时引导提交并自动继续 | `internal/ui` git 相关测试 |
| **编辑消息被回收** | 编辑历史消息改完发不出去——统一按消息 ID 定位历史 | `internal/ui/inline_edit_*_test.go` |
| **工具输出滚动** | 工具输出改用真正的滚动容器，修复调用轨迹越界崩溃 | `Test...Scope` |
| **开源化收尾** | MIT 许可、CI、打包参数外置、本机路径脱敏、主分支历史压缩 | `make doc-links` |
| **文档状态复核** | 逐篇对照代码修正过期状态行：「已实现但文档写待做」的 SVG 预览（含 SMIL/CSS 动画）、UI 组件整合 Phase 2、内置工具动态发现、使用统计页；网关多设备补 G1–G6 进度表（G1–G3 落地、G5 半程、G4/G6 未做）；压缩、TUI、模型目录、知识库、跨会话来源、三级折叠补齐表头状态。仍待做的项（P2-2 write 前置读、P2-4 事件溯源、A19 编辑页/运行历史、模型目录阶段 3、Web 分组折叠、网关 G2 分页 / G4 / G6 等）保持原样 | `make doc-links`（116 文件 / 285 链接） |

---

## 2026-12-04 Windows 可用性：shell 解析层、ConPTY 与方言安全分级

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **shell 解析收口到 `pkg/shell`** | 新增 `pkg/shell`（纯内核，内核层可 import）：`Resolve()` 按平台挑执行命令文本的 shell——Windows 依次 Git Bash → pwsh → Windows PowerShell → `ComSpec`/`cmd.exe`，非 Windows 为 `$SHELL` → bash → sh；`ResolvePOSIX()` 只给需要 sh 语义的调用方（Hooks），Windows 无 Git Bash 时返回 `false` 而不是跑错方言；`ResolveTerminal()` 对齐桌面终端（mygo 插件）的选择顺序（Windows 优先 pwsh），保证标题栏 shell 名与实际网格一致。Git Bash 发现顺序：固定安装目录 → PATH 中 `git.exe` 反推 → `ProgramFiles*` → `GIT_INSTALL_ROOT`；原版的注册表/Scoop/Chocolatey 探测刻意不收（收益集中在少数包管理器安装，每次命令都探测代价过高，且有 pwsh/cmd 兜底） | `pkg/shell/shell_test.go` 8 例（argv 形状、$SHELL 优先、POSIX 必可用、路径有效性） |
| **Bash 工具不再硬编码 bash** | `bash.go` 两处、`background.go` 一处 `exec.Command("bash", "-c", …)` 改为 `shell.NewCommand{,Context}`。此前 Windows 未装 Git Bash 时 Agent 第一条命令就 `executable file not found`，整个会话不可用 | `internal/tools/bash` 全量测试（含 `-race`） |
| **Hooks 需要 sh 时明确报错** | `hooks.executeHook` 的 `sh -c` 改为 `ResolvePOSIX()`；Windows 未装 Git Bash 时返回可操作错误（提示安装 Git Bash），而不是让 `exec` 抛 `file not found` 被当成 Hook 崩溃 | `internal/core/hooks` 测试 |
| **Web 终端支持 Windows（ConPTY）** | 把 `internal/terminal` 的 PTY 抽象成 `ptyProc` 接口，拆 `ptyproc_unix.go`（creack/pty）与 `ptyproc_windows.go`（kernel32 `CreatePseudoConsole` + `STARTUPINFOEX` + `CreateProcess`，纯 syscall 无 CGO）。此前 `creack/pty` 在 Windows 只有返回 `ErrUnsupported` 的桩，Web 端终端在 Windows 完全起不来 | Linux/Windows 交叉编译；`internal/terminal` 测试（含 `-race`） |
| **安全分级按 shell 方言** | `AnalyzeCommandSafety` 按 `Resolve()` 的方言分流：POSIX 仍走 mvdan AST；PowerShell/cmd 用「只读白名单 + 管道/语句首 token + 高危模式」判定。此前 PowerShell 命令交给 sh 解析器必然 SyntaxError，一律落到 `SafetyNeedConfirm`——Windows 上每条只读命令都弹审批，Agent 无法自主工作。递归删根/格式化盘仍判 `SafetyStrictDeny` | `safety_dialect_test.go` 7 组（只读安全 / 写需确认 / 灾难硬拒 / 管道与引号） |
| **终端测试按平台跳过** | `TestTerminalWheelScrollsBack` 的命令是 POSIX 语法，Windows 默认 shell 跑不了，按 `runtime.GOOS` 跳过；同时修正了它「数据源是 internal/terminal 的 SnapshotAt」的过期注释（桌面端回看走 libghostty-vt 的 scrollback） | `internal/ui` 测试 |

### 追加：集成终端 Shell 设置、运行态一致性与 Windows 环境清洗

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **「集成终端 Shell」可配置** | 新增 `config.TerminalConfig`（磁盘字段 `terminal.shell`，已加进 `appConfigWire`，`TestAppConfigWireCoversAllFields` 反射兜底）。取值是稳定 ID 而非绝对路径：`auto`（空串）/ Windows 的 `git-bash`·`pwsh`·`powershell`·`cmd` / 其它平台的 shell 名；手改成绝对路径也认。设置页在「行为与工具 → 终端」给出下拉（含「自动选择」），写盘成功后才翻转界面事实 | `terminal_config_test.go` 8 例（归一化 / JSON 字段 / 往返 / 自动选择清空） |
| **偏好解析与回落** | `pkg/shell` 新增 `ResolvePreference` 与 `List`：选中的 shell 不可用（被卸载、换盘、写错 ID）时**静默回落到自动选择**，终端照常能开，符合「绝不设启动门槛」。`List` 第一项固定是自动选择，不可用的选项也照样列出（标 `Supported=false`），设置页能解释「这台机器没装 Git Bash」。`Options` 支持注入 GOOS/LookPath/Stat，Windows 分支可在 Linux 上单测 | `options_test.go` 10 例（自动顺序 / 指定生效 / 回落 / 绝对路径 / 列表顺序与缺项） |
| **三处终端共用同一份偏好** | 桌面终端（mygo `Options.Command`）、Web 终端（`internal/terminal.startPTY`）与标题栏显示都走 `shell.ResolvePreference(cfg.Terminal.ShellValue())`。标题栏改为显示该标签**实际启动**的 shell（`TerminalTab.ShellPath`），不再重新解析——否则偏好在建会话后变化时，标题会和网格不符。已在跑的会话不因设置变化重启 | `TestStartTerminalSession_UsesPreference`（端到端断言 ShellPath 与标题） |
| **热更新链路** | `intentSource` 纳入 `cfg.Terminal.ShellValue()`，外部改写 config.json 会触发 `ApplyConfig`；`ApplyExternalConfig` 同步 `app.TerminalShell` 与设置草稿 | `TestApplyExternalConfig_ProjectsTerminalShell` |
| **Windows 宿主环境清洗** | 新增 `shell.SanitizeEnv`：从 Git Bash / WSL 启动 Windows 版时，宿主带着 `SHELL=/usr/bin/bash` 与 `/c/...` 形式的 PATH，MCP 子进程与 Hook 子进程会找不到解释器与 npx。清洗规则：POSIX 形状的 `SHELL` 换成 `ComSpec`/`cmd.exe`；PATH 里的 `/c/x` → `C:\x`、`/cygdrive/d/x` → `D:\x`，纯 POSIX 目录丢弃；同时兼容 Git Bash 的**冒号分隔** PATH（盘符冒号不误判）。POSIX 平台完全不动 | `env_test.go` 12 例（noop / 替换 / 保留 / 兜底 / MSYS / Cygwin / 丢条目 / 大小写 / 盘符冒号 / 混合分隔） |

---

## 2026-12-04 知识库 P0：纯 Go + FTS5 的可检索资料库

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **定位** | 新增与「记忆」并列的「知识库」子系统：记忆由模型自动提炼，知识库由用户主动导入、可反复检索并带来源。设计与路线见 [knowledge-base-spec.md](../knowledge/knowledge-base-spec.md) | — |
| **存储** | `internal/knowledge`：单库 `~/.cofellow/knowledge.db`（`KnowledgeDBPath()`），表 `knowledge_bases / knowledge_items / knowledge_chunks` + FTS5 外部内容表 `knowledge_chunks_fts`（`tokenize='trigram'`）。代理列 `fts_rowid` 保证 VACUUM 后索引不错位；触发器维护增删改 | `service_test.go`/`reader_test.go` 走真实 SQLite |
| **分块** | 移植 Cherry Studio 的结构感知切分：1024/200 token 默认、标题/代码围栏/分隔线/段落打分、22% 回看窗口、代码围栏内禁止切分、结构断点不重叠。输出 UTF-8 字节偏移，锁定 `source[start:end] == text` | `chunker_test.go` 5 例（偏移/标题/围栏/重叠/CJK token） |
| **检索** | 长 CJK 串切重叠三元组进 `MATCH`，1~2 字短词退化为 `LIKE` 过滤；无可索引词时纯 `LIKE` 扫描；`bm25()` 取负统一为「越大越相关」 | `ftsquery_test.go` 4 例、`service_test.go` 4 例 |
| **导入** | `ImportText` / `ImportFile`（md/txt/代码/json/yaml/csv/html，去 BOM、CRLF→LF、拒绝目录/符号链接/非 UTF-8/32MB+），导入即建索引 | `reader_test.go` 2 例 |
| **工具** | 注册只读 `kb_search`（带 `[cite:chunkID]`）、`kb_read`（字节分页 + pattern 定位，单次 20KB）、`kb_list`（库/条目目录）；结果带 base/item ID 供继续读取。P0 无条件注册，P1 再接 Agent 绑定门禁 | `builtin/knowledge_test.go` 2 例 |
| **未做** | 嵌入模型/混合检索/RRF、异步任务与崩溃恢复、rerank、DOCX/PDF、`kb_manage`、桌面与 Web 的「知识库」页面和导入入口 | 下一里程碑 |

### 同日补充：桌面「知识库」UI 入口

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **入口** | 侧栏与自动化、插件市场并列新增「知识库」（`ActiveTab == 3`），`OpenKnowledgePage` / `OpenKnowledgeBase` 两个入口；顶栏在 Tab 3 隐去会话标题与视图分段，与插件市场同规则 | `TestKnowledgePage_SidebarEntry` |
| **列表页** | 新建知识库弹窗（名称 + 描述 + 默认分块口径概览），空库给可执行引导 | `TestKnowledgePage_RendersBaseList` |
| **条目页** | 导入文件（系统多选，扩展名与 `knowledge.IsTextPath` 一致）、新建 Markdown 笔记、删除二次确认；状态与错误原因直接画在行上 | `TestKnowledgePage_CreateAndNoteImport`、`_DeleteItem` |
| **召回测试** | 固定问题检索 → 片段、片段号、分数、耗时；片段截断到 320 字，完整内容仍由 `kb_read` 读取 | `TestKnowledgePage_DetailShowsItemsAndRecall` |
| **接线** | `cmd/app/main.go` 注入 `chatApp.Knowledge = rt.Knowledge` 与 `OnPickKnowledgeFiles`（mygo 原生多选对话框）；导入在后台协程执行，结果经 Dispatcher 回 UI 线程 | `TestKnowledgePage_PickFilesWithoutHost` |
| **未做** | 知识库元数据的编辑/重建、Web 端与管理接口、异步导入进度、嵌入配置表单 | P1 与 Web 端 |

### 同日补充：嵌入混合检索（P1）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **存储** | 新表 `knowledge_embeddings`（chunk_id 主键、kb_id/model_id/dims/text_hash、float32 BLOB）。不建 ANN：桌面规模用 Go 内余弦扫描；`sqlite-vec` 是 CGO 扩展，违反铁律 1 | `embed_test.go` 走真实 SQLite |
| **嵌入客户端** | `internal/knowledge/embed.go` + `embedder_openai.go`：`Embedder` 接口与 OpenAI 兼容 `/v1/embeddings` 实现（Ollama ≥0.2 同形状，指 baseURL 即可）。批大小 16，响应按 `index` 回填，校验数量/维度/空向量，保存前归一化 | `TestOpenAIEmbedder_*`（httptest：分批、乱序回填、维度不符、401） |
| **混合检索** | `service_embeddings.go`：BM25 与余弦各取 `topK*5`（上限 200）候选，RRF（k=60，α=0.5）融合。查询向量嵌入失败时降级为纯 BM25，不阻断检索；库里没有该模型向量时直接走 BM25 | `TestService_HybridSearchWithEmbedder`、`TestService_EmbeddingFailureDoesNotBlockBM25` |
| **模型生命周期** | 首次建向量把 `embedding_model + dims` 固化到库；换模型后旧向量按 `model_id` 隔离、不参与检索；`RebuildEmbeddings` 先清空再重建，失败保留提示供重试 | `TestService_RebuildEmbeddingsSwitchesModel`、`_DeleteItemRemovesVectors` |
| **配置** | `config.KnowledgeConfig`（providerId/baseUrl/apiKey/model）写入 `config.json` 的 `knowledge` 段与 wire schema；`ResolveKnowledgeEmbedding()` 复用供应商连接信息。Runtime 构造与 `ApplyConfig` 热更新时重建嵌入器 | `config` 包构建与既有测试 |
| **UI** | 条目页新增「向量索引状态条」（全文/混合 + 已索引 N/M）与「嵌入模型」弹窗：选供应商、填模型名、保存前 `ProbeEmbedder` 实测，失败不写盘；「重建索引」在后台协程执行 | `TestKnowledgePage_EmbeddingModal`、`_SaveEmbedding`、`_SaveEmbeddingProbeFails`、`_RebuildWithoutEmbedder` |
| **工具输出** | `kb_search` 每条结果追加 `（bm25/vector/hybrid）`，便于模型和用户判断命中来源 | 既有工具测试 |

> **降级语义**：未配置嵌入模型 = 纯 BM25，与 P0 完全一致；嵌入失败 = 条目照常导入、BM25 可检索，页面显示索引缺口。没有任何路径会让「知识库变不可用」。

> **本地网关实测（2026-12-04）**：用 `http://127.0.0.1:3425/v1` 的 Magpie 网关跑通端到端，
> 模型 `mistral/mistral-embed`（1024 维）。语义问法（「住酒店一晚最多能报多少钱」）混合检索
> top1 命中《差旅制度》，纯 BM25 在该语料上 0 命中；3/3 语义问题都靠向量补齐。
> 注意网关只认 `provider/model` 形式的嵌入模型名，裸名（`text-embedding-3-small`）返回 404。
> 回归入口：`COFELLOW_EMBED_E2E=1 ... go test ./internal/knowledge/ -run TestE2E -v`。

> **模型用途与嵌入标记（同日补）**：`ModelSpec.Kind` 区分对话/嵌入模型，写入 `config.json`；
> `EnabledModels()` 不再返回嵌入模型，因此**聊天模型菜单不会出现嵌入模型**。
> 模型编辑弹窗新增「嵌入模型」勾选框，供应商设置页把嵌入模型单独成组；
> 「获取模型列表」会按远端 `type/object` 与命名族自动归类。
> 知识库「嵌入模型」弹窗支持从已标记条目下拉选择，并可「探测可用嵌入模型」：
> 按供应商给出常见模型名逐个实测，成功的自动补进模型目录。
> 本机网关实测：`mistral/mistral-embed`（1024 维）探测成功并自动登记。

> **三处实测缺陷修复（2026-12-04）**：
> ① 导入不再卡死——此前把「读文件 + 分块 + 逐块嵌入」整段派发回 UI 线程，
> 80KB 文档 48 个分块会阻塞主线程数秒；现在只有状态写回经 Dispatcher 回 UI。
> ② 嵌入模型可自动发现——OpenAI 兼容端点补发 `?kind=embedding`（网关支持，
> 不支持的端点返回同一批数据、按 ID 去重无副作用；Anthropic 不发），
> 并识别远端 `kind=embedding` 标签；本机网关 53→58 条，识别出 5 个嵌入模型。
> ③ 「获取列表」不再删嵌入模型——远端目录重建时保留本地嵌入模型，选择回落只挑对话模型；
> 知识库弹窗默认落到当前供应商、候选为空时后台拉一次目录，保存时登记进供应商目录并刷新设置草稿。

> **交互对齐 Cherry Studio（2026-12-04）**：资料列表改表格并显示真实嵌入进度
> （`knowledge_items.progress`，按批上报）；行菜单补「预览原文 / 查看 Chunks / 重新索引 / 删除」；
> 输入框「+」新增「知识库」分组，勾选后常驻胶囊，作用域写入 `session.knowledgeBaseIds`
> 并限制 `kb_search/kb_read/kb_list`；嵌入模型弹窗收敛为「供应商 + 模型」两项。
> 截图见 `docs/knowledge/knowledge-base-spec.md` §7.4。

> **UI 改用 lobe-mygo 组件（2026-12-04）**：此前页面只用了 `theme` + `display.Text`，
> 其余全是手搓 `ui.Row`/`ui.Column` 与写死尺寸，设计语言没有落地。现在：
> 详情页拆 `nav.Tabs` 三页签（资料 / 召回测试 / 参数）；空态 `display.Empty`、
> 加载态 `display.Skeleton`、状态与条目数 `display.Tag`；参数表单 `form.View` +
> `form.Group` + `form.Field`（字段级校验，失败不写库）；下拉统一 `field.Select`，
> 召回输入 `field.SearchBar`；尺寸集中到 `internal/ui/knowledge_metrics.go`。

> **两个交互缺陷修复（2026-12-04）**：
> ① 输入框「+ → 知识库」点不开——`SubmenuItem` 嵌在 Popover 里又共用同一个 open 指针，
> 悬停/点击互相关闭；改为菜单内联展开，并给每行唯一无障碍标签（避免与侧栏同名项冲突）。
> ② 常驻胶囊只有 × 可点；现在整块点击进该库详情页，× 仍只负责停用。
> 两个问题各补了一条回归测试。

> **实现审计与 DOCX 补齐（2026-12-04）**：逐条对照知识库规范后补了 DOCX 导入
> （纯 Go：`archive/zip` + `encoding/xml` 读取 `word/document.xml`，段落之间留空行供结构分块）。
> 规范里的后端能力已全部补齐（2026-12-04）：
> `kb_manage`（create/update/delete/add/reindex）、异步导入任务与崩溃恢复
> （`importQueue`，重启把做了一半的条目标为 interrupted）、可选 rerank + 阈值
> （OpenAI 兼容 `/rerank`，失败降级）、纯 Go PDF 文本提取（扫描件提示 OCR）、
> 知识库参数编辑弹窗、`kb_search` 引用渲染为可点入口。
> 仍未做：外部文档处理器接口（OCR/版面还原，规范里本就是可选项）。
> 界面已按 lobe-mygo 改过一轮，剩余细节见规范 §11.5「已知遗留」。
> 详见 [knowledge-base-spec.md §实现审计](../knowledge/knowledge-base-spec.md)。

---

## 2026-12-01 关软件丢整轮输出、进会话不到底与会话秒开

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **轮次中途检查点落盘** | 新增 `agent/session/checkpoint.go`：轮次进行中每 10s（`DefaultCheckpointInterval`）把「轮次开始时的 transcript + 已产生增量」落盘，只写稳定前缀（`StablePrefix` 在未闭合 tool call 处截断，守住铁律 2），无新增不写；终态前先停检查点并等在途写入结束，`FinishTurnWith` 的全量覆盖写必然胜出。`TurnLoop.noteAdded` 补轮次内稳定 ID（`<turnID>_a<n>`）并由 `addedMu` 保护，中途快照与终态写出同一批消息身份 | `checkpoint_test.go` 3 例（无新增不写 / 悬空调用不落 / StablePrefix 截断） |
| **退出前收尾在跑轮次** | 新增 `Service.ShutdownTurns(ctx)`：对所有 running seat 先暂停队列再发 `Interrupt`，轮询等到全部 idle；`cmd/app` 在 `App.Run` 返回后调用（5s 上限）。走停止按钮同一条路，半轮输出落盘并追加中断标记——此前托盘退出/✕/系统关窗直接结束进程，本轮输出全丢 | `shutdown_test.go` 2 例（中断并收敛 / 无轮次立即返回） |
| **手机聊天列表倒序渲染** | `inverted` FlatList + `newestFirst`：offset 0 即最新一条，进入会话天然到底、新内容长在手指停留处、上翻不被拽回；删除首屏 2s 补滚与 80ms 流式补滚（倒序后不存在「估算没滚到底」这个失败模式）。空态移出 `ListEmptyComponent`，`paddingBottom` 改 `paddingTop`（scaleY 翻转） | `list-order.test.ts` 3 条；`vitest` 350 条、`tsc --noEmit` |
| **手机会话秒开与按需刷新** | `load({cacheFirst:true})`：先渲染本地快照再联网替换，断线复用内存快照；回前台按 `snapshotIsFresh`（`messageCount` / `running` / `awaitingInteraction` 三项对账，不比 `updatedAt`——检查点每 10s 推一次会让它退化成每次都拉）判定，新鲜则只续订事件流。服务端快照分页仍未做 | `snapshot-freshness.test.ts` 6 条 |

---

## 2026-12-01 跨端交互结算：已答复的卡片不再挂在其他端

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **问题** | PC 答复「需要你确认」卡片（权限 / 澄清提问 / 方案审批）后，手机端同一会话的卡片一直不消失，重进、切前后台都清不掉，而轮次其实已经继续跑 | 用户截图（澄清提问）+ 复现路径 |
| **根因** | ① 协议只有 `*.asked` 没有结算事件，桌面靠内核本地回调 `permission.RequestBroker.SetOnSettled` / plan 的 notify 收卡，**不进事件流**；② 手机/Web 归约只加不减；③ 重进页面时 `fromSeq=0` 整轮重放，旧 `asked` 又当新请求塞回 `pending`，之后没有任何路径能删掉 | 代码走查（`service.go:293` 的快照其实是对的） |
| **内核** | 新增 `permission.settled` / `question.settled` / `plan.approval.settled`，payload `InteractionSettledPayload{requestId, sessionId, outcome, reason?}`，`outcome ∈ answered/declined/auto/cancelled`。统一在**等待函数退出处**发（`AskPermission`、`AskQuestionsOutcome`、`AwaitApproval` 的 defer），天然覆盖作答 / 忽略 / 超时自动继续 / ctx 取消（停止轮次）/ 离开计划模式；与 asked 同处 `(sessionId, turnId)` 事件环，经 TurnSink 盖 Seq，重放时按 seq 抵消 | `broker_test.go` 3 例、`plan/settled_test.go` 6 个子用例、`service/settled_replay_test.go`（快照清空 + 环内 asked→settled 且 seq 递增） |
| **不放进关注流** | `service.isNotable` 不放行 settled（跨会话通知/角标只为「需要你处理」服务）；`notify.Notifier.HandleEvent` 只拿它撤掉已弹出的待办通知（答复可来自任一端） | `notable_test.go`、`notifier_test.go` 各补 1 例 |
| **手机端** | `stream.ts` 消费三种 settled（按 `requestId` 删 `pending`）；`applySnapshot` 用快照做权威对账（新增 `pendingSeenAt` 接收时刻 + `reconcilePending`，只删「快照请求发起前收到、快照里没有」的项，在途新事件不误删）；页面在 settled 到达时同时摘快照与事件两份待办（卡片可能来自先到的快照），`settledRequests` 记住已结算 ID，晚到的旧快照不能把卡带回来 | 新增 9 条 vitest（settled 删除 / 重放不复活 / 对账不误删新事件），全量 341 条通过 |
| **Web 端** | `useAppStore` 消费三种 settled 走既有 `removePendingInteraction`；`types/index.ts` 补事件类型；`api.ts` 注册 SSE 事件名（漏注册 = 事件静默丢弃） | `tsc -b` 通过（无 reducer 测试基建，靠类型 + 事件注册表） |
| **安全语义不变** | `RespondPermission` / `SubmitAnswersByID` / `ApprovePlanByID` 仍按 RequestID 严格匹配，绝不投给「当前」等待者；本次只补通知性事件与客户端撤卡 | 既有按 ID 路由测试全绿 |
| **验证** | `CGO_ENABLED=0 go build ./...`、`go vet ./...`、`go test ./internal/core/... ./internal/agent/... ./internal/webapi/ ./test/arch/`；mobile `tsc --noEmit` + vitest 341 条；web `tsc -b` | 全绿（未跑真机，见下） |
| **未做 / 需要重编** | 手机端与 Web 端要看到撤卡，**桌面端必须用本次改动重编重启**（settled 事件由内核发出）；真机/浏览器手工验证（PC 作答 → 手机重进 / 停留）留待用户按验收清单跑 | 待验证 |

协议文档同步：[web-api-spec-and-progress.md §3.3 事件字典](../web/web-api-spec-and-progress.md)、
[kernel-ui-decoupling-spec.md §3 / §10.2](../kernel/kernel-ui-decoupling-spec.md)。

---

## 2026-12-01 文件图标换成 Material Icon Theme 原色素材

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **素材内嵌** | `internal/ui/assets/material-icons/` 放 102 个 SVG（65 KB，Material Icon Theme，MIT，`LICENSES/MaterialIconTheme-MIT.txt` 登记），`go:embed` 进二进制。原版 ZCode 有 1146 个，这里只挑选图表引用到的子集 | 桌面端二进制 +76 KB（38,273,287 → 38,351,111） |
| **选图语义照搬原版** | `file_icon.go` 的 `resolveFileIconName` 复刻 `fileDisplayHelpers.ts` 的 `resolveIconName`：完整文件名别名 → 多段 stem 逐级回退（`tsconfig.base.json`、`.env.local`）→ 扩展名别名（`tsx`→`react_ts`、`sh`→`console`、`xlsx`→`table`）→ 扩展名直通 → `document` 兜底。别名表与原版逐条对齐 | `file_icon_test.go` 7 例（含 Windows 路径、多段 stem、表覆盖完整性、原色像素） |
| **原色渲染** | `ui.Image` + `ParseSVG`，**不**走按文字色染色的 `display.Icon`；工具卡 16px，变更列表 / 侧栏 Tab / 预览顶栏 14px（原版 `FileDisplayIcon` 尺寸）。**已定（2026-12-01）**：变更列表维持 14px、预览顶栏保留「语言药丸 + N 行」，不再调整 | `ui.Render` 离屏截图（1x/2x、深浅两版、102 图标全表）人工比对 |
| **解析缓存** | `material_icons.go` 用 `sync.Once` 在首次使用时把 102 个 SVG 全部解析进 `map[string]*ui.SVG`，之后只读；缺图就地收敛到 `document`，不会破图 | `TestMaterialIcons_AllEmbeddedAssetsParse` 校验每个素材都解析成功且尺寸非零 |

规范与素材来源见 [file-type-icons-spec.md](../ui/file-type-icons-spec.md)。

---

## 2026-12-01 手机端任务列表实时活动（运行中 / 待确认）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **列表附加实时活动** | `GET /api/sessions` 每条附 `running` / `awaitingInteraction`。`running` 读 seat 权威状态（与桌面侧栏同源，不看事件印象）；`awaitingInteraction` 读审批请求表 + 计划控制器（待提问 / 待批方案）。两者刻意不进 `session.SessionMeta`：那是落盘元数据，写进去会在异常退出后留下永远亮着的假状态 | `handlers_activity_test.go`、`activity_test.go` |
| **手机端指示** | 会话行首互斥状态：待确认（琥珀点）> 运行中（小转圈）> 未读 > 置顶 > 空圈。等审批时 seat 仍是 running，但待确认压过运行中——用户唯一能推进的动作是去点确认。伙伴卡片头像运行中变 `thinking`，副标题显示「正在工作 / 等待你确认」 | `sessions.test.ts`、`buddies.test.ts` |
| **列表轮询** | 列表页聚焦期间每 3s 静默 `refreshActivity`。原因：notable 流按设计只发终态与三类交互请求（`turn.started` 明确不进），桌面刚发起的轮次手机收不到任何事件。轮询比对 `sessionActivitySignature`，内容没变不替换 store；离线不打空请求，失败静默 | `tsc --noEmit` + vitest 全量 |
| **Web 端不跟进** | 按既定方向 Web 端后续舍弃，本次只补手机端；Web 侧栏仍只有当前会话的 `isGenerating` | — |

---

## 2026-11-30 内核补口：后台 bash / 思考落盘 / MCP 刷新

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **后台 bash** | `bash` 新增 `run_in_background`：进程脱离当前轮次运行，输出写 `~/.cofellow/background/<session>/`；退出后把短 `<task-notification>` 注入该会话下一次模型请求，完整输出由模型按需 `Read`。Runtime.Close 统一终止进程组 | 管理器/工具/循环单测；bash/loop/agent 套件通过 |
| **思考落盘** | `messages` 表新增 `reasoning` 列与存量迁移。此前思考只活在流式事件与内存消息里，切会话/重启后历史卡片会把「思考」整段丢掉（用户看到的只是当前进程内存态） | SQLite 往返单测 |
| **MCP 动态刷新** | 每轮开始异步探测已连接 server 的 `tools/list`，按名差量 Replace/Remove；配置不变也能看到 server 端新增/下线的工具，同名工具的描述与 schema 也会更新 | 动态 fake MCP 测试 |
| **滞留分支合并** | `feat/runtime-logging`（结构化 JSONL 日志）与 `feat/queue-panel-actions`（排队消息面板/原位编辑）合入 main；`main` 此前确实漏了这两个分支 | 相关包测试通过 |

> 手机端 APK 瘦身（R8 + shrinkResources + 按 ABI 出包）见
> [mobile-rn-2026-11-29.md](mobile-rn-2026-11-29.md) §32。

---

## 2026-11-30 手机端 M3 流式（RN 线）

> 详细方案、契约、里程碑与踩坑：[mobile-rn-2026-11-29.md](mobile-rn-2026-11-29.md) §13
> 上一阶段（M1/M2 与构建踩坑）见同文档 §5/§6。

| 主题 | 变更 | 状态 |
| :--- | :--- | :--- |
| **SSE 订阅** | 新增 `src/api/sse.ts`：`react-native-sse` 显式注册全部事件名；4xx 停止重试，网络错误由页面退避重连 | M3 完成 |
| **流式归约** | 新增 `src/chat/stream.ts` 纯函数：同轮追加正文/思考/工具卡，换轮开新行，去重键 `(turnId, seq)`（seq 换轮归零） | 21 条 vitest |
| **聊天页** | 去掉 1.5s 轮询；事件驱动；乐观用户气泡；`turn.finished` 等落盘后再对账（按内容覆盖判定，不按消息条数） | 完成 |
| **审批卡** | 三种交互事件（permission / question / plan.approval）都进 pending；question 支持选项/多选/自由输入，plan 支持批准/拒绝 | 完成 |
| **续订** | 服务端新增可选 `turnId` 重放作用域：running 时整轮重放补全增量，空闲时从 `lastSeq` 续订；不再带回更早的完整轮次 | 2 条 Go 测试 |
| **前后台** | 后台断开长连接省电；回前台先拉快照校准 `running` 再续订，不再「永远转圈」 | 完成 |
| **键盘避让** | edge-to-edge 下 `adjustResize` 不缩窗口（M1 遗留）：改为自行监听键盘高度补 padding，输入框不再被遮挡 | 完成 |
| **模型切换** | 聊天页模型 chip → 底部面板：供应商筛选 + 模型列表 + 思考档位（levels/toggle/always 按能力渲染）；走 `GET /api/models` 与 `POST /api/sessions/{id}/model`，无原生依赖 | 16 条 vitest + 模拟器实测 |
| **内部提示过滤** | `[System Note: …]`、`<system-reminder>`、中断标记不再渲染成用户气泡（内核会把它们持久化成 user 消息） | 2 条 vitest |
| **新建任务草稿** | 顶部「新建任务」先进入草稿页（不建会话）；草稿页可选项目/模型，首次发送才创建并替换路由 | 模拟器实测 |
| **失败原因** | `turn.finished` 的 errorTitle/errorMessage 显示在对话上方，不再「没反应」；用户停止显示「已停止」 | 2 条 vitest + 实测 |
| **模型一致性** | 运行中芯片优先显示 `turn.started` 带来的真实模型；打开面板同时校准快照与目录 | 模拟器实测 |
| **轮次折叠** | 历史按「提问 + 助手回合」聚合：最终正文常驻，思考/中途旁白/工具卡收进「已工作 N 秒」（运行中「工作中 N 秒」） | 13 条 vitest |
| **消息操作** | 每条消息支持复制；用户消息可编辑（truncate + 重发）；可删除该条及之后；最新回复可重试 | 完成 |
| **列表实时化** | 列表可见时订阅 `/api/notable-events`，终态/审批到达自动刷新；回前台与返回列表也校准；网关无需升级 | 模拟器实测 |
| **已读与在线态** | 服务端 PATCH 会话新增 `unread`，手机打开会话即清未读；主机名右侧显示在线绿点 | Go 单测 + 实测 |
| **长按菜单** | 会话：置顶/重命名/移动项目/归档/删除；项目：置顶/重命名/移除项目 | 模拟器实测 |
| **图标与滚动** | 手机图标改用项目 logo；进入会话自动落到最新消息 | 实测 |
| **首轮标题生成** | 生成逻辑下沉 `internal/sessiontitle`，桌面与 webapi 共用；手机建会话先带派生标题，首轮后服务端异步生成并用 CAS 写回 | Go 单测 + 端到端 |
| **Mermaid 渲染** | ` ```mermaid ` 代码块用 `react-native-webview` 单块渲染（mermaid 11 CDN），高度按内容回报；加载失败自动回退源码卡 | 4 条 vitest + 模拟器实测 |
| **本地通知** | Notifee 前台服务保活（connectedDevice），常驻通知按「已连接 / 工作中 / 等输入 / 多任务」聚合；完成/失败 HIGH 告警；通知栏「停止本轮」；后台保持会话 SSE | 模拟器实测 |
| **Release 闪退修复** | R8 minify 裁掉 Notifee→WorkManager→Room 的反射类，启动即崩；关闭 release minify 并预置 keep 规则 | 模拟器复现 + 修复验证 |
| **超级岛（Live Updates）** | 常驻通知、前台服务通知与提升通知合并为同一条原生通知（PROMOTED_ONGOING + shortCriticalText）；Notifee 只留 HIGH 告警；点击深链、停止本轮走原生接收器 | dumpsys + 模拟器实测 |
| **验证** | 隔离 `COFELLOW_HOME` + `cmd/web` 起本机服务，模拟器（debug）直连跑通：真实模型逐字流、思考增量、终态、工具卡、前后台恢复、模型/档位切换、草稿建会话、失败提示、折叠/操作/长按/自动刷新、标题生成、Mermaid、前台服务保活/后台进度/完成告警/通知栏停止/超级岛标记 | 124 条 vitest + Go 测试 |
| **横向滚动手势** | 代码块/表格只在内容溢出时启用横向滚动（`horizontal-scroll.ts` 纯函数），并开 `nestedScrollEnabled`；短块不再抢竖向手势 | 3 条 vitest + 模拟器实测（横滑可滚、在长代码块上竖滑列表正常滚动） |
| **下一步** | KaTeX、APK 瘦身、离线发送队列 | 待做 |

手机端构建：`make mobile-rn`（脚本内固定 JDK 21 / Android SDK / Maven 镜像；默认双 ABI，`MOBILE_ABI=arm64-v8a` 可只打真机架构）。
已知：电脑名称与桌面版本依赖 `/api/system` 的 `hostname`（桌面端需用当前 main 重新构建）。
**桌面端必须用 ≥ `1d474e7`（2026-11-30 10:47）重编**，否则新会话首轮仍会把会话模型丢掉、改用全局模型（已复现：界面 WorkBuddy、请求实际发 CodeArts）。

记忆提炼已改为跟随**本轮实际生效的模型**（`loop.ModelAwareMemoryExtractor`，2026-11-30）：
会话选 kiro 时不再向全局模型多发一次提炼请求。语义召回的 selector 仍绑定全局模型，
但它默认关闭（`memory.semanticRecall=false`），只有显式开启才生效。

---

## 2026-11-30 手机端 M4/M5+：连接态 / 列表结构 / 附件 / 输入区 / 计划 / 离线

> 详细记录与踩坑：[mobile-rn-2026-11-29.md](mobile-rn-2026-11-29.md) §23–§28。

| 主题 | 变更 | 状态 |
| :--- | :--- | :--- |
| **真实在线态** | `online` 与配对 `status` 分离：Client 每次请求回写可达性 + 根布局心跳（前台在线 10s/离线 3s、后台 30s）+ notable SSE 退避重连；网关纯文本 404 归类为断线；全局重连气泡替代页面内联提示；常驻通知如实显示「已连接/已断开」 | 模拟器实测（停/起 mock 桌面） |
| **列表结构** | 未归类「任务」沉底并改成小标题；「项目」箭头折叠**整段项目区块**；项目行 ⋯ 菜单（置顶/重命名/移除）+ ＋；worktree 会话显示 FolderGit2；伙伴区与 canonical 过滤保留 | 模拟器实测 |
| **聊天附件** | `expo-document-picker` + 输入框内 ＋；上传 `POST /api/attachments`（RN 原生 XHR，绕开 expo/fetch 不支持 RN 文件段的限制）；附件胶囊、移除、submit 携带完整 `attachments`、草稿支持 | 模拟器实测（multipart 与 submit JSON 校验） |
| **新输入区** | 单卡片 + 底部工具栏：左 ＋/审批权限，右 上下文圆环/模型/发送；上下文按 `turnUsages.contextTokens` + 模型 `contextWindow` 算占用，面板含来源拆分；权限三档 + 完全访问二次确认 | 模拟器实测 |
| **计划模式** | 计划是独立布尔（非权限档位）：service 在 `Origin=web` 轮次起跑时切 PlanCtrl 只读闸门；PATCH 立即生效；旧 Web `mode=plan` 兼容拆解；手机菜单首行计划开关 + 计划胶囊 + 草稿 PATCH + 待审提示 | Go 单测 4 条 + 模拟器 PATCH 实测 |
| **状态胶囊** | 输入框上方「计划 / 处理中 x/y / N 个文件变更 +A -D / 子智能体」，全部从工具卡推导；点击打开待办/文件/子智能体明细 | 6 条 vitest + 模拟器实测 |
| **离线缓存** | AsyncStorage 缓存列表/项目/伙伴/设备 + 每会话最近快照（最多 20，剥图片 base64）；断网冷启动进列表、打开缓存会话看历史；恢复在线自动刷新；换设备清分区（capability 哈希，不存明文） | 6 条 vitest + 模拟器断网冷启动/恢复实测 |
| **流式收尾/表格/贴底** | 结算覆盖支持一轮正文拆成多条 assistant 消息；表格统一列宽 + 完整网格；贴底只认用户拖动 + 流式 80ms 节流补滚 | 183 条 vitest + 模拟器长流式/宽表格实测 |
| **验证** | `pnpm test` **183 条**、`pnpm typecheck`；`CGO_ENABLED=0 go build ./...`、`go vet ./...`；模拟器逐项端到端 | 全绿 |
| **注意** | 计划只读闸门是 Go 改动，桌面端需用当前 main 重编/重启才生效；离线为只读（发送仍需联网）；图片不落缓存 | — |
| **下一步建议** | KaTeX；APK 瘦身；离线发送队列；附件历史缩略图/下载卡；项目文件侧栏（图三）与项目排序；计划方案历史面板 | 待做 |

---

## 2026-11-27 对话页体验修复（停止/失败折叠、运行中排队、本地文件链接）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **停止/失败轮次可收起** | `isForcedOpen` 只对运行中返回 true；`已停止` / `本轮失败` 默认收起、点击可展开。手动停止不再渲染红色错误卡；错误卡只挂在最新一轮助手消息上，后续轮次开始后历史失败轮只在折叠标题与折叠区保留原因 | `conversation_parts_test.go`: `TestFoldFailedDefaultsCollapsedButExpandable`、`TestFoldStoppedIsCollapsible`、`TestHistoricalFailureCardHidden` |
| **重开会话的中断轮不再误标失败** | `hydrateMessagesLocked` 遇到 `InterruptNotice` 同时置 `Failed` 与 `Stopped`，折叠标题稳定显示「已停止」 | 同上 + `go test ./internal/ui` 全绿 |
| **「排队」发送方式真正生效** | `SubmitSteerOrPrompt` 按 `Behavior.SendMode` 分流：排队走 `SubmitPrompt` → 内核队列（只在输入框上方显示 chip，不插对话气泡，本轮结束自动续发）；插话才 `Steer`，失败回退排队。运行中发送按钮 Tooltip 随模式变化，入队弹 toast | `composer_steer_test.go`: `TestComposerQueueModeQueuesInsteadOfSteering`；内核续发由 `TestQueuedSubmissionAutoContinues` 覆盖 |
| **Ctrl+Enter 发送偏好生效** | 开启后 Enter 换行、Ctrl/Cmd+Enter 发送；设置页文案同步说明两种模式 | `go test ./internal/ui ./internal/config` |
| **Markdown 本地文件链接可点击** | `markdownOptions` 接入 `OnLink`/`LinkMenu`：`file:///…`、绝对/工作区相对路径、`path:line` 解析为真实文件；单击进右侧只读预览（二进制/目录交给系统），右键提供「在侧栏中打开 / 在文件管理器中打开 / 复制路径」 | `markdown_links_test.go` 3 例，含真实点击渲染帧到侧栏 Tab 的端到端用例 |

---

## 2026-11-27 手机远控 R1：网关 + 隧道 + 桌面内嵌服务

> 规划：[../archive/remote-control-implementation-plan-2026-11-27.md](../archive/remote-control-implementation-plan-2026-11-27.md)（含联调实录与部署指引）
> 差距调研：[../archive/remote-control-gap-analysis-2026-11-27.md](../archive/remote-control-gap-analysis-2026-11-27.md)
> 部署：[../archive/gateway-deployment-2026-11-27.md](../archive/gateway-deployment-2026-11-27.md)

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **凭据层 (`internal/remote`)** | capability（32 字节 base64url，43 字符）生成/轮换/吊销；`~/.cofellow/remote.json` 0600 原子写；与 `config.json` 分文件（那边会被插件与热更新频繁改写） | `capability_test.go` 16 例、`agent_secret_test.go` 2 例 |
| **隧道协议 (`internal/remote`)** | `TunnelFrame` 七种帧：`register` / `http.request` / `http.response.{start,chunk,end,error}` / `http.abort`。HTTP 也是帧化的——网关到达不了 NAT 后面的桌面，替代 TCP 反代 | `tunnel_proto.go`，网关侧集成测试覆盖 |
| **桌面出站客户端 (`internal/remote`)** | `TunnelClient`：一条 WS 承载多路并发请求（按 ID 关联）；断线退避 1s→30s；`OnConnState` 供 UI 区分「开着但连不上」 | 7 例网关集成测试（真 TCP + 真 WS） |
| **网关 (`internal/gateway`)** | capability 路由 + 双索引（`caps` 路由 / `live` 运维计数）+ 手机侧 HTTP/SSE 代理 + 心跳保活。**零预置凭据**：capability 就是唯一凭据，任何桌面可注册 | `server_test.go` 12 例（含多桌面隔离） |
| **桌面内嵌服务 (`internal/remotehost`)** | `NewServerWithRuntime` 复用宿主已有的 Runtime/Service（**不另建一份**，避免双写 `~/.cofellow` 的 last-write-wins）；随机端口 + `endpoint.json`；开关语义与设备管理 | `controller_test.go` 9 例、`pairing_test.go` 4 例、`manager_test.go` 2 例 |
| **网关地址（`internal/buildinfo` + `internal/remotehost`）** | 构建期 ldflags 注入**初值**（未注入时留空，`go build ./...` 恒可编）；运行时可在「设置 → 远程设备 → 网关地址」改，保存即落盘 `remote.json` 并重启隧道。输入经 `NormalizeGatewayURL` 统一成 ws/wss（隧道只认这两种 scheme）：`example.com`、`https://example.com` 都补成 `wss://example.com/agent`；校验失败不落盘。地址偏离默认值时该行出现「恢复默认」（`ResetGateway` 复用 `SetGateway`，按**已保存值**而非草稿判断，默认值经 `NormalizedDefaultGatewayURL` 规范化后比较） | `buildinfo_test.go` 2 例、`gateway_test.go` 2 例、`controller_test.go` 的 `SetGateway` 2 例 + `ResetGateway` 3 例、`remote_gateway_settings_test.go` 7 例、`remote_gateway_flow_test.go` 2 例、`remote_gateway_reset_test.go` 6 例 |
| **桌面 UI (`internal/ui/remote_control.go`)** | 侧栏手机图标三态（默认=关 / 黄=开但无手机 / 绿=手机在线）+ 设置「基础设置 → 远程设备」分区 + 配对浮层（二维码/链接/停止）；面板可见时 1s 完整刷新，侧栏常驻时 2s 只同步手机在线 | 设置导航 16 分区 + 手机在线探针 3 例 |
| **路径改写（远程可用性的关键）** | 网关转发 HTML 时注入 `window.__COFELLOW_BASE__` 并改写 `src`/`href`；改写 CSS 的 `url()`。前端 `assetUrl()` 统一拼前缀 | `TestGateway_HTMLInjectsBasePath`、`TestGateway_CSSFontURLsGetPrefix` |
| **打包** | `scripts/package-gateway.sh`（nfpm）产出 deb + Arch `.pkg.tar.zst`；systemd 单元 `DynamicUser` + 最小权限；无需凭据文件 | 两包实测产出，Debian 2.9 MB / Arch 2.9 MB |
| **入口** | `cmd/gateway`（网关，10 MB）、`cmd/remote`（无 GUI 桌面远控宿主，联调用） | 均 `CGO_ENABLED=0` 静态编译 |

### 修掉的 5 个真实缺陷（都由联调/测试暴露）

| # | 缺陷 | 根因 | 修法 |
| :-- | :--- | :--- | :--- |
| 1 | 桌面「网关离线」但开关显示已开启 | 隧道 ctx 绑在调用方 20s 启动超时上，超时即退出 | `Start()` 去掉 ctx 参数；隧道绑 Manager 自己的取消函数 |
| 2 | 点「开启」界面卡死 | `Start` 持 `m.mu` 后调 `instanceID()` 再次加锁（`sync.Mutex` 不可重入） | 新增 `instanceIDLocked()`，持锁路径专用 |
| 3 | 网关内存里留死连接 | `agentPingLoop` 出错只 `return` 不 `Close` | 补 `ac.conn.Close()` |
| 4 | 手机白屏（静态资源 404） | SPA 用站点根绝对路径，经 `/c/<cap>/` 访问丢前缀 | 网关注入 base 变量 + 改写 HTML/CSS |
| 5 | 手机所有 API 404 | 同 4，但请求由 JS 运行时发出，HTML 改写够不到 | 前端 `assetUrl()`/`BASE_PATH` 读取注入值 |

### 联调实录（真实服务器 `cofellow-gateway.your-domain.example`）

```
网关 healthz:  {"ok":true,"agents":1,"devices":1,"capabilities":1}
静态页 / API:  HTTP 200
SSE 流式:      turn.started → text.delta → turn.finished
45 秒后:       agents 仍为 1（连接不因启动超时断开）
多桌面:        agents:2, devices:2, capabilities:2，两台会话互相隔离
```

### 明确未做（后续期次）

- 手机侧 WebSocket 透传（`/c/<cap>/ws` 目前显式 501）→ 终端远程是 R2/R3
- 快照分页与字节预算、事件持久化（重启后的重放窗口）
- 推送（APNs/FCM）与两页式手机壳层
- `Snapshot` 待审批卡片的前后端结构不一致（`service.go:149-155` vs `types/index.ts:81-101`）仍未修，冷启动看不到审批卡

---

## 2026-11-27 桌面通知（`internal/notify` + 宿主 `internal/hostnotify`）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **通知策略层 (`internal/notify`)** | 新增纯 Go 策略包：`Decide(ev, Input)` 是纯函数判定（可表驱动测试）；`Notifier` 负责 3 秒去重、`RequestID` 级去重与 `Sender` 平台抽象。内核与 `internal/ui` 都不依赖 mygo 的通知 API | `policy_test.go` 14 例、`notifier_test.go` 10 例全绿 |
| **四类触发点** | ① 轮次终态（完成 / 失败；cancelled 与用户主动停止不打扰）② 工具审批 ③ 澄清提问 ④ 方案待批准；定时任务终态走独立 `AutomationFinished` 入口（补齐 automation-parity-spec A16） | `TestDecide_*` 覆盖焦点抑制、当前会话抑制、跨会话必弹 |
| **抑制与去重规则** | 窗口在前台时不弹终态；交互请求仅在「前台 + 正是当前会话」时静默（别的会话的阻塞即使前台也弹，否则那一轮会一直空等）；同一会话的终态通知复用同一 ID（系统侧替换而非堆叠） | `TestNotifier_TerminalRewritesSameNotificationID`、`TestDecide_PermissionAsked_*` |
| **通知生命周期** | 用户答复后撤销对应通知（挂在 RequestID 结算点，覆盖所有 adapter）；轮次收尾时撤销该会话全部待办通知；回到前台清空通知中心 | `TestNotifier_OnAnswered`、`TestNotifier_TurnFinishedClearsPendingAsks`、`TestNotifier_ClearAll` |
| **配置与设置页** | `config.NotificationConfig`（总开关 / 提示音 / 审批提醒 / 自动化，全指针 + `Normalize`）进 `config.json` 与 `appConfigWire`；设置页「常规 → 桌面通知」四个即时生效开关，点击即写盘并热应用；外部改写 config.json 同步热更新 | `notification_config_test.go` 4 例、`notifications_test.go` 10 例、设置页快照 |
| **宿主接线 (`internal/hostnotify`)** | mygo Sender（`NotificationsSupported` 失败静默跳过）；`TrackWindowFocus` 用 `OnFocus/OnBlur` 维护焦点快照（不轮询 `IsFocused`），并在 `OnFocus` 时清空通知中心（Linux 后端不实现 `App.OnDidBecomeActive`，只挂那一个在 Linux 上是死代码）；点击通知先把主窗口 `Restore→Show→Focus` 再路由，统一走 `App.OnNotificationClick`（per-notification 监听在进程重启后失效，兜不住跨进程残留通知）；自动化通知按 Topic 落到自动化页 | `CGO_ENABLED=0 go build ./...`、桌面二进制与 Web 二进制编译通过 |

### P1 / P2 追加（同日）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **轮次终态自动置未读** | `notify.ShouldMarkUnread` 纯判定（完成/失败 + 用户没在看该会话）；`Notifier.SetOnUnread` 回调派发，**不受通知总开关影响**（关掉通知后侧栏蓝点仍工作）；UI 落库并刷新角标 | `policy_test.go` 6 例、`notifications_unread_test.go` 5 例（含端到端） |
| **应用角标** | `ChatApp.OnUnreadCountChanged` 上报未读总数（排除已归档）；归档 / 手动标记未读 / 打开会话清除未读三处都会刷新；宿主经 `App.SetBadgeCount` 写入 Dock badge 与 Linux launcher 徽标，启动时播种 | `TestUnreadSessionCount_ExcludesArchived`、`TestSelectSession_ClearsUnreadAndUpdatesBadge` |
| **Web 端浏览器通知** | 新增跨会话 SSE 端点 `GET /api/notable-events`（`Service.SubscribeNotable` 只扇出终态 + 三类交互请求，不重放历史）；前端 `lib/webNotifications.ts` 复刻 Go 侧策略（`visibilityState`/`hasFocus` 抑制、3 秒去重、同会话终态同 tag 替换、点击切会话）；设置页新增「浏览器通知」开关与权限请求 | `internal/agent/service/notable_test.go` 5 例、`handlers_notable_test.go` 3 例、`tsc --noEmit` 与 `vite build` 通过 |

### 托盘常驻与关闭行为（同日）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **状态栏图标（`internal/hostnotify/tray.go`）** | `mygo.NewTray` 常驻图标（图标 `go:embed` 进二进制，不依赖资源目录）；菜单动态重建：最近任务（≤5 条，运行中显示「运行中」副标题、未读显示 ● 徽标）、新建任务、打开窗口、退出。Linux 走 `libayatana-appindicator3`，缺失时降级为无托盘（不阻断启动） | `tray_test.go` 3 例；本机实际运行无报错 |
| **关闭主窗口行为** | 新增 `config.BehaviorConfig{CloseAction}` 三态（未设置 / 最小化 / 退出，用字符串而非 bool 是为了保留「未设置」）。首次关闭弹询问，选择写盘后静默执行；自绘 ✕ 与系统关闭按钮（Alt+F4、窗口管理器）走同一套 `HandleWindowRequest` 判定 | `behavior_config_test.go` 4 例、`close_behavior_test.go` 8 例 |
| **常驻后台** | 选「最小化」时 `PreventDefault` + `Hide()`，正在跑的轮次与定时任务不受影响；托盘菜单可唤回窗口并直接切到某个任务 | `TestHandleCloseRequest_MinimizeHidesWithoutAsking` |
| **设置页对齐图一** | 「常规 → 通知」分组文案改为「任务完成、出错或需要你回复时提醒。普通任务仅在窗口处于后台时通知。」；首行改为「系统通知」；新增「应用行为 → 关闭主窗口时」分段控件（最小化窗口 / 退出 CoFellow） | 设置页快照 |

**已知边界**：闲时队列尚无自动消费（A10），只在用户点「运行下一个」时执行——那时用户在场，不发通知，同一入口等派发落地后复用。Web 端浏览器通知依赖 `Notification` API，非 HTTPS/localhost 环境不可用（前端显式降级提示）。

---

## 2026-11-23 MyGo 原生桌面 UI 对齐内核解耦能力与交互增强

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **项目领域仓储收口 (`internal/project`)** | 原生 UI 层 `projects_state.go` 彻底收口至内核统一的 `project.Store`；`ProjectItem` 改为类型别名；`internal/project` 内建旧版 `projects.json` 自动幂等平滑迁移 | `TestProjects` 全套、`project_test.go` 全通过 |
| **任务右键菜单支持「移动到项目」** | 侧栏任务右键上下文菜单增加「移动到项目」级联菜单，支持在已有项目之间流转或移出为独立任务；切换后自动同步活跃会话的项目模型与权限偏好，且伴随 Toast 提示 | `TestMoveSessionToProject` 单测与 `group_move_test.go` 全绿 |
| **交互 Dock 全面对接 `service.Service`** | 统一交互坞（方案审批 `PlanCard` 与澄清提问 `QuestionCard`）全面接入内核 `service.RespondPlanApproval` 与 `service.RespondQuestions`，打通内核请求表与多端事件闭环 | 交互审批链路单测与手动点击回归验证 |
| **放开历史消息内联编辑与截断重发** | 去除原先只允许编辑最后一条用户消息的硬编码限制；支持在任意历史轮次发起内联编辑，保存后调用内核 `service.TruncateAt` 安全裁剪后续历史并无缝发起新一轮生成 | `TestInlineEditHistoricalUserMessageTruncatesAndRegenerates` 全绿 |
| **思维链（Reasoning）流式与耗时增强** | `PartReasoning` 在流式生成期间展示动态思考秒数，详情展开态附加游标动效，并在正文或工具到达时精确冻结该段思考时长 | `TestReasoning*`、`TestStreaming*` 8 个测试 100% 通过 |
| **会话生效模型展示与项目偏好继承** | 顶栏标题旁常驻当前生效模型/提供商芯片徽标；草稿态切换项目即时触发 `applyProjectExecutionLocked`，自动继承项目的模型与权限预设 | `TestTopBar*`、`TestProjectExecution*` 全绿 |

---

## 2026-11-22 Web 适配器独立解耦与多二进制架构落地 (K4)

> **前后端协作与总全景规范文档**：
> - 🗺️ **全景接口总名单与规划图谱**：[web-api-master-blueprint.md](../web/web-api-master-blueprint.md)（11 大业务域、32 个核心接口的权威对照表）
> - 📄 **前端接口对接与字段规格**：[web-api-spec-and-progress.md](../web/web-api-spec-and-progress.md)
> - 🎨 **前端 UI 组件与对接状态看板**：[web-ui-spec-and-progress.md](../web/web-ui-spec-and-progress.md)

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **独立 Web 适配器 (`internal/web`)** | 完全独立于 MyGo 桌面 UI，纯 Go 原生标准库实现：REST API（会话 CRUD、提交、打断、重试）+ SSE 长连接（`TurnEvent` 流式增量推送），深度打通 `service.Service` 与 `RequestBroker` 交互请求（工具权限审批、用户澄清提问、实施方案批准） | `server_test.go` 全通过（配置、静态根、会话生命周期与 SSE 流断言） |
| **开箱即用 Web 前端** | `internal/web/static/index.html`：基于 Go `embed.FS` 内嵌现代高质感单页应用，支持流式打字机、思考过程折叠、工具调用卡片、行内权限审批决策卡片、澄清提问回答与实施方案审批 | 真实 E2E 接口与页面渲染断言 |
| **独立构建目标 (`cmd/web`)** | 新增 `apps/zcode-go/cmd/web`，编译为轻量独立二进制 `cofellow-web`（仅 20MB，`CGO_ENABLED=0`，零 C/零 GUI 库依赖），支持 `--port`、`--host`、`--workspace` 与 `--open` 自动启动浏览器 | 单独构建 `CGO_ENABLED=0 go build -o /tmp/cofellow-web ./cmd/web` 成功，仅用时 2s |
| **多二进制拆分决策** | 架构层正式确立单内核+多入口模式：`cmd/cli`（纯终端/TUI，~18MB）、`cmd/web`（Web 服务端，~20MB）、`cmd/app`（原生桌面 GUI）。杜绝将图形引擎与轻量服务强行捆绑成臃肿单二进制 | 独立入口验证通过 |
| **Web API v1.1 扩展能力交付** | 新增模型与提供商列表与全局/会话级切换（`GET/POST /api/models`、`POST /api/sessions/{id}/model`）、会话任意节点分叉（`POST /api/sessions/{id}/fork`）、能力集查询（`GET /api/skills`、`GET /api/tools`）、工作区沙箱文件树与文件安全读取（`GET /api/workspace/tree`、`GET /api/workspace/file`） | `server_test.go` 5 个集成用例 100% 通过，单二进制内嵌验证通过 |
| **Web API v1.2 扩展能力交付** | 新增 Git 状态统计与 Diff 对比（`GET /api/git/status`、`GET /api/git/diff`）、多模态附件上传与静态读取（`POST /api/attachments`、`GET /api/attachments/{id}`）、系统诊断与健康探针（`GET /api/health`、`GET /api/system`） | `server_test.go` 7 个集成测试全覆盖通过（耗时 8.2s），独立单二进制编译测试通过 |
| **Web API v1.3 项目与会话联动** | 新增项目领域核心 `internal/project` 并打通统一 SQLite 持久化；交付 `/api/projects` 全套 CRUD（支持统计 sessionCount 与模型预设）；`GET /api/sessions` 支持 `?projectId=` 与归档状态过滤；创建会话自动继承项目物理工作区与模型偏好；会话快照完整呈现消息、TurnUsages 逐轮用量与上下文 Breakdown 拆解 | `server_test.go` 8 个集成套件全部通过（项目生命周期、会话绑定、项目偏好继承断言验证） |
| **Web API v1.4 统计、自动化与长期记忆（基础 CRUD）** | 新增使用量聚合统计 `GET /api/usage`（复用纯函数 `internal/usage`，返回摘要/热力图/模型与工具排行）；新增自动化任务基础 CRUD `GET/POST /api/automations`、`GET/DELETE /api/automations/{id}`、`POST /api/automations/{id}/toggle`（2026-11-27 已扩展为完整管理面：`PATCH` 编辑、`/run` 立即运行、`/restart` 重排、`/runs` 历史，并新增 `/api/offpeak/tasks` 全套闲时任务接口）；新增长期记忆 `GET /api/memory`（支持 `?query=` 检索）、`GET/DELETE /api/memory/{name}`（删除同步清理 MEMORY.md 索引）。自动化端点只做到基础执行状态，调度语义见 `automation-parity-spec.md` | `server_test.go` 9 个集成套件全部通过（含使用量、自动化基础生命周期与记忆检索断言），耗时约 60s |
| **Web API v1.5 编辑回退、检索与设置项** | 新增 `POST /api/sessions/{id}/truncate`（走内核 `service.TruncateAt`，支撑「编辑消息后重发」）、`GET /api/sessions/search`（标题优先 + 正文 UTF-8 安全摘要）、`GET /api/skills/{name}`（技能详情）、`GET/PUT /api/settings/user-instructions`（AGENTS.md 个性化指令，超 100 KiB 返回 413）、`GET /api/mcp/servers`（只暴露环境变量键名，绝不返回值）；`PATCH /api/sessions/{id}` 新增 `projectId`/`groupId`（侧栏分组「移动走 PATCH」，目标不存在返回 400、空串移回「任务」组） | `handlers_v15_test.go` 3 组集成测试（截断/检索/技能/指令/超限/MCP、会话移动项目）与全量 `go vet`、`gofmt` 通过 |
| **Web API v1.6 插件生态与嵌入式 PTY 终端** | 新增插件生态全套 Web 接口：`GET /api/plugins/marketplaces`（市场全景与多维搜索）、`POST /api/plugins/marketplaces/refresh`、`GET /api/plugins/installed`、`POST /api/plugins/install`（在线免 git 安装并热重载 `ReprojectPlugins`）、`POST /api/plugins/{id}/toggle`（持久化启停）、`DELETE /api/plugins/{id}`（卸载并热重载）、`GET /api/plugins/diagnostics`；新增嵌入式 PTY 终端 WebSocket 双向通道：`/api/sessions/{id}/terminal`（会话工作区对齐）与 `/api/terminal/ws`（工作区/独立终端，尺寸自适应与进程生命周期回收）；`POST /api/sessions` 补充 `projectId` 校验（不存在返回 400 对齐 PATCH） | `handlers_v16_test.go` 2 组集成测试（插件全生命周期、PTY WebSocket 握手/回显/resize/exit）全通过，单二进制编译冒烟成功 |

---

## 2026-11-21 内核与 UI 解耦 P2/K2/K2.5/K3：AgentService 统一请求表与 UI 闭环接入

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **AgentService 服务层 (K2)** | `internal/agent/service`：抽象核心服务层，支持准入排队（`Queue`/`StartNow`）、统一请求表（`RequestPending`/`RespondRequest`）、多端事件订阅广播；提问与审批完全下沉到内核请求表 | `service_test.go` 8 条（排队/幂等/打断/请求响应） |
| **UI 全面接入 service.Submit (K2.5)** | `chat.go` 的 `submitContent` 彻底下沉内核服务：UI 仅保留四个生命周期展示钩子（`OnStarted`/`OnFinished`/`OnEvent`/`PrepareRunner`），展示数据按 `Submission.ClientRef` 绑定；队列芯片在起跑时由 `OnStarted` 自动移除；消息截断走 `service.TruncateAt` | `concurrent_session_test.go`、`session_execution_parity_test.go`、UI 全量测试 |
| **CLI headless 接入 (K3)** | `cmd/cli` 完全切入 `AgentService`，终端交互审批下沉内核统一流程 | CLI headless 流程验证 |
| **取消提前登记** | 修复 cancel 之前在异步协程内登记的窗口期缺陷：Submit 返回后立即 Stop 会落空（导致多步轮次永久挂死）——改为起跑前同步 `seat.SetCancel` | `long_turn_test.go` |
| **排队续发独立 Context** | 修复排队续发沿用上一轮即将 cancel 的 ctx 导致续发轮瞬间被取消缺陷，改用独立会话级上下文 | 队列排队自动续发测试 |
| **Seat 状态泄漏防护** | 修复早返回路径（如缺少 runner）未调用 `seat.FinishTurnWith` 导致 seat 卡死在 `running` 状态阻塞后续轮次缺陷，增加兜底回收 | `seat_test.go` |
| **Session 存储快照语义** | `SessionStore`（JSON 与 SQLite）实现 `Session.Clone`：`LoadSession` 永远返回独立私有副本，彻底消除执行协程改写 Messages 与 UI 读方并发数据竞态，解决收尾中断标记被旧历史覆盖的分叉缺陷 | `-race ./internal/session/...` 全绿 |
| **Automation 竞态修复（仅内存快照）** | `automation.Store` 同样实现快照语义，修复执行协程与查询读方的既有数据竞态；调度、持久化与生命周期仍未对齐，详见自动化规范 | `-race TestRuntime_AutomationRunnerExecutes` 全绿 |
| **侧栏状态异步落盘竞态修复** | `saveSidebarStateAsync` 在锁内抓取 map 快照后再起 goroutine 落盘，既消除了与 UI 线程写活 map 的竞态，又避免了提前拍快照导致过期状态反向覆盖的问题 | `TestChatApp_PerSessionComposerDrafts` 8 连跑全绿 |

---

## 2026-11-20 内核与 UI 解耦 P1：多会话真并行

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **TurnRunner 抽象** | `internal/agent/session/turn_runner.go`：UI 不再依赖具体 `*loop.TurnLoop`（12 个方法的接口 + `ModelFactory`）。为「每会话一个 runner」铺路 | `turn_runner_test.go`（编译期断言 + 经接口跑一轮） |
| **SessionSeat** | `seat.go` / `registry.go`：状态机、准入（Queue / StartNow）、队列、会话级授权、`Close` 回收。授权不落盘、不跨 seat、不跨进程 | `seat_test.go` 16 条（含并发 Submit 只有一个起跑、迟到收尾拒绝） |
| **seat 收尾** | `finish.go` + `adapter.go`：落盘顺序（先 Save 再 RecordUsage）、中断保留半轮 + 标记、上下文分类落盘、`StoreRepo` 只覆盖 seat 拥有的字段 | `finish_test.go` 5 条、`adapter_test.go` 3 条 |
| **多会话真并行** | `Runtime.NewSessionRunner(sessionID, workspacePath)`：每会话一个 TurnLoop（各自的 `turnMu`）。共享工具注册中心/记忆/模型客户端，隔离状态机与用量 | `parallel_test.go`：barrier 证明能同时进模型调用 + 反向证明同 runner 确实串行 |
| **工作区快照** | `Registry.For(root)` + `WorkspaceCloner`：工具根从「进程内可写字段」改为「每轮只读快照」，不同工作区的会话不再互相踩 | `registry_snapshot_test.go` |
| **按会话路由** | `activeAssist map[sessionID]`、工具事件进 `TurnEvent`、`RunningSessionID` → seat 状态。UI 只是投影 | `multi_session_test.go` 5 条、`e2e_parallel_test.go`（真实 SubmitPrompt 并发，barrier 判定） |
| **授权按会话隔离** | `permission.Request.SessionID` + `scopeKey` 会话前缀 + `GrantToolsFor` / `RevokeSession` | `session_isolation_test.go` 4 条 |
| **审批按 requestID** | 单槽 → 请求表；`SubmitPermissionByID`；「拒绝并停止」取消发起方会话而非当前显示会话 | `permission_route_test.go` 3 条 |
| **计划模式按会话** | `plan.Registry`：每会话一个 Controller。方案文件按会话分，授权按会话发放 | `plan/registry_test.go` 4 条 |
| **任务归属回投（基础）** | `tools.ContextWithSession` + `Automation.OriginSessionID`；模型入参伪造在工具路径无效，但 Web API 仍可直接写 `origin_session_id`。三级回退（执行会话 → 创建会话 → 最近活跃 → 新建）的“最近活跃”会投错会话，目标模型见自动化规范 | `origin_session_test.go` 3 条、`automation_binding_test.go` 4 条 |
| **CLI 收尾统一** | 改用 `seat.FinishTurnWith`：修掉「中断丢半轮」与「从不记录逐轮用量」两个既有缺陷 | `adapter_test.go` |
| **运行中指示** | 侧栏 `ui.Spinner` 按会话渲染（与该任务未读点互斥） | `running_state_follow_test.go` |
| **运行态收敛** | `ChatApp.Seats` 是唯一事实（UI 只做投影：查 `seat.State()`、`seat.FinishTurn`、`seat.CancelFunc()`）。消除 `runningSessions` 与 `Seat` 的双份状态 | `seat_test.go`、`concurrent_session_test.go` |
| **热更新广播** | 六处热更新（提示词 / 工作区 / 技能 / 模型 / 记忆库 / 权限）广播到每会话 runner。此前 `syncSessionRunners` 定义了从未调用，多会话永远用旧配置 | `runner_sync_test.go` 3 条 |

### 实测报障后的三轮修复

多会话并行落地后，用户实测报了三批问题，全部定位并修复：

| 症状 | 根因 | 修复 | 回归 |
| --- | --- | --- | --- |
| 切走再切回，正在跑的内容消失 | `hydrateMessagesLocked` 全量重建 `Messages`，但进行中的 assistant 消息不在磁盘历史里；`activeAssist` 成为孤儿指针（后续增量写进已丢弃的对象） | hydrate 后把活跃消息接回列表尾 | `concurrent_session_test.go` |
| 切会话导致正在跑的会话用错工作区、界面卡顿 | `rebindWorkspaceLocked` 用「当前显示会话是否在跑」判断，从跑着的 A 切到空闲的 B 会触发 `SetWorkspace`，改掉 Runtime 级共享工具根；且 `SetWorkspace` 在 UI 线程（持锁）上重扫技能/插件/记忆 | 改用「任意会话是否在跑」判定 | `concurrent_session_test.go` |
| 停不下来 / 没回答 / 加载动画消失 | `StopCurrentTurn` 在**持有 `app.mu` 时**调用 `cancel()`：同步 Dispatcher 立即死锁；异步 Dispatcher 回调堆积，表现为「点了没反应」 | 取 cancel 后先解锁再调用 | `long_turn_test.go` 2 条 |
| 多会话答非所问 | 六处热更新只作用于主 TurnLoop，`syncSessionRunners` 从未调用 | 全部广播（见上表） | `runner_sync_test.go` |
| 切会话丢失运行态（无身份轮次） | `anonymousTurnKey` 被写成字符串字面量而非常量引用 | 统一引用常量 | 既有 UI 测试覆盖 |

> **状态**：多会话并行已实测可用（两个长轮次并行、来回切换、分别停止）。
> 规范与分步计划：`docs/kernel/p1-session-seat-steps.md`、`docs/kernel/kernel-ui-decoupling-spec.md` §3–§5。
>
> **已知既有竞态**（非本次引入，干净 HEAD 上同样复现）：`tools/scheduler/interrupt_test.go`
> 的 `blockingTool`、`agent/TestRuntime_AutomationRunnerExecutes`、`ui` 的
> `composer.go` / `usage_view.go` 两条。
>
> **已知失败用例**（与多会话改动无关，设置页重构遗留）：
> `ui/settings_geometry_test.go::TestModelProviderSectionLayout`
> （断言缺 "Claude" 与 "模型（2）" badge）。

---

## 2026-11-20 本轮落地（内核与 UI 解耦 P0：TurnEvent + TurnSink）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **事件契约** | 新增 `internal/core/types/events.go`：`TurnEvent`（纯数据、可 JSON 往返）、`TurnSink`、`SeqSink`（补 SessionID / 盖章 Seq 与 At，换轮归零）、`MultiSink`（扇出且隔离单 sink panic）、`WithTurnSink` / `EmitTurnEvent(For)` | `internal/core/types/events_test.go`（JSON 往返 / seq 单调与换轮归零 / 缺 payload / 扇出与 panic 隔离 / 并发 Emit 唯一 seq） |
| **流归属下沉** | 删除 `WithParentTurn` / `IsParentTurn`（及全仓未使用的 `SessionEvent`）；`StreamHandler` 只剩子代理 scoped 通道，父轮增量改经 ctx 里的 sink 发出。fail-closed 语义不变，判据从布尔标记换成「有没有 sink」 | `internal/model/stream_scope_test.go` 改写为 sink 断言（无 sink 静默 / 有 sink 投递 / agentScope 优先 / nil 与空增量） |
| **轮次生命周期事件** | `TurnLoop` 入口发 `turn.started`（模型身份），`defer` 统一发 `turn.finished`（状态 / 用量 / 上下文分类），覆盖正常、中断、错误全部返回路径 | `go test ./internal/core/loop/` |
| **定时任务不再串台** | detached 轮次的 ctx 不装 sink，因此复用同一个 `ModelClient` 也不会把正文写进当前对话（旧机制靠父轮布尔标记，loop 统一打标导致必然串台） | `internal/agent/detached_stream_test.go`（主轮 sink 收不到 detached 正文，且自身通道确非空） |
| **三处 adapter** | UI：`internal/ui/turn_events.go` 把 delta 翻成既有渲染动作，`submitContent` 每轮装 `SeqSink`；CLI：`runTurn` 装 sink 输出到终端；自动化：不装（静默） | `internal/ui/turn_events_test.go`（分派 / 未知与畸形事件忽略 / 不改 IsStreaming） |
| **子代理事件多订阅** | `SetObserver` → `AddSink(fn) (remove func())`：列表化、串行投递、单订阅者 panic 隔离、幂等取消 | `internal/core/subagent/events_test.go`（多订阅 / 取消 / panic 隔离） |
| **顺手修复** | `known-issues §1` 的 `IsStreaming` 裸读：`View` 改为帧首带锁快照，新增 `IsStreamingSnapshot()` 供跨 goroutine 调用方使用 | `go test -race ./internal/ui/ -run 'TestChatApp_HeadlessUIRenderAndSend\|TestQueuedPromptAutoSendsAfterTurn\|TestInlineEditSaveButtonActuallyRegenerates'` |
| **热切模型丢子代理流** | UI 两处热切模型（设置页保存 / 模型胶囊切换）原本新建 `StreamHandler` 时没有 scoped 回调，导致切模型后子代理卡停止更新且无报错。改为宿主注入 `ChatApp.ModelClientFactory`（Runtime 提供 `NewModelClient`），与构造路径共用同一工厂 | `go build ./...`、`go test ./internal/agent/ ./internal/ui/` |

> 规范：`docs/kernel/kernel-ui-decoupling-spec.md` §3.0（盖章归属与 P0 范围）、§3.2（验收记录）。
> **未完成**：`SessionSeat` / `AgentService`（P1）、工具事件收编进 sink、`permission.asked` / `question.asked` 事件真正发出。

---

## 2026-11-19 本轮落地（Agent 编排对齐 P0/P1 部分）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **权限审批接线（P0-1）** | `ChatApp` 实现 `permission.Broker`，审批模态卡阻塞到用户决策；`cmd/app` 调 `SetPermissionBroker` 启用权限层（此前该调用点缺失，档位与 Plan 闸门全部空转） | `internal/ui/permission_prompt_test.go`（阻塞/拒绝理由/取消/并发；`-race` 通过） |
| **Plan 只读闸门（P0-2）** | 随 Broker 接线生效：计划模式下非只读工具被 deny，`ExitPlanMode` 阻塞审批与 `allowed_prompts` 授权闭环 | `internal/core/plan/*_test.go`、`internal/core/permission/permission_test.go` |
| **Anthropic 端点** | 新增 `internal/model/baseurl.go` 统一补 `/v1`；实测 `POST api.anthropic.com/messages` → 404、`/v1/messages` → 401（正确），Z.ai 同类错位 | `internal/model/anthropic_endpoint_test.go`（断言 `RequestURI == /v1/messages`） |
| **工具调用顺序** | Anthropic 按 content_block index 排序（旧实现走 map 迭代，顺序随机）；OpenAI 兼容按 index 升序（旧实现假设 index 从 0 连续，跳号会静默丢调用） | `TestAnthropicToolCallsKeepModelOrder`（`-count=50` 稳定）、`TestOpenAIToolCallsWithNonContiguousIndex` |
| **思考强度下发** | `ReasoningLevel/ReasoningLevels` 进客户端 `Config`；OpenAI 发 `reasoning_effort`（仅目录声明档位时），Anthropic 发 `thinking.budget_tokens`（≥1024 且 < max_tokens） | `internal/model/reasoning_test.go`（含预算边界与「不支持时不发」） |
| **思考档位保真** | `/v1/models` 的 `none/minimal/low/medium/high/xhigh/max/ultra` 原值保留，不再把 `max` 折叠成 `high`；刷新覆盖旧档位，OpenAI 原值下发，Anthropic 按完整档位梯度换算；设置页移除重复档位选择 | `internal/config/reasoning_levels_test.go`、`internal/model/remote_models_test.go::TestListRemoteModelsKeepsWideReasoningLevels`、`internal/model/reasoning_test.go`（扩展档位透传/预算） |
| **中断闭合（P1-4）** | 新增 `loop.ErrInterrupted`；调度器为所有未结算调用补齐 `[interrupted by user]` 结果，批次结束后检查取消；`appendToolBatch` 兜底；UI 中断轮次同样落盘、追加中断标记并保留半轮正文 | `internal/tools/scheduler/interrupt_test.go`（`-race`、`-count=3`）、`internal/ui/interrupt_persist_test.go` |
| **子代理治理（P1-5）** | 子代理继承父级 `Permission`/`Broker`；后台执行改为可取消 ctx（旧实现 `context.Background()` 无法停止）；热切模型同步 `SetModelClient`；`Runtime.Close` 级联 `CancelAll` | `internal/core/subagent/governance_test.go`（继承阻断写入、取消、模型同步、批量取消） |
| **子代理展示（P1-5）** | 新增 `internal/core/subagent/events.go`（事件镜像 + 实例快照 + 存活上限）；`tools.CallClassifier` 让 explore/后台 Agent 可并发（旧实现按静态 `ReadOnly:false` 一律串行）；`lid` 透传经 `tools.ContextWithCallID` 把实例挂回派生它的工具卡；新增 `TaskOutput`/`TaskStop`；UI 新增子代理卡（描述/类型/状态/步数/最近工具，运行中实时刷新）与侧栏 `subagent` Tab | `internal/core/subagent/events_test.go`、`internal/tools/scheduler/classify_test.go`、`internal/ui/subagent_card_test.go` |
| **子代理流归属** | `types.WithStreamScope` + `StreamHandler.emitText/emitReasoning`：子代理流式正文不再追加进父对话，改走 `OnScopedText`（未订阅时丢弃，不回退 `OnText`） | 同上；`internal/model` 全量测试通过 |
| **待办工具（P2-1）** | 新增 `TodoWrite`/`TodoRead` 与 `TodoStore`（全量覆盖语义、状态收敛）；UI 待办卡分支此前是死代码 | `internal/tools/builtin/todo_test.go` |
| **步数软限制** | 主循环与子智能体的 `MaxSteps` 从硬停改为「超过即注入一次模型可见提醒、轮次继续」（对齐原版「tool call 数量不设硬停止条件」）；重复工具调用同样从 `PhaseError` 熔断改为注入警告；保留 ctx 取消、模型错误、压缩 rapid-refill、自动化超时等真实资源边界 | `internal/core/loop/step_limit_test.go`、`internal/core/context/compact_test.go`、`internal/core/loop/turn_recovery_test.go` |
| **轮次退出原因落盘** | `TurnUsageRecord` 增加 `errorTitle/errorSummary/errorDetail/retryable`，由 `ClassifyTurnError` 统一填充（seat 与定时任务两条写入路径）；原生 UI 水合时还原错误卡，`cancelled` 显示「已停止」、`error` 显示「本轮失败」，并为「模型首步即失败」补失败占位消息 | `internal/agent/session/exit_reason_test.go`、`internal/ui/turn_exit_reason_test.go`、`internal/ui/conversation_parts_test.go` |

> 已知未完成：~~CLI 交互审批器~~、~~闲时任务 UI 消费入口~~、~~Hooks~~、~~模型总结式压缩~~、
> ~~reasoning 落盘~~（前五项均已完成，2026-12-09 复核）。
> 仍未做的只剩 **write 前置读**（P2-2 的写前校验）与 P2-4 的事件溯源（待决策），
> 明细见 [agent-orchestration-parity-spec.md](../kernel/agent-orchestration-parity-spec.md) §1。

---

## 架构演进与里程碑总览

| 模块 | 核心能力与关键技术 | 交付状态 |
| :--- | :--- | :---: |
| **执行状态机** | `TurnMachine` 严格保证状态单向演进与铁律两阶段闭合，杜绝死锁与非法转移 | ✅ 已就绪 |
| **并发调度器** | DAG 只读操作并发执行、写操作绝对串行，前置读依赖校验 (`Pre-read Violation`) | ✅ 已就绪 |
| **多 Provider 连接** | 原生兼容 OpenAI, DeepSeek (R1 思考流), Claude (Extended Thinking), Ollama 与本地辅助引导 | ✅ 已就绪 |
| **全链路记忆体系** | 双阶段检索 (Manifest 清单 + 启发式/模型精选)、系统提示词动态装配、Turn 后异步提炼与并发安全锁 | ✅ 已就绪 |
| **上下文管理** | 动态微压缩 `Microcompact`（保留 ToolID/拓扑，清除旧输出）、`EnforceBudget` 滑动窗口修剪与死循环熔断 `LoopGuard` | ✅ 已就绪 |
| **核心工具集** | 20 个原生核心工具就绪（Read, Write, Edit, Diff, Bash, Glob, Grep, TodoWrite, TodoRead, Skill, Plan, Agent, SendMessage, TaskOutput, TaskStop, Cron, OffPeak）+ 动态 MCP | ✅ 已就绪 |
| **双端运行时** | 统一核心 `agent.Runtime` 同时驱动桌面端 (`cmd/app`) 与终端客户端 (`cmd/cli`)；体积随功能增长，以当前构建产物为准 | ✅ 已就绪 |
| **原生自绘 UI** | 基于 MyGo `ui` 引擎，支持流式 Markdown、思维链折叠卡片、产物查看器与双向交互提问 | ✅ 已就绪 |
| **聊天可用性 P1** | 图片/文本附件（选择、拖拽、粘贴）、流式输入队列、结构化错误卡片与重试、上下文分类占用/缓存命中率、模型胶囊与启用模型列表、流式中切模型不阻塞、429/5xx 退避重试与按窗口推导预算 | ✅ 已就绪 |
| **端到端集成测试** | 真实沙箱磁盘操作、多步 ToolCall 闭合、会话持久化、计划模式与子 Agent 委托全链路通过 | ✅ 已就绪 |

> P1 聊天可用性的规则、状态所有者与验收场景见 [chat-usability-spec.md](../ui/chat-usability-spec.md)。

---

## 1. 统一内核架构 (`internal/agent/runtime.go`)

### 1.1 双端共享运行时
无论是桌面客户端 (`cofellow-app`) 还是终端交互模式 (`cofellow-cli`)，均通过单一统一门面 `agent.NewRuntime` 构建，包含：
1. **多环境配置**：自动扫描并持久化于专属隔离工作区 `~/.cofellow/`；
2. **20 个生产级核心工具**：
   - 文件与审查：`read`, `write`, `edit`, `diff`
   - 执行与检索：`bash`（内置 AST 安全审查）、`glob`, `grep`
   - 进度跟踪：`TodoWrite`, `TodoRead`
   - 技能与扩展：`Skill`（自动加载 `.agents/skills` 等目录）、动态 `MCP` 外部插件接入
   - 交互与规划：`EnterPlanMode`, `ExitPlanMode`, `AskUserQuestion`
   - 多智能体体系：`Agent`（隔离上下文执行）、`SendMessage`、`TaskOutput`（不阻塞读进度）、`TaskStop`（停止后台子代理）
   - 自动化引擎：`CronCreate`, `CronList`, `CronUpdate`, `CronDelete`, `CronPauseSelf`, `OffPeakCreate`, `OffPeakList`
     （后端语义已对齐原版：cron/ScheduleRule 计算、run 台账、退避重试、misfire 跳过、工作区作用域、执行轮工具隔离）
3. **大模型推理引擎**：统一适配 OpenAI 协议标准分块合并 (`ToolCallAccumulator`) 与 Claude 原生分块事件；
4. **记忆全生命周期挂载**：在单轮执行前后自动执行相关度召回与异步沉淀；
5. **双向流式管道**：实时分发思考 Token (`OnReasoning`) 与最终回复 Token (`OnText`)。

---

## 2. 记忆系统全链路闭环 (`internal/memory`)

```mermaid
flowchart TD
    UserPrompt[用户发起 Prompt] --> PreRecall[Pre-turn: MemoryRetriever 检索]
    PreRecall --> Manifest[扫描 Manifest 清单]
    Manifest --> Selector[Heuristic / ModelSelector 精选 Top-K]
    Selector --> Inject[组装 <system-reminder> 注入系统提示词]
    Inject --> Loop[TurnLoop 驱动自主执行]
    Loop --> ToolExec[DAG 工具并发与串行执行]
    ToolExec --> FinalReply[模型输出最终汇报]
    FinalReply --> PostExtract[Post-turn: MemoryExtractor 异步触发]
    PostExtract --> HeuristicExtract[启发式与模型提炼持久偏好/架构事实]
    HeuristicExtract --> MemStore[写入 ~/.cofellow/memories/projects/]
```

1. **记忆类型区分**：
   - `feedback`：用户习惯或行为约束（包含 `Why` 和 `How to apply`）
   - `user`：用户画像与技术栈
   - `project`：项目背景、架构决策
   - `reference`：关键文档索引
2. **两阶段召回**：
   - 阶段 1：遍历本地 YAML 前置头，快速聚合 Manifest 摘要；
   - 阶段 2：通过词元/精确度打分器或轻量模型精确选出最相关的 5 条记忆，避免上下文污染。
3. **Turn 后异步提炼**：
   - 轮次执行完毕后，在后台 Goroutine 中对对话记录进行信息蒸馏，保存至本地并同步更新 `MEMORY.md` 索引。
4. **设置页开关与浏览**（`internal/ui/settings_memory.go`）：
   - `memory.enabled` 为真实总开关，点击即写盘并热应用运行时；关闭后停止召回/沉淀，文件保留；
   - 扫描 `~/.cofellow/memories/projects/*/memory`，按项目哈希映射项目名，支持项目切换、
     搜索与刷新，行内可打开文件或定位目录（只读，对齐原版边界）。

---

## 3. 上下文预算与熔断保护机制 (`internal/core/context`)

1. **动态微压缩 (Microcompact)**：
   - 仅对历史超出保留窗口（默认最近 2 轮）的工具输出做正文清理，替换为 `[Old tool result content cleared]`；
   - 绝对保留 `ToolCallID`、工具名与输入参数拓扑，确保严格满足模型协议的不变式。
2. **滑动窗口截断 (EnforceBudget)**：
   - 若微压缩后仍超过上下文预算 `MaxTokens`，系统保留第 0 位系统提示词与活跃尾部交互，修剪中间早期对话并插入系统安全告示，避免触发模型 Context Window 报错。
3. **死循环熔断保护器 (LoopGuard)**：
   - 跟踪连续相同工具与相同参数哈希调用；
   - 连续出现 3 次无实质推进调用时自动熔断中止，防止模型陷入递归无限消耗 Token。

---

## 4. 验证与门禁指标

- **编译与构建验证**：
  ```bash
  CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/cofellow-cli ./cmd/cli
  CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/cofellow-app ./cmd/app
  ```
  - `cofellow-cli`：**7.7 MB**
  - `cofellow-app`：**15 MB**
  - 无任何 CGO 外部动态链接库依赖。

- **全量单元测试与 E2E 集成测试**：
  ```bash
  CGO_ENABLED=0 go test -v ./...
  ```
  - `internal/agent`：通过
  - `internal/core/...` (loop, context, machine, plan, subagent, types)：通过
  - `internal/memory/...` (dream, extraction, recall, store)：通过
  - `internal/model`：通过
  - `internal/session`：通过
  - `internal/skills`：通过
  - `internal/tools/...` (bash, builtin, diff, mcp, scheduler, search)：通过
  - `internal/ui/...` (chat, components, snapshots)：通过
  - `test/e2e` (全链路自主循环、计划模式与子智能体)：通过
  - **总通过率**：**100% PASS**（全工程测试耗时约 1.5 秒）

---

## 2026-11-26 配置热重载、标题去前缀与右侧面板收起

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **配置文件外部改写热重载** | 新增 `internal/config/watch.go`（800ms 轮询 + 字节哈希 + 运行时意图哈希两级判定）与 `Runtime.ApplyConfig`（按 diff 重建模型客户端/预算/权限/记忆/搜索）；`main.go`、`cmd/app`、`cmd/web`、`cmd/cli` 全部接线。外部工具（插件/脚本/手改）改写 `~/.cofellow/config.json` 后立即生效，不再需要重启。进程内写盘经 `markConfigApplied` 同步监听器基线，杜绝自写回环。`LoadConfig` 解析失败改为返回错误（原实现静默回落默认配置，会把半截 JSON 误当成空配置）。详见 [settings-spec.md §13](../config/settings-spec.md) | `internal/config/watch_test.go` 4 条、`internal/agent/apply_config_test.go` 3 条、`internal/agent/watch_config_e2e_test.go`（真实 Runtime + 直接改写文件）全绿 |
| **侧栏标题剥离项目名前缀** | 新增 `internal/ui/session_title.go`：`displaySessionTitle` 在展示期按当前项目名剥掉「`<项目名> · `」前缀，与 Web 端 `cleanSessionTitle` 同规则；侧栏任务行、顶栏标题、搜索命中三处统一调用。落盘数据不变（历史会话立刻变干净，项目改名也不会错剥） | `internal/ui/session_title_test.go` 6 个子用例 + 纯函数边界 5 条 |
| **右侧面板关最后一个 Tab 自动收起** | `CloseSidePaneTab` 在 Tab 清空时同时置 `SidePaneOpen=false`，不再留下常驻的空面板；显式点顶栏开关仍可回到「打开一个视面」启动页 | `TestSidePaneTabsLifecycle`（含重开断言）、`TestSidePaneCloseLastTabDoesNotAffectOtherSessions` |
| **权限 E2E 适配步数软限制** | 步数硬停移除后，`wireModelServer` 无限重复同一 `write` 会把轮次跑到 ctx 超时（三个 E2E 从 0.02s 退化到 30.5s）。改为「前 3 次请求工具、之后正常收口」，与真实模型收到拒绝结果后的行为一致 | `test/e2e` 整包 0.13s（修复前 91.6s） |

---

## 2026-12-10 工作区绑定按会话隔离（修「切项目后上下文被换走」）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **会话上下文被串到别的项目** | `Runtime.SetWorkspaceFor` 原先把 `WorkspacePath` / 项目 `AGENTS.md` / 技能清单广播给**所有**已创建的每会话 runner；再叠加 `workspace_binding.go` 的「引擎忙就跳过重绑」，切回旧会话后再发消息，会出现 present 的会话按另一个项目的 cwd/AGENTS 执行（实测被切到另一个 worktree）。修复：`SetWorkspaceFor` 只更新主 TurnLoop（草稿/无会话路径），每会话 runner 保留构造时的快照；`runnerKey` 已含工作区，worktree 切换会自然构造新 runner | `internal/agent/workspace_isolation_test.go`：A 建 runner → 全局切到 B → 断言 A 的 workspace/AGENTS/技能均不变；全局在 B 时为 A 新建 runner 仍拿到 A 的 AGENTS/技能 |
| **技能清单跨项目** | 插件重投影、技能重扫、内置工具开关三处原先把当前工作区的一份 `SkillsPrompt` 广播给所有 runner。改为 `refreshSessionRunnerSkills` 按每个 runner 自己的执行目录/项目根重建；`NewSessionRunner` 也按会话工作区扫描技能，并把 runner 缓存判断移到扫描之前（排队消息不再重复扫目录） | 同上；`internal/agent`、`service` 全量 + `-race` 通过 |
| **技能设置页显示上个项目的目录** | 设置 → 技能改用 `resolveCurrentWorkspaceRoot()`（当前显示会话），不再读可能因「引擎忙」而滞后的 `boundWorkspacePath` | `internal/ui` 设置页既有用例通过 |

同一批次已继续修掉两项：

- **子代理工作目录**：`SpawnOptions.WorkspacePath` 从父轮 ctx 取（`tools.WorkspaceFromContext`），Manager 统一走 `workspaceFor`；系统提示词的 AGENTS.md、子循环 WorkspacePath、子会话记录都跟随父轮。
- **插件 hooks 与后台轮**：会话 runner 各自持有按项目构建的 hooks 执行器；`ReloadHooks` 重读用户+插件 hooks 并逐个项目刷新（设置页经 `OnHooksChanged` 通知）。定时/闲时轮也改用任务自己项目的技能清单与 hooks。

- **workspace 级 MCP**：所有启用的 server 一起连接（server 名全局唯一），MCP 工具不再进全局 `Registry`，按 server 存在 `mcpToolsByServer` 并注入会话注册表（用户级对所有项目可见，workspace 级只对该项目可见）。会话 Runner 与后台轮把 `ProjectRoot` 填进 `TurnLoopOptions`，子代理经 ctx 继承。

- **插件投影（P2）**：每个执行目录一份 `Projector` 与独立 `MCPPool`（`plugin_targets.go`），插件工具不进全局 `Registry`，由 `buildSessionScope` 注入会话注册表；同名插件在两个项目启用时各自一份，不再互相覆盖。`TurnLoop.SetRegistry` 负责插件变更后的热替换（覆盖层工具会重新叠加）。

- **MCP 会话视图（P3a）**：MCP 工具也不再进全局 `Registry`，按 server 存在 `mcpToolsByServer`，与会话注册表同一出口注入；用户级 server 对所有项目可见，workspace 级只对该项目可见。

- **工作区不可变（P4）**：`workspace_binding.go` 删除「引擎忙就跳过重绑」；正式会话的执行参数固定在 SessionScope/TurnRunner，重绑只影响 UI 全局态。设置→插件的项目作用域与自动化默认工作区改为跟随当前会话。

- **清理（P5）**：删除过渡用的 `tools.ScopedTool/ForProject`（工具隔离已由会话注册表承担），`runtime-flow-spec.md` 的工作区章节改写为会话作用域模型。

- **MCP 空闲回收（P3b）**：MCP 工具改为 `mcpToolBinding`（执行时按需取连接），回合边界回收空闲 10 分钟以上的连接；工具绑定保留，下次执行自动重连。

- **复审修复（P6）**：子代理继承父轮工具面（含插件/MCP）、Skill 工具按会话解析、`Runtime.Tools()` 合并 scoped 工具；另修插件 target 回收、MCP 刷新/重连口径等 minor。
- **二次复审（P7）**：停用 MCP 时也推会话注册表（不再残留调用必失败的工具）；`pluginTarget.lastUsed` 改原子；子代理 `skills:` 按父轮项目解析。
- **三次复审（P8）**：MCP 在途调用登记 `mcpInFlight`，空闲回收不打断执行；插件提供的子代理规格按父轮项目解析（`LoadAllAt` + 解析器注入）。
- **四次复审（P9）**：Agent 工具的 `subagent_type` 描述按会话项目列出插件/工作区 agents；规格表按 exec+project 缓存并在 Reload/注册变更时清空。

- **对照原版（P10）**：子代理定义每轮加载、类型清单改为每轮 ambient note（不写进 Agent 工具 schema）、未知类型/background 按父轮项目判断；MCP 配置移除改为等在途调用归零后关闭（对齐原版 pool 的 refs 语义）。
- **复审回归修复（P11）**：ambient listing 后置到用户消息/hooks 之后（修用户消息重复发送与 SessionStart 失效）；子代理 `Reload` 只载内置+用户级（修跨项目 agent 泄漏）；CLI 改用 `NewSessionRunner`（恢复插件/MCP 工具）；TodoStore 按 sessionID 分桶；MCP 连接默认 session isolation（新增 `Isolation` 配置，workspace 才共享）+ 按 server 建连锁；插件 target 按执行目录+会话分池并在 force 重投影时等待在途调用。

会话作用域迁移 P0–P11 已全部落地，详见 [session-scope-migration-plan.md](../kernel/session-scope-migration-plan.md)。
