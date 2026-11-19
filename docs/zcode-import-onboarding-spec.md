# ZCode 数据导入与首启引导（阶段一）

## 1. 背景

用户在首次使用 CoFellow（`apps/zcode-go`）时，机器上通常已经装有原生 ZCode，
历史数据分布在两处：

| 数据 | 位置 | 说明 |
| --- | --- | --- |
| 记忆 | `~/.zcode/cli/memories/projects/<hash>/memory/*.md` | 与 `MemoryStore` 同构（Markdown + frontmatter） |
| 会话 | `~/.zcode/cli/db/db.sqlite` → `session` / `message` / `part` | SQLite，需聚合 part 为消息 |

现有 `internal/importer/zcode` 只实现了记忆导入，且 UI 层没有任何入口
（`ChatApp.TriggerImportZCode` 定义了却没人调用，并写死项目 `"global"`）。
`ImportSessionFromFile` 期望的 JSON 文件格式在真实数据里并不存在，等于空转。

## 2. 产品规则

1. **首启引导只出现一次**：`~/.cofellow/ui-state.json` 记录 `onboardingDone`。
   该字段为 false（旧文件缺失时视为未完成）时，主界面之上显示引导页。
2. **引导不阻塞**：允许「跳过」，跳过即写入 `onboardingDone = true`，之后不再出现。
3. **检测优先于导入**：引导页先探测 `~/.zcode` 是否存在，并统计可导入的
   记忆条数与会话数。检测不到时只显示说明与「跳过」，不显示空的导入选项。
4. **导入默认只勾记忆**：会话量大（本机实测 505 个），默认不勾选，避免首启就
   灌入几百个历史会话。用户可显式勾选。
5. **只读源目录**：全程只读 `~/.zcode`，绝不回写。
6. **幂等**：导入记录写 `~/.cofellow/imports/zcode.json`，记录已导入的记忆文件名
   与会话 ID。重复执行跳过已导入项，不会产生重复会话。
7. **导入目标**：
   - 记忆 → 当前工作区的 `MemoryStore`（按 `ComputeProjectHash(workspacePath)` 分桶）；
   - 会话 → `SessionStore`，文件名 `sess_imported_<zcode 会话 id>`（稳定 ID，保证幂等），
     统一归入自动创建的项目「已导入的 ZCode 会话」。
8. **设置页入口常驻**：`设置 → 数据与统计 → 导入 ZCode 数据`，复用同一套
   检测与导入流程，可随时重跑并显示上次导入结果。

## 3. 状态所有权

| 状态 | 所有者 | 持久化 |
| --- | --- | --- |
| `onboardingDone` | `ChatApp.onboardingDone` | `ui-state.json` |
| 导入记录（已导入项） | `importer/zcode.Importer` 内部 | `~/.cofellow/imports/zcode.json` |
| 检测结果（记忆数/会话数） | 引导页局部状态，每帧重算一次（带 1s TTL 缓存） | 不持久化 |
| 导入进度与结果 | `ChatApp.importState` | 不持久化（一次性结果） |

唯一写入口：

- `ChatApp.completeOnboarding()` → 写 `onboardingDone` 并调用 `saveSidebarState()`；
- `importer.ZCodeImporter.Import(...)` → 写记忆、写会话、写导入记录。

## 4. 接口

```go
// internal/importer/zcode
type Detection struct {
    Found        bool   // ~/.zcode 是否存在
    MemoryCount  int    // 可导入的记忆条数（不含 MEMORY.md）
    SessionCount int    // 可导入的会话条数（排除已导入）
    DatabasePath string // 会话数据库路径，供界面展示
}

type ImportOptions struct {
    Sessions  bool
    Memories  bool
    TargetDir string // 目标 MemoryStore 根目录
}

type ImportResult struct {
    MemoriesImported int
    SessionsImported int
    MemoriesSkipped  int
    SessionsSkipped  int
    Errors           []string
}

func (imp *ZCodeImporter) Detect() (Detection, error)
func (imp *ZCodeImporter) Import(opts ImportOptions, sessions *session.SessionStore) (ImportResult, error)
```

## 5. 验收场景

1. **无 ZCode**：不存在 `~/.zcode` → 引导页显示「未检测到本机 ZCode」，只有「跳过」。
2. **有 ZCode**：显示「N 条记忆 / M 个会话」，记忆默认勾选、会话默认不勾选。
3. **导入记忆**：勾选记忆并确认 → 当前工作区记忆目录出现源文件同名的 `.md`，
   返回的 `MemoriesImported` 等于实际新增数。
4. **导入会话**：勾选会话并确认 → `SessionStore` 出现 `sess_imported_*` 会话，
   消息数与源库一致（user / assistant 正文，tool 与 synthetic 系统消息不进正文）。
5. **幂等**：重复导入同一份数据 → `Skipped` 计数增加，`Imported` 为 0，
   会话列表不出现重复项。
6. **跳过引导**：点「跳过」→ 重启后不再显示引导页。
7. **设置页重跑**：设置页导入分区显示同样的检测数字，导入后显示结果摘要。

## 6. 非目标（阶段一不做）

- 用量统计（`turn_usage` / `tool_usage` / `model_usage`）迁移；
- 旧 `~/.zcode/cli/rollout/*.jsonl` 转录导入（含完整 system prompt，不适合当会话）；
- 增量同步与双向合并；
- 非交互式的后台自动导入。

## 7. 消息映射规则

源库 `message` 行带 `data.role`，内容在同会话 `part` 表：

| part type | 处理 |
| --- | --- |
| `text`（无 `synthetic`，`visibility` 非 `model-only`） | 正文 → `ModelMessage.Content` |
| `text`（`synthetic: true` 或 `visibility: model-only`） | 跳过（系统注入） |
| `reasoning` | 跳过（推理过程不是正文） |
| `tool` | 跳过（工具状态不进正文；工具调用卡由实时对话产生） |
| `timeline` / `step-start` / `step-finish` / `file` | 跳过 |

一轮里的多条 `text` part 以 `\n\n` 拼接成一条消息正文，与现有会话渲染的
hydrate 规则一致（`docs/ui-shell-spec.md` §12）。

## 8. 会话范围过滤（实施中新增）

`session.task_type` 区分三类会话，本机实测：`interactive` 318 / `fork` 18 /
`subagent_child` 169。

只导入 `interactive` 与 `fork`：`subagent_child` 是子智能体的内部会话，
搬进任务列表后用户看到的是一堆点开看不懂的内部工作分支。探测与会话导入
共用同一个过滤条件（`importableSessionFilter`）。

## 9. 记忆解析兜底（实施中新增）

源库存在 frontmatter 不合法的记忆文件：ZCode 写记忆时不对 YAML 转义，
`description` 里出现未加引号的 `: ` 就会让严格解析整体失败
（本机实测 `user-interview-prep.md`）。这类文件正文完好，只有头部不合规。

处理顺序：先用 `MemoryStore` 的严格 YAML 解析；失败则回落到逐行宽松解析，
只取 `name` / `description` / `metadata.type` 三个字段，正文原样保留；
连 frontmatter 都没有时按整篇正文导入，`name` 由文件名推导。

目标：宁可少一个字段，也不丢正文；不为一个坏文件中断整批导入。

## 10. 导入记录位置

导入记录写在 `config.AppHome()/imports/zcode.json`，**不是**硬拼
`~/.cofellow/imports/zcode.json`：

- 测试通过 `config.SetCustomAppHome` 隔离数据目录，硬拼家目录会让测试
  污染用户的真实安装；
- 用户可以把数据目录指到别处，记录必须跟着数据走。

这是一个实施过程中发现的真实缺陷（首版实现按家目录拼路径，测试运行时
在真实 `~/.cofellow` 里留下了 506 条会话的导入记录）。

