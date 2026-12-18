# 会话正文 Mermaid 图表纯 Go 原生渲染规范（路线 A）

> 日期：2026-11-23（2026-11-30 扩展多图表类型）｜ 范围：`apps/zcode-go`（单机版 GUI）与通用 Mermaid 渲染库 ｜ 状态：**已实现**（2026-12-18 引擎已抽离为独立模块 `github.com/xmengnet/go-mermaid`，仓库内不再保留 `pkg/mermaid`；当前依赖 v0.2.0，支持 30 种图类型）
>
> 关联文档：[math-rendering-spec.md](math-rendering-spec.md)（LaTeX 接入规范）、
> [message-stream-rendering-spec.md](message-stream-rendering-spec.md)（消息流呈现）、
> [03-conversation.md](ui-reference/03-conversation.md)

---

## 0. 摘要

**现状**：
当前 `apps/zcode-go` 的 Markdown 渲染器未注册 `Options.Code["mermaid"]` 回调，遇到 ````mermaid` 代码块时退化为普通等宽代码文本输出，无法呈现任何可视化图表。
对比 Web 端通过 npm 官方库动态执行渲染，桌面 Go 单机版缺少原生流程图排版引擎。

**目标（路线 A）**：
实现一个**纯 Go、零 CGO、零外部依赖、脱网可用、轻量高效**的 Mermaid 流程图解析与排版渲染引擎（现为独立模块 `github.com/xmengnet/go-mermaid`）。
1. 模块高度解耦独立，纯标准库实现，方便后续剥离为开源项目；
2. 输出标准 SVG 矢量图形，由 `mygo` 原生 `ui.MustParseSVG` / `ui.ParseSVG` 矢量渲染，清晰锐利；
3. 遵循与 LaTeX（untie）一致的设计哲学：支持流式等待、语法解析、分层布局、主题适配，以及语法不支持时的无感平滑回退（降级为代码视图）。

---

## 1. 语法支持范围（P0 核心子集）

AI 助手在对话中生成的 Mermaid 超过 80% 为流程图（Flowchart）。首期重点支持 Flowchart 完整核心语法：

### 1.1 图声明与方向
- `graph TD` / `graph TB`（从上到下 Top-Down）
- `graph LR`（从左到右 Left-Right）
- `graph BT`（从下到上 Bottom-Top）
- `graph RL`（从右到左 Right-Left）
- `flowchart TD` / `flowchart LR` 等同义声明

### 1.2 节点与形状
- 矩形：`A[文本]` 或 `A`
- 圆角矩形：`A(文本)`
- 胶囊/体育场：`A([文本])`
- 子程序/双竖线：`A[[文本]]`
- 菱形/决策：`A{文本}`
- 六角形：`A{{文本}}`
- 圆柱/数据库：`A[(文本)]`
- 圆形：`A((文本))`

### 1.3 子图与样式类
- 子图分组：`subgraph ID["标题"]` ... `end`，支持虚线圆角卡片背景与局部嵌套
- 内部方向忽略：容错并吸收 `direction TB` / `direction LR` 指令
- 样式定义：`classDef hot fill:#ffe0b2,stroke:#e65100,stroke-width:1px`
- 样式绑定：`class B,F,J hot` 或行内 `A:::hot`
- 智能对比度：在亮色填充背景下自动使用暗色文本保证清晰可读

### 1.4 连线与箭头
- 实线有向箭头：`A --> B`
- 实线无向线段：`A --- B`
- 虚线有向箭头：`A -.-> B`
- 粗线有向箭头：`A ==> B`
- 带文本连线：
  - `A -->|说明| B`
  - `A -- 说明 --> B`
  - `A -. 说明 .-> B`
  - `A == 说明 ==> B`

### 1.5 多节点链式声明与注释
- 链式连线：`A --> B --> C`
- 多节点分组：`A & B --> C & D`
- 注释行过滤：`%% 注释内容`
- 节点内换行与转义：`<br/>`、`\n`、特殊字符与 `#quot;` 等实体容错
- 嵌套 subgraph、`style` 节点内联样式、`linkStyle` 连线样式

### 1.6 其它图表类型（2026-11-30 新增）

`Render` 会先通过首个有效行判定图表类型，再分派到各自的解析器 / 排版器 / SVG 生成器：

| 类型 | 支持范围 |
| --- | --- |
| `sequenceDiagram` | participant/actor 与别名、7 种消息箭头、Note、激活条、autonumber、loop/alt/opt/par/critical/break/rect 分组、else/and/option 分支、box 分组 |
| `classDiagram` | 类体成员、`<<interface>>` 等注解、继承/实现/组合/聚合/关联/依赖、基数、关系标签、类便签、`direction` |
| `stateDiagram(-v2)` | `[*]` 起止伪状态、普通/复合状态、choice/fork/join、迁移标签、状态描述、便签 |
| `erDiagram` | 实体属性与 PK/FK/UK、实体关系、鸦爪基数记号、标识/非标识关系、关系标签 |
| `pie` | `showData`、`title`、扇区百分比、图例 |
| `gantt` | `dateFormat`/`axisFormat`、section、标签、`after` 依赖、时长、里程碑、`excludes weekends`、今日标线 |

v0.2.0 起引擎补齐了第二批图类型，当前共支持 30 种（完整矩阵见该库 README）：

`flowchart`/`graph`、`sequenceDiagram`、`classDiagram`、`stateDiagram(-v2)`、`erDiagram`、
`pie`、`gantt`、`gitGraph`、`mindmap`、`timeline`、`info`、`packet`、`treemap`、
`treeView-beta`、`swimlane-beta`、`requirementDiagram`、`kanban`、`sankey`、`radar-beta`、
`block-beta`、`journey`、`quadrantChart`、`venn-beta`、`ishikawa`、`cynefin-beta`、
`C4*`、`architecture`、`railroad-*`、`wardley-beta`、`xychart`。

仍未移植的类型返回 `ErrUnsupportedChartType`，由调用方降级为代码块。

---

## 2. 算法与渲染架构（`github.com/xmengnet/go-mermaid`）

架构划分为 4 个职责单一的子模块：

```
                ┌───────────────────────────────────┐
                │         Mermaid DSL 源码           │
                └─────────────────┬─────────────────┘
                                  │
                                  ▼
      1. parser/ (词法与语法分析，输出 Graph AST: Nodes & Edges)
                                  │
                                  ▼
      2. layout/ (Sugiyama 分层图论排版算法)
         - 拓扑去环 (Cycle Removal)
         - 最长路径分层 (Rank / Layer Assignment)
         - 跨层虚节点拆分 (Dummy Nodes Insertion)
         - 重心启发式层内排序 (Barycenter Ordering / Cross Minimization)
         - 几何坐标与外形计算 (Coordinate Assignment & Node Sizing)
         - 边平滑路径规划 (Edge Routing)
                                  │
                                  ▼
      3. svg/ (SVG 矢量代码生成器)
         - 自适应 ViewBox
         - 主题颜色（Dark/Light 自动适配）
         - 形状绘制、箭头 Marker、连线文本遮罩
                                  │
                                  ▼
      4. internal/ui/ (MyGo Markdown 回调适配与交互)
         - 流式生成检测 (b.Open 回退)
         - 双模切换选项卡 (图表预览 / 代码切换)
         - 语法失败平滑回退 DefaultCodeBlock
```

---

## 3. 错误处理与降级原则

1. **流式生成安全**：`if b.Open { markdown.DefaultCodeBlock(c, b); return }`。生成中一律保留高亮代码文本，防止流式过程频繁解析不完整语法引起闪烁或崩溃。
2. **未支持图表优雅降级**：若用户或模型输出的是引擎尚未移植的图表类型，解析器返回 `ErrUnsupportedChartType`，直接平滑降级为 `markdown.DefaultCodeBlock` 源码高亮，不给用户呈现突兀的红屏或空白。
3. **容错机制**：忽略无效的配置指令，尽可能提取节点间的逻辑联系；对于无法完全排版的孤立节点予以排版保底。

---

## 4. 视觉比例与交互优化（V2 增强）

1. **高度约束与双向平滑滚动**：
   - 默认将图表卡片视口高度限制在 `defaultMermaidMaxHeight = 360px` 内，防止多层长流程图过度占据聊天气泡高度；
   - 超过高度限制的图表在工具栏右侧展示「展开 / 收起」切换按钮，点击即在紧凑限高与全量展开间无缝切换；
   - 结合外层 `ui.Scroll(c).MaxHeight(360)` 与内层 `ui.ScrollHorizontal(c)`，实现超宽/超高图表的平滑双向滚动，图表始终水平居中呈现。
2. **长连线通道对齐与锯齿消除**：
   - 在 Sugiyama 坐标分配后增加 `alignDummyChains` 阶段，将跨越多个层级的虚拟通道节点强制对齐到同一直线通道，彻底解决各层宽度不均导致的锯齿折线问题；
   - 针对跨列转折与长通道边路由，引入共线连续线段压缩与三次平滑贝塞尔曲线（Cubic Bézier），转折圆润自然；
   - 优化回退边（Loopback Edge）三次贝塞尔曲线顶点与分支连线标签的定位算法，保证连线标签精准附着于曲线中心，杜绝孤立悬空与子图边界遮挡；
   - 更新 `<defs>` 箭头 Marker 为现代带倒角锐角箭头，节点字重升级为 500，视觉层次更加清爽。
