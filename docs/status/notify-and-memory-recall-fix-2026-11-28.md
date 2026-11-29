# 通知点击与记忆召回修复（2026-11-28）

修复用户报告的两个现象，并顺带解决它们牵出的三个关联缺陷。提交
`779ef8c`，合并入 main 为 `e020be1`。

---

## 一、点击桌面通知，应用没有反应

### 现象与根因

通知只在「应用不在前台」时才弹（`notify.Decide` 里 `Focused` 为真直接返回），
而此时窗口多半已最小化或收进托盘。点击回调
（`ChatApp.FocusSessionFromNotification`）却只调 `SelectSession` 改内部会话
指针，**从头到尾没有动过窗口**——函数注释写着「把窗口带到前台」，代码里
没有对应动作。

三个连带缺口：

| 缺口 | 后果 |
| --- | --- |
| `mygo.App.OnNotificationClick` 从未注册 | mygo 的 `byID` 是进程内 map；进程重启后通知中心里的残留通知点击时查不到对象，被 `system.go:51` 静默丢弃 |
| `TopicAutomation` 通知不带 SessionID | `ParseNotificationID` 得到空 SessionID，`FocusSessionFromNotification` 第一行就 return，定时任务通知点了必然无反应 |
| `App.OnDidBecomeActive` 只有 darwin/mobile 实现 | 挂在它上面的「回前台清空通知中心」在 Linux 上是死代码，点过的通知永远留在通知中心 |

### 修法

- `hostnotify.Mount(app, activate)` 接收宿主注入的激活函数，点击时先
  `Restore → Show → Focus` 再路由。宿主传的就是 `cmd/app/main.go` 里已有的
  `showMainWindow`（第二实例唤起用的同一份）。
- 点击统一走 **App 级** `OnNotificationClick`，不再给每条通知注册
  `OnClick`。两者都注册会让同一击触发两次激活；而 App 级还能兜住跨进程
  残留通知（per-notification 监听根本不会被调用）。
- `ParsedNotificationID` 增加 `Topic()`；自动化通知落到自动化列表页
  （`FocusAutomationFromNotification`，切 `ActiveTab = 2` 并退出编辑子态）。
- 清空通知中心改由 `win.OnFocus` 触发（全平台可用的焦点信号）。
  `OnDidBecomeActive` 仍保留（darwin/mobile 有实现），`ClearAll` 幂等，
  重复触发无害。

### 已知边界

- **Wayland 抢焦点**：`gtk_window_present` 在没有 compositor 授予 activation
  token 时可能只降级成 urgent 闪烁。mygo 只有 GDK startup-id（用于第二实例
  转发与 portal 热键），没有 `xdg_activation_v1`。X11 正常。当前修复的效果是
  「至少把窗口从最小化/托盘恢复出来并请求焦点」，满额抢焦点属于 mygo 层面
  的后续工作。

---

## 二、记忆每轮都提示获取，且会召回到别的会话

拆成三个独立问题，其中「同项目多任务共享记忆」是**设计如此**。

### 2.1 每轮重复召回（真 bug）

召回分支只有 `opts.Retriever != nil` 一个条件，全仓库没有任何会话级召回
状态。Selector 每轮都看到完整清单，于是反复选中同一批「明显相关」的文件。

原版 ZCode 同样每轮跑，但有 `MemoryRecallState{recalledPaths, 61440 字符预算}`，
且 selector prompt 明示「不要重复选」。我们补上了这个状态。

### 2.2 每次重建 system message 里的召回块（真 bug，连带缓存）

召回块拼进 system message，而 system message **不落盘**（`noteAdded` 只收
assistant/tool/steer），所以第二轮 `hasSystem` 又是 false、整段重新拼。
不同 query 选中不同记忆 → 提示词前缀每轮变化 → **整条对话的缓存每轮失效**。

这与用户之前关注的缓存率口径直接相关。

### 2.3 跨项目串味（真 bug）

`Runtime.Retriever` / `MemStore` 是进程级单例，`rebindMemoryClients` 把同一
指针推给所有每会话 runner；而 UI 在「有任意会话在跑」时跳过重绑
（`workspace_binding.go`），已有会话提交时 `ensureSessionForSubmitContent`
又直接 return。于是：

```
A 项目会话在跑 → 用户切到 B 项目会话（重绑被 busy 拦掉）
→ 在 B 里发消息（不重绑）→ 新建的 B runner 拿到上次绑定的 A 的 store
```

### 设计要点

| 决策 | 理由 |
| --- | --- |
| 去重发生在 **Selector 之前**（`RecallExcluding` 过滤候选清单） | 先选后滤会让 Selector 每轮选中同一批、过滤后得到空集，表现成「有记忆却永远召不到新的」 |
| **累积**而非替换召回块 | 模型不该忘掉已注入的记忆；且无新命中时逐字不变才能保住前缀缓存 |
| `SetMemory` 仅在检索器**真的变化**时清空状态 | `PrepareRunner` 会带着同一份检索器重复调用，无条件清空会让去重每轮失效 |
| 记忆客户端按**项目哈希**缓存（`memoryClientsFor`） | 同项目多会话共用一份（Selector 无状态，复用安全）；不同项目互不覆盖 |
| `NewSessionRunner` 用 `projectRootForSession` 查 `ProjectRoot` | 隔离键是**项目主目录**不是执行目录；worktree 会话必须回溯源仓库 |
| 索引在会话内只读一次并缓存 | 外部改写（Extraction/Dream）会让提示词中途变化，破坏缓存 |

### 顺带补上的缺失项

`MemoryStore.LoadIndexContent` 之前**零调用方**，`MEMORY.md` 索引从未注入，
与原版「每会话注入索引」的语义不符。现在 `FormattedIndexContent` 对齐原版
`index-content.ts`：剥 frontmatter/顶层 HTML 注释、200 行 / 25KB 截断并附
可解释警告。

索引与召回是两个层次：索引告诉模型**有哪些记忆**，召回替它**预先挑几条正文**，
两者都进系统提示词。

---

## 三、验证

新增三个测试文件，覆盖可观测语义而非实现细节：

| 文件 | 覆盖 |
| --- | --- |
| `internal/core/loop/recall_state_test.go` | 跨轮去重、无新命中时提示词**逐字不变**、`SetMemory` 清空、字符预算、`filterNew`、索引只读一次 |
| `internal/agent/memory_isolation_test.go` | 两项目会话绑定不同 retriever、worktree 回溯项目根、热更新不摘掉其它项目记忆、模型指纹变化触发重建 |
| `internal/memory/store/index_content_test.go` | 原样透传、剥离 frontmatter/注释、行数截断、格式化**确定性**、缺失文件为空 |

门禁：`go build ./...`、`go vet`、`go test ./...` 全通过；
`CGO_ENABLED=1 go test -race` 覆盖 loop / agent / notify / hostnotify / memory / ui
全部通过。

关键断言是 `TestTurnLoop_RecallKeepsPromptStableWithoutNewHits`——它直接比较
两轮的系统提示词字符串相等，这是「前缀缓存能命中」的机器可验证判据。

---

## 四、回归测试清单（手工）

1. 窗口最小化/收进托盘时等任务跑完 → 点通知：窗口恢复并跳到对应会话。
   （Wayland 可能只闪烁，见「已知边界」。）
2. 点完通知后，通知中心里那条消失。
3. 新会话首轮出现「已参考 N 条记忆」；后续轮次**只在真召回到新记忆时**出现。
4. 同一会话连续几轮，输入 token 缓存命中率明显上升。
5. A 项目任务在跑时切到 B 项目会话发消息，B 不应召回 A 的记忆。
