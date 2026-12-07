# 斜杠命令目录（单一权威来源）

> 日期：2026-12-07 ｜ 状态：已实施 ｜ 范围：`internal/command`、桌面端、CLI、Web API
> 参考基准：原版 ZCode `packages/shared/src/zcode-slash-command-help.ts` 与
> `apps/zcode-cli/packages/cli/src/command-center/`

## 1. 为什么要有这个包

在此之前，斜杠命令在**三处各写一份**：

| 位置 | 形态 |
| --- | --- |
| `internal/ui/composer_menu.go` | `builtinSlashCommands` 硬编码切片 |
| `cmd/cli/main.go` | REPL 里的一串 `case input == "/xxx"` |
| `internal/ui/composer_candidates.go` | 菜单顺序与能力判定另写一遍 |

后果是同一命令在不同端语义不同（最典型的是 `/clear`：原版是 `/new` 的别名，
CoFellow 桌面端是「原地清空上下文」），而且新增一条命令要改三处，必然漂移。

现在命令的**声明**只在 `internal/command/catalog.go`，表现层只负责**执行**。

## 2. 目录条目

```go
type Entry struct {
    Name     string        // 命令名，不含斜杠
    Aliases  []string      // /btw → side、/continue → resume
    Usage    string        // "/model [list|provider/model]"
    Summary  string        // 一句话说明（补全列表与 /help 总表）
    Details  []string      // 分行补充说明（仅 /help <cmd>）
    Kind     Kind          // Local | Panel | Prompt | Session | Workflow
    Hidden   bool          // 不在/help 与补全里出现，但仍可执行
    Surfaces []Surface     // 哪些端有实现；空 = 三端都有
    Enabled  func(Gate) bool  // 按配置门控
}
```

设计要点：

- **`Usage` 是唯一文案**：补全列表的 `argumentHint` 由它派生
  （`argumentHintFromUsage`），不再单独维护一份参数提示。
- **`Surfaces` 表达端能力差异**：`/cron`、`/offpeak`、`/plan`、`/approve`、
  `/import`、`/agents` 只在 CLI 有实现；`/settings`、`/side` 只在桌面端；
  未标注表示三端都有。某端缺实现时，该端必须输出「本端暂不支持」，
  **不允许静默退化成一条发给模型的消息**。
- **`Gate` 承载运行时门控**：`BuddyCanonical` 屏蔽 `/new`（绕开
  `send_to_session` 的归属与 `ReportToBuddy` 回报链），`Surface` 过滤端能力。

## 3. 自定义命令（`commands/*.md`）

对齐原版 `command-center-custom`：

```
{workspace}/.cofellow/commands/*.md   项目级（worktree 先于项目主目录）
~/.cofellow/commands/*.md             用户级
```

文件名即命令名（`review.md` → `/review`），frontmatter 支持：

```markdown
---
description: 审查暂存的改动
argument-hint: "[focus]"
---
请审查 `git diff --cached` 的内容，$ARGUMENTS
```

- 正文是提示词模板，`$ARGUMENTS` 被用户参数替换；没有占位符时
  参数以 `Arguments: …` 附在正文后。
- 没有 `description` 时取正文第一行，补全列表不会出现空说明。
- **内置命令名是保留字**：`new.md`、`help.md` 之类会被忽略，
  避免本地动作被悄悄改成提示词。
- YAML 写坏时回退为「整份内容作正文」，命令仍然可见可点，
  用户在菜单里看得到才知道要去修文件。

## 4. 各端的接线

| 端 | 文件 | 做法 |
| --- | --- | --- |
| 桌面 | `internal/ui/composer_menu.go` | `builtinSlashCommands` 由 `command.Available(Gate{Surface: desktop})` 投影；执行在 `resolveSlashPrompt` |
| CLI | `cmd/cli/main.go` | `/help` 直接调 `command.Help`；别名经 `command.Parse` 归一；未知但目录声明过的命令给出「本端暂不支持」 |
| Web | `internal/webapi/handlers_capabilities.go` | `/api/commands` 合并 builtin + custom + plugin，带 `source` 字段 |

桌面端新增了 `/help`、`/init`、`/skill`、`/effort`、`/mode`：
- `/help [cmd]` 把目录渲染进状态栏与提示；
- `/init` 展开为「检查工作区并创建或更新根目录 AGENTS.md」的提示词；
- `/skill <name> [task]` 与 `/ + 技能名` 共用同一展开模板（`skillExpansionPrompt`）。

CLI 新增了 `/stop`、`/clear`、`/compact`（此前只有桌面端有）。

## 5. 不变量与测试

`internal/command/catalog_test.go`：

| 测试 | 钉住的不变量 |
| --- | --- |
| `TestCatalog_NoDuplicateNames` | 命令名与别名全局唯一 |
| `TestCatalog_EveryEntryHasUsageAndSummary` | 每条命令都能被 `/help` 描述 |
| `TestParse_Cases` | 别名折叠、大小写、参数切分 |
| `TestAvailable_BuddyCanonicalHidesNew` | 伙伴主会话屏蔽 `/new` |
| `TestHiddenEntriesAreExecutableButNotListed` | 隐藏命令可执行但不展示 |
| `TestNames_MatchesAvailableOrder` | 名字列表与条目列表同源同序 |

`internal/command/custom_test.go` 覆盖 frontmatter、优先级、保留字、
坏文件回退与 `$ARGUMENTS` 展开。

`internal/ui/composer_command_test.go`：

- `TestBuiltinSlashCommands_DerivedFromCatalog`：菜单与目录一一对应（防止塞回手写名单）；
- `TestBuiltinSlashCommands_EveryEntryDispatches`：**目录声明的每条命令都必须有执行分支**
  ——这是最容易出现的退化。

`cmd/cli/main_test.go`：CLI 端每条命令都有处理路径，且桌面专属命令不进 CLI 的 `/help`。

## 6. 已知差异（有意为之）

| 命令 | 原版 ZCode | CoFellow | 原因 |
| --- | --- | --- | --- |
| `/clear` | `/new` 的别名 | 原地清空上下文 | 对齐 Cindy；`/new` 单独存在 |
| `/effort` | 独立的档位选择器 | 打开模型菜单（与模型同屏） | 桌面端没有独立档位面板 |
| `/mode` | 独立权限模式选择器 | 打开「行为与工具」设置 | 同上 |
| `/goal` `/rewind` `/expert` `/dwf` `/workflow` | 有 | **未收录** | 对应能力（goal、checkpoint 回滚、dynamic workflow）尚未实现，不写进目录以免 `/help` 承诺做不到的事 |

## 7. 后续

按调研结论的后续两级：

1. **CLI 子命令结构**：`cofellow tui|-p|-c|--resume|doctor|skills|plugins|commands|version|help`
   （对齐原版 `run.ts` 的分发），替换现在只有一个 `main()` 的形态。
2. **TUI**：参考 PiG 的自研渲染器路线（`tui/` 6.6 万行，不用 Bubbletea），
   而不是本仓库旧文档 `docs/status/tui-cli-spec.md` 里的 Bubbletea 方案。

那份旧文档的 Bubbletea 选型已过时，且引用的是被 `service.Subscribe` 取代的
`Seat.ExecuteTurn`/`types.SeqSink` 注入方式；真要做 TUI 时应先重写该规范。
