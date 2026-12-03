# ZCode 数据导入与首启引导

## 1. 背景

用户在首次使用 CoFellow（`apps/zcode-go`）时，机器上通常已经装有原生 ZCode，
历史数据分布在三处：

| 数据 | 位置 | 说明 |
| --- | --- | --- |
| 记忆 | `~/.zcode/cli/memories/projects/<slug>-<hash>/memory/*.md` | 与 `MemoryStore` 同构（Markdown + frontmatter） |
| 会话 | `~/.zcode/cli/db/db.sqlite` → `session` / `message` / `part` | SQLite，需聚合 part 为消息 |
| 第三方模型配置 | `~/.zcode/v2/provider_config.json` → `providerRules` | 阶段三（见 §12），本阶段只留扩展点 |

现有 `internal/importer/zcode` 只实现了记忆导入，且 UI 层没有任何入口
（`ChatApp.TriggerImportZCode` 定义了却没人调用，并写死项目 `"global"`）。
`ImportSessionFromFile` 期望的 JSON 文件格式在真实数据里并不存在，等于空转。

阶段一落地后暴露的问题是**只能整类导入**：`ImportOptions` 只有两个布尔位，
用户无法只搬某个项目的记忆、也无法跳过不关心的历史任务；而且所有会话被写进
一个硬编码的 `zcode-imported` 项目，可那个项目从未登记进 `projects.json`，
默认「按项目」视图只遍历已登记项目，导入结果在侧栏里看不见。

## 2. 产品规则

1. **首启引导只出现一次**：主事实源是 `~/.cofellow/db.sqlite` 的
   `ui_settings.onboarding_done`，`~/.cofellow/ui-state.json` 的
   `onboardingDone` 是兼容备份。该标记只允许 `false → true`（0→1），
   任何普通侧栏快照保存都不能把它写回 false；两处读取时做 OR 合并。
   字段为 false（旧文件缺失时视为未完成）时，主界面之上显示引导页。
2. **引导不阻塞**：允许「跳过」，跳过即写入 `onboardingDone = true`，之后不再出现。
3. **检测优先于导入**：引导页先探测 `~/.zcode` 是否存在，并统计可导入的
   记忆条数与会话数。检测不到时只显示说明与「跳过」，不显示空的导入选项。
4. **默认不全选会话**：会话量大（本机实测 346 个可导入主会话），默认不导会话，
   只导记忆，避免首启就灌入几百个历史会话。用户可显式勾选。
5. **只读源目录**：全程只读 `~/.zcode`，绝不回写。
6. **幂等**：导入记录写 `~/.cofellow/imports/zcode.json`，按「记忆 key =
   源项目目录名 + 文件名」与「会话 ID」逐项记录。重复执行跳过已导入项，
   不会产生重复会话，也不会重复覆盖用户后来改动过的记忆。
7. **可选范围**：导入以「源项目」为第一级单位，项目内可再逐条勾任务、
   单独勾该项目记忆。任何一级都可以只导一部分（见 §4）。
8. **导入目标**：
   - 记忆 → **按源项目分桶**写到 `config.ProjectMemoryDir(<与源项目一致的 hash>)`，
     不再全部倒进当前工作区一个桶；
   - 会话 → `SessionStore`，文件名 `sess_imported_<zcode 会话 id>`（稳定 ID，保证幂等）。
9. **会话归属**：不再硬编码 `zcode-imported`。宿主注入
   `ImportOptions.ResolveProject(sourcePath)` 回调，由 UI 层决定落到哪个已登记项目；
   回调返回空则创建（或复用）以源目录为 Path 的自动项目，保证
   「按项目」视图马上能看到、续聊时工作区也正确。任何情况下导入都不能产生
   一个 `ProjectID` 指向未登记项目的会话。
10. **设置页入口常驻**：`设置 → 数据与统计 → 导入 ZCode 数据`，可随时重跑、
    重新选择范围并查看上次结果。

## 3. 状态所有权

| 状态 | 所有者 | 持久化 |
| --- | --- | --- |
| `onboardingDone` | `ChatApp.onboardingDone` | `ui_settings.onboarding_done`（主）+ `ui-state.json`（兼容备份） |
| 导入记录（已导入项） | `importer/zcode.Importer` 内部 | `~/.cofellow/imports/zcode.json` |
| 检测结果（按项目分桶 + 任务明细） | `ChatApp.ImportDetect`，1s TTL 缓存 | 不持久化 |
| 勾选范围 | `ChatApp.ImportSelection`，只在界面存活期内有效 | 不持久化 |
| 导入进度与结果 | `ChatApp.ImportRunning` / `ChatApp.ImportResult` | 不持久化（一次性结果） |

唯一写入口：

- `ChatApp.completeOnboarding()` → 写 `onboardingDone` 并调用 `saveSidebarState()`；
- `importer.ZCodeImporter.Import(...)` → 写记忆、写会话、写导入记录；
- **项目登记只能走宿主回调**：importer 不 import `internal/ui`，它通过
  `ResolveProject` 返回的 ID 与路径写会话的 `ProjectID`，项目实体本身由 UI 侧
  `EnsureImportProject` 登记，避免两个包互相依赖。

### 3.1 单调持久化与测试隔离

- SQLite upsert 使用 `onboarding_done = MAX(ui_settings.onboarding_done, excluded.onboarding_done)`，
  兼容 JSON 写盘前也先读旧值做 OR 合并；读取时再由两处 OR 合并。
  因此第二个实例、旧构建进程或持有 `onboardingDone=false` 旧快照的写者，
  都无法把已完成状态清回 0。
- `persistSidebarState` 的所有写入都经 `config.GuardedWrite`。测试进程若误把
  `AppHome` 还原到真实 `~/.cofellow`，会拒绝写盘，避免再次出现
  「跑一次 UI 测试就把用户首启标记写回 false」的污染。
- `TestMain` 钉住的临时 AppHome 只能由用例还原到调用前的值，禁止在
  `internal/ui` 测试中调用 `config.ResetAppHome()`。

## 4. 接口

```go
// internal/importer/zcode
type Detection struct {
    Found        bool            // ~/.zcode 是否存在
    MemoryCount  int             // 可导入的记忆条数（不含 MEMORY.md，不含已导入）
    SessionCount int             // 可导入的会话条数（排除已导入）
    DatabasePath string          // 会话数据库路径，供界面展示
    Projects     []ProjectBucket // 按源项目聚合，供界面做二级勾选
}

// ProjectBucket 是一个源项目（ZCode 用工作区路径区分）下的可导入内容。
type ProjectBucket struct {
    Key          string        // 记忆目录名 <slug>-<hash>；无记忆时回退为目录 hash
    Name         string        // 展示名（目录最后一级 / slug 去掉 hash）
    Path         string        // 源工作区绝对路径（会话与记忆都可反查到）
    Sessions     []SessionItem // 该项目下可导入的会话（含已导入标记）
    MemoryCount  int           // 该项目下可导入的记忆条数
    MemoryKeys   []string      // 待导入记忆的 "项目目录名/文件名"，供白名单使用
    SessionCount int           // 会话总数（含已导入，供界面展示）
    Imported     int           // 其中已导入的会话数
}

// SessionItem 是一条可导入会话的摘要。
type SessionItem struct {
    ID        string
    Title     string
    UpdatedAt time.Time
    Imported  bool // 已导入过，再次导入会跳过
}

// Selection 显式描述「导哪些」。零值表示什么都不导。
type Selection struct {
    Memories  bool
    Sessions  bool
    // SessionIDs 为空表示该类别下全部可导入会话；非空即白名单。
    SessionIDs []string
    // MemoryKeys 为空表示全部可导入记忆；非空即白名单（"项目目录名/文件名"）。
    MemoryKeys []string
}

type ImportOptions struct {
    Selection Selection
    // ResolveProject 把源工作区路径映射到目标项目；返回空表示不归属任何项目。
    // nil 时全部落到「已导入的 ZCode 会话」兜底项目。
    ResolveProject func(sourcePath string) (projectID string)
    // MemoryDirFor 把源项目 key 映射到目标记忆目录；nil 时按源 hash 分桶。
    MemoryDirFor func(bucketKey string) string
}

type ImportResult struct {
    MemoriesImported int
    SessionsImported int
    MemoriesSkipped  int
    SessionsSkipped  int
    ProjectsTouched  []string // 本次真正写入的目标项目 ID，供 UI 刷新侧栏
    Errors           []string
}

func (imp *ZCodeImporter) Detect() (Detection, error)
func (imp *ZCodeImporter) Import(opts ImportOptions, sessions *session.SessionStore) (ImportResult, error)
```

### 4.1 为什么是回调而不是布尔字段

- `ResolveProject` 让「会话归到哪个项目」成为宿主策略，importer 只负责读源库、
  写会话，不 import UI；后续要加「按路径匹配已有项目 / 全部归一」只改 UI 一处。
- `MemoryDirFor` 让「记忆落到哪个桶」同理可换。默认实现用
  `store.ComputeProjectHash(sourcePath)`，与 ZCode 目录名里的 16 位 hash 一致
  （本机实测 48/50 个会话目录可反查到同名记忆目录）。
- `Selection` 用具名白名单而非「排除集」：白名单为空即全量，语义只有一种，
  不会出现「既选了又排除了」的歧义。

### 4.2 类别注册（为第三方模型导入预留）

导入分区按「数据类别」渲染，每个类别只暴露三件事：`Detect` / `Import` / 展示元数据。
阶段一/二的会话与记忆是两个类别；§12 的供应商配置作为第三个类别接入时，
不需要改现有类别的代码。类别清单目前写在 UI 侧（`importCategoryIDs`），
不引入全局注册表：单机版只有三类，注册表带来的间接层没有收益。

## 5. 验收场景

1. **无 ZCode**：不存在 `~/.zcode` → 引导页显示「未检测到本机 ZCode」，只有「跳过」。
2. **有 ZCode**：显示「N 条记忆 / M 个会话」，记忆默认勾选、会话默认不勾选。
3. **项目分桶**：检测结果按源项目分桶，每个桶带该项目的会话数、记忆数、
   已导入数；同一个工作区路径只出现一次。
4. **只导一个项目**：勾选单个项目 → 只有该桶下的记忆与会话落盘，
   其它项目的数据不写入；`ImportResult.ProjectsTouched` 只包含该项目。
5. **逐条挑任务**：展开项目、只勾部分任务 → 只写这些会话；
   未勾选的会话即使属于同一项目也不写入。
6. **记忆单独勾选**：项目下「记忆 N 条」是独立勾选项，取消它不影响该项目的任务导入。
7. **导入记忆**：目标桶出现源文件同名的 `.md`，`MemoriesImported` 等于实际新增数。
8. **记忆按源项目分桶**：两个源项目各自的记忆分别落到
   `ProjectMemoryDir(hash)` 下互不混淆（不再全部写进当前工作区一个桶）。
9. **导入会话**：`SessionStore` 出现 `sess_imported_*` 会话，消息数与源库一致
   （user / assistant 正文，tool 与 synthetic 系统消息不进正文）。
10. **会话可见**：导入完成后，默认「按项目」侧栏立刻能在对应项目下看到这些任务；
    不存在 `ProjectID` 指向未登记项目的会话。
11. **幂等**：重复导入同一份数据 → `Skipped` 计数增加，`Imported` 为 0，
    会话列表不出现重复项；已导入项在界面上带标记且默认不勾。
12. **跳过引导**：点「跳过」→ 重启后不再显示引导页。
13. **设置页重跑**：设置页导入分区显示同样的分桶数字，导入后显示结果摘要；
    重新检测后已导入项从可勾选集合里消失。
14. **旧快照不回退**：实例 A 完成引导后，实例 B（启动更早、内存中仍为 false）
    保存侧栏或退出，重启仍不显示引导；SQLite 为 false 但兼容 JSON 为 true 时也不显示。

## 6. 非目标（阶段一不做）

- 用量统计（`turn_usage` / `tool_usage` / `model_usage`）迁移；
- 旧 `~/.zcode/cli/rollout/*.jsonl` 转录导入（含完整 system prompt，不适合当会话）；
- 增量同步与双向合并；
- 非交互式的后台自动导入；
- 第三方模型配置导入（阶段三，见 §12）。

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
hydrate 规则一致（`docs/ui/ui-shell-spec.md` §12）。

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

## 11. 项目归属与侧栏可见性（阶段二新增）

阶段一把所有导入会话的 `ProjectID` 写成常量 `zcode-imported`，但负责登记该项目的
`ensureImportedSessionsProject` 从未被调用。默认「按项目」视图只遍历
`app.Projects`（`shell_view.go` 的 `renderProjectTree`），「任务」区只收
`ProjectID == ""` 的会话（`renderTasksSection`），于是导入的会话在两个区块里都不出现
——用户看到「导入成功」，侧栏却空着。

阶段二改为：

| 步骤 | 行为 |
| --- | --- |
| 1 | 对每个源目录，UI 侧按归一化路径匹配已登记项目（`Path` 相同即命中） |
| 2 | 命中 → 该项目的会话归入命中项目 |
| 3 | 未命中 → 自动登记一个项目，`Path` 取源目录、`Name` 取目录最后一级 |
| 4 | 源目录是 ZCode 内部工作区（`~/.zcode/workspace/*`）→ 统一归入「已导入的 ZCode 会话」，不建垃圾项目 |

路径归一化用 `filepath.Clean` + 去尾部分隔符（ZCode 的 `directory` 列大量以 `/` 结尾，
本机 346 条会话里有 5 个目录带尾斜杠），并保留大小写敏感语义
（与 `store.ComputeProjectHash` 的口径一致：Linux 上区分大小写）。

「已导入的 ZCode 会话」这个兜底项目现在**真的会被登记**（`EnsureImportProject`），
再进入会话导入流程，不再是死代码。

登记时机是**按需**的：只有解析到内部工作区会话时才登记，导入前不预先创建。
旧实现只要导入时勾了会话就无条件登记，若会话全部落到真实项目，侧栏会多出一个
空壳项目（2026-12-03 报障）；启动首帧的 `pruneEmptyImportFallbackProject` 会清理
旧版本遗留的空兜底项目（名下确实有会话时不动）。

记忆不参与项目匹配：记忆桶 key 用源目录 hash，与 ZCode 的
`<slug>-<hash>` 目录名最后一节完全对齐，因此同一个项目在两边落到同一个桶。

## 12. 第三方模型配置导入（阶段三，尚未实现）

ZCode 的供应商配置在 `~/.zcode/v2/provider_config.json`：

```
config.providerConfigRules.providerRules[]:
  providerId, providerName
  config.access { type: "apiKey"|..., apiKey }
  config.api    { type, baseUrl }
  config.personalModelIds[]
config.modelConfigRules.providerModelRules[]:
  providerId, modelId, config.properties.contextWindow
```

字段与 CoFellow 的 `config.ProviderConfig`（`id/name/baseUrl/apiKey/models`）
几乎一一对应，导入是可行的。本阶段**只做接口预留**，不实现解析：

1. 类别位：`Detection` 增加 `Providers []ProviderItem`，与 `Projects` 平级；
   `Selection` 增加 `ProviderIDs []string`。
2. 密钥处理：源文件里的 `apiKey` 是明文，导入时必须让用户在界面上确认
   「要导入哪些供应商的密钥」，不能默认全选，且日志/结果摘要里不得回显。
3. 冲突策略：目标是「合并进现有供应商列表」而不是覆盖 —— 已存在的
   `ProviderID` 只补空字段（复用 `config` 包里既有的去重与补字段逻辑）。
4. 落盘时机：仍走 `config.LoadConfig` / `config.SaveConfig` 的唯一写入口，
   importer 只产出结构化数据，不直接写 `config.json`。

在 UI 上，它与会话/记忆同属「导入 ZCode 数据」分区的第三个类别块，
共用同一套勾选与结果摘要，因此不需要新的设置页入口。

