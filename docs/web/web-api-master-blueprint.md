# CoFellow Web API 终极全景接口规划与实施总名单 (Master Blueprint)

> **版本**：v1.6 (Master Edition)  
> **更新时间**：2026-11-23  
> **维护目标**：向前端团队（LobeHub 风格实现会话）与全栈开发者提供清晰、确定、不模糊的**全量后端接口图谱**。杜绝“走一步看一步”的黑盒感，明确每个接口的职责边界、当前交付状态与后续迭代路线。
>
> **路径说明（2026-12 复核）**：文中 `internal/web` 已拆为 `internal/webapi` + `internal/webstatic`，
> `apps/zcode-go` 即当前仓库根；接口本身未变。

---

## 目录

1. [核心架构与数据分层模型](#一核心架构与数据分层模型)
2. [为什么之前感觉“没有项目列表”和“会话没有具体信息”？](#二为什么之前感觉没有项目列表和会话没有具体信息)
3. [全景接口总名单汇总表 (全 16 业务域、48 核心接口)](#三全景接口总名单汇总表)
4. [核心数据模型深度剖析 (会话快照与项目实体)](#四核心数据模型深度剖析)
5. [分模块接口详细规格清单](#五分模块接口详细规格清单)
6. [端到端交互闭环验证与分工协作建议](#六端到端交互闭环验证与分工协作建议)

---

## 一、核心架构与数据分层模型

CoFellow 的数据体系严格遵循 **“物理工作区 (Project) ➔ 逻辑会话 (Session) ➔ 执行轮次 (Turn) ➔ 流式事件 (Event)”** 的四层漏斗模型：

```mermaid
graph TD
    Project["1. 项目容器 (Project)<br/>• 物理工程根目录 (WorkspacePath)<br/>• 关联会话统计 (SessionCount)<br/>• 默认专属模型偏好 (Execution)"]
    Session["2. 会话实体 (Session)<br/>• 继承/覆盖工作区与模型偏好<br/>• 置顶/未读/归档状态<br/>• 分叉父子关联 (ParentSessionId)"]
    Snapshot["3. 会话全量详情快照 (Snapshot)<br/>• 历史消息数组 (Messages)<br/>• 逐轮消耗记录 (TurnUsages)<br/>• 上下文开销拆解 (Context Breakdown)<br/>• 阻断中的决策卡片 (PendingInteractions)"]
    EventStream["4. 实时执行流 (SSE TurnEvent Stream)<br/>• 打字机正文与思考增量<br/>• 工具卡片生命周期<br/>• 审批/提问/方案卡片挂起与释放"]

    Project --> Session
    Session --> Snapshot
    Session --> EventStream
```

- **第一层：项目容器（Project）**：开发者本地的一个个真实 Git/源码仓库（如 `/home/user/VSCode/ZCode`）。它承载了该目录专属的代码规范、默认模型档位与关联的所有会话。
- **第二层：逻辑会话（Session）**：围绕某个开发目标（如“重构登录弹窗”）展开的独立任务。会话归属于某一个项目，也可以独立存在于通用临时区。
- **第三层：会话具体快照（Snapshot）**：会话的静态真相。包含所有的历史对话气泡、工具执行记录、Token 消耗统计和当前等待人类决策的卡片。
- **第四层：执行事件流（SSE Events）**：会话处于活跃生成时的动态管道。

---

## 二、为什么之前感觉“没有项目列表”和“会话没有具体信息”？

这是一个非常关键且敏锐的痛点问题：

1. **项目列表（Projects）的收敛演进**：
   - *原有状态*：在原生桌面 GUI 时代，项目列表由本地配置和桌面侧边栏隐式读取，没有抽象出标准的 RESTful 项目领域服务，导致 Web 端在最初基线阶段只暴露了 `/api/sessions`，前端无法像现代 IDE 那样先“选项目/切工作区”，再“查会话”。
   - *当前现状 (v1.3)*：我们已全新落地 `internal/project` 领域层与 SQLite 存储，发布了标准的 `/api/projects` 全套 CRUD 接口。每个项目不仅有独立的 ID、名称、物理绝对路径，还支持关联会话数量统计（`sessionCount`）与项目专属的模型执行偏好。
2. **会话具体信息（Session Detail & Snapshot）的认知对齐**：
   - *原有误解*：许多开发者看到 `GET /api/sessions` 列表只有标题、时间和路径，以为后端没有返回详细数据。
   - *真实设计*：列表接口 `GET /api/sessions` 专为轻量渲染侧边栏设计（避免加载大量消息导致卡顿）；而会话的**全量具体信息**（包含所有历史气泡、工具调用参数/输出、逐轮 Token 账单明细、输入上下文容量拆解、分叉父会话等）全部完整沉淀在 `GET /api/sessions/{id}` 快照接口中，一调即可获得当前会话的 100% 完整真相。

---

## 三、全景接口总名单汇总表

以下是 CoFellow 针对 Web 前端打造的**全量 15 个业务域、共 40 个核心接口的权威清单**：

| 业务域 | 接口路径 / 协议 | 请求方式 | 状态 | 功能简述 |
| :--- | :--- | :---: | :---: | :--- |
| **1. 项目管理** | `/api/projects` | `GET` | ✅ **已就绪 (v1.3)** | 获取项目列表，带物理路径与关联会话数统计 |
| | `/api/projects` | `POST` | ✅ **已就绪 (v1.3)** | 创建新项目，绑定工作区根目录与模型偏好 |
| | `/api/projects/{id}` | `GET` | ✅ **已就绪 (v1.3)** | 获取单个项目的具体配置详情 |
| | `/api/projects/{id}` | `PATCH` | ✅ **已就绪 (v1.3)** | 更新项目名称、路径、置顶状态与模型预设 |
| | `/api/projects/{id}` | `DELETE` | ✅ **已就绪 (v1.3)** | 移除项目映射（安全保护：不删物理代码） |
| **2. 会话管理与快照** | `/api/sessions` | `GET` | ✅ **已就绪 (v1.3)** | 获取会话列表，支持 `?projectId=` 与归档过滤 |
| | `/api/sessions` | `POST` | ✅ **已就绪 (v1.3)** | 创建会话（自动继承项目工作区与模型偏好） |
| | `/api/sessions/{id}` | `GET` | ✅ **已就绪 (v1.0)** | **获取单会话全量具体信息与运行态快照** |
| | `/api/sessions/{id}` | `PATCH` | ✅ **已就绪 (v1.5)** | 更新会话属性（标题/置顶/归档/**移动项目 projectId**/模型/权限/方案） |
| | `/api/sessions/{id}/fork` | `POST` | ✅ **已就绪 (v1.1)** | 从任意历史位置分叉出新会话分支 |
| | `/api/sessions/{id}` | `DELETE` | ✅ **已就绪 (v1.0)** | 删除会话并安全回收内核资源 |
| **3. 执行与流式中枢** | `/api/sessions/{id}/submit` | `POST` | ✅ **已就绪 (v1.0)** | 提交用户指令/提问，内核排队保障安全执行 |
| | `/api/sessions/{id}/interrupt` | `POST` | ✅ **已就绪 (v1.0)** | 立即打断当前轮次的生成与工具执行 |
| | `/api/sessions/{id}/retry` | `POST` | ✅ **已就绪 (v1.0)** | 重试上一轮提问（支持失败快速重跑） |
| | `/api/sessions/{id}/truncate` | `POST` | ✅ **已就绪 (v1.5)** | 截断历史到指定索引（编辑消息后重发 / 回退） |
| | `/api/sessions/search` | `GET` | ✅ **已就绪 (v1.5)** | 跨会话检索（标题优先 + 正文命中 UTF-8 安全摘要） |
| | `/api/sessions/{id}/events` | `GET (SSE)` | ✅ **已就绪 (v1.0)** | 实时事件总线（正文/思考/工具/卡片/游标续传） |
| **4. 人机交互卡片决策** | `/api/interactions/permission` | `POST` | ✅ **已就绪 (v1.0)** | 高危工具权限审批（单次允许/会话允许/拒绝） |
| | `/api/interactions/questions` | `POST` | ✅ **已就绪 (v1.0)** | 响应 Agent 澄清提问（单选/多选/文本输入） |
| | `/api/interactions/plan-approval` | `POST` | ✅ **已就绪 (v1.0)** | 实施方案审批（批准执行/驳回反馈） |
| **5. 模型与供应商** | `/api/models` | `GET` | ✅ **已就绪 (v1.1)** | 查询全部可用模型、供应商及全局生效模型 |
| | `/api/models` | `POST` | ✅ **已就绪 (v1.1)** | 切换全局默认模型与思考强度档位 |
| | `/api/sessions/{id}/model` | `POST` | ✅ **已就绪 (v1.1)** | 为特定会话单独切换绑定的模型与思考档位 |
| **6. Git 审查与对比** | `/api/git/status` | `GET` | ✅ **已就绪 (v1.2)** | 工作区 Git 分支、文件变更状态聚合统计 |
| | `/api/git/diff` | `GET` | ✅ **已就绪 (v1.2)** | 代码差异 Diff（支持单文件与暂存区过滤） |
| **7. 多模态附件中心** | `/api/attachments` | `POST` | ✅ **已就绪 (v1.2)** | 多模态图片/文件上传（32MB Multipart） |
| | `/api/attachments/{id}` | `GET` | ✅ **已就绪 (v1.2)** | 附件静态读取与直连回显（支持图片渲染） |
| **8. 能力集与工具树** | `/api/skills` | `GET` | ✅ **已就绪 (v1.1)** | 获取当前已挂载的所有 Agent 技能清单 |
| | `/api/skills/{name}` | `GET` | ✅ **已就绪 (v1.5)** | 单个技能详情（描述、路径与 SKILL.md 正文） |
| | `/api/tools` | `GET` | ✅ **已就绪 (v1.1)** | 获取底层工具能力清单与内置风险安全级别 |
| **9. 工作区沙箱文件** | `/api/workspace/tree` | `GET` | ✅ **已就绪 (v1.1)** | 递归读取工作区文件树（自动排除构建缓存） |
| | `/api/workspace/file` | `GET` | ✅ **已就绪 (v1.1)** | 安全读取文件文本内容（沙箱防目录穿越） |
| **10. 系统诊断与全局配置** | `/api/health` | `GET` | ✅ **已就绪 (v1.2)** | 轻量健康探针（状态、时间戳与应用标识） |
| | `/api/system` | `GET` | ✅ **已就绪 (v1.2)** | 系统诊断信息（CPU/内存/Goroutines/运行时长） |
| | `/api/config` | `GET` | ✅ **已就绪 (v1.0)** | 获取全局系统配置 |
| | `/api/config` | `POST` | ✅ **已就绪 (v1.0)** | 热更新全局配置并持久化 |
| **11. 使用统计与分析** | `/api/usage` | `GET` | ✅ **已就绪 (v1.4)** | 使用量聚合统计快照（支持 `?range=7d\|30d\|all`、热力图、模型与工具排行） |
| **12. 计划与自动化任务** | `/api/automations` | `GET` | ⚠️ **基础 CRUD (v1.4)** | 获取全部计划任务列表与最后执行状态 |
| | `/api/automations` | `POST` | ⚠️ **基础 CRUD (v1.4)** | 创建定时/持续自动化任务；完整调度语义待对齐 |
| | `/api/automations/{id}` | `GET` | ⚠️ **基础 CRUD (v1.4)** | 获取单项任务详情 |
| | `/api/automations/{id}` | `DELETE` | ⚠️ **基础 CRUD (v1.4)** | 删除计划任务并从 SQLite 数据库移除 |
| | `/api/automations/{id}/toggle` | `POST` | ⚠️ **基础 CRUD (v1.4)** | 切换定时任务启用/暂停状态 |
| **13. 长期记忆与经验库** | `/api/memory` | `GET` | ✅ **已就绪 (v1.4)** | 查询记忆文件列表（支持 `?query=` 关键字模糊匹配） |
| | `/api/memory/{name}` | `GET` | ✅ **已就绪 (v1.4)** | 查看单条记忆详情与 Frontmatter 正文 |
| | `/api/memory/{name}` | `DELETE` | ✅ **已就绪 (v1.4)** | 遗忘/删除指定记忆并同步更新 MEMORY.md 索引 |
| **14. 设置项** | `/api/settings/user-instructions` | `GET` | ✅ **已就绪 (v1.5)** | 读取个性化指令（AGENTS.md）与上限/截断状态 |
| | `/api/settings/user-instructions` | `PUT` | ✅ **已就绪 (v1.5)** | 保存个性化指令（超 100 KiB 返回 413） |
| | `/api/mcp/servers` | `GET` | ✅ **已就绪 (v1.5)** | 列出 MCP 服务器（命令/参数/环境变量键名，值绝不返回） |
| **15. 内置终端 PTY** | `/api/sessions/{id}/terminal` | `WS` | ✅ **已就绪 (v1.6)** | 网页端嵌入式 PTY 终端交互（会话工作区对齐） |
| | `/api/terminal/ws` | `WS` | ✅ **已就绪 (v1.6)** | 独立工作区 PTY 终端交互（双向流式/尺寸自适应/ping-pong） |
| **16. 插件市场与插件生态** | `/api/plugins/marketplaces` | `GET` | ✅ **已就绪 (v1.6)** | 插件市场目录列表（官方 CDN + Claude 源，支持搜索/分类/安装态过滤） |
| | `/api/plugins/marketplaces/refresh` | `POST` | ✅ **已就绪 (v1.6)** | 远端拉取最新市场目录并落盘 |
| | `/api/plugins/installed` | `GET` | ✅ **已就绪 (v1.6)** | 当前已安装与生效插件清单 |
| | `/api/plugins/install` | `POST` | ✅ **已就绪 (v1.6)** | 在线安装插件并热重载投影 |
| | `/api/plugins/{id}/toggle` | `POST` | ✅ **已就绪 (v1.6)** | 切换插件启用/禁用状态并热重载 |
| | `/api/plugins/{id}` | `DELETE` | ✅ **已就绪 (v1.6)** | 卸载或停用插件并热重载 |
| | `/api/plugins/diagnostics` | `GET` | ✅ **已就绪 (v1.6)** | 插件投影器诊断快照与报错原因 |

---

## 四、核心数据模型深度剖析

### 4.1 项目领域模型 (`ProjectItem`)
```typescript
interface ProjectItem {
  id: string;               // 唯一标识，如 "proj_1795350123"
  name: string;             // 项目展示名称，如 "ZCode 核心引擎"
  path: string;             // 物理工作区根目录，如 "/home/user/VSCode/ZCode"
  pinned: boolean;          // 是否置顶
  sessionCount: number;     // 该项目关联的活跃会话数
  execution?: {             // 该项目级预设的执行偏好
    providerId?: string;    // 默认模型提供商
    modelId?: string;       // 默认模型 ID (如 "claude-3-7-sonnet")
    reasoningLevel?: string;// 思考强度 ("none" | "low" | "medium" | "high")
    permissionMode?: string;// 权限模式 ("guarded" | "yolo" | "plan")
    planEnabled?: boolean;  // 是否开启方案审批模式
  };
  createdAt: string;        // 创建时间 (ISO-8601)
  updatedAt: string;        // 更新时间 (ISO-8601)
}
```

### 4.2 会话具体信息与全量快照模型 (`SnapshotResponse`)
当调用 `GET /api/sessions/{id}` 时，后端会返回该会话的**全量细节**：

```typescript
interface SnapshotResponse {
  session: {
    id: string;                     // 会话 ID
    title: string;                  // 会话标题
    workspacePath: string;          // 绑定的物理工作区
    projectId?: string;             // 归属的项目 ID (可关联项目模型与路径)
    groupId?: string;               // 所属分组
    parentSessionId?: string;       // 若为分叉会话，记录父会话来源 ID
    pinned: boolean;                // 是否置顶
    unread: boolean;                // 是否有新消息未读
    archived: boolean;              // 是否已归档
    createdAt: string;              // 创建时间
    updatedAt: string;              // 最近活动时间
    
    // 1. 核心历史消息气泡全量数组
    messages: Array<{
      role: 'user' | 'assistant' | 'system';
      content: {
        isText?: boolean;
        text: string;
        blocks?: Array<{
          type: string;             // text | reasoning | tool_call | tool_result
          text?: string;
          [key: string]: any;
        }>;
      };
      createdAt?: string;
    }>;

    // 2. 累计 Token 账单开销
    usage?: {
      promptTokens: number;
      completionTokens: number;
      totalTokens: number;
    };

    // 3. 逐轮耗时与账单流水 (Turn Usages)
    turnUsages?: Array<{
      turnId: string;
      model: string;
      durationMs: number;
      promptTokens: number;
      completionTokens: number;
      totalTokens: number;
      timestamp: string;
    }>;

    // 4. 最近一次请求的上下文容量分类拆解 (Token Breakdown)
    lastBreakdown?: {
      systemTokens: number;         // 系统提示词占用
      toolTokens: number;           // 工具定义规范占用
      skillTokens: number;          // 挂载的技能占用
      messageTokens: number;        // 历史消息占用
      totalInputTokens: number;     // 总输入占用
    };

    // 5. 本会话生效的运行配置
    providerId?: string;
    modelId?: string;
    reasoningLevel?: string;
    permissionMode?: string;
    planEnabled?: boolean;
  };

  // 6. 当前挂起等待人类决策的交互卡片 (若无则为空数组)
  pendingInteractions: Array<{
    id: string;                     // 决策卡片唯一 ID
    type: 'permission' | 'question' | 'plan_approval';
    toolCallId?: string;
    toolName?: string;
    command?: string;
    title?: string;
    planContent?: string;
    questions?: any[];
  }>;

  lastTurnId?: string;              // 最后一轮的轮次 ID
  lastSeq: number;                  // 最新事件游标 (断点续传的关键依据)
}
```

---

## 五、分模块接口详细规格清单

### 5.1 项目管理接口 (v1.3 全新就绪)

#### 1. 查询所有项目
- **请求**: `GET /api/projects`
- **响应 (200 OK)**:
```json
{
  "projects": [
    {
      "id": "proj_1795350123",
      "name": "CoFellow Web Project",
      "path": "/home/user/VSCode/ZCode",
      "pinned": true,
      "sessionCount": 5,
      "execution": {
        "modelId": "claude-3-7-sonnet",
        "reasoningLevel": "high"
      },
      "createdAt": "2026-11-22T10:00:00Z",
      "updatedAt": "2026-11-22T18:30:00Z"
    }
  ],
  "count": 1
}
```

#### 2. 新建项目
- **请求**: `POST /api/projects`
- **请求体**:
```json
{
  "name": "电商中台重构",
  "path": "/home/user/Projects/mall-system",
  "pinned": false,
  "execution": {
    "providerId": "anthropic",
    "modelId": "claude-3-7-sonnet",
    "reasoningLevel": "high"
  }
}
```
- **响应 (201 Created)**: 返回刚生成的 `ProjectItem` 完整实体。

#### 3. 编辑项目
- **请求**: `PATCH /api/projects/{id}`
- **说明**: 字段全部为可选，支持改名、换路径、设置顶或更新默认模型偏好。

#### 4. 删除项目
- **请求**: `DELETE /api/projects/{id}`
- **说明**: 仅从系统移除项目映射条目，绝不物理删除磁盘上的任何代码。

---

### 5.2 会话管理接口 (支持与项目联动)

#### 1. 获取会话列表 (支持项目联动与归档过滤)
- **请求**: `GET /api/sessions?projectId={id}&archived={bool}`
- **说明**:
  - 传 `projectId=proj_xxx`：仅返回该项目关联的会话；
  - 传 `archived=true`：仅看归档会话；
  - 不传参数：默认返回全部活跃会话。

#### 2. 新建会话 (自动继承项目偏好)
- **请求**: `POST /api/sessions`
- **请求体**:
```json
{
  "title": "新建需求探索",
  "projectId": "proj_1795350123" // 传项目 ID 时，自动继承该项目的工作区路径与专属模型设置！
}
```

#### 3. 获取单会话快照与具体详情
- **请求**: `GET /api/sessions/{id}`
- **说明**: 前端进入会话页面、刷新页面时必调接口，直接恢复所有消息、统计账单与阻塞卡片。

#### 4. 分叉会话 (Fork)
- **请求**: `POST /api/sessions/{id}/fork`
- **请求体**: `{"messageIndex": 3, "newTitle": "探索分支方案B"}`
- **说明**: 从任意历史位置切出一条独立会话平行发展，原会话完好无损。

---

### 5.3 交互审批卡片响应接口

当 Agent 执行高危命令、需要用户确认或需要审批实施方案时，会通过 SSE 推送事件并挂起轮次。前端用户点击确认或驳回后，直接调用以下接口解除阻塞：

1. **响应工具权限**：`POST /api/interactions/permission`
   - 参数：`{"sessionId": "...", "interactionId": "...", "decision": "allow" | "allow_forever" | "deny"}`
2. **回答澄清提问**：`POST /api/interactions/questions`
   - 参数：`{"sessionId": "...", "interactionId": "...", "answers": {"选择架构": "方案A"}}`
3. **批准实施方案**：`POST /api/interactions/plan-approval`
   - 参数：`{"sessionId": "...", "interactionId": "...", "approved": true, "feedback": ""}`

---

### 5.4 审查与开发辅助接口

1. **Git 状态**：`GET /api/git/status` ➔ 返回变更文件、未暂存、已暂存统计；
2. **Git Diff**：`GET /api/git/diff?path=...&staged=true` ➔ 呈现代码 Diff 视图；
3. **附件上传与下载**：`POST /api/attachments`（上传图片）➔ `GET /api/attachments/{id}`（直连回显）；
4. **工作区目录树**：`GET /api/workspace/tree` ➔ 侧边栏文件浏览。

---

### 5.5 统计、自动化与长期记忆接口 (v1.4)

1. **使用量聚合统计**：`GET /api/usage?range=7d|30d|all`
   - 说明：纯函数高速聚合全会话逐轮开销，返回总消耗、自然日热力图、模型开销分布与工具调用频次/错误率；
2. **自动化计划任务**：
   - 获取列表：`GET /api/automations`
   - 创建任务：`POST /api/automations`（支持 `interval_minutes`、`delay_minutes`、`recurring`、`prompt`；`cron` 与 `workspace_path` 当前只落库，执行语义见自动化规范）
   - 启停切换：`POST /api/automations/{id}/toggle`
   - 删除任务：`DELETE /api/automations/{id}`
   - 当前未提供：编辑、立即运行、失败重排、运行历史、归档联动、调度 owner。
     完整目标见 [automation-parity-spec.md](../kernel/automation-parity-spec.md)。
3. **长期记忆与知识沉淀**：
   - 检索记忆：`GET /api/memory?query=...`（支持按标题、标签、分类搜索）
   - 记忆详情：`GET /api/memory/{name}`（查看 YAML Frontmatter 与 Markdown 正文）
   - 遗忘删除：`DELETE /api/memory/{name}`（磁盘移除并同步清理 MEMORY.md 索引指针）

---

### 5.6 消息编辑回退、检索与设置项接口 (v1.5)

1. **会话移动项目**：`PATCH /api/sessions/{id}`，body `{ "projectId": "proj_xxx" }` 移入项目、`{ "projectId": "" }` 移回「任务」组。
   - 目标项目不存在 → 400（防拼错 id 产生孤儿分组）；这是「移动走 PATCH」的唯一入口，前端不要自造分组字段。
2. **编辑回退**：`POST /api/sessions/{id}/truncate`，入参 `{ "index": N }` 保留 `[0, index)`；返回截断后的新快照。
   - 前端「编辑消息后重发」= `truncate(index)` + `POST /submit`（两步都走内核，UI 不直写历史）。
2. **跨会话检索**：`GET /api/sessions/search?q=&limit=`
   - 标题命中优先，正文命中返回 UTF-8 安全摘要；同一会话只出现一次。
3. **单技能详情**：`GET /api/skills/{name}`，含 `path`、`dir`、`content`（SKILL.md 正文）与 `metadata`。
4. **个性化指令**：
   - 读取：`GET /api/settings/user-instructions` → `{ content, filePath, truncated, maxBytes }`
   - 保存：`PUT /api/settings/user-instructions`，body `{ "content": "..." }`；超过 100 KiB 返回 413。
5. **MCP 服务器清单**：`GET /api/mcp/servers` → 每项含 `name/command/args/envKeys/disabled`；**只给键名不给值**（防凭据泄露）。

---

### 5.7 插件市场与嵌入式 PTY 终端接口 (v1.6)

1. **插件市场目录与搜索**：`GET /api/plugins/marketplaces`
   - 支持 `?q=...` 关键词、`?category=...` 分类、`?installed=true|false` 过滤；
   - 融合已安装与生效状态（`installed` / `enabled` / `builtin`），支持 390+ 官方与社区插件。
2. **刷新市场源**：`POST /api/plugins/marketplaces/refresh`
   - 从 ZCode 官方 CDN 与 Claude 官方 GitHub 拉取最新 `marketplace.json` 并落盘。
3. **已安装插件查询**：`GET /api/plugins/installed`
   - 返回全部已装载生效的插件实体（版本、安装路径、启用状态、内置标识）。
4. **在线安装插件**：`POST /api/plugins/install`
   - 请求体 `{ "name": "...", "marketplace": "..." }` 或 `{ "id": "name@marketplace" }`；
   - 自动解压或拉取 GitHub 归档，写入存储并调用内核 `ReprojectPlugins` 立即生效。
5. **插件启停与卸载**：
   - 启停切换：`POST /api/plugins/{id}/toggle`，body 可选 `{ "enabled": bool }`；
   - 卸载插件：`DELETE /api/plugins/{id}`（安装记录移除并热重载投影）。
6. **插件诊断快照**：`GET /api/plugins/diagnostics`
   - 获取各插件 MCP / Skill 装载健康状态与排错日志。
7. **嵌入式 PTY 终端 WebSocket 通道**：
   - 会话终端：`GET /api/sessions/{id}/terminal` (WS)，自动对齐该会话的物理工作区；
   - 工作区/独立终端：`GET /api/terminal/ws?dir=...&cols=120&rows=30` (WS)；
   - 协议：客户端发送 `{"type":"stdin","data":"..."}`、`{"type":"resize","cols":N,"rows":N}` 或原始输入字节流；服务端推送 `{"type":"stdout","data":"..."}`、`{"type":"connected"}` 与 `{"type":"exit"}`。

---

## 六、端到端交互闭环验证与分工协作建议

### 6.1 前端团队（LobeHub 风格会话）最佳实践
1. **顶栏/工作区选择**：调用 `GET /api/projects` 渲染项目切换器；选择项目后调用 `GET /api/sessions?projectId=...` 刷新该项目会话；
2. **进入会话**：点击会话时调用 `GET /api/sessions/{id}` 获取快照恢复所有历史气泡，然后建立 `GET /api/sessions/{id}/events` SSE 连接监听新动态；
3. **卡片处理**：当 SSE 收到审批/提问事件或快照中存在 `pendingInteractions` 时，内联渲染交互卡片，提交决策到 `/api/interactions/*`；
4. **编辑与重发**：用户编辑历史消息时调用 `POST /api/sessions/{id}/truncate`（`index` 取该用户消息下标）后再 `/submit`，不要在前端本地裁剪消息数组；
5. **插件市场**：直接接入 `GET /api/plugins/marketplaces` 与 `POST /api/plugins/install` / `toggle`，无需假数据占位；
6. **内置终端**：直接基于 `new WebSocket('/api/sessions/' + id + '/terminal')` 挂载 xterm.js 即可运行完整 PTY 会话。

### 6.2 后端质量基线
所有上述非自动化接口（v1.0 ~ v1.6）均在 `internal/web/server_test.go`、`internal/web/handlers_v15_test.go`
与 `internal/web/handlers_v16_test.go` 中拥有集成测试覆盖；自动化 5 个端点只有基础 CRUD 断言，
完整调度语义尚未对齐（见 [automation-parity-spec.md](../kernel/automation-parity-spec.md)）。独立构建的
纯 Go 二进制 `cmd/web`（约 22MB）零 CGO 依赖、开箱即用。
