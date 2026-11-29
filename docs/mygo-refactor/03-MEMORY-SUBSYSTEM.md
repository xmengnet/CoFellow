# 03 - 记忆系统（Memory System）完全兼容规格

ZCode 的记忆系统之所以深受用户喜爱，核心在于它没有采用复杂的本地向量数据库，而是采用**纯文件化（Markdown + YAML Frontmatter）+ 两阶段辅助模型决策（Two-stage Recall）+ 异步双 Agent 闭环（Extraction & Dream）**。

Go 重构版必须在文件格式、路径规则和决策逻辑上与 ZCode 保持 **100% 互操作兼容**。

---

## 1. 存储结构与文件规范

### 1.1 目录拓扑
```text
~/.zcode/cli/memories/projects/<project-hash>/memory/
├── MEMORY.md                   # 记忆索引（每会话注入系统提示，见 §2.4）
├── user-role.md                # 独立事实文件 1
├── code-style-preference.md    # 独立事实文件 2
├── .consolidate-lock           # 闲时睡眠整理文件锁
```

- **路径计算**：`project-hash` 采用工作区真实路径的哈希值（Sha256 前 16 位），例如 `zcode-cc98cee34f2ddf49`。
- **隔离键是项目主目录，不是执行目录**：`ComputeProjectHash(项目主目录)`。
  worktree 会话的执行目录是 worktree cwd，但记忆库必须回溯源仓库那一份，
  否则每个 worktree 都会得到一份空白记忆（语义同「worktree 只是 cwd」）。
  实现见 `agent.Runtime.projectRootForSession` + `memoryClientsFor`。

### 1.2 单个记忆文件格式（Frontmatter + 正文）
每个 `.md` 文件记录一个独立事实：
```markdown
---
name: prefer-pure-go
description: 强调必须使用纯 Go 实现，杜绝引入任何 CGO 依赖
metadata:
  type: feedback
---

用户要求所有功能必须保持 `CGO_ENABLED=0` 编译，底层能力通过 purego 动态绑定。

**Why:** 保留极致便携的交叉编译体验与极小的二进制体积。
**How to apply:** 审查任何引入的第三方库，拒绝包含 C 代码的绑定。参见 [[architecture-rules]]。
```

- **四大类型（metadata.type）**：
  - `user`: 用户的身份、角色、技术栈偏好。
  - `feedback`: 用户给出的明确行为纠正、工作方式指导（必须包含 Why 和 How to apply）。
  - `project`: 项目的特定背景、外部不可推导的业务目标或约束。
  - `reference`: 外部资源指针、文档链接、看板。
- **双向链接**：正文使用 `[[slug-name]]` 关联其他记忆条目。

### 1.3 `MEMORY.md` 索引格式
`MEMORY.md` 是一张轻量索引，每行一个条目，**禁止包含正文内容**：
```markdown
- [纯 Go 无 CGO 约束](prefer-pure-go.md) — 强调必须使用纯 Go 实现，杜绝引入任何 CGO 依赖
- [用户技术偏好](user-role.md) — 资深架构师，关注代码性能与简洁设计
```

---

## 2. 两阶段检索（Two-stage Recall）

> **默认关闭。** 对齐原版 ZCode 的默认分支：只注入 Memory 说明 + `MEMORY.md` 索引，
> 由模型按需用 `Read`/`Grep` 查记忆正文。要启用本节的两阶段自动召回，在
> `~/.cofellow/config.json` 里写 `"memory": { "semanticRecall": true }`。
> 没有该字段（旧配置）一律按关闭处理。

### 2.1 触发条件
- 用户的 Prompt 属于真实用户非平凡输入（非 `<system-reminder>`，去空白后长度 ≥ 4）。
- 记忆总开关开启，且会话已绑定记忆库。
- **本会话尚未召回到字符预算上限**（`MemoryRecallSessionCharLimit = 61440`，见 §2.5）。
- 候选清单里**还有未召回过的文件**（全部召回完则直接短路，不再花模型调用）。

### 2.2 两阶段流程
```
[用户提交 Query]
       │
       ▼
[阶段 0: 从候选清单中剔除本会话已召回的文件]
       │   （去重发生在 Selector 之前，不是先选后滤——见 §2.5）
       ▼
[阶段 1: 扫描内存目录 Manifest]
  读取 memory 目录下所有 .md 文件的 Frontmatter:
  - filename
  - name
  - description
  - type
       │
       ▼
[阶段 2: 辅助模型选择器 (Selector Model)]
  向轻量模型发送结构化评估请求 (JSON Schema 强制输出)
       │
       ▼
[挑选出 <= 5 个最相关的 memory 文件]
       │
       ▼
[读取文件正文，组装为 <system-reminder> 追加到本会话的累积召回块]
       │
       ▼
[累积召回块整段注入系统提示词（无新命中时逐字不变）]
```

### 2.3 Selector 提示词与 JSON 契约
```text
System Prompt:
You are selecting memories that will be useful to the coding agent as it processes a user's query.
The first message lists the available memory files with their filenames and descriptions; subsequent messages each contain one user query.

Return a list of filenames for the memories that will clearly be useful to the coding agent as it processes the user's query (up to 5). Only include memories that you are certain will be helpful based on their name and description.
- If you are unsure if a memory will be useful, do not include it. Be selective.
- Be especially conservative with user-profile and project-overview memories. Match on what the question IS ABOUT.
- Do not re-select memories already returned for an earlier query.
```

**JSON Schema 结构**：
```go
type MemorySelectorResponse struct {
	SelectedMemories []string `json:"selected_memories"`
}
```

> 提示词里那句「Do not re-select memories you already returned for an earlier query」
> 只是软约束；**硬去重靠实现**（见 §2.5）。不能指望模型自己记住选过哪些。

### 2.4 MEMORY.md 索引注入

索引与召回是**两个层次**的信息，两者都进系统提示词：

| | 内容 | 作用 |
| --- | --- | --- |
| MEMORY.md 索引 | 一行一条指针（标题 + 链接 + 一句话描述） | 让模型知道**有哪些记忆存在**，可主动用 `Read` 去取 |
| 两阶段召回 | 按 query 精选的 ≤5 条正文 | 替模型**预先挑几条**最可能相关的 |

- **注入时机**：每个会话首次组装配系统提示词时读取一次，之后**缓存**在
  `loop.recallState.index`，不再重读。
  缓存而非每轮重读的理由：索引在会话中途几乎不变，且外部改写（Extraction/Dream）
  会让系统提示词在会话中途变化，破坏前缀缓存。
- **格式化口径**（`store.FormatMemoryIndexContent`，对齐原版 `index-content.ts`）：
  - 剥离开头的 YAML frontmatter 与顶层 HTML 注释（对模型无意义）；
  - 上限 200 行 / 25 000 字节；超限截断并附 `> WARNING: ...` 说明被截掉了多少，
    避免模型误以为「某条记忆不存在」；
  - **必须确定性**：同一份文件多次格式化结果逐字相同，否则前缀缓存失效。
- 读失败或缺文件按「没有索引」处理，绝不因为索引问题让本轮失败。

### 2.5 会话级去重与累积（关键语义）

同一份记忆在**一个会话里只注入一次**。状态记在 `loop.recallState`（每会话
TurnLoop 一个实例，天然按会话隔离，由 `turnMu` 串行保护）：

| 字段 | 含义 |
| --- | --- |
| `files` | 本会话已注入过的记忆文件名集合 |
| `block` | 累积的 `<system-reminder>` 召回正文 |
| `chars` | `block` 的字符数，对抗 61440 预算上限 |
| `index` / `indexLoaded` | 索引正文与其「已读取」标记 |

规则：
1. **去重必须发生在 Selector 之前**。把已召回的文件从候选清单里摘掉
   （`RecallExcluding`），而不是「先让 Selector 选完再过滤」。
   > 易错点：先选后滤会让 Selector 每轮都选中同一批「明显相关」的文件，
   > 过滤后得到空集，表现为「明明有记忆却永远召不到新的」。
2. **累积而非替换**。新命中的块追加到 `block`，旧的保留（模型不该忘掉已知信息）。
3. **无新命中时 `block` 逐字不变** → 系统提示词逐字不变 → 整条对话的前缀缓存持续命中。
   这是「每轮都在获取记忆」与「缓存命中率断崖」两个现象的共同根因修复。
4. **`SetMemory` 只在检索器真的变化时清空状态**。换库（切项目 / 记忆开关 / 模型热更）
   必须清，否则项目 A 的正文会留在项目 B 提示词里；但 `PrepareRunner` 等路径会带着
   同一份检索器重复调用，无条件清空会让会话去重每轮失效——等于没做。

**UI 表现**：召回事件（`EventMemoryRecalled`）只上报本轮**新增**条目，
渲染成默认收起的「已参考 N 条记忆」。没有新命中的轮次不出现该行。

---

## 3. 异步提取（Memory Extraction）

在用户进行若干轮交互后，主 Agent 响应结束，系统在后台 Goroutine 中自动唤醒 Extraction 子流程：

1. **触发与节流**：
   - 检查最近历史中是否包含用户对记忆的直接写入（若用户主动调用写工具改了 memory，则本次跳过）。
   - 检查自上次提取后是否有足够的新对话增量。
2. **启动轻量 Memory Agent Loop**：
   - 设定转数上限（例如 `maxTurns = 3`）。
   - **严格收缩工具权限**：
     - 只读工具：`Read`, `Grep`, `Glob`, 只读 `Bash`。
     - 写权限：**仅允许对 `memory/` 目录下的文件进行 `Edit` / `Write` / `rm`**。拒绝调用任何 MCP、Agent 或危险 Bash 命令。
3. **两步并行写入策略**：
   - 第一轮：并行发出 `Read` 请求读取可能需要合并更新的现有记忆文件。
   - 第二轮：并行发出 `Write`/`Edit` 请求更新目标文件并同步更新 `MEMORY.md` 索引。
   - 若无可记录内容，仅输出 `"Nothing to save."` 并退出。

---

## 4. 闲时睡眠整理（Memory Consolidation / Dream）

长时间积累后，记忆库可能出现碎片化、重复或自相矛盾的事实。

1. **执行时机**：
   - 距上次整合大于 24 小时（`AUTO_DREAM_MINIMUM_INTERVAL_MS = 24 * 3600 * 1000`）。
   - 具备至少 10 分钟的调用防抖节流。
2. **文件锁机制（`.consolidate-lock`）**：
   - 写入当前进程 PID，并在 1 小时内有效。通过原子读写校验所有权，防止多个客户端或多窗口同时整理发生冲突。
3. **整合任务**：
   - 读取全部记忆文件与近期会话 Session 摘要。
   - 合并同类项、修剪过期的临时指令，重新生成精炼的 `MEMORY.md`。
   - 释放 `.consolidate-lock`。
