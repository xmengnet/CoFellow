# 输入区 · 权限模式与计划模式

> 作用：记录原版输入区左侧「模式」这一组按钮的**点击/热键各自的触发动作、写了哪份状态**，
> 作为 Go/mygo 版改造依据。外观数值见 [04-composer.md](04-composer.md) §5.4 / §6.4。
> 源码坐标以当前检出为准。
>
> **相关规格**：Go 侧档位的产品规则已写在 [../settings-spec.md](../../config/settings-spec.md) §7，
> 计划模式的会话语义写在 [../runtime-flow-spec.md](../../kernel/runtime-flow-spec.md) §4。
> 本文只记录**原版的交互**与**两者差异**；改实现前必须先读 §7 的阻断清单。

---

## 1. 控件清单

| # | 控件 | 位置 | Go 版对应 | 语义 |
| :-: | --- | --- | --- | --- |
| 1 | 模式触发器 `V4ComposerModeSwitch` | 工具栏左侧，`+` 右边 | `renderModeSelector` | 图标 + 当前权限模式名 + 箭头 |
| 2 | 模式面板（Dropdown） | `side=top`、宽 256px | `composerPopover` | 第一行「计划」勾选项，分隔线后是 3 个权限单选 |
| 3 | Plan marker（独立小按钮） | 仅 `planEnabled` 时出现，在模式触发器右侧 | **无** | 灯泡↔X 切换的「取消下次提交的计划模式」 |
| 4 | 快捷键 `Ctrl+Shift+M` | 全局 | 无 | 循环权限模式，不开菜单 |
| 5 | 完全访问确认弹窗 | 切到 `yolo` 时 | 无 | 二次确认后才落值 |

**注意：「计划模式」在原版不是权限四选一里的一项。** 权限是 3 选 1（build / guarded / yolo），
plan 是独立的**布尔勾选**，可以和任一权限并存。Go 版目前把 plan 当成四选一里的一项，
这是最根本的语义差异。

---

## 2. 动作速查

| 用户动作 | 原版行为 | 是否关面板 | 写入什么 |
| --- | --- | --- | --- |
| 点模式触发器 | 打开面板 | 打开 | 无 |
| `Ctrl+Shift+M` | 按选项顺序切到下一个权限模式（不弹菜单） | — | 下次提交的 mode（yolo 仍走确认） |
| 点「计划」勾选项 | `onSwitchMode(checked ? "plan" : "plan-off")` | 关闭 | `planEnabled` 布尔；并处理 mode 与 plan 的互斥 |
| 点某个权限单选 | `requestSwitchMode(mode)` | 关闭 | 下次提交的 mode |
| 点某个权限单选 = 完全访问 | 先弹「要启用完全访问吗？」确认；确认后才 `onSwitchMode("yolo")` | 关闭 | 同上 |
| 确认框取消 | 不写任何状态，面板已关闭 | — | 无 |
| 点 Plan marker | `onSwitchMode("plan-off")` | — | `planEnabled = false` |
| 悬停模式触发器 | Tooltip「切换模式」+ 快捷键键帽 | — | 无 |
| 点面板外 / `Esc` | 关闭；焦点回输入框（触屏不回、有待确认弹窗时不恢复） | 关闭 | 无 |

---

## 3. 模式与 Plan 的互斥规则（核心逻辑）

源码：`packages/ui/src/v4/composer/useDraftConfigControl.ts:1049-1069`。

```text
onSwitchMode("plan")     → mode = (当前是 plan ? "build" : 保持当前)；planEnabled = true
onSwitchMode("plan-off") → mode = (当前是 plan ? "build" : 保持当前)；planEnabled = false
onSwitchMode("build"|"guarded"|"yolo"|"edit") → mode = 该值；planEnabled 不变
```

展开说：

- 勾上「计划」时，若当前权限本身就是 `plan`（历史数据），把它改成 `build`，避免 mode 和 plan 双重表达。
- 关掉「计划」时同样把 `mode=plan` 归一到 `build`。
- 切权限不影响 `planEnabled`：可以「自主模式 + 计划」并存。

Go 版当前是：`PermissionModePlan` 是四选一之一，`selectPermissionMode` 会
`PlanCtrl.EnterPlanMode()` / `LeavePlanMode()` 联动。**改造需要决定**：
是引入「权限 + plan 布尔」二维模型，还是保留 Go 现有的一维模型但把 UI 表达对齐。
（见 §7 决策 1）

---

## 4. 触发器规格

源码：`packages/ui/src/v4/composer/V4ComposerModeControls.tsx:118-147`。

| 项 | 值 |
| --- | --- |
| 尺寸 | `h-7`（28px）；`gap-1`；`rounded-lg`；`px-2` |
| 字号 | `text-ui-base` |
| 结构 | 图标 16px → 文案 `RollingToolbarLabel` → `ChevronDownIcon` 14px |
| 默认背景 | ghost：透明；hover / 展开 `bg-hover` |

### 4.1 图标与配色（按当前权限）

| 权限 | 图标 | 颜色 |
| --- | --- | --- |
| `build` / `default` | `HandIcon` | 默认前景 |
| `plan` | `NotepadText` / 灯泡 | 默认前景 |
| `guarded`（自主） | `ShieldCheckIcon` / Shield | `text-icon-blue`（hover / 展开保持） |
| `yolo`（完全访问） | `ShieldAlertIcon` | `text-warning`（hover / 展开保持） |
| `edit`（历史值） | `ShieldCheckIcon` | 默认 |

配色是**持续状态色**，不是靠 hover 才出现——高权限必须让人一眼看见风险。
Go 版当前四态全部用默认前景色，缺这套语义色。

### 4.2 文案

来自 `mode.label.glm.*` 本地化映射（`display-help.ts`），不是协议原始 name：

| 值 | 中文 | 英文 |
| --- | --- | --- |
| `default` | 默认模式 | Default |
| `build` | 变更前确认 | Ask before changes |
| `edit` | 自动编辑 | Edit automatically |
| `plan` | 计划模式 | Plan mode |
| `guarded` | 自主模式 | Autonomous mode |
| `yolo` | 完全访问 | Full access |

面板里每行还有 `mode.description.glm.*` 的副标题（12px、`text-foreground-subtle`）。

### 4.3 压缩态

`data-composer-collapse-priority="1"`：工具栏空间不足时塌成 28px 方形按钮，
只留图标，隐藏文案与箭头（`group-data-[composer-compact=true]/mode:hidden`）。

---

## 5. 面板规格

源码：`packages/ui/src/v4/composer/V4ComposerModeControls.tsx:149-204`。

| 项 | 值 |
| --- | --- |
| 宽 | `w-64`（256px） |
| 方向 | `side=top`、`sideOffset=4` |
| 行高 | `min-h-13`（52px）、`items-start gap-3 py-2`（标题 + 两行文案需要更高行） |
| 图标 | `size-4.5`（18px），`mt-0.5` 与首行文字对齐 |

结构：

```text
[☑ 灯泡 · 计划模式]
      编辑前先出计划，确认后再实施。          ← 副标题
──────── 分隔线 ────────
(•) 🖐 变更前确认 / 改文件前先问我
( ) 🛡 自主模式 / 在有风险时询问
( ) 🛡⚠ 完全访问 / 减少确认次数
```

- 第一行是 `DropdownMenuCheckboxItem`（可勾可不勾），后面才是 `RadioGroup`。
- 勾选/单选标记：checkbox 自带方勾；radio 是左侧圆点语义（Radix 默认）。
- `plan` 这一项**从权限单选里被过滤掉**（`modes.filter(m => m.id !== "plan")`）。

### 5.1 Plan marker（独立按钮）

源码：`V4ComposerModeControls.tsx:206-232`。

- 出现条件：`draftConfig.planEnabled === true`。
- 前面有一条 `1px × 12px` 的竖向分隔线（`bg-border`）。
- 内容：灯泡图标 + 「计划」文案；**hover / focus 时灯泡换成 X**（`group-hover/plan:hidden` +
  `hidden group-hover/plan:block`），表达「点这里取消」。
- Tooltip：`chat.plan.removeMarker` =「取消下一次提交的计划模式」。
- 点击：`onSwitchMode("plan-off")`。
- 压缩优先级 `2`：空间不足塌成方形图标。

Go 版完全没有这个 marker——它的「计划模式」本身就是触发器显示的一项，勾选态无从表达。

### 5.2 关闭行为

- 关闭后恢复输入框焦点，但：
  - 有「完全访问」待确认弹窗时不恢复；
  - 触屏设备不恢复（避免拉软键盘）。

---

## 6. 完全访问确认

源码：`packages/ui/src/hooks/useConfirmDialog.ts:22-60`、`packages/ui/src/ConfirmDialog.tsx:78-210`。

| 项 | 行为 |
| --- | --- |
| 触发条件 | `nextMode === "yolo" && currentMode !== "yolo"` |
| 弹窗内容 | 标题「要启用完全访问吗？」+ 三类能力清单（文件 / 终端命令 / 网络与应用）+ 风险说明 + 确认按钮 |
| 确认 | 才执行 `onSwitchMode("yolo")` |
| 取消 | 不写状态；面板已关，不回滚 |
| 去重 | 已有同 presentation 的待确认请求时，重复触发直接忽略 |
| 失效 | scope（workspace/session）或当前 mode 变化时 abort 旧的确认，避免「确认把权限写进后来切到的任务」 |

**这是 Go 版完全缺失的一环**，而 Go 的 `yolo` 是真实生效的高权限档位。

---

## 7. Go 版当前默认档位的前置阻断（先读这段再动手）

另一个会话已把 `config.DefaultPermissionMode` 从 `guarded` 改成 `plan`
（`internal/config/config.go:69-72`），并同步写了 `docs/config/settings-spec.md` §7 与
`docs/kernel/runtime-flow-spec.md` §4 的规则。这与本文件的 UI 改造**有直接冲突**，必须先解决：

| 事实 | 位置 | 后果 |
| --- | --- | --- |
| `mode == ModePlan` 会被当作 Plan 闸门 | `internal/core/permission/permission.go:197,213-218` | 档位处于 plan 时，所有非只读工具 `Deny` |
| `ApprovePlan` 只把 status 改成 approved + 发 Grants | `internal/core/plan/controller.go:132-145` | **不改权限服务的 mode** |
| `IsInPlanMode()` 在 approved 后为 false | `internal/core/plan/controller.go:68-73` | 闸门里的 `s.planMode()` 分支不再命中，但 `mode == ModePlan` 仍然命中 |

结果：`plan → 提交方案 → 批准 → write` 依然 `deny`，reason
`plan mode only allows read-only tools; call ExitPlanMode to submit the plan`。
`docs/config/settings-spec.md` §7.2 写的「用户批准后才获得写权限」**当前不成立**。

这条同时也是本文件 §9.1 决策 1 的现实理由：**「计划」必须从权限档位里拆出来**，
否则「批准后继续执行」这个承诺无法实现。

因此建议的实施顺序是：

1. 先把 `plan` 拆成独立布尔（或让 `ApprovePlan` 同步把权限 mode 切回基础档位），
   让「批准 → 可写」成立；
2. 再做本文件的 UI 对齐（面板分组 / 语义色 / marker / 确认框）。

顺序反了会把「默认档位是 plan + 批准后不能写」变成新用户的默认体验。

另有两处已存在的相关缺陷（同属本文件范围）：

| 缺陷 | 位置 | 说明 |
| --- | --- | --- |
| 启动时 `plan` 不进 PlanCtrl | `internal/ui/chat.go:330` vs `cmd/app/main.go:71` | `syncPermissionModeFromConfig` 在构造期调用，此时 `PlanCtrl` 尚未注入，`applyPlanModeFor` 直接返回 → 界面 plan、控制器 none |
| 项目偏好无记录时不回退全局 | `internal/ui/project_execution.go:28-30` | `p.Execution == nil` 时直接返回「保留当前值」，切到没配置过的项目会沿用上一个项目的档位 |

`docs/config/settings-spec.md` §5.5 声明的「全局回落」规则与第二条的实现不一致，
改 UI 前要先修，否则下拉框显示的值和实际执行策略可能不是同一份事实。

---

## 8. Go 版现状对照

源码：`apps/zcode-go/internal/ui/composer.go:356-448`、`apps/zcode-go/internal/ui/plan_mode.go`。

| 项 | 原版 | Go 现状 | 差距 |
| --- | --- | --- | --- |
| 维度 | 权限 3 选 1 + plan 布尔（可并存） | 四选一（plan 是其中一项） | 语义不同 |
| 触发器 | 图标 + 名称 + 箭头，高权限带状态色 | 图标 + 名称 + 箭头，全部默认色 | 缺语义色 |
| 面板 | checkbox + 分隔线 + 3 radio，52px 高 | 4 行 32px 逻辑行，无分隔线 | 结构不同 |
| Plan marker | 有，可取消 | 无 | 缺 |
| 热键 | Ctrl+Shift+M 循环 | 无 | 缺 |
| yolo 确认 | 有 | 无 | **缺安全护栏** |
| 写入 | 下次提交的 mode | `selectPermissionMode` 立刻写盘 + 通知宿主 | 语义不同（见决策） |
| 会话级 plan 状态 | 随提交 | `PlanCtrl` 单例 + 切会话 `resetPlanStateLocked` | Go 更严格，保留 |
| 默认档位 | `build` + `planEnabled=false` | `plan`（另一会话刚改） | 见 §7 |

Go 已有件：`availableModes`（含 title/desc/icon，key 已改为 `config.PermissionMode*` 常量）、
`composerTrigger`、`composerPopover`、`normalizePermissionMode`、`selectPermissionMode`
（唯一写入口）、`appModal`（确认弹窗可用）、`toast`。
`modeOptionOf` 已统一 Composer 菜单 / 设置页 / 闲时任务弹窗三处的展示名（`permissionModeLabel`
也改为调它），改造时不要另起一份映射。

---

## 9. 改造要点与待决策

### 9.1 决策

1. **是否拆成「权限 + plan 布尔」**。
   - 若拆：需要新增 `PlanEnabled` 界面字段与提交字段；`selectPermissionMode` 改为「权限切换」，
     另加 `setPlanEnabled`；`PlanCtrl` 联动改由两者共同决定。
   - 若不拆：保留四选一，但面板至少要区分「计划」与「权限」，并把 marker 的表达换成
     「当前处于计划模式」的提示块，而不是混在同一组单选里。
   - **建议：必须拆**。理由见 §7——不拆就无法实现「批准方案后获得写权限」，
     而 `docs/config/settings-spec.md` §7.2 已经把这句承诺写进规格了。
2. **写入语义**：Go 现状立刻写盘 + 通知宿主；原版只改下次提交。同 13 文档决策 1，
   两者要一起定，不然模式/模型会出现不一致的写入时机。
3. **默认值**：原版默认 mode=`build`、`planEnabled=false`；Go 现在默认 `PermissionModePlan`。
   - 若按 1 拆开：`planEnabled=true` 可以作为默认（首轮只读更安全），但基础权限要有值
     （建议 `build` 或 `guarded`），这样批准后能直接继续执行。
   - 若不拆：**建议先把默认值退回 `guarded`**，等拆分落地再考虑改回 plan；
     否则新用户第一条任务就会卡在「批准了也不能写」。

### 9.2 可以直接落地

前置：先解决 §7 的三条阻断，否则 UI 做完也只是把不一致提前暴露出来。

- [ ] 面板分组：第一行「计划」勾选（或用当前一维模型映射成「计划模式」开关）→ 分隔线 → 权限单选
- [ ] 行高提到 44–52px，标题 + 副标题两行；图标 18px
- [ ] 触发器语义色：`guarded` → 蓝，`yolo` → warning，且 hover/展开不回退
- [ ] Plan marker：当前处于计划模式时，模式触发器右侧出现灯泡按钮，点击退出计划模式
- [ ] `Ctrl+Shift+M` 按配置顺序循环权限模式
- [ ] **切到完全访问前弹确认框**（用 `appModal`，文案照 `mode.yoloConfirmation.*`）
- [ ] 压缩态：空间不足塌成 28px 图标按钮（先做手动阈值，后续接工具栏测量）
- [ ] 闲时任务弹窗：`plan` 档位要么排除，要么标注「需要人工审批，不可用于闲时任务」
      （`internal/ui/shell_view.go:1210-1233` 现在四档全可选，无人值守时必然失败）

### 9.3 验收清单

- [ ] `go test ./internal/ui -run 'Plan|Mode|Composer'` 通过
- [ ] 切 `guarded` 后触发器持续蓝色，切 `yolo` 持续 warning 色，切其它回默认色
- [ ] 首次切 `yolo` 弹确认；取消后模式不变
- [ ] 处于计划模式时有 marker，点 marker 后退出且横幅消失
- [ ] `Ctrl+Shift+M` 循环顺序与面板选项一致，末项回到首项
- [ ] 面板关闭后焦点回输入框
