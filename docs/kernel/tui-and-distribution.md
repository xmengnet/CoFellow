# 终端客户端：TUI 架构与分发

> 日期：2026-12-07 ｜ 状态：**M0 + M1 + M2 已完成**（M3 未排期） ｜ 范围：`cmd/cli`、`internal/tui`
> 本文取代并作废 [../status/tui-cli-spec.md](../status/tui-cli-spec.md)（2026-11-20 的 Bubbletea 方案）。
> 2026-12-09 复核：M2 交互浮层、补全、Markdown/diff 着色均已落地，`internal/tui` 新增
> `screen.go`/`terminal.go`/`width.go` 等文件，文档表格已同步。
>
> ✅ **2026-12-28 实测缺陷已修**：真实终端里曾出现状态栏文字被覆盖
> （`~/VSCode/CoFellow` 显示成 `~/VSCni h/CoFellow`）、输入内容不回显、光标错位。
> 根因是**渲染完从不把光标放回输入框**——字确实画在输入行了，但光标停在末行
> （状态栏），用户敲的字与输入法预编辑就写进了状态栏。
>
> 教训：单元测试覆盖的是组件与差量算法，**没有覆盖真实终端的光标/换行行为**，
> 所以「M1+M2 已完成」只代表功能面齐全，不代表可用。现在由 §4.5 的三条
> 不变量 + 对应测试守住，PTY 实测（输入/退格/中文/长输入）也纳入验收。

## 0. 三个概念不要混

| 概念 | 形态 | 现在有吗 |
| --- | --- | --- |
| 单次执行（one-shot） | `cofellow-cli -p "..."`，输出完退出 | ✅ |
| 行式 REPL | 循环读一行、打印一段 | ✅ |
| **TUI** | 全屏/内联渲染、状态化、面板、快捷键 | ✅（M1+M2，终端且非 `COFELLOW_NO_TUI` 时默认进入） |

`/` 斜杠命令不属于 TUI，三者都能有；命令的权威数据在
[slash-command-catalog.md](slash-command-catalog.md)（`internal/command`）。

## 1. 为什么不用现成的 Go TUI 库

Go 有 bubbletea / tview / tcell / gocui / termui / pterm，但**没有一个是
coding agent 级别的**。三个最像我们的项目都是自研渲染器：

| 项目 | 技术选型 |
| --- | --- |
| **PiG**（Pi 的 Go 移植） | `golang.org/x/term` + `charmbracelet/x/ansi` + terminfo，自研约 6.6 万行 |
| **原版 ZCode CLI** | OpenTUI（React 渲染到终端） |
| **Claude Code** | 自研 Ink fork（React reconciler + Yoga + 双缓冲） |

Bubbletea 在 agent 场景有三个硬伤：

1. **滚轮与终端原生文本选择互斥**：`MouseModeCellMotion` 一旦开启，
   拖选复制就失效；coding agent 用户天天要复制命令与代码。
2. **看不见 scrollback**：终端回滚区对应用不透明，无法做「折叠历史消息」
   「跳到上一个用户提问」。
3. **全量 `View()` 与流式 token 冲突**：每个字符触发整屏 Markdown 重解析。

## 2. 要抄 PiG 的什么：内联差量渲染

PiG 的核心不是 alt-screen，而是**内联流式渲染（inline flow）**：
新内容用 `\r\n` 追加，终端自然向上滚动，历史沉入**终端原生 scrollback**。
退出后仍可用滚轮/`Shift+PageUp` 翻阅，拖选也不受影响。

算法（`tui/tui.go` 的 `Render`，逐条对应）：

1. 宽/高变化 → 全量重绘（换行位置全变）；
2. 首帧 → 全量内联输出；
3. diff 上一帧与当前帧的**行数组**，得 `[firstChanged, lastChanged]`；
4. 只有删除 → 原地清除这些行；
5. `firstChanged` 在视口上方 → 全量重绘；
6. 否则光标移到 `firstChanged`，重写受影响的行。

配套的两个关键抽象：

```go
// 每个可渲染单元只负责「给定宽度，返回行数组」。
type Component interface {
    Render(width int) []string
    Invalidate()          // 标记下一帧需要重绘
}

// 终端抽象：把 ANSI 细节挡在渲染器之外，也便于测试用假终端。
type Terminal interface {
    Start(onInput func(string), onResize func()) error
    Stop()
    Write(string)
    Columns() int
    Rows() int
    HideCursor() / ShowCursor() / ClearLine() / ClearFromCursor()
}
```

**我们只抄这套骨架，不抄 6.6 万行**。编辑器、Markdown、图片等按需增量实现。

## 3. 分阶段

### M0：参数、信号、子命令（✅ 已完成）

| 能力 | 说明 |
| --- | --- |
| `--help` / `-h` | 打印帮助，斜杠命令部分直接读 `internal/command` |
| `--version` / `-v` | 版本 + Go/平台/CGO 信息 |
| `-p/--prompt <text>` | 单次执行 |
| `-c/--continue` | 恢复当前目录最近会话 |
| `--resume <id>` | 恢复指定会话 |
| `--no-color` | 禁用颜色；**重定向/管道时自动关闭** |
| 子命令 | `doctor` `skills` `commands` `version` |
| 未知选项 | **报错退出（码 2）**，绝不当作提示词 |
| Ctrl+C | 停止当前轮次但**不退出程序**，落盘 `interruptReason=cli-stop` |
| 超时 | 去掉整轮 180 秒硬超时；长任务保护交给内核的空闲超时 |

修复前 `cofellow-cli --help` 会把 `--help` 拼成提示词发给模型，
消耗一次 API 调用并得到模型编造的回答。

### M1：最小可用 TUI（✅ 已完成）

`internal/tui` 已落地（约 2000 行生产代码 + 同规模测试）：

| 文件 | 职责 | 状态 |
| --- | --- | --- |
| `width.go` | 显示宽度、截断、换行（CJK 认宽字符） | ✅ |
| `ansi.go` | SGR 生成/剥离、光标移动、同步更新 | ✅ |
| `terminal.go` | raw mode 驱动、按键解析 | ✅ |
| `screen.go` | 内联差量渲染（6 步算法） | ✅ |
| `component.go` | `Component` 接口、`Text`/`Container`/`StreamingText` | ✅ |
| `editor.go` | 多行编辑、光标、历史、Ctrl+W | ✅ |
| `blocks.go` | 工具卡、思考块、用户消息 | ✅ |
| `app.go` | 状态机、事件循环、状态栏、渲染组装 | ✅ |
| `cmd/cli/tui_bridge.go` | `TurnEvent` → 组件树（按 CallID 配对工具卡；交互事件 → 浮层） | ✅ |
| `cmd/cli/tui_mode.go` | TUI 模式启动与回落判定 | ✅ |
| `internal/tui/overlay.go` | 审批 / 提问 / 方案审批浮层 | ✅ M2 |
| `cmd/cli/tui_decide.go` | 浮层作答 → `service.Respond*` 翻译 | ✅ M2 |
| `internal/tui/completion.go` | `/` `$` `@` 补全浮层（复用 `internal/composer`） | ✅ M2 |
| `internal/tui/markdown.go` | 终端 Markdown 与 diff 着色 | ✅ M2 |
| `cmd/cli/tui_completer.go` | 补全候选来源（命令目录 / 技能 / 文件） | ✅ M2 |

**已交付的交互**：

| 按键 | 行为 |
| --- | --- |
| `Enter` | 提交（执行中拒绝，输入保留） |
| `Tab` / `Ctrl+J` | 插入换行（Tab 暂未接补全浮层） |
| `↑` / `↓` | 行内移动，到边界翻历史 |
| `←` / `→` / `Home` / `End` | 光标移动 |
| `Ctrl+C` | 执行中停止本轮；空闲时清空输入 |
| `Ctrl+D` | 空输入时退出；否则删除字符 |
| `Ctrl+O` | 展开/折叠工具卡与思考块 |
| `Ctrl+W` | 删除前一个词 |
| `Ctrl+L` | 清屏重绘 |
| `Esc` | 清空输入 |

**渲染特性**：内联差量（内容不变不写终端）、历史进终端 scrollback、
宽度变化全量重排、视口外改动触发重绘、非终端自动回落行式 REPL。

### M2 之一：交互浮层（✅）

审批、提问、方案审批改为浮层面板，**不再走行式提问**。

为什么必须做：TUI 把终端切到 raw mode 并自己接管渲染，行式提问
（`bufio` 读一行）会与输入事件流抢字节，画面直接错乱。浮层把
「等待作答」变成状态机的一种状态，渲染继续每帧跑，输入全部导向浮层。

| 浮层 | 选项 | 默认 | Esc |
| --- | --- | --- | --- |
| 权限审批 | 允许一次 / 本会话始终允许 / 拒绝 | **允许一次** | 拒绝 |
| 澄清提问 | 单选 / 多选（空格勾选）/ 开放题 | 第一项 | 跳过（空答案） |
| 方案审批 | 批准执行 / 驳回 | **批准执行** | 驳回 |

设计要点：

- 权限默认落在「允许一次」，「本会话始终允许」需要多按一次方向键——
  后者是本会话内持续放行的授权，不该一回车就生效。
- 未知风险等级照原样显示（宁可看到陌生词，也不静默当成「安全」）。
- 放弃作答一律按「拒绝 / 空答案」提交，绝不悄悄放行。
- 浮层是多轮的：多题逐题走完才提交，切题时记录上一题答案
  （切完再读会把当前题的 cursor 当成上一题的）。
- 浮层打开时输入框提示改成「请先回答上方的问题」，
  避免用户对着输入框打字却不知道要先作答。

### M2 其余项（✅ 全部完成）

**补全浮层**（`internal/tui/completion.go`）：

- `/` 命令、`$` 技能、`@` 文件三类，贴在输入框上方。
- 触发规则**不重写**：直接复用 `internal/composer.TokenAt`，
  桌面端 / Web / 手机端共用同一套边界语义。
- `/` 的候选来自 `internal/command` 权威目录，再叠加自定义命令
  `commands/*.md`——补全与 `/help`、桌面菜单同源。
- 候选过滤统一走 `MatchPrefix`（前缀优先于包含），只有一份排序实现。
- `@` 文件只做浅层扫描并跳过 `node_modules`/`vendor`/`dist` 等重目录：
  补全不是文件浏览器，递归整个仓库会明显卡顿。
- 补全打开时 `↑/↓` 与 `Tab/Enter` 优先给补全；**回车也是补全而不是提交**，
  否则用户选候选时回车会把半截命令 `/he` 发给模型。

**bracketed paste**（`terminal.go`）：

- 启动时发 `\x1b[?2004h`（DECSET 2004），退出时关闭；`ParseKeys` 把
  `\x1b[200~ … \x1b[201~` 解析成一个 `Key{Paste: …}`，整段插入。
- 没有它时多行粘贴会被当成多次回车，**每一行都触发一次提交**。
- 浮层打开时忽略粘贴（用户此刻在作答）。

**Markdown 与 diff 着色**（`internal/tui/markdown.go`）：

- 代码块（底色 + 语言角标，内容原样保留，不解析里面的 Markdown）、
  标题、列表、引用、行内代码、加粗/斜体。
- `inlineMarkdown` 的处理顺序是刻意的：先反引号（代码里的 `*` 不该变斜体），
  再 `**`（`**粗**` 若先按 `*` 拆会碎成星号）。
- diff 只认 `@@` / `+` / `-` / ` ` 四种前缀，`+++`/`---` 按文件头着灰色
  （不是增删行）。
- 工具卡展开时自动识别 diff 并着色；判定要求同时出现块头与增删行，
  避免把普通分隔线误判成 diff。

### M3（暂不排期）

会话树、多面板、鼠标区域化（滚轮滚动时临时关闭 mouse reporting
以保住终端原生拖选）、行内图片。

**明确不做**（终端表达不了或收益极低）：表格与嵌套引用渲染、
图片直显（除 M3 的行内图片）、富文本粘贴。

## 4. 可复用的既有资产

| 资产 | 用途 |
| --- | --- |
| `internal/command` | `/` 浮层的候选与 `/help` 文案 |
| `internal/composer` | `/ @ $` 触发符的纯字符串解析 |
| `internal/chat/model` | 消息片段模型（纯数据，不依赖 UI） |
| `internal/session` | 历史加载 |
| `service.Subscribe` / `SubscribeTurn` | 实时事件流 |
| `svc.RespondPermission` / `RespondQuestions` / `RespondPlanApproval` | 审批与提问 |

## 4.5 渲染不变量（2026-12-28 补）

内联渲染器有三条必须同时成立的不变量，缺一条就会「看起来能用但实际不可用」：

| 不变量 | 违反后的表现 | 守它的测试 |
| --- | --- | --- |
| **画完必须把光标放回输入框** | 敲的字与输入法预编辑写进状态栏（`~/VSCode/CoFellow` 变成 `~/VSCni h/CoFellow`），输入框看起来「不显示内容」 | `TestApp_Render_PositionsCursorInInput`、`TestScreen_RenderAt_PlacesCursor` |
| **每行不得超过终端宽度** | 终端硬折行后，渲染器的「上移 N 行」算错，整块界面错位 | `TestApp_Render_LongInputWraps`、`TestWrap_CJKHardBreak` |
| **ANSI 序列不得拆到两行** | 终端把后半截当普通字符打印（`\x1b[2m` → `\x1b[2` + `m`），屏幕上凭空多出字符 | `TestWrap_DoesNotSplitANSI` |

另外 `Screen.Size()` 必须**实时问终端**，不能返回上一帧缓存：首帧缓存还是
默认的 80x24，窄终端上第一屏就错位；resize 后也会有一帧用旧宽度。

还有一条**保留模式缓存**的不变量：子组件内容变了（流式追加、工具卡结算、
展开/折叠），必须同时把父容器标脏（`Container.MarkDirty`）。只标子组件的话
`Container.Render` 会直接返回上一帧缓存——表现为「流式输出不实时，要等整轮
结束才出现」「展开/折叠没反应」。用 `MarkDirty` 而不是 `Invalidate`：后者会
丢掉所有子组件的缓存，长对话里每来一个 token 就全量重渲染一次。

## 5. 分发：GUI 与 CLI 分开装

### 5.1 命名（方案 A）

| 二进制 | 路径 | 来源 | 依赖 |
| --- | --- | --- | --- |
| GUI | `/opt/cofellow/cofellow` | `make app` → mygo 打包 | GTK3 / WebKitGTK |
| CLI/TUI | `/usr/bin/cofellow-cli` | `make cli` → `dist/cofellow-cli` | **无**（纯静态 Go） |

GUI 不放进 PATH：它只由桌面条目 `/usr/share/applications/cofellow.desktop`
调用，从终端启动没有意义，也避免了两个 `cofellow` 抢 PATH 的问题。

### 5.2 现状

| 项 | GUI | CLI |
| --- | --- | --- |
| 打包脚本 | mygo 内置（deb/rpm/PKGBUILD/tar.gz） | ❌ **缺** |
| 已有产物 | `build/linux-amd64/` | 仅 `make cli` 出的裸二进制 |
| 安装位置 | `/opt/cofellow/` + desktop 条目 | — |

### 5.3 待办：`scripts/package-cli.sh`

仿照 `scripts/package-gateway.sh`（nfpm 一次产出 deb + Arch 包）：

```
包名      cofellow-cli
二进制    /usr/bin/cofellow-cli
Man 页    /usr/share/man/man1/cofellow-cli.1（由 --help 生成）
依赖      无
推荐依赖  git（Agent 的 Git 工具需要）
```

## 6. 构建与运行

### 6.1 最快路径

```bash
make cli          # 构建 → dist/cofellow-cli（18MB，纯静态）
make cli-run      # 构建并直接进入 TUI
make install-cli  # 装到 ~/.local/bin/cofellow-cli（无需 root）
```

`make install-cli` 装在 `~/.local/bin`，与 GUI 的 `/opt/cofellow/`
完全分开：卸载只需删一个文件，也不会和 GUI 抢 PATH 上的 `cofellow`。

### 6.2 直接 go build

```bash
CGO_ENABLED=0 go build -o /tmp/cofellow-cli ./cmd/cli
```

不需要任何 CGO 或系统库。`internal/tui` 只依赖标准库、
`golang.org/x/term`（raw mode 与尺寸）与 `github.com/mattn/go-runewidth`
（CJK 显示宽度），两者都是纯 Go。

### 6.3 运行时行为

| 场景 | 行为 |
| --- | --- |
| `cofellow-cli` | stdin/stdout 都是终端 → 进 TUI |
| `echo x \| cofellow-cli` | stdin 不是终端 → 回落行式 REPL |
| `cofellow-cli -p "..."` | 单次执行，输出干净（无横幅、无相位日志） |
| `cofellow-cli --help` | 本地输出，**不调用模型** |
| `COFELLOW_NO_TUI=1 cofellow-cli` | 强制走行式 REPL（排障用） |

`cli/web/remote/gateway` 这几个纯 Go 二进制统一由 `scripts/build.sh` 编译
（ldflags 只此一份，含 `-trimpath`、`buildinfo.Version` 与 `config.AppVersion`）。
`make cli` 只是它的薄包装。`build.sh` 会注入 `GATEWAY_URL`，但 CLI 不使用它，
所以对终端客户端无害；好处是不再为 CLI 维护第二份 ldflags。
GUI 用 `make app`，走 mygo，但复用同一套 ldflags（`build.sh --print-ldflags`），
版本号与包命名保持一致。

### 6.4 已知的构建注意

- 别用 `go build ./...` 产出的临时文件当产物：用 `make cli`（或直接
  `scripts/build.sh cli`），它会带上版本号（`--version` 显示 `dev` 说明没走注入）。
- `scripts/build.sh` 固定 `-o dist/cofellow-<name>`；直接 `go build ./cmd/cli`
  若忘了 `-o`，会在当前目录生成 `cli` 可执行文件，别当产物用。

## 7. 验证

```bash
# 构建与门禁
CGO_ENABLED=0 go build ./...
go vet ./cmd/cli/
go test ./cmd/cli/ ./internal/command/ ./test/arch/

# 手工验收
cofellow-cli --help          # 本地输出，不调模型
cofellow-cli --version
cofellow-cli doctor
cofellow-cli commands
cofellow-cli -p "1+1=?"      # 单次执行
cofellow-cli commands > /tmp/out.txt   # 应无 ANSI 转义
# Ctrl+C：一轮执行中按下 → 「本轮已中断」，程序继续
```

## 8. 与原版的差异

| 项 | 原版 ZCode | CoFellow |
| --- | --- | --- |
| 默认无参数 | 打开 TUI | 终端下进入 TUI（M1+M2 已落地）；管道/非终端回落行式 REPL |
| 子命令 | `tui` `doctor` `login` `logout` `commands` `plugins` `skills` `agent-server` `app-server` | `doctor` `skills` `commands` `version`（无登录体系，暂无 server） |
| Ctrl+C | `app.interrupt` | 相同语义，落盘 `cli-stop` |
