# 全局弹窗与覆盖层（Dialogs & Overlays）

> 入口：二次确认 / 登录 / 引导 / 远程连接 / 更新 / 命令面板 / 媒体预览 / 会话内交互卡 ｜平台：桌面 Electron（macOS/Windows/Linux）+ 宽/窄 Web；部分仅桌面 ｜复刻优先级：**P0**（Dialog 基础契约 + ConfirmDialog + 命令面板 + 会话内权限/问答卡），其余 P1/P2

本文按「基础契约 → 全局确认 → 会话内卡 → 页面级覆盖层 → 命令面板 → 预览」组织。规格与源码冲突处以源码为准并注明。

> **单机版裁剪**：登录/OAuth、分享、迁移向导、远程连接/SSH、更新弹窗在单机（无账号/无远程）版本列为 P2 暂不实现（见 `README.md`「单机版裁剪建议」）；保留 Dialog 契约、ConfirmDialog、YOLO 确认、会话内权限/问答卡、命令面板族。

---

## 1. 职责与打开方式

| 族 | 组件 | 触发 | 形态 | 源码 |
| --- | --- | --- | --- | --- |
| 二次确认 | `ConfirmDialogHost` | `confirmDialogStore`（删除任务/移除项目/YOLO/边界等） | Radix `Dialog` 或 `AlertDialog`（YOLO/Alert） | `ConfirmDialog.tsx:38-389` |
| 单一确认 | `AlertDialogHost` | `alertDialogStore` | Radix `AlertDialog` | `AlertDialogHost.tsx:15-53` |
| 会话内权限 | `PermissionDialog` | CLI `PermissionRequested` 投影 | **非模态卡**，位于时间线 bottom dock | `v4/V4InteractionDialogs.tsx:360-419`、`v4/SessionPane.tsx:6534-6551` |
| 会话内问答 | `ElicitationDialog`（AskUserQuestion） | `userInput` 请求 | 非模态卡，同一 dock | `ElicitationDialog.tsx:335-345`、`:963-975` |
| 登录 | `WelcomeScreen` / `LoginPanel` | 启动无登录或无可用 provider；手动登录入口 | 整页（不是弹窗） | `WelcomeScreen.tsx:148-192` |
| 引导（职业） | `OccupationOnboarding` | 首启 / 设置「打开引导」 | 整页覆盖 | `onboarding/OccupationOnboarding.tsx:272-285` |
| 引导（迁移向导） | `OnboardingDialog` | 数据同步「迁移」/ 首启检测到可导入内容 | Radix Dialog，`max-w-4xl` | `onboarding/OnboardingDialog.tsx:454-501` |
| 远程连接 | `RemoteConnectionDialog`（别名 `SSHDialog`） | 远程项目/连接向导 | Radix Dialog，顶部 10vh，`max-w-2xl` | `SSHDialog.tsx:35-130` |
| 目录浏览器 | `DirectoryBrowser` | 选择目录（本地/远程） | 自绘全屏遮罩 + 面板 | `DirectoryBrowser.tsx:392-404` |
| 更新 | `UpdateStatusDialog` | 主进程 update 事件 | 主窗 Radix Dialog；独立更新窗为页内 `role=dialog` | `UpdateStatusDialog.tsx:258-287`、`UpdateStatusWindowRoot.tsx:72-90` |
| Bots | `BotsDialog` | 头像菜单/设置入口 | Radix Dialog，`max-w-4xl` | `BotsDialog.tsx:1012-1243` |
| 分享 | `ConversationSharePopover` | 顶栏分享按钮 | Radix Popover（锚定按钮） | `conversation-share-interaction/ConversationSharePopover.tsx:28-80` |
| 命令面板 | `QuickPickCommandDialog` | 旧入口/兼容快捷键 | `CommandDialog` | `quickpick/QuickPickCommandDialog.tsx:49-112` |
| 命令中心 | `CommandCenterDialog` | `Cmd/Ctrl+K` | `CommandDialog`（顶部浮层） | `command-center/CommandCenterDialog.tsx:999-1088` |
| 任务搜索 | `TaskSearchDialog` | `Cmd/Ctrl+G` | `CommandDialog` | `TaskSearchDialog.tsx:83-419` |
| 会话查找 | `TaskFindDialog` | `Cmd/Ctrl+F` | 非模态顶部浮层 | `quickpick/TaskFindDialog.tsx:351-365` |
| 附件预览 | `ChatMediaAttachmentPreviewDialog` | 点击图片/视频/PDF/文本附件 | Radix Dialog，`rounded-xl max-w-5xl` | `ChatMediaAttachmentPreviewDialog.tsx:81-160` |
| 图片查看/标注 | `ImagePreviewSurface` | 点击聊天图片 | 全屏自绘覆盖层 | `image-preview-editor/ImagePreviewSurface.tsx:435-535` |
| 重命名 | `TaskRenameDialog` | 任务列表重命名 | Radix Dialog，`max-w-xl` | `TaskRenameDialog.tsx:38-113` |

---

## 2. 整弹窗线框图

### 2.1 通用 `DialogContent`（`components/ui/dialog.tsx:49-93`）

```
┌──────────── 遮罩 fixed inset-0 z-50 bg-black/60 + backdrop-blur-xs ─────────────┐
│                                                                                 │
│              ┌── DialogContent  z-50  w-full max-w-[calc(100%-2rem)] ──┐         │
│              │  rounded-2xl border border-popover-border bg-popover p-4 │        │
│              │  top-1/2 left-1/2 -translate-x/y-1/2  shadow-md           │        │
│              │  ┌──────────────────────────────────────────┐  (×) top-4 right-4  │
│              │  │ DialogHeader  flex flex-col gap-1        │  icon-sm ghost   │
│              │  │  Title  text-ui-base font-medium         │                  │
│              │  │  Description text-ui-base/relaxed subtle │                  │
│              │  └──────────────────────────────────────────┘                  │
│              │  children（内容区）                                             │
│              │  DialogFooter flex-col-reverse gap-2 sm:flex-row sm:justify-end │
│              └──────────────────────────────────────────────────────────────────┘
└─────────────────────────────────────────────────────────────────────────────────┘
```

### 2.2 `ConfirmDialogHost`（标准二次确认，`ConfirmDialog.tsx:239-388`）

```
┌──────────── 遮罩（compact 时 bg-black/20 + blur 2px） ────────────┐
│        ┌──── sm:max-w-md(448)  p-5  gap-5  rounded-2xl ────┐     │
│        │ Title  text-ui-lg font-semibold                  │     │
│        │ Description  whitespace-pre-line text-ui-base/6   │     │
│        │ [可选] CodeBlock（sm:max-w-2xl，desc max-h-32）    │     │
│        │ [可选] checkbox 行（左）                          │     │
│        │                     [取消 esc][确认 ⏎]（右，h-9） │     │
│        └───────────────────────────────────────────────────┘     │
└──────────────────────────────────────────────────────────────────┘
```

### 2.3 会话内权限卡（`PermissionDialog.tsx:892-908`）

```
时间线 bottom dock（会话列宽度，非遮罩、非模态）
┌─ w-full rounded-2xl border border-border bg-popover shadow-xs ───────────┐
│ p-3 flex flex-col gap-3                                                  │
│  ┌ space-y-4 ────────────────────────────────────────────────────────┐  │
│  │ chat.permission.title + InteractionRequestOriginBadge             │  │
│  │ reason 文本（text-ui-base leading-5 text-foreground）               │  │
│  │ 工具详情块（Edit/MCP/Skill/WebFetch/Search/Execute/Workflow…）      │  │
│  └───────────────────────────────────────────────────────────────────┘  │
│  role=listbox：每选项 rounded-xl px-3 py-2（序号 + 标题 + 说明）          │
│  [可选] 反馈输入行（序号 + Textarea，最多 5 行）                          │
└──────────────────────────────────────────────────────────────────────────┘
```

### 2.4 迁移向导（`OnboardingDialog.tsx:465-500`）

```
┌──────────── 遮罩 ────────────────────────────────────────────────┐
│  ┌── h-[calc(100vh-6rem)] max-h-168 max-w-4xl rounded-2xl p-0 ──┐│
│  │ ┌ 侧栏 w-56（md+）──┐ ┌ 主区 p-6 gap-5 ───────────────────┐ ││
│  │ │ ONBOARDING 标签   │ │ Header：标题 + 说明                │ ││
│  │ │ ① Sessions      │ │ Body：min-h-0 flex-1（按步渲染）    │ ││
│  │ │ ② Skills        │ │ Footer：helper 文案 | [返回][继续]… │ ││
│  │ │ ③ MCP… ④ …      │ │                                    │ ││
│  │ └──────────────────┘ └────────────────────────────────────┘ ││
│  └──────────────────────────────────────────────────────────────┘│
└──────────────────────────────────────────────────────────────────┘
```

---

## 3. 尺寸与样式表

### 3.1 尺寸档位（宽度契约）

| 档位 | 宽度 | 使用处 | 源码 |
| --- | --- | --- | --- |
| 基础上限 | `w-full max-w-[calc(100%-2rem)]`（小屏留 32px） | 所有 `DialogContent` 默认 | `components/ui/dialog.tsx:69` |
| `sm` | `sm:max-w-md`（448px）确认框 / `AlertDialogContent` | 二次确认、AlertDialogHost | `ConfirmDialog.tsx:259`、`alert-dialog.tsx:48` |
| `md` | `sm:max-w-lg`（512px） | 更新弹窗 | `UpdateStatusDialog.tsx:90` |
| `lg` | `sm:max-w-xl`（576px） | 设置搜索、边界确认、任务重命名、技能详情 | `SettingsSearch.tsx:133`、`ConfirmDialog.tsx:226`、`TaskRenameDialog.tsx:40`、`SkillsSection.tsx:896` |
| `xl` | `sm:max-w-2xl`（672px） | 带代码块的确认框、远程连接 | `ConfirmDialog.tsx:262`、`SSHDialog.tsx:76` |
| `2xl` | `max-w-4xl`（896px） | 迁移向导、Bots | `OnboardingDialog.tsx:466`、`BotsDialog.tsx:1013` |
| `3xl` | `max-w-5xl`（1024px） | 附件预览 | `ChatMediaAttachmentPreviewDialog.tsx:83` |
| 紧凑覆盖 | `sm:max-w-[400px]` + `top-[44%] min-h-[161px]` | `compact` 确认（临时提示形态） | `ConfirmDialog.tsx:260` |
| 命令类 | `max-w-lg` + `top-1/2`（QuickPick）/ `top-16 sm:top-20`（CommandCenter） | 面板 | `quickpick/quickPickStyles.ts:1-2`、`CommandCenterDialog.tsx:67-74` |
| 查找浮层 | `w-[min(360px,calc(100%-1rem))]`，`top-3`，居中 | `Cmd+F` | `TaskFindDialog.tsx:351` |
| 分享浮层 | `w-[22.5rem]`（360px），`max-w-[calc(100vw-1rem)]` | 分享 popover | `ConversationSharePopover.tsx:43` |
| 目录浏览器 | `w-[min(44rem,calc(100vw-2rem))]`、`h-[min(36rem,calc(100vh-4rem))]` | 自绘 | `DirectoryBrowser.tsx:398` |
| 独立更新窗 | `h-dvh w-dvw max-w-none`（无边框/无阴影） | `edgeToEdge` | `UpdateStatusDialog.tsx:96-100` |

### 3.2 圆角/遮罩/阴影

| 元素 | 值 | 源码 |
| --- | --- | --- |
| 常规弹窗圆角 | `rounded-2xl`（16px） | `dialog.tsx:69` |
| 预览类圆角 | `rounded-xl`（12px/图片预览） | `ChatMediaAttachmentPreviewDialog.tsx:83`、`dialog.tsx:48` 注释 |
| 确认/边界弹窗 | `rounded-2xl border-none bg-popover/98 p-5 ring-border shadow-2xl` | `ConfirmDialog.tsx:256` |
| YOLO 确认 | `rounded-2xl bg-popover p-4 shadow-md sm:p-5`，`max-h-[calc(100dvh-2rem)] overflow-y-auto` | `ConfirmDialog.tsx:136-140` |
| AlertDialog | `rounded-2xl border-none bg-popover/98 p-5 ring-border shadow-2xl` | `alert-dialog.tsx:48` |
| 遮罩 | `bg-black/60` + `supports-backdrop-filter:backdrop-blur-xs`；`z-50` | `dialog.tsx:40`、`alert-dialog.tsx:30` |
| 紧凑遮罩 | `bg-black/20` + `backdrop-blur-[2px]` | `ConfirmDialog.tsx:252-254` |
| 目录浏览器遮罩 | `bg-foreground/30 backdrop-blur-sm` | `DirectoryBrowser.tsx:394` |
| 阴影 | `shadow-md`（常规）/`shadow-2xl`（确认）/`shadow-xs`（会话内卡） | 各文件 |
| 动画 | `duration-100`，`fade-in-0`/`zoom-in-95` 进出 | `dialog.tsx:69` |

### 3.3 z-index 与层级

| 层 | z | 源码 |
| --- | --- | --- |
| 页面内容 | 0 | — |
| Dialog / AlertDialog / Tooltip | `z-50` | `dialog.tsx:40,69`、`alert-dialog.tsx:30,48`、`tooltip.tsx:64` |
| Popover / DropdownMenu / SelectContent | `z-[60]`（必须高于 tooltip） | `popover.tsx:29-30`、`dropdown-menu.tsx:45` |
| Toast | `z-[9999]` | `toast.tsx:57-69` |
| 会话内 dock 卡 | `z-1`（局部） | `PermissionDialog.tsx:893`、`ElicitationDialog.tsx:970` |

---

## 4. 组件树与关键伪代码

### 4.1 全局宿主（唯一挂载点）

```tsx
// packages/ui/src/root/RootShell.tsx:7-19 —— 顺序即叠加顺序（后挂载更高）
<div className="relative h-dvh">
  {children}
  <CuaPermissionObservationAttachment />
  <AlertDialogHost />          // alertDialogStore
  <ConfirmDialogHost />        // confirmDialogStore（含 YOLO / source-server-boundary）
  <PluginUiFollowUpDialogHost />
  <PluginUiBackgroundHost />
</div>
```

### 4.2 ConfirmDialogHost 分流

```tsx
// ConfirmDialog.tsx:76-78,132-237,239-263
if (presentation === "yolo-confirmation")      → <AlertDialog>（专用风险列表 + checkbox）
else if (presentation === "source-server-boundary") → <Dialog sm:max-w-xl p-0> + <SourceServerBoundaryDialogContent/>
else → <Dialog>
        className = compact ? "top-[44%] min-h-[161px] … sm:max-w-[400px]"
                  : codeBlock ? "… sm:max-w-2xl grid-rows-[auto_minmax(0,1fr)_auto]"
                  : automation ? AUTOMATION_CONFIRM_DIALOG_CONTENT_CLASS
                  : "sm:max-w-md"
```

### 4.3 会话内交互（bottom dock）

```tsx
// v4/SessionPane.tsx:6534-6551（与 composer 同列）
{snapshot?.sessionId === effectiveSessionId
  ? <V4InteractionDialogs key="conversation-interactions" … /> : null}
{composerNode}
// V4InteractionDialogs.tsx:340-347 —— workspaceHookReview 不降级；pluginInstall → PluginInstallCard；permission/elicitation → 卡
```

---

## 5. 区域解剖（逐个弹窗）

### 5.1 ConfirmDialogHost（标准确认）

| 区域 | 内容 | 源码 |
| --- | --- | --- |
| 标题 | `title`，`text-ui-lg font-semibold text-foreground`（覆盖 DialogTitle 默认 `text-ui-base`） | `ConfirmDialog.tsx:265-268` |
| 描述 | `whitespace-pre-line pt-0.5 text-ui-base leading-6 text-foreground-subtle`；`scrollableDescription` → `max-h-96 overflow-y-auto overscroll-contain break-words` | `:269-281` |
| 代码块 | `CodeBlock` + `CodeBlockHeader`（隐藏换行按钮），`border bg-card`，`contentClassName="min-h-0 overflow-auto"`；描述 `max-h-32` | `:283-302` |
| 复选框 | `mr-auto flex items-center gap-2 text-ui-base text-foreground-subtle`，仅在 `request.checkbox` 时出现（footer 变 `flex-row flex-wrap`） | `:303-322` |
| 取消按钮 | `Button variant=secondary size=lg`（compact 时 `outline`），`h-9 gap-3 px-4 justify-between sm:min-w-28`，右侧 `esc` 提示（`font-mono text-ui-base text-foreground-subtle`） | `:326-343` |
| 确认按钮 | `Button variant={confirmVariant ?? default} size=lg`，`h-9 gap-3 px-4 justify-between sm:min-w-32`，右侧 `⏎`（`text-primary-foreground/60`）；`autoFocus={!destructive}` | `:344-370` |
| 按钮顺序 | 取消（左）→ 确认（右）；`requiredAcknowledgement` 时**不渲染取消** | `:326-370` |
| 关闭按钮 | 仅 `showCloseButton` 且非必确认时渲染：`ghost icon-sm absolute right-5 top-5`，`X size-4` | `:373-385` |
| 焦点 | destructive → `onOpenAutoFocus` 阻止并把焦点给取消按钮；非 destructive → 确认按钮 `autoFocus` | `:245-250`、`:346` |

**键盘**：窗口级 capture 监听 Enter → `settleConfirmation(true)`；但 `destructive` 与 `isYoloConfirmation` 不接管（`ConfirmDialog.tsx:102-130`）。有 checkbox/codeBlock 时，若事件目标在 `button`/`input` 内则不自动确认（`:113-118`）。Esc/点遮罩 → Radix `onOpenChange(false)` → `settleChoice("dismiss")`，`requiredAcknowledgement` 时保持打开（`:87-96`）。

**关闭行为**：Promise 结算后 `pendingRequest` 清空但保留 `displayedRequestRef`，避免退场动画时标题先变空（`:60-67`）。

### 5.2 YOLO 模式确认（`presentation: "yolo-confirmation"`）

| 区域 | 内容 | 源码 |
| --- | --- | --- |
| 容器 | `AlertDialogContent` `max-h-[calc(100dvh-2rem)] gap-4 overflow-y-auto bg-popover p-4 sm:p-5` | `ConfirmDialog.tsx:134-141` |
| 标题 | `TriangleAlertIcon size-5` + 标题，`flex items-center gap-3` | `:144-148` |
| 说明 | i18n `mode.yoloConfirmation.description` | `:149-151` |
| 风险清单 | `ul divide-y divide-border rounded-xl bg-surface px-3`；三类：files(FolderIcon,`text-icon-blue`)、commands(SquareTerminalIcon,subtle)、network(GlobeIcon,`text-icon-blue`)；行 `flex gap-3 py-2`，标题 `text-ui-base font-semibold`，说明 `text-ui-base text-foreground-subtle sm:text-ui-sm` | `:153-173` |
| 风险小字 | i18n `mode.yoloConfirmation.risk`，`text-ui-base leading-relaxed text-foreground-subtle sm:text-ui-sm` | `:174-176` |
| 勾选 | `Checkbox` + 可点击 label，`mode.yoloConfirmation.acknowledgement`；未勾选确认按钮 disabled | `:177-187`、`:205` |
| 按钮 | `AlertDialogFooter grid grid-cols-2 gap-3 sm:flex sm:gap-2`；取消 `variant=secondary`、确认 `variant=destructive`，移动端 `h-auto min-h-11 whitespace-normal px-4`，桌面 `sm:h-9` | `:189-210` |
| 初始焦点 | `cancelRef.current?.focus()`（阻止默认自动焦点） | `:139-142` |

**键盘**：不接管 Enter（规格要求"Enter 遵循当前按钮焦点"）；Esc 关闭 = dismiss。规格：`docs/ui/yolo-mode-confirmation.md:44-46`。

### 5.3 AlertDialogHost

`AlertDialogContent gap-5` → Header（Title `text-ui-lg font-semibold` + Description `whitespace-pre-line`）→ Footer 仅一个 Action：`size=lg h-9 justify-between gap-3 sm:min-w-32`，左侧文案 `actionLabel ?? common.confirm`，右侧 `⏎`（`AlertDialogHost.tsx:29-52`）。Esc/遮罩关闭 → `settleAlert(false)`（`:20-26`）。

### 5.4 PermissionDialog（会话内卡，非模态）

| 区域 | 内容 | 源码 |
| --- | --- | --- |
| 容器 | `w-full rounded-2xl border border-border bg-popover shadow-xs overflow-hidden`（save-workflow 变体限高 `max-h-[min(72dvh,42rem)]`） | `PermissionDialog.tsx:893-901` |
| 内层 | `flex flex-col gap-3 p-3` | `:903-908` |
| 头部 | `chat.permission.title`（`text-ui-base font-medium leading-tight text-foreground-subtle`）+ 来源徽标 | `:917-922` |
| 主体 | 按 `blockKind` 选工具块：edit / mcp / skill / web-fetch / search / execute / fallback；`switch-mode` 显示 loading 占位；workflow / saveWorkflow 用专用块 | `:862-961` |
| 选项列表 | `role=listbox space-y-1`；每项 `flex w-full items-center gap-3 rounded-xl px-3 py-2`，选中 `bg-selected`、hover `bg-hover`；带序号 + 标题 + 说明；blocked `opacity-50 cursor-not-allowed` | `:965-1062` |
| 数字快捷 | 键 `1/2/3` 直接选中并提交（反馈行占 `feedbackIndex+1`） | `:765-783` |
| 反馈行 | `rounded-xl px-3 py-2` + `Textarea rows=1 maxLength=MAX_PERMISSION_FEEDBACK_CHARS` | `:1193-1239` |
| 按钮顺序 | 无 footer 按钮组；每个选项本身就是提交按钮（选择即应答） | — |

**键盘**：`ArrowUp/Left`、`ArrowDown/Right` 移动；`Tab`/`Shift+Tab` 在选项间循环（首项反向 Tab 有出口）；`Enter` = `confirmSelection()`；反馈框内 `Enter` 提交、`Esc` 只 blur（`PermissionDialog.tsx:736-849`）。不响应全局 Esc 关闭（非模态）。

### 5.5 ElicitationDialog（AskUserQuestion）

| 区域 | 内容 | 源码 |
| --- | --- | --- |
| 容器 | `flex w-full max-h-[min(72dvh,42rem)] flex-col overflow-hidden rounded-2xl border border-border bg-popover shadow-xs outline-none`；`tabIndex` 0 当无选中项 | `ElicitationDialog.tsx:963-973` |
| 内层 | `flex min-h-0 flex-1 flex-col gap-3 p-3` | `:974` |
| 头 | 可选 `Badge`（`outline max-w-40 truncate`）+ 问题正文（`whitespace-pre-wrap break-words leading-6`，移动端默认 `line-clamp-4` 可展开）+ 来源徽标 | `:982-1024` |
| 右侧 | 倒计时按钮、翻页 `‹ n / m ›`（`icon-xs`，`min-w-10` 居中）、移动端整卡折叠 | `:1025-1076` |
| 选项区 | `role` = `listbox`（单选）/`group`（多选），`space-y-1`，选项行 + 自定义输入 | `:1079-1089` |
| 底部 | 继续/提交按钮（见 `:900-961` 区域） | — |

**键盘**：`ArrowUp/Left`、`ArrowDown/Right`、`Tab`(+Shift) 移动；`Space` 勾选（多选）或聚焦自定义输入；`Enter` 单选即选、多选则继续/提交；`Esc`：计划审批或第一题 → `dismiss()`，否则 `goBack()`（`ElicitationDialog.tsx:605-658`）。

工具调用消息里的「已回答」只读展示用 `ToolCallBlocks/renderers/ask-question.tsx:14-51`（图标 + 缩进列表），不参与交互。

### 5.6 WelcomeScreen / LoginPanel（整页）

| 区域 | 尺寸 | 源码 |
| --- | --- | --- |
| 页面 | `main relative h-full min-h-dvh overflow-hidden bg-background` + `ThemeHeroVisual absolute inset-0` | `WelcomeScreen.tsx:152-153` |
| 拖拽条 | `absolute left-0 top-0 right-0 z-10 h-12 [app-region:drag]`，Win/Linux `right-[134px]` | `:155` |
| 滚动容器 | `relative z-10 flex h-dvh flex-col items-center overflow-y-auto px-4 pb-6 pt-14 sm:px-6` | `:158` |
| 登录卡 | `w-full max-w-sm flex flex-col gap-7 rounded-2xl bg-background p-8 shadow-md sm:p-10`（**无边框**） | `:160` |
| 页脚协议 | `flex flex-col items-center gap-2 text-center text-ui-xs text-foreground-subtle` | `:164-188` |
| 卡内 header | logo 64×64 `rounded-2xl` 深色渐变 → 标题 `text-ui-xl font-semibold` → 描述 `text-ui-base/relaxed text-foreground-subtle`；`gap-4`，标题/描述间 `gap-1` | `:669-690` |
| 操作区 | `min-h-36 space-y-6` 固定最小高，避免 idle→waiting 高度抖动 | `:479` |
| 主按钮 | 浏览器授权 `h-11 w-full rounded-lg text-ui-base font-medium`；「使用 API key」`mt-2.5 h-10 w-full rounded-lg` | `:507-531` |
| 等待态 | `h-11 rounded-lg border bg-surface` + spinner；取消按钮 `mt-2.5 h-10`；第三行固定 `h-7` 用于「复制登录链接」 | `:574-610` |
| 失败态 | 仅两个按钮：重新登录（`h-10 w-full`）、取消（outline） | `:613-649` |
| API Key 表单 | provider Select `h-10`、密钥 Input `h-10`（右侧「Get API Key」外链）、保存/取消 `h-10 w-fit min-w-50 px-6`、跳过链接 | `login/LoginApiKeyForm.tsx:153-279` |
| 区域切换 | `mt-4 flex h-7` + 小号下划线按钮；中文→国内、英文→海外 | `WelcomeScreen.tsx:533-554`、`144-146` |

规格：卡片到标题 16px、标题到副标题 4px、副标题到操作区 28px、标题 `text-ui-xl`、卡片与协议不重叠（`docs/ui/login-page.md:41-45`）——源码以 `gap-7`(28px)/`gap-4`/`gap-1` 实现，与规格一致。

头像只在已登录区域的 `WorkspaceSidebarFooter` 渲染（`docs/ui/oauth-avatar-flow.md:4-10`），登录页本身没有头像选择步骤。

### 5.7 职业引导（整页，非弹窗）

| 区域 | 尺寸 | 源码 |
| --- | --- | --- |
| 页面 | `relative flex h-dvh w-full flex-col overflow-hidden bg-background` | `OccupationOnboarding.tsx:273-277` |
| 拖拽条 | `absolute inset-x-0 top-0 z-20 h-12 [app-region:drag]` | `:278` |
| 窗控 | `absolute right-1 top-1 z-30 mt-px mr-px flex h-12` | `:280-284` |
| 主体网格 | `grid flex-1 grid-cols-1 lg:grid-cols-2 lg:gap-1 lg:p-1` | `:285` |
| 左列 | `pt-12`，Header + 可滚内容 `overflow-y-auto px-6 py-4 sm:px-10`；内容 `mx-auto my-auto w-full max-w-lg` | `:286-296` |
| 标题/说明 | `text-ui-xl font-semibold text-center` / `mt-3 max-w-md text-center text-ui-base leading-relaxed` | `:299-310` |
| 职业网格 | `mt-8 grid grid-cols-1 gap-3 sm:grid-cols-2`；选项 `min-h-12 rounded-xl border px-3 py-3`，选中 `border-foreground/60 bg-card-selected`，右侧 16px 圆形勾选 | `OnboardingOccupationGrid.tsx:24-70` |
| 偏好勾选卡 | `grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-xl border bg-card p-5`（暗色 `dark:bg-surface/40`） | `OccupationOnboarding.tsx:333-361` |
| Header | `grid h-14 grid-cols-[1fr_auto_1fr] px-6 sm:px-10`（矮窗 `h-10`）：左返回、中 3 段 1px 进度条（宽 `w-28`）、右关闭 | `onboarding/OnboardingHeader.tsx:19-65` |
| 页脚 | `mt-6 flex flex-col gap-3`（矮窗收紧） | `OccupationOnboarding.tsx:381-` |

### 5.8 迁移向导（OnboardingDialog）

| 区域 | 尺寸 | 源码 |
| --- | --- | --- |
| 容器 | `h-[calc(100vh-6rem)] max-w-4xl max-h-168 overflow-hidden rounded-2xl p-0` + 右上关闭 | `OnboardingDialog.tsx:465-470` |
| 侧栏 | `hidden w-56 shrink-0 flex-col gap-2 p-1 md:flex`；内 `h-full flex-col gap-4 rounded-xl border bg-surface p-4`；标题 `text-ui-base font-medium uppercase tracking-wide`；步骤行 `rounded-xl px-3 py-3`，序号圆 `size-6` | `OnboardingDialogParts.tsx:49-95` |
| 主区 | `flex min-h-0 flex-1 flex-col gap-5 overflow-hidden p-6` | `OnboardingDialog.tsx:476` |
| Body | `min-h-0 flex-1`（按 wizardStep 渲染 Sessions/Skills/MCP/Commands/AGENTS.md/Migration） | `:478`、`:380-451` |
| Footer | 左 helper 文案（`truncate text-ui-base text-foreground-subtle`），右按钮组 `gap-2`：首步 `[取消 secondary][继续 default]`；外部导入步 `[返回 secondary][继续 default]`；`agents-file` 步 `[返回 secondary][开始迁移 default]`；`migration` 完成态 `[完成 default]`；均 `h-10 min-w-0 px-5` | `OnboardingDialogParts.tsx:158-291` |

**键盘/关闭**：Esc 与遮罩点击都被 `onOpenChange(false)` 收口到 `handleCloseRequest()`；迁移执行中会弹二次确认，不会直接关闭（`OnboardingDialog.tsx:456-462`）。

### 5.9 远程连接向导（SSHDialog / RemoteConnectionDialog）

| 区域 | 尺寸 | 源码 |
| --- | --- | --- |
| 容器 | `top-[10vh] flex max-h-[calc(90dvh-1rem)] w-[calc(100vw-2rem)] max-w-2xl translate-y-0 flex-col overflow-hidden rounded-2xl p-0`；`showCloseButton=false` | `SSHDialog.tsx:74-77` |
| 内层 | `flex min-w-0 flex-1 flex-col gap-3 overflow-hidden p-4 sm:gap-4 sm:p-6` | `:79` |
| 头部 | `DialogHeader space-y-2` → `RemoteConnectionWizardHeader`：步骤条（`flex gap-2 text-ui-sm`，节点 `size-4 rounded-md border`，当前 `border-primary bg-primary`；节点间 `h-px w-5 bg-border`）+ 标题 `text-ui-lg font-medium` + 类型标签 + 预览 `break-all font-mono text-ui-sm`；右上 最小化/关闭 `ghost icon-sm` | `RemoteConnectionWizardChrome.tsx:91-177`、`:22-63` |
| 错误条 | `flex items-start gap-3 rounded-md bg-destructive-surface px-3 py-3 text-ui-sm` + `AlertTriangleIcon size-4` | `SSHDialog.tsx:87-97` |
| 步骤体 | device(`RemoteConnectionSelection`) / settings / connecting / directory | `:99-120` |
| 焦点 | 每次切步把焦点移到屏内第一个可用 `input/button/[tabindex=0]`（若焦点仍在本屏则不抢） | `:49-56` |
| 按钮顺序 | 由各步骤自绘（设备选择 → 下一步；连接中 → 取消；目录页 → 取消/打开） | `RemoteConnectionDialogContent.tsx` |

**关闭行为**：Esc/遮罩 → `onOpenChange` → `handleOpenChange`；连接中可按 `allowBackground` 走"最小化到后台"而不是关闭（`SSHDialog.tsx:46-47`、`81-84`、`111-112`）。

### 5.10 DirectoryBrowser（自绘覆盖层）

| 区域 | 尺寸 | 源码 |
| --- | --- | --- |
| 遮罩 | `fixed inset-0 z-50 flex items-center justify-center bg-foreground/30 backdrop-blur-sm`；点击空白 = 取消 | `DirectoryBrowser.tsx:392-396` |
| 面板 | `h-[min(36rem,calc(100vh-4rem))] w-[min(44rem,calc(100vw-2rem))] flex flex-col rounded-xl border border-border bg-popover p-4 shadow-xl` | `:398` |
| 路径输入 | label `mb-1 block text-ui-base text-foreground-subtle`；输入 `h-9 flex-1 font-mono`；旁边「显示隐藏目录」「前往」等按钮 `h-9 px-3/4` | `:221-256` |
| 列表 | `flex-1 overflow-y-auto`；`..` 行 `h-10 px-3 hover:bg-hover/50`；目录行 `px-3 py-2`，图标 `size-4` | `:288-320` |
| 底部 | `mt-3 flex justify-end gap-2`；取消 `secondary size=lg h-10 px-5`；确认 `size=lg h-10 px-5`，加载时按钮内并排显示 spinner + `directoryBrowser.opening`（网格占位避免变宽） | `:332-380` |
| 嵌入模式 | `embedded` 时不画遮罩，直接 `flex min-h-0 flex-1 flex-col` | `:383-390` |

**键盘**：面板根 `onKeyDown` 捕获 `Escape` → `onCancel()`（`DirectoryBrowser.tsx:209`）。

### 5.11 更新（UpdateStatusDialog）

| 区域 | 内容 | 源码 |
| --- | --- | --- |
| 标题区 | 48px app 图标（`-ml-[5px] size-12`）+ 标题（版本号单独一段，`whitespace-nowrap`）+ 发布日（`CalendarDays size-3` + `text-ui-xs`） | `UpdateStatusDialog.tsx:104-127` |
| 内容区 | 仅下载阶段：进度标题 + `font-mono` 百分比 + `Progress h-2` | `:129-148` |
| 下载前 | 复选框「自动下载并安装」 | `:151-167` |
| Footer | 左：「跳过此版本」（`secondary h-9 px-4`，仅可跳过版本）；右：`[稍后/后台下载 secondary][下载并更新 default]` 或 `[后台下载][取消下载]` 或 `[稍后][重启更新]`；全部 `h-9 px-4`；`sm:justify-end`，可跳过时 `sm:justify-between` | `:168-253` |
| 独立窗 | `role=dialog aria-modal=true`，`h-dvh w-dvw`、`bg-popover/98 pt-10`、无边框阴影、整窗 drag（控件区 no-drag） | `:258-271`、`:96-100`、`UpdateStatusWindowRoot.tsx:72-89` |

### 5.12 BotsDialog

`DialogContent`：`flex h-[calc(100vh-6rem)] max-h-168 max-w-4xl flex-col overflow-hidden rounded-2xl`（`BotsDialog.tsx:1012-1013`）。头部 `flex flex-wrap items-center gap-2` + `Bot size-5` + 标题 `text-ui-lg font-medium` + 描述；主体 `flex min-h-0 flex-1 md:flex-row`：左列表 `w-full md:w-64`（移动 `max-h-40`，`+ 新建` 按钮 `rounded-xl`），右详情 `min-w-0 flex-1 overflow-y-auto rounded-xl border bg-background p-4`，内部列 `mx-auto max-w-3xl gap-6`（`:1028-1100`）。

### 5.13 分享浮层（ConversationSharePopover）

| 项 | 值 | 源码 |
| --- | --- | --- |
| 锚点 | 虚拟 anchor，取 `[data-share-session]` 的 `getBoundingClientRect` | `ConversationSharePopover.tsx:17-27` |
| 尺寸 | `w-[22.5rem] max-w-[calc(100vw-1rem)] max-h-(--radix-popover-content-available-height) gap-0 p-0`；选择模式下 `maxHeight: min(45dvh, var(--radix-popover-content-available-height))` | `:43-48` |
| 位置 | `align="end" side="bottom" collisionPadding={8}` | `:37-39` |
| 关闭 | Esc：先取消选择，再关闭；`pointerdown` 外部只关闭设置；发布中不关闭 | `:55-78` |
| 权限选择 | `grid gap-1` + label `text-ui-base text-foreground-subtle` + `SelectTrigger size=lg w-full` | `ConversationSharePermissionPicker.tsx:37-63` |
| 链接行 | `flex gap-2 px-2 pb-2`；链接框 `h-9 rounded-lg border-input-border bg-input px-3`，hover 才显示 `ArrowUpRight`；复制按钮 `size=lg h-9 px-4 ml-auto` | `ConversationShareLinkRow.tsx:21-63` |

### 5.14 命令面板族

| 面板 | 容器 | 输入区 | 列表 | 源码 |
| --- | --- | --- | --- | --- |
| QuickPick | `top-1/2 max-w-lg overflow-hidden rounded-2xl p-0 shadow-md` | `CommandInput`（`border-b` 内壳 `h-8`） | `max-h-[min(460px,64vh)] py-0.5`；item `min-h-8 rounded-xl px-2.5`；快捷键 pill `h-4 min-w-7 rounded-sm bg-surface` | `quickpickStyles.ts:1-17` |
| CommandCenter | `top-16 sm:top-20`，`max-h-[calc(100dvh-4.5rem)] sm:max-h-[calc(100dvh-6rem)]`；Linux 变体显式重写 top | 自绘 header：`border-b px-2 py-2`，胶囊输入 `h-8 rounded-full border-input-border bg-input px-2.5` + 范围 tabs（`-mx-1 mt-1.5 flex gap-1 overflow-x-auto`） | `max-h-[min(440px,calc(100dvh-15rem))]`；分组标题 `px-2.5 py-1.5 text-ui-base font-medium`；item `quickPickItemClassName` | `CommandCenterDialog.tsx:67-78`、`:999-1088` |
| TaskSearch | QuickPick 同款 | 同款 | 结果最多 9 条，分组可折叠（`TASK_SEARCH_RESULT_LIMIT=9`、`GROUP_COLLAPSED_SNIPPET_LIMIT=3`） | `TaskSearchDialog.tsx:32-33`、`:309-419` |
| TaskFind | `absolute top-3 left-1/2 z-30 w-[min(360px,calc(100%-1rem))] -translate-x-1/2 rounded-2xl border bg-popover p-0 shadow-md` | `flex h-9 items-center gap-1.5 px-2`：`SearchIcon size-3.5` + 透明 input + 计数 `w-8 tabular-nums` + 上/下/范围/关闭按钮（`border-l pl-1.5`） | 无 | `TaskFindDialog.tsx:279-320`、`:351-365` |

**键盘**：

| 面板 | 键 | 行为 | 源码 |
| --- | --- | --- | --- |
| CommandCenter / QuickPick | ↑/↓ | cmdk 移动（`loop`） | `CommandCenterDialog.tsx:1006`、`QuickPickCommandDialog.tsx:56` |
| 同上 | Enter | 执行选中项并关闭 | `CommandCenterDialog.tsx:633-707` |
| 同上 | Esc | Radix Dialog 关闭 | `command.tsx:46-51` |
| CommandCenter | 前缀 `>` `#` `@` | 限定 commands / conversations / files | `docs/ui/quickpick-command-palette.md:10-15` |
| TaskFind | ↑/↓/Enter/Shift+Enter | 循环匹配（可回绕） | `docs/ui/task-find-dialog.md:12-14` |
| 设置搜索 | Esc | 有词先清空，再关闭 | `SettingsSearch.tsx:143-152` |

### 5.15 预览类

| 弹窗 | 结构 | 源码 |
| --- | --- | --- |
| 附件预览 | `DialogContent rounded-xl max-w-5xl gap-0 p-0`（**显式 xl 圆角**）；Header `gap-1 border-b border-popover-border px-4 py-3 pr-12`（标题/媒体类型均 truncate）；内容 `flex max-h-[72vh] min-h-64 items-center justify-center bg-background-alt p-4`；内部 `<pre>` / `PdfViewer` / `<video>` / `<img>` 均 `max-h-[calc(72vh-2rem)] rounded-lg` | `ChatMediaAttachmentPreviewDialog.tsx:81-158` |
| 图片查看/标注 | 全屏层：视口 `absolute inset-x-14 bottom-24 top-20 sm:inset-x-16`（点击空白关闭）；缩放 `50–300%`；顶部工具条 `absolute left-1/2 top-20 rounded-xl border bg-popover p-2`；右侧竖排绘图工具条 `absolute top-1/2 rounded-xl border bg-popover p-1 shadow-md`；左下比例按钮 `h-9 rounded-lg px-4`；关闭前有 Add/Discard/Keep editing 的 `AlertDialog` | `image-preview-editor/ImagePreviewSurface.tsx:435-535`、`:571-633`；`docs/ui/shared-image-preview-dialog.md:24-52` |

### 5.16 TaskRenameDialog

`DialogContent max-w-xl overflow-hidden rounded-2xl p-0` → 内层 `flex flex-col gap-6 p-6`：标题（DialogHeader `space-y-2`）→ `Input size=lg` → Footer `justify-end gap-3`：取消 `secondary size=lg h-10 px-5`、确认 `size=lg h-10 px-5`（`TaskRenameDialog.tsx:38-113`）。
**键盘**：输入框 Enter 确认，但中文输入法组合中 Enter 被忽略（`isImeComposingKeyEvent`，`:60-82`）。

---

## 6. 状态与交互

| 主题 | 规则 | 源码 |
| --- | --- | --- |
| 单例请求 | `confirmDialogStore` / `alertDialogStore` 只保留一个 pending；Promise 结算 | `ConfirmDialog.tsx:45-46`、`AlertDialogHost.tsx:17-18` |
| 退场稳定性 | 结算后仍用最后一次 `displayedRequest` 渲染，避免闪空 | `ConfirmDialog.tsx:60-67` |
| 勾选隔离 | checkbox 绑定当前请求对象，重开不复用上次勾选 | `ConfirmDialog.tsx:68-74` |
| 必确认 | `requiredAcknowledgement`：不显示取消/关闭，Esc 与遮罩不结算 | `ConfirmDialog.tsx:85-96`、`:326`、`:373` |
| 确认禁用 | `confirmDisabled` 直接禁用主按钮 | `:350` |
| 危险动作 | 仅 `confirmVariant="destructive"` 用红按钮（不在文案里区分）；初始焦点移到取消 | `:83`、`:245-250`、`:347-348` |
| 焦点恢复 | 关闭后 Radix 默认还给触发元素；设置搜索特殊：目标设置行抢焦点（`preventDefault`） | `SettingsSearch.tsx:134-142` |
| 嵌套 | 弹窗内可再开 Popover/Dropdown（`z-[60]`）；全局宿主（Confirm/Alert/Plugin）在 `RootShell` 末尾，天然盖住页面内 Dialog | `popover.tsx:29-30`、`RootShell.tsx:13-18` |
| 错误 | 远程连接错误条 `bg-destructive-surface`（非裸色值）；登录错误改为全局 toast | `SSHDialog.tsx:88-96`、`WelcomeScreen.tsx:350-362` |
| 空态 | 命令面板 `CommandEmpty px-4 py-5`；迁移/技能等弹窗内空态沿用设置页虚线规范 | `CommandCenterDialog.tsx:1062-1064` |

---

## 7. 响应式与平台差异

| 差异 | 说明 | 源码 |
| --- | --- | --- |
| 遮罩全视口 | Dialog/AlertDialog 遮罩固定 `inset-0`，覆盖 Linux 旧标题栏留白 | `dialog.tsx:38-40`、`alert-dialog.tsx:29-30` |
| Electron drag 冲突 | `DialogContent` 整体 `[app-region:no-drag]`，否则右上关闭按钮会被窗口拖拽吞掉 | `dialog.tsx:67-69` |
| Linux 顶部补偿 | 居中弹窗会被共享 `DialogContent` 补偿标题栏高度；顶部定位面板必须在 `platform-linux-desktop` 变体里重写 `top` | `command-center/CommandCenterDialog.tsx:69-74`、`docs/ui/quickpick-command-palette.md:8` |
| 更新独立窗 | 宽度 480px < `sm` 断点，故按钮用 `edgeToEdge` 分支强制 `flex-row`，不依赖 `sm:flex-row` | `UpdateStatusDialog.tsx:171-181` |
| 移动/窄屏确认 | YOLO 与 AlertDialog footer `grid grid-cols-2`，按钮最小高 44px，允许换行 | `ConfirmDialog.tsx:189-210`、`docs/ui/yolo-mode-confirmation.md:52` |
| 手机远控 dock | 交互卡与 composer 同列，卡片限高后内部滚动 | `ElicitationDialog.tsx:964-980`、`PermissionDialog.tsx:896-900` |
| 迁移向导侧栏 | `md` 以下隐藏侧栏，只留主区 | `OnboardingDialogParts.tsx:54` |
| 职业引导双栏 | `lg:grid-cols-2`，窄屏单列；矮窗（`max-height:740px`）收紧头部/间距 | `OccupationOnboarding.tsx:285-286`、`OnboardingHeader.tsx:19` |

---

## 8. mygo 复刻建议（P0 最小实现）

可用原语：`DialogBase`（`api_gen.go:1382`，给出 backdrop + panel 两个 Element）、`Modal`（`:1785`）、`AlertDialog`（`:918`，返回按钮索引）、`Popover`/`PopoverBase`（`:1938`/`:1963`）、`MenuBase`（`:1729`）、`TooltipBase`（`:3082`）、`ToastBase`/`ToastViewportBase`（`:2909`/`:2943`）、`Overlay`（`:1927`）、`Scroll`（`:2185`）、`TextInput`（`:2787`）、`TextArea`（`:2737`）、`Checkbox`（`:1068`）、`Spinner`（`:2459`）。

```go
// 1) 统一「对话框皮肤」：圆角 16、popover 背景、1px 边框、p-4/p-5、z 顺序靠后
func dialogPanel(c *ui.Context, maxW float32) ui.Element {
    return ui.Box(c).Width(maxW).Radius(16).
        Background(c.Theme().Popover).Border(1, c.Theme().PopoverBorder).
        Padding(16).Shadow(ui.ShadowMD)
}

// 2) 标准二次确认：标题 18px semibold + 描述 + [取消 secondary][确认 primary/destructive]
func confirmDialog(c *ui.Context, req ConfirmRequest, open *bool) {
    ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
        backdrop.Fill(c.Theme().Black.WithAlpha(0.60))   // 遮罩 60%
        panel.Use(dialogPanel(c, 448))                    // sm:max-w-md
        ui.Text(c, req.Title).FontSize(18).SemiBold()
        ui.Text(c, req.Description).FontSize(14).Color(c.Theme().Subtle)
        ui.Row(c).Justify(ui.End).Gap(8)
        cancelButton(c, "esc")     // secondary, h-36
        confirmButton(c, "⏎")     // destructive 时红色且初始焦点给取消
    })
}

// 3) 会话内权限卡：不是 Modal，直接放在时间线 dock 的 Column 末尾
ui.Column(c).Width(conversationWidth).Radius(16).Border(1, border).
    Background(popover).Padding(12)
//   头部标题 → 工具详情块 → 选项列表（每项 h≈36、圆角 12、选中态 bg-selected）

// 4) 命令面板：顶部浮层 + 单输入 + 结果列表
ui.Box(c).Width(512).Radius(16).Background(popover).Border(1, popoverBorder)
ui.TextInput(c, &query).AutoFocus()          // 自定义 h-8 胶囊外壳更接近原样式
ui.Scroll(c, func() { /* 每行 h-32，选中行 bg-menu-hover，右侧快捷键 pill */ })
```

P0 落地顺序：
1. 对话框皮肤 + 遮罩 + 焦点陷阱（`DialogBase` + 自绘取消/确认按钮 + 键盘 Esc/Enter）。
2. `ConfirmDialogHost` 等价物：单例 store + 标准/compact/destructive/必确认四种形态。
3. 会话内权限卡与问答卡（放在 composer 上方同一列，非模态，键盘 1/2/3、↑↓、Enter、Esc）。
4. 命令面板（QuickPick 尺寸档）与 `Cmd+F` 查找浮层。
5. 附件/图片预览（`rounded-xl`，内容 `max-h-[72vh]`）。
6. 迁移向导、远程向导、Bots 等 P1 页面级弹窗（`max-w-2xl`/`max-w-4xl` + 左侧步骤栏）。

---

## 9. 相关规格索引

- `docs/ui/confirm-dialog.md`（Esc 取消 / Enter 确认，单例 Promise）
- `docs/ui/yolo-mode-confirmation.md`（风险清单、勾选门槛、按钮语义）
- `docs/ui/login-page.md`、`docs/ui/oauth-avatar-flow.md`
- `docs/ui/onboarding-migration-flow.md`、`docs/ui/onboarding-session-unlimited-scan.md`
- `docs/ui/remote-directory-browser.md`、`docs/ui/ssh-config-alias.md`
- `docs/ui/quickpick-command-palette.md`、`docs/ui/command-center-cmd-k.md`、`docs/ui/task-find-dialog.md`
- `docs/ui/shared-image-preview-dialog.md`、`docs/ui/assistant-media-preview.md`
- `docs/ui/settings-header-breadcrumb.md`（顶栏安全区，弹窗内部不进入面包屑）
- `docs/ui/ask-user-question-header-title.md`、`docs/ui/chat-message-queue.md`（dock 协同）

---

## 10. 未确认项

1. **`DialogContent` 的平台补偿**：`command-center-cmd-k.md`/`quickPick` 注释提到 Linux 桌面会给居中弹窗补偿标题栏高度（`CommandCenterDialog.tsx:69-74`），但 `components/ui/dialog.tsx` 内未见该补偿实现，推测在 `styles.css` 的 `platform-linux-desktop` 变体或未读样式中；补偿的具体 px 未确认。
2. **会话内卡的 dock 容器样式**：`V4InteractionDialogs` 只返回卡片，外层 Column 的宽度/间距由 `SessionPane` 时间线容器决定（`SessionPane.tsx:6534` 附近），未逐个读取该容器的 `className`，卡片最大宽度与 column 的精确关系未确认。
3. **`PermissionDialog` 的「保存工作流」限高**：`max-h-[min(72dvh,42rem)]` 与 `@media(min-height:36rem)` 的切换点行为已读源码（`PermissionDialog.tsx:891-915`），但矮屏（横屏手机）实测未做，是否会与 composer 争高未确认。
4. **`DirectoryBrowser` 的 Esc 捕获范围**：根 `div` 用 `onKeyDown`（非 capture），若焦点在输入框内是否仍能冒泡到根未实测（`DirectoryBrowser.tsx:396`）。
5. **`UpdateStatusDialog` 主窗遮罩**：`showOverlay` 默认 true（`:40`、`:279`），由 `UpdateStatusDialogController` 决定；主窗与独立窗的具体调用参数未逐一确认。
6. **`BotsDialog` 的关闭/键盘**：只确认了容器与两栏布局（`BotsDialog.tsx:1012-1100`），未读 Footer/关闭按钮/ESC 处理，未确认。
7. **`ImagePreviewSurface` 的层级与 Esc**：工具条、绘图栏 z-20/z-30 已读，但整个预览层是否 `Modal`/`Overlay` 挂载、Esc 是否走"有编辑则确认"路径，只在规格中描述（`shared-image-preview-dialog.md:33`），源码层未确认。
8. **`CommandCenterDialog` 的范围 tabs 键盘**：tabs 是自绘 `role=tablist`（`CommandCenterDialog.tsx:1017-1050`），未读到左右箭头切换 tab 的实现，是否仅鼠标点击未确认。
9. **`TaskFindDialog` 的非模态语义**：`Dialog modal={false}`（`TaskFindDialog.tsx:363`）+ 自绘顶部浮层（`:351`）两条渲染路径的取舍条件未读全，未确认何时使用哪条。
10. **嵌套弹窗栈的焦点顺序**：依赖 Radix 的自动焦点管理（`ConfirmDialog.tsx:245-250`、`AlertDialogHost.tsx`），未验证"确认框内再开 Select/Popover"再关闭后焦点落点的实际表现。
