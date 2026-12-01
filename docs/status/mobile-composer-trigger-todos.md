# 移动端 Composer 触发规则待补清单

> 状态：2026-11-30 记录。桌面端已完成 `/`、`@`、`$`、`#` 触发、分组面板、
> 文件夹候选与 app 命令选中即执行；移动端（React Native，`mobile/`）基础触发
> 已于 2026-11-30 晚接入，剩余差异见下方更新与清单。
> 本清单只记录移动端需要补的内容，不包含 Web 端——Web 后续会舍弃，不再投入。
>
> **2026-11-30 晚更新（已落地）**：触发引擎（`mobile/src/chat/composer-trigger.ts`）、
> 候选构建、四类面板、app 命令选中即执行、发送侧技能展开与 `@` 文件读取、
> `/api/workspace/files` 与 `/api/commands`、气泡高亮与输入框上方彩色 token 胶囊。
> 输入框**内部**逐字高亮暂未做（RN TextInput 无富文本，overlay 需真机验证中文 IME）；
> `#` 会话引用只完成插入，模型读取会话正文的下游工具仍缺。
>
> **2026-12-01 更新**：移动端补上 `/clear`、`/compact`（webapi 新增
> `POST /api/sessions/{id}/clear` 与 `/compact`，手机端确认/进度/结果反馈；
> `/compact` 是 POST 启动任务 + GET 轮询，避开网关 15s 响应头超时）；
> 发送侧先解析本机命令，手输 `/clear` 不再被服务端当 app command 拒绝。
> 伙伴主会话里 `/new` 从菜单隐藏并在执行/发送两处拦截（任务必须由伙伴用
> `send_to_session` 开，才会带上归属与 ReportToBuddy 回报）。

## 1. 触发引擎

新增一个不依赖 UI 的 TS 模块（建议 `mobile/src/chat/composerTriggers.ts`），
逐条对齐桌面端 `internal/ui/composer_trigger.go`：

- 触发符：`/`、`@`、`$`、`#`，以及 `¥`、`￥` 归一为 `$`。
- `/`、`$` 只认**首个非空白 token**；允许前导空格/换行，不支持句子中间。
- `@` 允许行首/空白/汉字/中文标点前缀；汉字紧邻且 query 含中间点号时不触发
  （邮箱/域名保护）。
- `#` 只允许行首/空白后，可出现在正文任意位置。
- token 终止：空白或任一触发符；`@` 的 query 允许 `/`（路径）。
- 光标必须严格在触发符之后；光标在触发符前关闭面板。
- 补全写回实现 tail 规则：空 query 不吞后文；非空 query 只吃候选尚未输入且
  能对上的后缀。
- 评分：名称前缀 < 连续子串 < 子序列；中文 query 禁用子序列；描述命中 +250。
- 菜单状态：`trigger:query` 签名、token 快照、Esc 按签名关闭、默认选最佳项、
  `/`/`$` clamp、`@`/`#` 循环、零候选方向键透传。

桌面参考与行为示例见 [composer-trigger-rules.md](../ui/composer-trigger-rules.md)。

## 2. 面板 UI

- 通用分组面板：标题行 + 候选行 + 底部提示，限高滚动。
- 分组：
  - `/`：命令 → 技能；
  - `$`：技能；
  - `@`：文件与文件夹；
  - `#`：对话。
- 行内展示：图标、主文案、说明、右侧标签（`本地` / `插件` / `技能` / `文件夹`）。
- 键盘/点击选中；选中项变化时滚动到可见区域。
- 输入框高亮：`@` 蓝、`/`/`$` 紫、`#` 青；与触发边界同一套规则。
- `@` 文件夹显示 folder 图标，插入时补末尾 `/`。

## 3. 数据来源与 API

移动端目前 `mobile/src/api/client.ts` 只有 sessions/projects/models；
需要补：

| 能力 | 现有接口 | 移动端需要做的事 |
| --- | --- | --- |
| `/` 技能 | `GET /api/skills` | 增加 client 方法与技能类型 |
| `@` 文件/文件夹 | `GET /api/workspace/tree` 只有递归树 | 新增扁平搜索接口（建议 `GET /api/workspace/files?query=&limit=`，复用 `internal/tools/search` 的 `ListWorkspaceEntries`/`FilterWorkspaceEntries`），避免移动端拉整棵树 |
| `#` 会话 | `GET /api/sessions` | 已有；排除当前会话、按更新时间倒序、query 过滤 |
| `/` 内置命令 | 无 | 移动端本地维护 app 命令表；插件命令需要新增命令 catalog 接口或暂不展示 |
| 发送时技能展开 | 无 | 见第 4 节 |
| `@` 文件正文 | 仅桌面 UI 本地读文件 | 见第 4 节 |

## 4. 发送侧缺口

桌面端的 `/`、`$` 技能展开和 `@` 文件正文读取都发生在 `internal/ui`，移动端通过
webapi 提交时不会触发：

1. **技能展开**：把 `resolveSlashPrompt` 的技能/命令模板逻辑下沉到 webapi 或
   service 层，按首个 field 解析 `/name`、`$name`（含 `¥`/`￥`），找不到则保留原文。
2. **`@` 附件**：提交前由服务端按 `mentionPaths` 规则解析路径、读取文本/图片并
   组装成 `ModelMessageContent` 块；需要大小上限与工作区越界保护。
3. **`#` 会话引用**：内核目前没有 `ReadSession` 工具，模型只能看到 `#sess_...`。
   需要补会话读取工具，或在发送侧把被引用会话的摘要/正文作为上下文附件。
4. **app 命令**：`/new`、`/model`、`/settings`、`/skills`、`/stop`、`/clear`、
   `/compact` 在移动端映射到对应页面/动作；选中即执行，不插入文本、不发送请求。
   发送侧先解析本机命令，手输同样生效。`/side`、`/btw` 没有辅助会话，移动端不提供；
   伙伴主会话里 `/new` 隐藏并拒绝。

## 5. 交互与边界

- IME 组合期间不要按中间态拼音重算候选；提交后再刷新。
- 粘贴/程序预填不应触发首位 `、` → `/` 之类的输入纠正（桌面尚未做该别名，
  移动端也不要先做）。
- 含空格路径与桌面同样暂不支持；等桌面方案（引号或 Markdown 载体）拍板后一起补。
- `#` 插入的是 `#<sessionID>`，面板显示标题；不要在气泡里直接暴露长 ID 以外的新协议。

## 6. 测试清单

- 纯函数单测：边界、中文/邮箱保护、tail、评分、中文 query、快照、Esc 签名。
- 组件测试：四个面板分组、零候选、方向键 clamp/循环、文件夹图标与 `/` 后缀。
- 发送单测：`/name`、`$name`、`¥name` 展开；未知技能保留原文；`@` 文件/目录。
- 端到端：移动端连桌面宿主后，`@` 选文件、`$` 选技能、`/new` 新建任务、
  `#` 选会话四条最短路径。

## 7. 插件项目级启停（桌面已实现，移动端待接）

桌面端已按「全局安装 + 项目级启停覆盖」实现，详见
[workspace-plugin-scope-spec.md](../plugin/workspace-plugin-scope-spec.md)。

移动端接入时需要：

1. **API**：`GET /api/plugins/installed?scope=workspace&projectId=...`（或 `sessionId` /
   `workspacePath`）取项目视图；`POST /api/plugins/{id}/toggle` body 带
   `{"enabled":bool,"scope":"workspace",...}` 写项目覆盖。用户视图不传 scope。
2. **数据**：`plugins[]` 新增 `enabledSource`（`user` / `workspace`）；项目覆盖行显示
   「项目覆盖」与「恢复用户默认」。恢复默认走
   `POST /api/plugins/{id}/reset`（body 带 `scope=workspace` 与项目/会话定位参数）。
3. **设置入口**：移动端目前没有插件管理页；先决定移动端是否要完整插件页，
   还是只在任务视图提供「本项目插件启停」子页。
4. **安装边界**：安装/更新/卸载始终是本机级；移动端不要把 Scope 选择器放进市场。
5. **运行时限制**：与桌面相同，插件投影按当前绑定工作区；移动端同时跑多项目时
   需要先确认宿主侧 `SetWorkspaceFor` 的绑定语义。
