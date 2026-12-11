# Composer 触发规则（`/` `@` `$` `#`）

> 状态：2026-11-30 落地于桌面端 `internal/ui`。参照原版 ZCode 的
> `packages/ui/src/lib/promptInputTriggers.ts`，按 CoFellow 的单 token 发送语义做了收窄。
> 本文只描述**当前桌面实现**与已知限制。Web 端后续会舍弃，不再投入；
> 移动端待补清单见 [mobile-composer-trigger-todos.md](../status/mobile-composer-trigger-todos.md)。

## 1. 触发符与面板

| 触发符 | 面板 | 分组 | 选中结果 |
| --- | --- | --- | --- |
| `/` | 命令 + 技能 | 命令 → 技能 | app 命令选中即执行；插件命令/技能插入 `/name ` |
| `$`、`¥`、`￥` | 技能 | 技能 | 插入 `$name `，发送时展开技能正文 |
| `@` | 文件/文件夹 + 对话 | 文件与文件夹 → 对话 | 文件插入 `@path `；文件夹补末尾 `/`；会话插入 `#<sessionID> ` |
| `#` | 对话 | 对话 | 插入 `#<sessionID> `（会话引用） |

`$`、`#`、`¥`、`￥` 同时也是 token 终止符：出现在 query 中会结束当前 token。
输入框与消息气泡的配色：`@` 蓝、`/` 与 `$` 紫、`#` 青；`#` 只在 canonical
`#sess_…` / `#session_…` 时上色，避免把 Markdown 标题误染成会话。

## 2. 边界规则

### 2.1 `/` 与 `$`（会执行/展开的入口）

- `/`、`$`、`¥`、`￥` 必须是整段输入的**第一个非空白 rune**。
- 允许前导空格与换行：`"  /rev"`、`"\n\n$review"` 都能触发。
- 不支持句子中间：`"hello /review"`、`"hello $review"` 不触发，也不会被上色。
  发送侧同样只处理第一个 field，两边保持一致。
- 光标必须严格在触发符之后；光标停在触发符前面不打开面板。
- query 内再出现 `/ @ $ # ¥ ￥` 时 token 失效（`/foo@bar`、`$a$b` 不触发）。

### 2.2 `@`

- 前置边界：行首、空白、汉字、中文标点或全角符号区段
  （`\u3000-\u303f`、`\uff00-\uffef`）。
- 汉字紧邻 `@` 且 query 呈域名形态（中间含 `.`，等价原版 `\S\.\S`）时不触发：
  `看看@main.go` 不触发；`看看@main`、`看看，@main.go` 正常触发。
- `foo@bar.com` 这类邮箱不触发（`@` 前不是合法边界）。
- token 内的 `/` 属于路径：`@pkg/util.go` 正常搜索与插入。
- 其他触发符 `@ $ # ¥ ￥` 会截断 token。

### 2.3 `#`

- 前置边界：行首或空白后；不放到汉字紧邻（与原版通用触发规则一致）。
- 是引用而不是命令，可以出现在正文任意空白之后，不要求首个 token。
- query 内出现其他触发符时 token 失效。

输入框菜单、上色扫描（`composerTokens`）与发送侧附件解析（`mentionPaths`）共用
`composerTokenAt` / `composerMentionBoundary` 的同一套边界，禁止只改其中一处。

## 3. 补全写回

`composerTokenTailLength` 移植原版的 tail 规则：

- query 为空：只替换触发符本身，**不吞光标后的正文**。
  例：在 `hello` 前敲 `/`，选 `/new` 得到 `/new hello`。
- query 非空：只删除候选值尚未输入、且与光标后文本前缀能对上的那一小段。
  例：`/go|al` 选 `/goal` 吃掉 `al`；`/go|od bye` 选 `/goal` 保留 `od bye`。
- 选中后插入候选 + 一个尾随空格，光标落在空格后。
- `$` 面板即使触发时敲的是 `¥` / `￥`，插入统一归一为 ASCII `$`。

## 4. 菜单状态

- **分组**：`/` 固定「命令 → 技能」；`$` 只有「技能」；`@` 只有「文件与文件夹」；
  `#` 只有「对话」。分组标题只在组内有候选时渲染。
- **token 快照**：文本未变、光标仍在 token 内时复用上一次 query；方向键只移动光标，
  不按光标前缀重新过滤。光标离开 token 立即关闭。
- **签名关闭**：Esc / 点击外部按 `trigger:query` 记住关闭状态；换一个 token 或修改
  query 后签名变化，菜单可重新打开。
- **默认选中**：签名变化时按评分选全局最佳（名称前缀 < 子串 < 子序列；
  描述命中加 250 惩罚）。视觉分组顺序不因评分改变。
- **方向键**：`/`、`$` 到边界后 clamp；`@`、`#` 跨候选循环。零候选时方向键交还编辑器。
- **滚动跟随**：键盘把选中项移出可视区时，下一次渲染 `ScrollIntoView` 一次；
  用户手动滚动不会被每帧拉回。
- **中文 query**：不走子序列匹配（`型置` 不会命中 `模型设置`）。

## 5. 候选语义

### 5.1 `@` 文件与对话

- 索引来自 `search.ListWorkspaceEntries`，跳过依赖/版本库目录与隐藏目录。
- 空 query 时文件优先、文件夹随后；有 query 时按路径/基名评分，同分文件优先。
- 文件夹只作为**引用**插入（`@src/`），发送时不会被当作附件读取；
  模型可以通过文件工具继续查看目录。文件仍会读取正文作为附件。
- 「对话」分组对齐原版 `CONTEXT_GROUP_ORDER`（files → sessions），只列**当前工作区**
  的会话；跨工作区的引用留给 `#`（原版 `getSessionMentionWorkspaceScope` 的
  `@` 收窄、`#` 放宽）。选中后与 `#` 面板一样插入 canonical `#<sessionID> `。

### 5.2 `$` 技能

- 候选与 `/` 面板的技能组同源（`SkillCatalog` 中未停用的技能）。
- 发送时 `resolveSlashPrompt` 把首个 field 的 `$name`（含 `¥`/`￥` 别名）展开为技能正文；
  找不到技能就按普通文本发送，不会误当插件命令。

### 5.3 `#` 会话引用

- 候选来自 `SessionStore.ListSessions()`，排除当前会话，按更新时间倒序，最多 20 条。
- 输入框插入 `#<sessionID>`，面板显示标题、项目目录与相对时间。
- 引用**不会自动展开**：轮次开始时内核从用户输入提取 `#sess_…`，注入一条
  synthetic 提醒（对齐原版 `referenced_session_context`），告诉模型需要时调用
  `ReadSession`（`view=summary|messages`，offset 分页，默认 50 条、最多 200 条）。
  该工具只在根会话注册，子代理被 `blockedChildTools` 剔除。
- `@` 面板的「对话」分组复用同一套候选与插入格式，范围收窄到当前工作区。

### 5.4 app 命令

`/new`、`/model`、`/settings`、`/skills`、`/stop`、`/side`、`/btw`、`/clear`、`/compact` 标记为 `AppCommand`：

- 选中即执行本地动作，从输入框移除 `/xxx`，不插入文本、不发送模型请求。
- 选中后不把焦点抢回主输入框，避免 `/side` 打开的辅助对话被反抢焦点。
- 手动输入 `/new` 后直接按 Enter（面板仍开着）也走选中即执行。
- 伙伴主会话（canonical）里 `/new` 不展示，手输也拒绝：任务必须由伙伴用
  `send_to_session` 开，才会带上归属与 `ReportToBuddy` 回报。
- 移动端已对齐 `/clear`、`/compact`：webapi 提供 `POST /api/sessions/{id}/clear`
  与 `/compact`，手机端负责确认/进度/结果；手输本机命令在发送侧解析，
  未知名称仍按普通文本/插件命令交给服务端展开。

## 6. 已知限制：含空格的路径

> 决策：2026-11-30 确认**本轮不修改** mention 载体，后续单独立项。

当前 `@` 提及以裸文本 `@相对路径` 表示，token 在空白处结束。因此：

- 选中 `my notes.md` 后会得到 `@my notes.md `；
- 下一帧 token 只认 `@my`，高亮只覆盖 `@my`；
- 发送时 `mentionPaths` 也只解析出 `my`，附件读取失败并被静默跳过（原始文本仍保留）。

后续可选方案（未拍板）：

1. **引号形式** `@"my notes.md"`：改动最小，需要 tokenizer、上色、附件解析三处支持引号；
2. **原版 Markdown 载体** `[my notes.md](my notes.md)`：与 ZCode 一致，但会牵动
   输入框观感、消息气泡、复制、草稿与恢复兼容，工作量明显更大。

在方案落地前，含空格路径只能通过「+」菜单添加为附件，或用 shell 引用后手动补全。

## 7. 跨端

- 桌面端：本文规则，已实现。
- Web：`web/src/features/ChatInput/index.tsx` 仍是另一套规则；**后续会舍弃，不再投入**。
- 移动端：已接入 `/ @ $ #` 触发、分组面板与发送侧展开；本机命令在发送侧解析，
  `/clear`、`/compact` 走 webapi 接口。剩余差异见
  [mobile-composer-trigger-todos.md](../status/mobile-composer-trigger-todos.md)。

## 8. 测试

- `internal/ui/composer_trigger_test.go`：边界、中文、邮箱保护、tail、评分、索引、
  零候选方向键、Esc 签名、光标快照、写回不吞正文。
- `internal/ui/composer_menu_test.go`：文件夹候选、分组、`$`/`#` 选择与展开、
  app 命令选中即执行。
- `internal/ui/composer_highlight_test.go`：上色与菜单边界一致。
- `internal/ui/p1_chat_test.go`：`mentionPaths` 与附件解析边界。
- `internal/tools/search/filelist_test.go`：文件/文件夹索引与中文 query。
