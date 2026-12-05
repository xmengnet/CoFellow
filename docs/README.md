# CoFellow 文档索引

本目录按**领域**分类。新文档请放进对应子目录，不要在根目录新增散文件。

先读：[../AGENTS.md](../AGENTS.md)（开发规范与五条不变式）、
[status/PROGRESS.md](status/PROGRESS.md)（当前进度与已知差距）。

---

## kernel/ — Agent 内核与编排

运行时主链、状态所有权、以及与原版 ZCode 的能力对齐清单。

| 文档 | 内容 |
| --- | --- |
| [runtime-flow-spec.md](kernel/runtime-flow-spec.md) | 工具事件、提问阻塞、工作区绑定的运行时主链 |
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
| [cross-session-message-origin-spec.md](kernel/cross-session-message-origin-spec.md) | **跨会话消息来源**：消息级来源字段、wire-only 前缀、左对齐来源卡（待实施） |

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
| [conversation-work-hierarchy-spec.md](ui/conversation-work-hierarchy-spec.md) | **对话过程三级折叠**：已工作 → 已执行 N 命令 → 单条摘要（对齐原版 4.0，待实施） |
| [ui-component-consolidation-spec.md](ui/ui-component-consolidation-spec.md) | 组件收口与复用 |
| [tool-output-and-diff-review-spec.md](ui/tool-output-and-diff-review-spec.md) | 工具输出与 Diff 审查卡片 |
| [sidebar-search-filter-spec.md](ui/sidebar-search-filter-spec.md) | 侧栏搜索与视图筛选 |
| [sidebar-task-groups-spec.md](ui/sidebar-task-groups-spec.md) | 任务分组与项目归属 |
| [svg-file-preview-spec.md](ui/svg-file-preview-spec.md) | Side Pane SVG 预览 |
| [file-type-icons-spec.md](ui/file-type-icons-spec.md) | 文件类型图标：Material Icon Theme 子集、选图规则、尺寸与缓存 |
| [math-rendering-spec.md](ui/math-rendering-spec.md) | LaTeX 公式渲染 |
| [mermaid-rendering-spec.md](ui/mermaid-rendering-spec.md) | Mermaid 图表渲染 |
| [model-trajectory-spec.md](ui/model-trajectory-spec.md) | 调用轨迹侧栏：逐次模型调用、工具往返与实时刷新 |
| [git-graph-spec.md](ui/git-graph-spec.md) | Git 图谱：泳道布局、桌面弹窗与手机面板 |
| [voice-input-spec.md](ui/voice-input-spec.md) | 语音输入：模型用途标记、识别语言设置、mygo 麦克风采集与 OpenAI 兼容转写 |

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

## status/ — 进度、问题与过程记录

| 文档 | 内容 |
| --- | --- |
| [PROGRESS.md](status/PROGRESS.md) | **当前进度看板**（先读这个） |
| [layering-refactor-2026-11-29.md](status/layering-refactor-2026-11-29.md) | 目录分层重构：`webapi`/`webstatic` 拆分、手机端成层、`chat/model`+`chat/view` 抽出；含原生客户端落点与已知缺口 |
| [mobile-rn-2026-11-29.md](status/mobile-rn-2026-11-29.md) | **手机端 React Native 重写**（进行中）：舍弃 mygo、复用 HTTP/SSE 契约、里程碑与构建踩坑记录 |
| [mobile-composer-trigger-todos.md](status/mobile-composer-trigger-todos.md) | 移动端待补：`/ @ $ #` 触发、分组面板、文件/技能/会话数据源与发送侧展开 |
| [mobile-native-2026-11-29.md](status/mobile-native-2026-11-29.md) | mygo 自绘手机客户端（**已被 RN 方案取代**）：连接/状态/渲染层与已知缺口 |
| [notify-and-memory-recall-fix-2026-11-28.md](status/notify-and-memory-recall-fix-2026-11-28.md) | 通知点击提到前台、记忆召回会话级去重与跨项目串味修复（含 Wayland 边界与回归清单） |
| [plugin-sidechat-worktree-plan-2026-11-27.md](status/plugin-sidechat-worktree-plan-2026-11-27.md) | 插件系统修复、`/side`/`/btw` 辅助侧栏对话与 Git Worktree 整改规划 |
| [known-issues-2026-11-19.md](status/known-issues-2026-11-19.md) | 2026-11-19 复查发现的缺陷与修复记录 |
| [review-composer-changes-2026-11-18.md](status/review-composer-changes-2026-11-18.md) | 输入栏改动评审（2026-11-18） |
| [zcode-import-onboarding-spec.md](status/zcode-import-onboarding-spec.md) | 原生 ZCode 数据导入与首启引导 |
| [buddy-assistant-spec.md](status/buddy-assistant-spec.md) | 伙伴（主助手）V2 对齐规范与实施进度（Phase 1–2 已落地） |
| [tui-cli-spec.md](status/tui-cli-spec.md) | TUI / CLI 交互规范 |

## learn/ — 上手材料

面向「Go 只懂语法、没做过 Agent」的读者，按阶段推进；行号会漂移，全部教 `grep` 定位。

| 文档 | 内容 |
| --- | --- |
| [README.md](learn/README.md) | **从这里开始**：十分钟跑通、三条路线、全仓地图、检查点 |
| [project-conventions.md](learn/project-conventions.md) | **项目规范**：代码放哪、Go 写法、Agent/UI/持久化约定、测试门禁、改动配方 |
| [learning-guide.md](learn/learning-guide.md) | **总纲**：六阶段路线、三种走法、全仓地图、进度打勾表 |
| [go-primer.md](learn/go-primer.md) | 阶段 0：读懂本仓库需要的 12 个 Go 语法点 + 三个易晕点 |
| [kernel-main-path.md](learn/kernel-main-path.md) | 阶段 2：状态机 → 数据契约 → 工具 → 执行循环（主干） |
| [kernel-guardrails.md](learn/kernel-guardrails.md) | 阶段 3：调度 / 权限 / 上下文 / 工具面 / 钩子（护栏） |
| [wiring-and-extensions.md](learn/wiring-and-extensions.md) | 阶段 4–5：装配层、会话 Seat、模型协议、事件与 UI、全部子系统 |
| [exercises.md](learn/exercises.md) | 十个动手练习：从跑测试到让真实模型调用你自己写的工具 |

## mygo-refactor/ — 早期架构设计

立项阶段的全景设计文档，保留作为设计意图的溯源。**部分内容已过时**，
当前实现以 `kernel/` 与 `status/PROGRESS.md` 为准。

| 文档 | 内容 |
| --- | --- |
| [README.md](mygo-refactor/README.md) | 索引导航 |
| [01-ARCHITECTURE-OVERVIEW.md](mygo-refactor/01-ARCHITECTURE-OVERVIEW.md) | 系统全景架构 |
| [02-AGENT-LOOP-AND-TURN-MACHINE.md](mygo-refactor/02-AGENT-LOOP-AND-TURN-MACHINE.md) | Turn Loop 与状态机 |
| [03-MEMORY-SUBSYSTEM.md](mygo-refactor/03-MEMORY-SUBSYSTEM.md) | 记忆子系统 |
| [04-TOOLING-AND-BASH-SECURITY.md](mygo-refactor/04-TOOLING-AND-BASH-SECURITY.md) | 工具系统与 Bash AST 审计 |
| [05-MYGO-NATIVE-UI-SPEC.md](mygo-refactor/05-MYGO-NATIVE-UI-SPEC.md) | MyGo 原生 UI 规格 |
| [06-AI-HANDOFF-AND-ROADMAP.md](mygo-refactor/06-AI-HANDOFF-AND-ROADMAP.md) | AI 交接与路线图 |

## archive/ — 归档

已不再维护、仅供查阅的历史文档。

| 文档 | 内容 |
| --- | --- |
| [PROGRESS-MILESTONES.md](archive/PROGRESS-MILESTONES.md) | 原 ZCode 仓库根的 M1–M10 里程碑看板（与 status/PROGRESS.md 内容重叠） |

---

## 维护约定

1. **新增文档进对应子目录**，并在此索引登记一行；不要放 docs/ 根目录。
2. 修改文档位置后跑 `node scripts/check-doc-links.mjs` 确认没有断链。
3. 文档正文里提到其他文档时用仓库相对路径（`docs/kernel/xxx.md`），
   与代码注释的引用方式保持一致。
4. 状态一旦变化（待实施 → 已完成），同步更新文档首行的「状态」与
   `status/PROGRESS.md`，不要只改一处。
