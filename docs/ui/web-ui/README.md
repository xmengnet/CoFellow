# Web UI 设计文档

> 适用范围：`apps/zcode-go/web`（Go Web 端前端）。
>
> 目标：把 Web 端从“临时脚手架”收敛成与 LobeHub、Go 桌面版一致的安静工作台。每个区域先写独立设计文档，再按文档开工；代码与文档冲突时以文档为准，先改文档再改代码。

## 文档索引

| 文档 | 范围 | 状态 |
| --- | --- | --- |
| [00-design-system.md](00-design-system.md) | 全局 token、字体、间距、圆角、阴影、原语、禁止清单 | 已定稿，约束所有区域 |
| [01-chat-conversation.md](01-chat-conversation.md) | 会话头部、消息流、思考、工具、消息操作、欢迎页、审批停靠区、输入壳表面 | 本次实施 |
| 02-composer.md | 输入区完整交互：模型菜单、权限模式、附件、技能、快捷键 | 待调研 |
| 03-sidebar.md | 项目切换、会话列表、搜索、归档、右键菜单 | 待调研 |
| 04-markdown.md | Markdown/代码块/表格/公式/流式渲染细则 | 待调研（01 已先落地基础版） |

## 文档规则

1. **先文档后代码**。新增或修改行为前，先更新对应文档；文档不存在时先建文档。
2. **一份文档只负责一个区域**。跨区域共享的规则写进 `00-design-system.md`，区域文档只引用、不重复定义。
3. **数值必须可执行**。写清楚尺寸、字号、颜色 token、状态和验收场景；不要写“更高级”“更大气”这类无法验收的描述。
4. **状态所有者唯一**。区域文档必须写明状态由谁拥有、事件顺序、幂等边界；UI 只做派生展示。
5. **禁止清单优先**。新增组件前先看 `00-design-system.md` 的禁止清单，能删的层次不要加。

## 参考源

- LobeHub 设计系统：`~/VSCode/lobehub/DESIGN.md`、`DESIGN.dark.md`
- LobeHub 会话实现：`src/features/Conversation/ChatItem`、`ChatList`、`InterventionBar`、`ChatInput`
- LobeHub 欢迎页：`src/features/AgentHome`
- LobeHub 侧栏行：`src/features/NavPanel/components/NavItem.tsx`
- Go 桌面既有规范：`docs/ui-reference/12-go-composer-layout-spec.md`、`docs/ui/tool-output-and-diff-review-spec.md`

## 当前实施状态

- `00-design-system.md`：已写入 `web/src/ui/tokens.css`、`web/src/ui/base.css`。
- `01-chat-conversation.md`：本次改造会话主视图与输入壳表面；完整输入区菜单留给 `02-composer.md`。
- 历史思考持久化、工具状态/耗时、有序内容块属于数据契约缺口，记录在 `01` 的“后续数据契约”一节，不在本次前端假装修复。
