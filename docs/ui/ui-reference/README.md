# 原版 UI 布局参考（供 Go/mygo 复刻）

> 目标读者：在 `apps/zcode-go` 用纯 Go + mygo 原生框架重写 GUI 的实现会话。
> 这里的「原版」指 React + Tailwind 的 `packages/ui` / `packages/desktop` / `packages/web` 当前检出源码。
> 每份文档都是「可实现规格」：尺寸、层级、状态、交互、源码行号引用齐全；不确定的写「未确认」，不做臆测。

## 阅读顺序

| 顺序 | 文档 | 内容 | 复刻优先级 |
| :--: | --- | --- | :--: |
| 0 | [00-design-tokens.md](00-design-tokens.md) | 颜色/字号/间距/圆角/阴影/动效/断点/工作区 CSS 变量 + Go 常量结构 | **P0** |
| 1 | [01-app-shell.md](01-app-shell.md) | 窗口壳、标题栏/浮层、侧栏与主区分栏、Header、终端/Side Pane 槽位、拖拽与自动折叠 | **P0** |
| 2 | [02-sidebar.md](02-sidebar.md) | 左侧项目树/任务列表/分组/文件树/底部区 | **P0** |
| 3 | [03-conversation.md](03-conversation.md) | 会话时间线、消息行、工具卡、状态面板、阻塞交互卡、滚动/虚拟化 | **P0** |
| 4 | [04-composer.md](04-composer.md) | 输入卡、工具栏、模型/模式/思考菜单、@// 面板、附件/语音、队列 | **P0** |
| 5 | [05-side-pane.md](05-side-pane.md) | 右侧 tab 条 + 预览/Diff/Git/终端/浏览器/计划/子代理等面板 | **P0**(外壳+预览) / P1(其余) |
| 6 | [06-settings.md](06-settings.md) | 设置页外壳、导航、SettingsRow/卡片契约、23 个分区 | **P0**(外壳+General/Appearance) / P1 |
| 7 | [07-dialogs-overlays.md](07-dialogs-overlays.md) | 弹窗基础契约、确认/权限/问答卡、命令面板、覆盖层 | **P0**(契约+确认+命令面板) / P1 |
| 8 | [08-web-mobile.md](08-web-mobile.md) | 手机远控 Web（单列 + 抽屉 + 移动 composer） | P1 |
| 9 | [09-automations-plugin-store.md](09-automations-plugin-store.md) | Automations 主视图 + 插件商店主视图 | P1 |
| 10 | [10-go-roadmap.md](../../archive/go-roadmap-2026-11.md) | Go/mygo 现状差距、实施顺序、验证清单 | — |
| 11 | [11-ui-library.md](11-ui-library.md) | Lobe MyGo 组件库评估：能覆盖什么、缺什么、如何接入 + ai-logo | **先读** |
| 12 | [12-go-composer-layout-spec.md](12-go-composer-layout-spec.md) | Go 原生输入区的视觉契约：层级、圆角、间距、状态与验收 | **实现前必读** |
| 13 | [13-composer-model-switch.md](13-composer-model-switch.md) | 模型触发器/合并面板/思考强度滑杆/管理入口的触发动作与写入语义 | **P0**(改造依据) |
| 14 | [14-composer-mode-plan-switch.md](14-composer-mode-plan-switch.md) | 权限模式触发器/面板/Plan marker/完全访问确认/模式热键 | **P0**(改造依据) |
| 15 | [15-composer-context-usage.md](15-composer-context-usage.md) | 上下文容量圆环触发器/悬浮面板/分段进度/额度段 | **P0**(改造依据) |

### 12 与 13–15 的关系

| 文档 | 描述对象 |
| --- | --- |
| 12 | **Go 当前**输入区的视觉契约（当前实现长什么样、验收怎么量） |
| 13 / 14 / 15 | **React 原版**三个工具栏控件的触发动作、状态写入，以及 Go 与它的差异清单 |

两者不是同一条时间线上的同一份事实。12 §6/§7 记的段序（档位轨道在上、权限四选一）
就是 Go 现状；13/14/15 记的是原版段序（供应商→模型列表→滑杆、权限 3 选 1 + plan 独立勾选）。
**13–15 的改造落地后，必须回头同步改 12 的对应小节**，否则两份规格会互相矛盾。
各文档已在冲突处标注了交叉引用。

产品规则另见仓库根 `apps/zcode-go/docs/`：档位规则在 [../settings-spec.md](../../config/settings-spec.md) §7，
计划模式会话语义在 [../runtime-flow-spec.md](../../kernel/runtime-flow-spec.md) §4。

## 页面地图（原版全貌）

```
DesktopWindowFrame（窗口壳，平台 chrome）
├─ DesktopTopOverlay（左上浮层：侧栏开关/前进后退/新建任务/更新）
├─ WorkspaceShellLayout（唯一布局编排）
│  ├─ Sidebar 264px（默认=最小，可拖到容器 50%）
│  │   ├─ 导航区：新建任务 / 自动化 / 插件市场 …
│  │   ├─ 项目树 + 任务列表（两种视图：项目树 / 任务分组）
│  │   ├─ 文件树（展开时）
│  │   └─ WorkspaceSidebarFooter（用量/计划/日志导出/主题语言/头像）
│  └─ #content（min-w 320px，右/下 4px 外沿）
│     ├─ WorkspaceHeader 48px（工作区/任务标题、Git 分支、分享、终端/面板开关、窗控）
│     ├─ conversation-column（min 360px，面板开时默认 52%）
│     │   ├─ 会话区：多 pane 分屏 workbench（≤4 pane）
│     │   │   ├─ 时间线（唯一纵向滚动）：turn → user 气泡 / reasoning / 工具卡 / assistant 正文
│     │   │   ├─ 右上状态面板（绝对定位浮层，320px / mini 胶囊）
│     │   │   ├─ 左 rail turn navigator（≥864px）
│     │   │   └─ bottom dock（sticky）：横幅 → 队列 → 权限/问答卡 → composer → 建议提示
│     │   └─ 终端 frame（可选，30%，min 140 / max 50%）
│     └─ Side Pane（45%，min 240px；tab 条 48px + 内容区）
│         └─ 26 类 tab：new-tab / code-viewer / diff / git / terminal / browser /
│            plan-detail / subagent / selection-chat / workflow-* / trajectory /
│            treemap / whiteboard / devtools / bash-output / plugin-ui / extension-* …
├─ 主视图分支：chat / automations / plugin-store（只换 <main> 内容）
├─ Settings（kind:"settings" 占位 tab + absolute inset-0 z-10 覆盖层）
├─ 弹窗层：ConfirmDialog / 命令面板(Cmd+K) / 任务搜索(Cmd+G) / 会话查找(Cmd+F) /
│          迁移向导 / 远程连接 / 更新 / Bots / 分享 / 目录浏览器 / 图片标注
└─ 手机远控 Web：home（复用侧栏）+ chat（移动 header + 单列 + 抽屉），断点 767px
```

## 全局关键结论（跨页不变的事实）

- **窗口顶部没有工作区 tab 条**。`tabStore.workspaceTabs` 只是侧栏导航数据；唯一 tab 条在 Side Pane 顶部（48px）。
- **会话区没有自己的可见页头**：`ConversationHeader` 是 `sr-only` + 悬浮徽标；页面级 48px 顶栏是外壳的 `WorkspaceHeader`。
- **消息列与 composer 共用同一宽度公式**：草稿 `672px`；会话态 `<864px` 全宽、`≥864px` 容器−96px（上限 896）、`≥1280px` 容器−384px（上限 1152）。
- **唯一纵向滚动 owner 是会话时间线视口**；composer 是 dock 内 `sticky bottom-0`，不是 fixed。
- **面板/窗口几何**：侧栏 264px（min=默认，max 50%）；Side Pane 45%（min 240）；终端 30%（min 140/max 50%）；conversation min 360px；窗口外沿 4px（Windows 6px）；面板圆角 6/12px 随平台。
- **弹窗契约**：`rounded-2xl`、遮罩 `bg-black/60`、宽度档 448/512/576/672/896/1024；会话内权限/问答是 dock 里的**非模态卡**，不是遮罩弹窗。
- **字体体系**：`--ui-font-size`（默认 14px）驱动 `text-ui-*`；代码/终端字号独立；禁止自定义 px 字号（详见 00）。
- **侧栏自身无背景色**，露出窗口根背景；面板才有 `bg-background + border-[0.5px] + shadow-xs`。

## 已确定的技术决策（2026-11-17）

- **组件库**：采用 `github.com/lobehub/lobe-mygo` 作为通用控件层（pin commit），`github.com/yldm-tech/ai-logo/mygo` 作为 provider/model 图标；已用本机 mygo v0.9.2 实测编译通过。
- **视觉**：使用 **Lobe 默认 token**（`theme.Apply(c)`），不再逐项复刻 Zai 色板；`00-design-tokens.md` 保留为原版布局/状态色参考。
- **侧栏**：264px ↔ 完全隐藏（`layout.DraggablePanel` Left 或自研 split），不采用 Lobe `DraggableSideNav` 的 64px rail。
- **聊天专用组件**：在 `internal/ui` 内用 Lobe 原语自研组合（ChatTimeline/MessageRow/ToolCallCard/ComposerShell/TabStrip/Diff/FileTree），不 fork 上游。
- **窗口顶部**：保留原版结构，无工作区 tab 条；48px `WorkspaceHeader` 留在会话列内。
- **输入区视觉**：主输入卡只保留一层表面；工具触发器默认透明；浮层使用统一的紧凑菜单皮肤。完整规则见 [12-go-composer-layout-spec.md](12-go-composer-layout-spec.md)。

详见 [11-ui-library.md](11-ui-library.md)。

## 文档约定

- 引用格式 `path:line`，指向当前检出源码；规格（`docs/ui/*.md`、`DESIGN.md`）与源码冲突时以源码为准，并在该节标注「源码为准的冲突」。
- 线框图为 ASCII，px/比例直接标注；区域表统一列：尺寸/约束、布局、背景/边框/圆角、滚动、源码。
- 「mygo 复刻建议」小节给出可直接落地的组件划分；其中 mygo API 名已与 `~/VSCode/mygo/ui/api_gen.go` 核对过的写实名，未核对的标「未确认」。
- 「未确认项」是留给实现侧实测的清单（Radix 碰撞后实际位置、容器断点具体值、mygo 行为等）。

## 单机版裁剪建议（按用户要求）

以下内容文档中有完整描述，但在**单机（无账号/无远程）版本**列为 P2，暂不实现：

- 登录/欢迎页账号态、OAuth 头像、Coding Plan 计费/配额/升级入口（07 §5.6、06 usage/coding-plan 相关行）
- 分享（ConversationShare*）、分享管理（06 shares）、数据同步/迁移（06 dataSync、07 迁移向导）
- 远程设备/远程连接向导/SSH/RemoteProjectPicker（06 remoteDevices、07 §5.9）
- 手机远控 Web 的鉴权与连接链路（08 只保留布局，连接链路 P2）

保留实现：本地工作区、任务/会话、工具卡、composer、side pane、设置（General/Appearance/模型/Agent 能力）、确认弹窗、命令面板、Automations。
