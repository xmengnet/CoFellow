# Git 图谱规格（桌面 + 手机）

> 状态：已实施（2026-11-30）
> 对齐对象：原版 ZCode `packages/ui/src/git-graph/` 与 `gitCliRepo.getCommitGraph`

## 1. 目标与边界

在 CoFellow 里复刻原版的「Git 图谱」：左列自绘泳道与节点，右列提交列表
（描述 / 日期 / 作者 / 短哈希），点击行展开详情，悬停高亮相关链路，滚到底自动翻页。

**不做**：Web 端（本次明确排除）；手机端的悬停（触摸设备没有 hover，只用点击选中）。

## 2. 分层与数据流

```text
pkg/gitgraph (内核层，不知道 HTTP 也不知道窗口)
  ├─ gitgraph.go   Load: git log → 解析 → Commit 列表 + hasMore
  ├─ layout.go     Layout: 泳道分配（分支配色 / merge 走向 / 窗口外截断）
  └─ pixels.go     Build: 逻辑坐标 → 像素点 + 三次贝塞尔控制点

表现层
  ├─ 桌面 internal/ui/git_graph.go      居中弹窗，ui.Path 自绘
  ├─ 手机 mobile/src/chat/graph.ts      同一套算法的 TS 移植（纯函数，vitest 覆盖）
  └─ 手机 mobile/src/chat/git-graph-sheet.tsx  react-native-svg 渲染

传输层
  └─ internal/webapi/handlers_git_graph.go  GET /api/git/graph（手机端读数据）
```

桌面端**不走 HTTP**：直接调 `pkg/gitgraph`，省一次序列化，也避免自己起服务连自己。
手机端靠 `/api/git/graph` 拿提交序列，布局在本地按屏幕行高算。

## 3. 取数：`git log` 的精确参数

```text
git -C <dir> log HEAD --branches --tags --remotes \
    --date-order --topo-order \
    --skip=<skip> --max-count=<max+1> \
    --format=%H%x00%P%x00%an%x00%at%x00%s%x00%D%x1e
```

几个必须踩准的点：

| 点 | 说明 |
| --- | --- |
| **不能用 `--all`** | 会把 `refs/zcode/checkpoints` 等内部 ref 拉进图里。必须显式列 `HEAD --branches --tags --remotes`。 |
| 取 `max+1` 条 | 多出的一条只用来判断 `hasMore`，不返回给表现层。 |
| 空仓库不算错误 | `does not have any commits yet` 等 stderr 归到空列表，表现为空态。 |
| `%D` 解析 | `HEAD -> main` 同时产出 head 与 branch 两个引用；`tag: v1.0` 是标签；`refs/remotes/*` 是远端分支。 |

15 秒超时兜住超大仓库/NFS 上的 `.git`。

## 4. 布局算法

与原版 `layoutAlgorithm.ts` 语义等价（`layout.go` 逐函数移植）：

- 每个提交是一个顶点，`parents` 指向下一行；
- 沿第一条父链一路向下画（`determineNormalPath`），遇到已在该分支上的父节点就停；
- merge 提交的第二父走 `determineMergePath`，连线到那条已存在的分支；
- **parent 不在本页窗口内时截断**，不能把线画到窗口底部；
- 配色槽位按「该分支结束行」复用，超过四档循环。

**确定性**：同一份输入永远得到同一份布局，所以分页追加时前面已画好的行不会跳位。

## 5. 渲染要点（踩过的坑）

| 坑 | 处理 |
| --- | --- |
| **`tk.Primary` 不能当泳道色** | 深色主题它是白色、浅色是近黑，主分支会画成白线/黑线并和背景糊在一起。改用 `Info / Purple / Success / Warning` 四档真实彩色。 |
| 节点与线端点必须同一坐标 | 都用 `graph.Style`，否则线头偏出圆心 1~2px。 |
| 节点别用描边 | 背景色描边会在圆内留一圈，节点变「甜甜圈」。改成先铺背景底盘再画实心圆。 |
| 线端点不要外扩 | 端点本就在圆心，节点底盘自然盖住线头；外扩会在链头/链尾露出一小截多余线头。 |
| 左侧泳道与右侧行对齐 | 两边都用 42px 行高，`TopPadding = rowHeight/2`，节点落在行中线。 |
| **别塞进右侧面板** | 面板默认 420px 装不下「泳道 + 四列」，描述会被压成省略号。原版就是居中弹窗（max-w-5xl），这里跟随。 |

## 6. 入口

| 端 | 入口 |
| --- | --- |
| 桌面 | ① Composer 分支菜单底部「Git 图谱」（对齐原版 GitBranchSwitcher）② 详情浮层「Git 工具 → Git 图谱」③ 右侧面板空态启动页「Git 图谱」 |
| 手机 | 会话标题栏右侧 Git 图谱图标（草稿态不显示：还没有工作区） |

## 7. 生命周期与并发

- **generation 失效**：关闭/重开、换目录都让 generation 前进，在途请求回包时对不上就丢弃，
  不会出现「关掉又弹出」或「旧仓库的提交覆盖新仓库」。
- **UI 线程派发**：后台 `git log` 完成后必须经 `app.dispatchUI` 回主线程（铁律 5）；
  手机端用 React state，天然在主线程。
- **滚动加载**：距底部 96px（手机 120px）触发下一页，`Loading` 未清零时不重复发。

## 8. 验证

| 层 | 测试 |
| --- | --- |
| 算法 | `pkg/gitgraph/gitgraph_test.go`：解析、线性历史、merge 双泳道、窗口外截断、确定性、像素几何 |
| 桌面 UI | `internal/ui/git_graph_test.go`：真实仓库加载、非仓库空态、关闭让在途失效、重开重置、翻页阈值、配色循环 |
| 桌面渲染 | `internal/ui/git_graph_snapshot_test.go`：无头 Tester 真画，断言标题/列头/提交主题/泳道饱和像素；深浅主题；点击展开与再次点击收起；Escape 关闭后能重开。产物 `/tmp/cofellow_git_graph.png` |
| 手机算法 | `mobile/src/chat/graph.test.ts`：与 Go 端用例一一对应（12 项） |
| 传输 | `internal/webapi/handlers_git_graph_test.go`：非仓库空态、方法校验、参数解析 |

性能（本仓库 180+ 提交实测）：`git log` 每页 3–4ms，布局 <60µs，5 条泳道。

## 9. 同步约定

`pkg/gitgraph/layout.go` 与 `mobile/src/chat/graph.ts` 是同一算法的两份实现
（Go 端桌面用，TS 端手机用；无法共享代码）。**改任何一边都必须同步另一边**，
否则同一仓库在两端画出的分叉/合流会不一致。两边的测试用例刻意一一对应，就是防这个。
