# 对话输入框改动审查记录

> 日期：2026-11-18（Asia/Shanghai）
> 审查对象：`apps/zcode-go` 未提交的 Composer / 执行档位 / 项目偏好相关改动
> 代码基线：`feat/mygo-agent-core` @ `9ec898d0` + 工作区未提交改动
> 说明：审查期间另一个会话仍在写入，因此本文记录的是**审查快照**，不是对后续版本的最终背书。

## 1. 结论

输入框的视觉外壳、菜单切换与编辑器单一表面改造基本可用，但**不应直接合入**：

- 默认执行档位改成 `plan` 后，方案批准并不能解除权限服务的只读闸门，普通写文件会继续被拒绝。
- 启动时的档位投影依赖 `PlanCtrl`，但构造阶段它还没注入；`plan` 档位会出现“界面已选、计划控制器未进入”的不一致。
- 项目级档位继承已有雏形，但读取路径缺少“项目没有偏好时恢复全局值”的规则，切换项目后仍可能沿用上一个项目的档位。
- 新增的输入区视觉规范把窄窗口浮层不裁切列为验收项，但当前只验证了 1180px 宽度，未覆盖该边界。

## 2. 阻断问题

### 2.1 批准方案后写操作仍被 Plan 闸门拒绝

**严重程度**：高（会阻断正常编码流程）

**现状**

- `config.DefaultPermissionMode` 被改为 `plan`：`internal/config/config.go:69-72`
- `permission.Check` 把 `mode == ModePlan` 也视为 Plan 闸门：
  `internal/core/permission/permission.go:197`
- Plan 闸门位于授权判断之前，命中后直接拒绝所有非只读工具：
  `internal/core/permission/permission.go:213-219`
- `ApprovePlan` 只是把状态改成 `approved`，没有改变权限服务的 `mode`：
  `internal/core/plan/controller.go:131-145`
- `IsInPlanMode()` 在 `approved` 后已返回 `false`：
  `internal/core/plan/controller.go:68-73`

因此批准方案后，实际执行仍会同时满足：

```text
plan.Controller.status = approved
permission.Service.mode = plan
→ planMode = true
→ write / edit 等副作用工具 = deny
```

**复现（本次审查实际执行）**

构造 `permission.NewService(Options{Mode: ModePlan})`，挂上
`plan.Controller.IsInPlanMode` 与 `GrantTools`；提交方案并以 `write` 作为
`allowed_prompts`，调用 `ApprovePlan()` 后再发一次 `write` 权限检查，结果：

```text
status=approved inPlan=false decision=deny
reason=plan mode only allows read-only tools; call ExitPlanMode to submit the plan
```

同一检查在批准前也是 `deny`，说明“批准后获得写权限”的承诺当前不成立。

**影响**

- 全新配置默认进入 `plan` 的用户，完成“计划 → 批准”后仍无法改文件、跑有副作用的命令。
- 现有测试只覆盖档位切换与计划状态，没有覆盖“批准后执行”的权限结果：
  `internal/ui/plan_mode_test.go:11-75`
- 新增文档 `docs/config/settings-spec.md:259-261` 明确写了“用户批准后才获得写权限”，与实现不符。

**建议**

1. 不在“计划开关”尚未与权限档位拆分前，把 `DefaultPermissionMode` 设为 `plan`；
   至少先回到 `guarded`。
2. 或把 `plan` 从权限模式中拆成独立 `planEnabled` 状态，批准后退出 Plan 闸门并保留
   基础档位（`guarded` / `build` 等）。
3. 增加一条回归测试：`plan → 提交方案 → 批准 → write` 的最终权限必须是 `Allow`，
   且方案未申请的写工具仍应被拒绝。

### 2.2 启动时 `plan` 不会进入计划控制器

**严重程度**：高（默认档位下首次启动行为不一致）

`NewChatApp` 在构造阶段调用 `syncPermissionModeFromConfig()`：

`internal/ui/chat.go:328-331`

但 `PlanCtrl` 是宿主在构造之后才注入的：

```go
chatApp = internalui.NewChatApp(...)
chatApp.PlanCtrl = rt.PlanCtrl
```

`cmd/app/main.go:70-71`

`syncPermissionModeFromConfig()` 内部通过 `applyPlanModeFor()` 尝试开启计划模式：

`internal/ui/plan_mode.go:48-58`、`:89-98`

此时 `app.PlanCtrl == nil`，函数直接返回。结果是：

```text
配置 permission.mode = plan
界面 PermissionMode = plan
PlanCtrl 初始状态 = none
```

直到用户手动切换一次档位，计划控制器才会与界面一致。默认值改成 `plan`
会把这条路径变成新用户的主路径。

**建议**

- 把计划状态同步放到 `PlanCtrl` 注入之后，或在设置 `PlanCtrl` 时补一次
  `applyPlanModeFor(app.PermissionMode)`。
- 增加构造后首帧断言：配置 `plan` 时 `PermissionMode` 与
  `PlanCtrl.IsInPlanMode()` 必须同时成立。

## 3. 中风险问题

### 3.1 项目偏好缺少“回退到全局档位”的读取规则

**位置**

- `internal/ui/project_execution.go:18-44`
- `internal/ui/chat.go:839-841`

**现状**

`applyProjectExecutionLocked(projectID)` 在项目存在 `Execution` 时覆盖界面档位；
项目没有 `Execution` 时直接返回，注释写明“保留当前全局选择”。

这在“当前值刚好是全局值”时成立，但切换项目时不一定成立。例如：

```text
全局 config.permission.mode = guarded
项目 A 的 Execution.PermissionMode = yolo
在 A 中新建任务 → UI = yolo
切到从未配置过的项目 B 新建任务 → B 没有 Execution → UI 继续是 yolo
```

用户会以为 B 使用全局 `guarded`，实际沿用了 A 的 `yolo`。项目级继承因此不是
“各自偏好”，而是“上一个项目的档位泄漏到下一个项目”。

**建议**

- 读取项目偏好前先明确基线：项目有记录用项目值，没有记录恢复全局
  `config.permission.mode`（并按同样顺序回调运行时）。
- 补一个 A（yolo）→ B（无记录）→ B 应为全局值的回归用例；现有
  `project_execution_test.go` 只覆盖“B 预先被手动改成 build”，没有覆盖无记录回退。

### 3.2 闲时任务允许选择 `plan`，但无人值守无法完成审批

**位置**

- `internal/ui/shell_view.go:1210-1233`（四个档位全部可选）
- `internal/ui/chat.go:742-750`（直接入队）
- `internal/agent/automation_runner.go:102-117`（无人值守权限服务）

**现状**

闲时任务弹窗把 `availableModes` 全部列出，`plan` 也会被写入队列。无人值守执行时
没有交互式审批方，结合 2.1 的 Plan 闸门，任务会进入队列后执行失败，而不是在创建时
提示用户选择可执行档位。

**建议**

- 闲时任务入口排除 `plan`，或把它明确标注为“需要人工审批，当前不可用于闲时任务”。
- 如果保留，至少要在创建时阻止入队并给出原因，而不是把失败留到后台执行时。

### 3.3 窄窗口下输入区浮层仍会被裁切

**位置**

- 浮层固定宽度：`internal/ui/composer.go:575-580`（模型菜单 328px）
- 工具栏最小宽度依赖会话列：`internal/ui/chat.go:424`（`ConversationMinWidth = 360`）
- 新规范验收项：`docs/ui-reference/12-go-composer-layout-spec.md:172`

**现状**

- 1180px 宽度下，模型菜单的右边缘约为 `676 + 328 = 1004px`，明显越过输入卡右边界，
  视觉上像从底部工具条“外挂”出来。
- 在 420px / 380px 窗口宽度下，点击“选择模型”触发器本身已经落在窗口外：

```text
w=420 "选择模型" rect={X:555 Y:491 W:0 H:28}
w=380 "选择模型" rect={X:575 Y:501 W:0 H:0}
```

这不是本次新引入的布局缺陷（HEAD 上同样溢出），但本次新增规范把它列为验收项，
而新增测试只覆盖 1180px、断言“菜单能打开”，没有覆盖边界。

**建议**

- 给模型/模式/容量浮层设置 `MaxWidth(window - margin)`，或按剩余空间自适应收起
  次要文本。
- 在 380 / 420 / 520 / 720 / 1180 宽度下增加几何断言：菜单矩形必须在窗口内，
  且触发器不能是零宽。
- 如果当前版本明确不支持窄窗口，应在新规范中写明适用最小宽度，不能用未通过的
  验收项冒充已覆盖。

### 3.4 模型菜单打开时会遮盖输入区正文

**位置**：`internal/ui/composer.go:575-580`

模型菜单向上展开，高度约 400px；在 800px 高的测试窗口中，菜单底部会覆盖输入框
正文区域。这个行为是否可接受需要产品确认；如果设计目标是“输入框像工作台而不是
一组悬浮卡片”，那么模型菜单应避免遮住当前输入内容，至少需要限制高度或把输入区
推向下方。

## 4. 已验证可用

以下行为在本次审查快照中通过：

| 项目 | 证据 |
| --- | --- |
| 编辑器只保留外卡一层表面 | `TestComposerEditorUsesOuterSurfaceOnly` 通过 |
| 模式 / 容量 / 模型 / 附件四个菜单可点击打开与再次点击关闭 | `TestComposerToolMenusToggleFromTheirTriggers` 通过 |
| 菜单之间一次点击即可切换 | 临时探针验证：模式 → 容量 → 模型均一次点击切换成功 |
| 外部点击与 Escape 由 `ui.PopoverBase` 统一处理 | 源码 `mygo/ui/base.go:649-684`；未单独编写 UI 测试 |
| composer 相关测试 | `go test ./internal/ui -run 'Composer\\|Model\\|Context\\|Effort'` 通过 |

## 5. 验证状态与跨范围失败

本次审查结束时：

- `go test ./internal/ui`：最后一次运行**失败**，失败项为
  `TestSettingsSavePersistsAndSwapsModel` 与 `TestComposerModelMenuUsesSavedSelection`；
  这两项与“未配置 Key 的模型默认禁用”迁移有关，不是输入框视觉改动本身。
- `go test ./internal/config`：失败项
  `TestConfig_SaveAndLoadWithEnvFallback`、`TestEnsureProvidersDisablesUnreadyModels`、
  `TestEnsureProvidersDoesNotRewriteUserState`，同样属于供应商默认状态、而非本次
  输入框改动。
- `go test ./...`：最后一次全量运行仍因上述 `config` 用例失败而返回非零；另有一次
  运行被 `internal/terminal::TestScrollbackKeepsScrolledLines` 超时干扰，该终端失败
  与本次改动无关。

因此本文的“输入框可合入性”结论仅基于定向测试与源码检查；全量基线需要另一会话完成
供应商迁移后再复跑，不能把当前全量失败写成“已通过”。

## 6. 建议的修复顺序

1. 先恢复默认档位，或拆分 `plan` 与基础权限档位，确保“批准后能继续执行”。
2. 修正 `NewChatApp` 构造后的计划状态同步，补首帧一致性断言。
3. 修正项目偏好的无记录回退，补 A→B 回归用例。
4. 处理闲时任务的 `plan` 入口，或明确禁用。
5. 再处理模型浮层的窄窗口与遮挡问题，并补几何测试。
6. 最后统一跑 `go test ./...`，并人工复核 `/tmp/cofellow-p1-*.png` 快照。
