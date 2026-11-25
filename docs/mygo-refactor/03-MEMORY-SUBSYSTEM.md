# 03 - 记忆系统（Memory System）完全兼容规格

ZCode 的记忆系统之所以深受用户喜爱，核心在于它没有采用复杂的本地向量数据库，而是采用**纯文件化（Markdown + YAML Frontmatter）+ 两阶段辅助模型决策（Two-stage Recall）+ 异步双 Agent 闭环（Extraction & Dream）**。

Go 重构版必须在文件格式、路径规则和决策逻辑上与 ZCode 保持 **100% 互操作兼容**。

---

## 1. 存储结构与文件规范

### 1.1 目录拓扑
```text
~/.zcode/cli/memories/projects/<project-hash>/memory/
├── MEMORY.md                   # 记忆索引文件 (每次启动加载进 Prompt)
├── user-role.md                # 独立事实文件 1
├── code-style-preference.md    # 独立事实文件 2
├── .consolidate-lock           # 闲时睡眠整理文件锁
```

- **路径计算**：`project-hash` 采用工作区真实路径的哈希值（Sha256 前 16 位），例如 `zcode-cc98cee34f2ddf49`。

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

### 2.1 触发条件
- 用户的 Prompt 属于真实用户非平凡输入（非 `<system-reminder>`，字数大于等于 3 个单词）。

### 2.2 两阶段流程
```
[用户提交 Query]
       │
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
[读取文件正文，组装为 <system-reminder> 注入当前 Turn 上下文]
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
