# CoFellow 文档索引

本目录按**领域**分类。新文档请放进对应子目录，不要在根目录新增散文件。

先读：[../AGENTS.md](../AGENTS.md)（开发规范与五条不变式）、
[status/PROGRESS.md](status/PROGRESS.md)（当前进度与已知差距）。

> **历史路径说明**：本仓库原为 ZCode 仓库的 `apps/zcode-go/` 子目录。
> 2026-11 及更早的文档里出现的 `apps/zcode-go/...`、`internal/web/...`、
> `cmd/mobile-*` 等路径是当时的目录形态，对应现在的仓库根、`internal/webapi`
> 与 `internal/webstatic`。这类历史表述不再逐篇改写，以当前代码为准。

---

## kernel/ — Agent 内核与编排

运行时主链、状态所有权、以及与原版 ZCode 的能力对齐清单。

| 文档 | 内容 |
| --- | --- |
| [runtime-flow-spec.md](kernel/runtime-flow-spec.md) | 工具事件、提问阻塞、工作区绑定的运行时主链 |
| [session-scope-migration-plan.md](kernel/session-scope-migration-plan.md) | **会话作用域迁移方案**：对齐原版 AgentRuntime 的 P0–P5 分步计划与验收 |
| [agent-orchestration-parity-spec.md](kernel/agent-orchestration-parity-spec.md) | **编排层追平总索引**：P0/P1/P2 差距、优先级与验收场景 |
| [kernel-ui-decoupling-spec.md](kernel/kernel-ui-decoupling-spec.md) | 内核与 UI 解耦：SessionSeat、service 层、多端 adapter |
| [p1-session-seat-steps.md](kernel/p1-session-seat-steps.md) | SessionSeat 分阶段实施步骤（S1–S5） |
| [context-compaction-spec.md](kernel/context-compaction-spec.md) | 上下文压缩：分层、模型摘要、reactive compact |
| [step-limit-and-turn-exit-spec.md](kernel/step-limit-and-turn-exit-spec.md) | 步数软限制（不再是硬停）与轮次退出原因落盘 |
| [automation-parity-spec.md](kernel/automation-parity-spec.md) | **自动化唯一进度索引**：cron 语义、run 台账、归档联动 |
| [gateway-multi-device-spec.md](kernel/gateway-multi-device-spec.md) | 多设备网关与远程链路 |
| [subagent-management-spec.md](kernel/subagent-management-spec.md) | 子代理并发分类、事件镜像、TaskOutput/TaskStop |
| [builtin-tools-discovery-spec.md](kernel/builtin-tools-discovery-spec.md) | 内置工具发现与元数据 |
| [tool-search-spec.md](kernel/tool-search-spec.md) | **工具搜索（按需加载）**：常驻/按需判定、ToolSearch、公告与提升、未提升调用拒绝 |
| [tool-artifacts-and-browser-spec.md](kernel/tool-artifacts-and-browser-spec.md) | 工具产物侧通道、视觉模型图片回灌、文字优先的 browser 工具 |
| [browser-backend-plan.md](kernel/browser-backend-plan.md) | **浏览器后端切换计划**：chromedp / mygo WebView 双后端、设置开关、与原版 IAB 对齐、Gen UI 共享 WebView 基础设施 |
| [cross-session-message-origin-spec.md](kernel/cross-session-message-origin-spec.md) | **跨会话消息来源**：消息级来源字段、wire-only 前缀、左对齐来源卡（已实施，三端） |
| [slash-command-catalog.md](kernel/slash-command-catalog.md) | **斜杠命令单一权威来源**：`internal/command` 目录、端能力（Surfaces）、自定义命令 `commands/*.md` 与三端接线 |
| [tui-and-distribution.md](kernel/tui-and-distribution.md) | **终端客户端**：为何不用现成 TUI 库、抄 PiG 的内联差量渲染、M0/M1 分阶段、GUI 与 CLI 分开分发 |
| [acp-adapter-spec.md](kernel/acp-adapter-spec.md) | **ACP 适配层**：CoFellow 作为 ACP Agent 被编辑器驱动，协议口径、事件投影、工具卡映射、权限桥、P0–P2 实施与测试策略 |

## knowledge/ — 知识库与资料库

用户导入资料的解析、分块、检索与 Agent 工具。与 `internal/memory` 的自动记忆相互独立。

| 文档 | 内容 |
| --- | --- |
| [knowledge-base-spec.md](knowledge/knowledge-base-spec.md) | **知识库总体规范**：数据模型、结构感知分块、FTS5 + RRF 检索、工具面、UI 设计语言与组件选型、P0–P3 路线与推进方式 |

## ui/ — 原生自绘 UI

桌面端界面规范、交互语义与渲染细节。`ui-reference/` 与 `web-ui/`
是原版 ZCode 的对照参考资料。

| 文档 | 内容 |
| --- | --- |
| [ui-shell-spec.md](ui/ui-shell-spec.md) | 外壳布局、侧栏、Side Pane、拖拽调宽 |
| [ui-shell-handoff.md](ui/ui-shell-handoff.md) | 外壳交接记录与踩过的坑 |
| [chat-usability-spec.md](ui/chat-usability-spec.md) | P1 聊天可用性：规则、状态所有者、验收场景 |
| [composer-trigger-rules.md](ui/composer-trigger-rules.md) | Composer `/ @ $ #` 触发边界、分组面板、补全写回与已知限制 |
| [message-stream-rendering-spec.md](ui/message-stream-rendering-spec.md) | 消息流与有序 parts 渲染 |
| [conversation-work-hierarchy-spec.md](ui/conversation-work-hierarchy-spec.md) | **对话过程三级折叠**：已工作 → 已执行 N 命令 → 单条摘要（对齐原版 4.0，已实施） |
| [ui-component-consolidation-spec.md](ui/ui-component-consolidation-spec.md) | 组件收口与复用 |
| [tool-output-and-diff-review-spec.md](ui/tool-output-and-diff-review-spec.md) | 工具输出与 Diff 审查卡片 |
| [sidebar-search-filter-spec.md](ui/sidebar-search-filter-spec.md) | 侧栏搜索与视图筛选 |
| [sidebar-task-groups-spec.md](ui/sidebar-task-groups-spec.md) | 任务分组与项目归属 |
| [svg-file-preview-spec.md](ui/svg-file-preview-spec.md) | Side Pane SVG 预览 |
| [html-preview-and-gen-ui-spec.md](ui/html-preview-and-gen-ui-spec.md) | **HTML 预览与 Gen UI / visualize 对齐**：原版链路、mygo WebView spike 结论、Phase 1–4 方案 |
| [preview-render-backends-spec.md](ui/preview-render-backends-spec.md) | **预览渲染后端与设置开关**：HTML artifacts / SVG / 浏览器三处 WebView 门控、默认值与回退 |
| [file-type-icons-spec.md](ui/file-type-icons-spec.md) | 文件类型图标：Material Icon Theme 子集、选图规则、尺寸与缓存 |
| [math-rendering-spec.md](ui/math-rendering-spec.md) | LaTeX 公式渲染 |
| [mermaid-rendering-spec.md](ui/mermaid-rendering-spec.md) | Mermaid 图表渲染 |
| [model-trajectory-spec.md](ui/model-trajectory-spec.md) | 调用轨迹侧栏：逐次模型调用、工具往返与实时刷新 |
| [git-graph-spec.md](ui/git-graph-spec.md) | Git 图谱：泳道布局、桌面弹窗与手机面板 |
| [voice-input-spec.md](ui/voice-input-spec.md) | 语音输入：模型用途标记、识别语言设置、mygo 麦克风采集与 OpenAI 兼容转写 |
| [brand-assets-and-mascot.md](ui/brand-assets-and-mascot.md) | 品牌图标、伙伴 mascot 与手机端图标资源规范 |

### ui-reference/ — 原版 ZCode 布局参考

从原版 Electron 应用逐屏拆出来的布局与交互事实，用于对照复刻；行号与文件路径会随原版漂移。

| 文档 | 内容 |
| --- | --- |
| [README.md](ui/ui-reference/README.md) | 索引与阅读顺序 |
| [00-design-tokens.md](ui/ui-reference/00-design-tokens.md) | 设计令牌与视觉基线 |
| [01-app-shell.md](ui/ui-reference/01-app-shell.md) | 桌面外壳（标题栏、分栏、拖拽调宽） |
| [02-sidebar.md](ui/ui-reference/02-sidebar.md) | 左侧工作区侧栏 |
| [03-conversation.md](ui/ui-reference/03-conversation.md) | 会话主视图 |
| [04-composer.md](ui/ui-reference/04-composer.md) | 输入区 |
| [05-side-pane.md](ui/ui-reference/05-side-pane.md) | 右侧面板 |
| [06-settings.md](ui/ui-reference/06-settings.md) | 设置页 |
| [07-dialogs-overlays.md](ui/ui-reference/07-dialogs-overlays.md) | 全局弹窗与覆盖层 |
| [08-web-mobile.md](ui/ui-reference/08-web-mobile.md) | 手机远控 Web UI |
| [09-automations-plugin-store.md](ui/ui-reference/09-automations-plugin-store.md) | 自动化与插件商店 |
| [11-ui-library.md](ui/ui-reference/11-ui-library.md) | Lobe MyGo 组件库评估与采用方案 |
| [12-go-composer-layout-spec.md](ui/ui-reference/12-go-composer-layout-spec.md) | 原生输入区布局规范 |
| [13-composer-model-switch.md](ui/ui-reference/13-composer-model-switch.md) | 输入区模型切换 |
| [14-composer-mode-plan-switch.md](ui/ui-reference/14-composer-mode-plan-switch.md) | 权限模式与计划模式 |
| [15-composer-context-usage.md](ui/ui-reference/15-composer-context-usage.md) | 上下文容量 |

### web-ui/ — Web 前端设计稿

| 文档 | 内容 |
| --- | --- |
| [00-design-system.md](ui/web-ui/00-design-system.md) | Web 设计系统与基础组件 |
| [01-chat-conversation.md](ui/web-ui/01-chat-conversation.md) | 会话页结构与交互 |
| [02-composer.md](ui/web-ui/02-composer.md) | 输入框与控制区 |

## web/ — Web 客户端与服务端 API

| 文档 | 内容 |
| --- | --- |
| [web-api-master-blueprint.md](web/web-api-master-blueprint.md) | Web API 总体蓝图 |
| [web-api-spec-and-progress.md](web/web-api-spec-and-progress.md) | API 契约与实施进度 |
| [web-ui-spec-and-progress.md](web/web-ui-spec-and-progress.md) | Web 前端规范与进度 |
| [web-sidebar-project-grouping-spec.md](web/web-sidebar-project-grouping-spec.md) | Web 侧栏项目分组 |
| [web-tools-spec.md](web/web-tools-spec.md) | 内置联网工具行为与配置 |

## plugin/ — 插件与 MCP

| 文档 | 内容 |
| --- | --- |
| [plugin-marketplace-arch-and-compat-spec.md](plugin/plugin-marketplace-arch-and-compat-spec.md) | 插件市场架构与生态兼容 |
| [workspace-plugin-scope-spec.md](plugin/workspace-plugin-scope-spec.md) | 项目级插件启停：全局安装 + 项目覆盖、存储与运行时语义 |
| [plugin-mcp-process-lifecycle-spec.md](plugin/plugin-mcp-process-lifecycle-spec.md) | MCP 子进程生命周期与空闲回收 |

## config/ — 配置与统计

| 文档 | 内容 |
| --- | --- |
| [settings-spec.md](config/settings-spec.md) | 设置页全部规则（权限档位、模型、外观等） |
| [usage-stats-spec.md](config/usage-stats-spec.md) | 使用统计口径与页面 |
| [usage-stats-implementation-plan.md](config/usage-stats-implementation-plan.md) | 使用统计实施拆解 |
| [model-catalog-spec.md](config/model-catalog-spec.md) | 内嵌模型能力目录：models.dev 快照、思考档位推断与刷新流程 |

## status/ — 进度、问题与过程记录

| 文档 | 内容 |
| --- | --- |
| [PROGRESS.md](status/PROGRESS.md) | **当前进度看板**（先读这个） |
| [layering-refactor-2026-11-29.md](status/layering-refactor-2026-11-29.md) | 目录分层重构：`webapi`/`webstatic` 拆分、手机端成层、`chat/model`+`chat/view` 抽出；含原生客户端落点与已知缺口 |
| [mobile-rn-2026-11-29.md](status/mobile-rn-2026-11-29.md) | **手机端 React Native 重写**（进行中）：舍弃 mygo、复用 HTTP/SSE 契约、里程碑与构建踩坑记录 |
| [mobile-composer-trigger-todos.md](status/mobile-composer-trigger-todos.md) | 移动端待补：`/ @ $ #` 触发、分组面板、文件/技能/会话数据源与发送侧展开 |
| [notify-and-memory-recall-fix-2026-11-28.md](status/notify-and-memory-recall-fix-2026-11-28.md) | 通知点击提到前台、记忆召回会话级去重与跨项目串味修复（含 Wayland 边界与回归清单） |
| [plugin-sidechat-worktree-plan-2026-11-27.md](status/plugin-sidechat-worktree-plan-2026-11-27.md) | 插件系统修复、`/side`/`/btw` 辅助侧栏对话与 Git Worktree 整改规划 |
| [known-issues-2026-11-19.md](status/known-issues-2026-11-19.md) | 2026-11-19 复查发现的缺陷与修复记录 |
| [review-composer-changes-2026-11-18.md](status/review-composer-changes-2026-11-18.md) | 输入栏改动评审（2026-11-18） |
| [zcode-import-onboarding-spec.md](status/zcode-import-onboarding-spec.md) | 原生 ZCode 数据导入与首启引导 |
| [buddy-assistant-spec.md](status/buddy-assistant-spec.md) | 伙伴（主助手）V2 对齐规范与实施进度（Phase 1–2 已落地） |
| [tui-cli-spec.md](status/tui-cli-spec.md) | ⚠️ 已作废（Bubbletea 选型过时）→ [tui-and-distribution.md](kernel/tui-and-distribution.md) |

## archive/ — 归档

已不再维护、仅供查阅的历史文档。

| 文档 | 内容 |
| --- | --- |
| [PROGRESS-MILESTONES.md](archive/PROGRESS-MILESTONES.md) | 原 ZCode 仓库根的 M1–M10 里程碑看板（与 status/PROGRESS.md 内容重叠） |
| [android-app-2026-11-28.md](archive/android-app-2026-11-28.md) | 早期 Android 原生 App 方案（已被 React Native 取代） |
| [mobile-native-2026-11-29.md](archive/mobile-native-2026-11-29.md) | mygo 自绘手机客户端（已被 React Native 取代） |
| [gateway-deployment-2026-11-27.md](archive/gateway-deployment-2026-11-27.md) | 网关部署实录（Nginx + TLS + systemd），域名与 IP 属作者环境 |
| [remote-control-gap-analysis-2026-11-27.md](archive/remote-control-gap-analysis-2026-11-27.md) | 远控能力差距分析（立项期） |
| [remote-control-implementation-plan-2026-11-27.md](archive/remote-control-implementation-plan-2026-11-27.md) | 远控实施计划（立项期，已落地） |
| [go-roadmap-2026-11.md](archive/go-roadmap-2026-11.md) | 立项期的 Go/mygo 复刻路线与差距盘点（已完成） |
| [mygo-refactor/](archive/mygo-refactor/README.md) | 立项期全景设计（7 篇），部分结论已被实现取代 |

---

## 维护约定

1. **新增文档进对应子目录**，并在此索引登记一行；不要放 docs/ 根目录。
2. 修改文档位置后跑 `node scripts/check-doc-links.mjs` 确认没有断链。
3. 文档正文里提到其他文档时用仓库相对路径（`docs/kernel/xxx.md`），
   与代码注释的引用方式保持一致。
4. 状态一旦变化（待实施 → 已完成），同步更新文档首行的「状态」与
   `status/PROGRESS.md`，不要只改一处。
