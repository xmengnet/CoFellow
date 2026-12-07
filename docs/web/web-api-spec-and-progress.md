# CoFellow Web API 接口集合与开发进度规范 (前端对接文档)

> **目标受众**：负责 Web 前端开发（LobeHub 风格实现）的会话与工程师。  
> **后端架构**：纯 Go 原生实现，直连 `agent/service`，零 CGO / 零 GUI 依赖。
> 代码位置：当时的 `internal/web` 已拆成 `internal/webapi`（JSON + SSE）与
> `internal/webstatic`（前端产物 embed 与静态托管）。  
> **服务地址**：专属默认端口 `http://127.0.0.1:5735`，已配置全局 CORS，支持 Vite 代理无缝接入。

---

## 快速导航与开发进度 (Status Board)

| 模块 | 接口/协议 | 状态 | 描述 |
| :--- | :--- | :--- | :--- |
| **项目管理** | `GET /api/projects` | ✅ 已就绪 (v1.3) | 获取项目列表，含各项目关联会话数量 `sessionCount` |
| | `POST /api/projects` | ✅ 已就绪 (v1.3) | 创建新项目（绑定物理工作区根目录与专属模型执行偏好） |
| | `GET /api/projects/{id}` | ✅ 已就绪 (v1.3) | 获取单个项目详情 |
| | `PATCH /api/projects/{id}` | ✅ 已就绪 (v1.3) | 修改项目（名称、物理路径、置顶、更新项目专属执行偏好） |
| | `DELETE /api/projects/{id}` | ✅ 已就绪 (v1.3) | 删除项目（保留磁盘工作区与会话数据） |
| **会话管理** | `GET /api/sessions` | ✅ 已升级 (v1.3) | 获取会话列表，支持 `?projectId=...` 按项目过滤与归档过滤 |
| | `POST /api/sessions` | ✅ 已升级 (v1.3) | 创建新会话（传 `projectId` 自动继承项目物理路径与模型偏好） |
| | `GET /api/sessions/{id}` | ✅ 已就绪 (v1.0) | 获取会话具体信息与快照（全部历史消息、进行中的交互卡片、seq游标） |
| | `PATCH /api/sessions/{id}` | ✅ 已升级 (v1.5) | 修改会话（标题、置顶、归档、**移动项目 projectId**、模型、思考强度、权限模式、方案开关） |
| | `POST /api/sessions/{id}/fork` | ✅ 已就绪 (v1.1) | 从指定位置分叉会话分支（支持截断到某条消息或整体分支） |
| | `DELETE /api/sessions/{id}` | ✅ 已就绪 (v1.0) | 删除会话并安全释放内核 Runner |
| **执行与流** | `POST /api/sessions/{id}/submit` | ✅ 已就绪 (v1.0) | 向会话提交提问/指令，支持排队语义 |
| | `POST /api/sessions/{id}/interrupt` | ✅ 已就绪 (v1.0) | 打断当前轮次（立即停止生成或工具运行） |
| | `POST /api/sessions/{id}/retry` | ✅ 已就绪 (v1.0) | 重新执行最后一轮提问 |
| | `POST /api/sessions/{id}/truncate` | ✅ 已就绪 (v1.5) | 截断历史到指定索引（编辑消息后重发 / 回退），返回新快照 |
| | `GET /api/sessions/search` | ✅ 已就绪 (v1.5) | 跨会话检索（标题优先 + 正文命中摘要，`?q=` 必填、`?limit=` 可选） |
| | `GET /api/sessions/{id}/events` | ✅ 已就绪 (v1.0) | SSE 实时事件流（正文、思考、工具卡片、审批请求等） |
| **交互卡片** | `POST /api/interactions/permission` | ✅ 已就绪 (v1.0) | 响应工具权限审批（允许一次/会话始终允许/拒绝） |
| | `POST /api/interactions/questions` | ✅ 已就绪 (v1.0) | 响应 Agent 澄清提问 |
| | `POST /api/interactions/plan-approval`| ✅ 已就绪 (v1.0) | 响应实施方案审批（批准/驳回） |
| **模型与供应商**| `GET /api/models` | ✅ 已就绪 (v1.1) | 获取全部供应商与可用模型清单，及全局生效选择 |
| | `POST /api/models` | ✅ 已就绪 (v1.1) | 切换全局默认模型与思考强度 |
| | `POST /api/sessions/{id}/model` | ✅ 已就绪 (v1.1) | 切换单个会话绑定的模型与思考强度 |
| **技能与工具** | `GET /api/skills` | ✅ 已就绪 (v1.1) | 获取当前已装载的 Agent 技能列表（Skills） |
| | `GET /api/skills/{name}` | ✅ 已就绪 (v1.5) | 获取单个技能详情（描述、路径与 SKILL.md 正文） |
| | `GET /api/tools` | ✅ 已就绪 (v1.1) | 获取核心工具清单（Tools）与内置风险级别 |
| **工作区文件** | `GET /api/workspace/tree` | ✅ 已就绪 (v1.1) | 递归获取工作区目录树结构（自动排除 node_modules/.git 等缓存） |
| | `GET /api/workspace/file` | ✅ 已就绪 (v1.1) | 安全读取工作区内指定文件的文本内容（严格防目录穿越） |
| **Git 状态与差异** | `GET /api/git/status` | ✅ 已就绪 (v1.2) | 查询工作区 Git 分支、文件变更状态统计（modified/added/deleted 等） |
| | `GET /api/git/diff` | ✅ 已就绪 (v1.2) | 获取工作区未暂存/已暂存差异，支持传入 `path` 单文件过滤 |
| **多模态附件** | `POST /api/attachments` | ✅ 已就绪 (v1.2) | 接收多模态图片与文档上传（multipart/form-data），生成持久化附件元数据 |
| | `GET /api/attachments/{id}` | ✅ 已就绪 (v1.2) | 提供前端图像与附件静态预览与直连读取 |
| **系统状态** | `GET /api/health` | ✅ 已就绪 (v1.2) | 轻量健康探针（返回状态、时间与应用标识） |
| | `GET /api/system` | ✅ 已就绪 (v1.2) | 系统诊断信息（系统架构、Go运行时、内存分配MB、Goroutine数、运行时间） |
| **使用统计** | `GET /api/usage` | ✅ 已就绪 (v1.4) | 使用量聚合快照（`?range=7d\|30d\|all`，含摘要、热力图、模型与工具排行） |
| **计划与自动化** | `GET /api/automations` | ✅ 已就绪 (v1.7) | 任务列表（`?workspace_path=` 按工作区过滤）；含调度状态、下次运行、运行次数 |
| | `POST /api/automations` | ✅ 已就绪 (v1.7) | 创建任务：支持 5 段 `cron`、`delay_minutes` 相对延迟、`interval_unit`+`interval`(1..200)；权限与归属由宿主注入，客户端自填 `permission_mode`/`origin_session_id` 无效 |
| | `GET /api/automations/{id}` | ✅ 已就绪 (v1.7) | 任务详情 |
| | `PATCH /api/automations/{id}` | ✅ 已就绪 (v1.7) | 编辑定义（标题/指令/cron/间隔/循环），重算下次运行时间 |
| | `DELETE /api/automations/{id}` | ✅ 已就绪 (v1.7) | 删除任务及其运行台账 |
| | `POST /api/automations/{id}/toggle` | ✅ 已就绪 (v1.7) | 暂停/恢复；`completed`/`failed` 终态返回 409，不可复活 |
| | `POST /api/automations/{id}/run` | ✅ 已就绪 (v1.7) | 立即运行：独立 manual run，不推进原定时计划、不消耗有限次数额度 |
| | `POST /api/automations/{id}/restart` | ✅ 已就绪 (v1.7) | 失败任务重排（仅 `failed` 允许） |
| | `GET /api/automations/{id}/runs` | ✅ 已就绪 (v1.7) | 运行历史台账（触发来源、派发/执行状态、绑定会话、错误） |
| **闲时任务** | `GET /api/offpeak/tasks` | ✅ 已就绪 (v1.7) | 闲时任务列表（独立领域，不占 20 条定时任务名额） |
| | `POST /api/offpeak/tasks` | ✅ 已就绪 (v1.7) | 创建并排队；空权限收敛到 `build`，绝不隐式提权到 `yolo` |
| | `GET /api/offpeak/tasks/{id}` | ✅ 已就绪 (v1.7) | 单个闲时任务详情 |
| | `POST /api/offpeak/tasks/run-next` | ✅ 已就绪 (v1.7) | 手动消费队首任务（自动消费仅在无用户轮次时进行） |
| | `POST /api/offpeak/tasks/{id}/cancel` | ✅ 已就绪 (v1.7) | 取消排队/暂停中的任务 |
| | `POST /api/offpeak/tasks/{id}/toggle` | ✅ 已就绪 (v1.7) | 暂停/恢复排队中的任务 |
| | `DELETE /api/offpeak/tasks/{id}` | ✅ 已就绪 (v1.7) | 删除非运行中的任务记录 |
| **长期记忆** | `GET /api/memory` | ✅ 已就绪 (v1.4) | 查询记忆列表（支持 `?query=` 关键字模糊检索） |
| | `GET /api/memory/{name}` | ✅ 已就绪 (v1.4) | 获取单条记忆详情（Frontmatter + 正文） |
| | `DELETE /api/memory/{name}` | ✅ 已就绪 (v1.4) | 遗忘删除记忆并同步清理 MEMORY.md 索引 |
| **设置项** | `GET /api/settings/user-instructions` | ✅ 已就绪 (v1.5) | 读取个性化指令（`~/.cofellow/AGENTS.md`）与其上限/截断状态 |
| | `PUT /api/settings/user-instructions` | ✅ 已就绪 (v1.5) | 保存个性化指令（超过 100 KiB 返回 413） |
| | `GET /api/mcp/servers` | ✅ 已就绪 (v1.5) | 列出已配置 MCP 服务器（命令/参数/环境变量键名，值绝不返回） |
| **内置终端** | `/api/sessions/{id}/terminal` | ✅ 已就绪 (v1.6) | 网页端嵌入式 PTY 终端交互（会话工作区对齐 WebSocket） |
| | `/api/terminal/ws` | ✅ 已就绪 (v1.6) | 独立/项目工作区 PTY 终端交互（双向流式/尺寸自适应/ping-pong WebSocket） |
| **插件市场** | `GET /api/plugins/marketplaces` | ✅ 已就绪 (v1.6) | 插件市场目录列表（官方 CDN + Claude 源，支持搜索/分类/安装态过滤） |
| | `POST /api/plugins/marketplaces/refresh` | ✅ 已就绪 (v1.6) | 远端拉取最新市场目录并落盘 |
| | `GET /api/plugins/installed` | ✅ 已就绪 (v1.6) | 当前已安装与生效插件清单 |
| | `POST /api/plugins/install` | ✅ 已就绪 (v1.6) | 在线安装插件并热重载投影 |
| | `POST /api/plugins/{id}/toggle` | ✅ 已就绪 (v1.6) | 切换插件启用/禁用状态并热重载 |
| | `DELETE /api/plugins/{id}` | ✅ 已就绪 (v1.6) | 卸载或停用插件并热重载 |
| | `GET /api/plugins/diagnostics` | ✅ 已就绪 (v1.6) | 插件投影器诊断快照与报错原因 |
| **全局配置** | `GET /api/config` | ✅ 已就绪 (v1.0) | 获取当前模型、工作区与全局设置 |
| | `POST /api/config` | ✅ 已就绪 (v1.0) | 热更新配置并持久化 |

---

## 1. 联调环境启动指南 (给前端同学)

在本地终端启动轻量 Web 后端服务（启动时间仅 1~2 秒，占用内存极低）：

```bash
# 1. 编译纯 Go 二进制
cd ~/VSCode/ZCode/apps/zcode-go
CGO_ENABLED=0 go build -o /tmp/cofellow-web ./cmd/web

# 2. 启动服务（专属 5735 端口，且不自动弹窗，适合前端 dev-server 代理联调）
/tmp/cofellow-web --port 5735 --open=false
```

### 前端开发代理配置建议 (Vite / Next.js)

在前端项目的 `vite.config.ts` 中配置代理：
```ts
server: {
  proxy: {
    '/api': {
      target: 'http://127.0.0.1:5735',
      changeOrigin: true,
    }
  }
}
```

---

## 2. 核心数据结构规范

### 2.1 会话元信息 (`SessionMeta`)
```typescript
interface SessionMeta {
  id: string;               // 会话唯一 ID (如 "sess_1795336166896835875")
  title: string;            // 会话标题
  workspacePath?: string;   // 工作区绝对路径
  projectId?: string;       // 归属项目 ID
  groupId?: string;         // 分组 ID
  pinned?: boolean;         // 是否置顶
  unread?: boolean;         // 是否包含未读信息
  archived?: boolean;       // 是否已归档
  messageCount: number;     // 历史消息总数
  updatedAt: string;        // ISO-8601 时间戳
  providerId?: string;      // 当前使用的模型提供商 ID
  modelId?: string;         // 当前模型名称 (如 "deepseek-v4.1-flash")
  reasoningLevel?: string;  // 思考等级 ("none" | "low" | "medium" | "high")
  permissionMode?: string;  // 权限模式 ("guarded" | "plan" | "yolo")
}
```

### 2.2 消息实体 (`ModelMessage`)
```typescript
interface ModelMessage {
  role: 'user' | 'assistant' | 'system';
  content: {
    isText?: boolean;
    text: string;
    blocks?: Array<{
      type: string;
      text?: string;
      [key: string]: any;
    }>;
  };
  createdAt?: string;
}
```

### 2.3 会话快照与详情数据模型 (`Snapshot`)
客户端切换或进入会话时，调用 `GET /api/sessions/{id}` 获取会话的**全量具体信息与完整运行态**：
```typescript
interface SnapshotResponse {
  session: {
    id: string;
    title: string;
    workspacePath: string;
    projectId?: string;             // 归属的项目 ID
    groupId?: string;               // 会话所属分组
    parentSessionId?: string;       // 分叉分支的父会话 ID
    pinned: boolean;                // 是否置顶
    unread: boolean;                // 是否有未读内容
    archived: boolean;              // 是否已归档
    createdAt: string;              // ISO 时间
    updatedAt: string;              // ISO 时间
    messages: ModelMessage[];       // 核心：全量历史消息数组 (含气泡、工具调用与执行结果)
    usage?: {                       // 核心：会话累计 Token 消耗
      promptTokens: number;
      completionTokens: number;
      totalTokens: number;
    };
    turnUsages?: Array<{            // 核心：逐轮耗时、模型归属与 Token 详细开销记录
      turnId: string;
      model: string;
      durationMs: number;
      promptTokens: number;
      completionTokens: number;
      totalTokens: number;
      timestamp: string;
    }>;
    lastBreakdown?: {               // 核心：最近一次真实请求的上下文容量拆解 (系统词/技能/工具/消息)
      systemTokens: number;
      toolTokens: number;
      skillTokens: number;
      messageTokens: number;
      totalInputTokens: number;
    };
    providerId?: string;            // 本会话绑定的独立供应商 ID
    modelId?: string;               // 本会话绑定的独立模型 ID
    reasoningLevel?: string;        // 独立思考强度 ("none" | "low" | "medium" | "high" | "max")
    permissionMode?: string;        // 独立权限模式 ("yolo" | "guarded" | "edit" | "plan")
    planEnabled?: boolean;          // 是否开启方案审批模式
  };
  pendingInteractions: PendingInteraction[]; // 当前会话正等待用户审批/决策的卡片
  lastTurnId?: string;
  lastSeq: number;                  // 当前会话最新事件游标 (可直接作为 SSE fromSeq 续传断点)
  running?: boolean;                // 该会话此刻是否有轮次在跑（列表/恢复钩子自愈用）
  turnStartedAt?: string;           // 当前轮的真实起跑时刻（ISO 8601），空闲时不返回。
                                   // 「工作中 N 秒」必须按它起算，不能按客户端进入页面的时刻，
                                   // 否则 PC 已经跑了两分钟、手机打开却从 0 数。
}
```

---

## 3. 已就绪 API 接口详细定义 (v1.0 ~ v1.3)

### 3.0 项目管理 (Projects) (v1.3 全新就绪)

项目是 CoFellow 的顶层物理容器（绑定具体的源码工程根目录与项目级专属模型执行偏好）。

#### 1. 获取所有项目列表
- **Endpoint**: `GET /api/projects`
- **Response**:
```json
{
  "projects": [
    {
      "id": "proj_1795350123",
      "name": "ZCode 引擎核心",
      "path": "/home/user/VSCode/ZCode",
      "pinned": true,
      "sessionCount": 12,
      "execution": {
        "providerId": "anthropic",
        "modelId": "claude-3-7-sonnet",
        "reasoningLevel": "high",
        "permissionMode": "guarded",
        "planEnabled": true
      },
      "createdAt": "2026-11-22T10:00:00Z",
      "updatedAt": "2026-11-22T18:30:00Z"
    }
  ],
  "count": 1
}
```

#### 2. 创建新项目
- **Endpoint**: `POST /api/projects`
- **Request Body**:
```json
{
  "name": "新工程项目",
  "path": "/home/user/Projects/demo", // 物理工作区根目录
  "pinned": false,
  "execution": {
    "providerId": "deepseek",
    "modelId": "deepseek-chat",
    "reasoningLevel": "low"
  }
}
```
- **Response**: 返回新创建的项目完整实体（HTTP 201）。

#### 3. 获取单项目详情
- **Endpoint**: `GET /api/projects/{id}`
- **Response**: 返回单个 `ProjectItem` 实体。

#### 4. 更新项目信息
- **Endpoint**: `PATCH /api/projects/{id}`
- **Request Body**: 可选修改 `name`、`path`、`pinned` 或项目级执行偏好 `execution`。
- **Response**: 返回更新后的项目实体。

#### 5. 删除项目
- **Endpoint**: `DELETE /api/projects/{id}`
- **Response**: `{"ok": true}`（注：仅移除项目映射关系，绝不删除磁盘物理代码与已生成的会话）。

---

### 3.1 会话管理

#### 1. 获取会话列表 (支持项目过滤)
- **Endpoint**: `GET /api/sessions?projectId=&archived=`
- **Query Params**:
  - `projectId` (string, 可选): 指定项目 ID，仅返回该项目下的会话；不传代表查询全部；
  - `archived` (boolean, 可选): `true` 或 `false` 过滤归档会话。
- **Response**:
```json
{
  "sessions": [
    {
      "id": "sess_1795336166896835875",
      "title": "优化登录界面样式",
      "workspacePath": "/home/user/VSCode/ZCode",
      "projectId": "proj_1795350123",
      "messageCount": 4,
      "updatedAt": "2026-11-22T16:29:26.896839812+08:00",
      "pinned": false,
      "archived": false
    }
  ],
  "count": 1
}
```

#### 2. 创建新会话 (支持继承项目偏好)
- **Endpoint**: `POST /api/sessions`
- **Request Body**:
```json
{
  "title": "新建会话",
  "projectId": "proj_1795350123", // 可选：指定归属项目，自动继承该项目的工作区路径与模型偏好
  "workspacePath": ""             // 可选：手工指定工作区路径（优先级高于项目路径）
}
```
- **Response**: 返回新创建的 `Session` 完整对象（HTTP 201）。

#### 3. 获取单会话具体信息与快照
- **Endpoint**: `GET /api/sessions/{id}`
- **Response**: 返回包含该会话全部历史消息、Token 逐轮开销、上下文容量拆解、父会话分支关系的 `SnapshotResponse`。

#### 4. 修改会话（重命名 / 置顶 / 归档 / 移动项目 / 模型与权限策略）
- **Endpoint**: `PATCH /api/sessions/{id}`
- **Request Body**（所有字段均为可选）：
```json
{
  "title": "新标题",
  "pinned": true,
  "archived": false,
  "providerId": "anthropic",
  "modelId": "claude-3-7-sonnet",
  "reasoningLevel": "high",       // "none" | "low" | "medium" | "high" | "max"
  "permissionMode": "guarded",    // "yolo" | "guarded" | "edit" | "plan"
  "planEnabled": true,
  "projectId": "proj_1795350123", // 移入项目；传 "" 移回「任务」组（未归类）
  "groupId": ""                   // 可选：会话分组
}
```
- **Response**: 返回修改后的最新快照。
- **项目归属规则（侧栏分组规范 §4.2「移动走 PATCH」）**:
  - `Session.ProjectID` 是唯一事实，`projectId` 传非空值前必须指向已存在项目，**目标不存在返回 400**（避免拼错 id 静默产生孤儿分组）；
  - `projectId: ""` 始终允许，表示移回「任务」组，不移除任何消息。

#### 5. 分叉会话分支 (Fork Session)
- **Endpoint**: `POST /api/sessions/{id}/fork`
- **Request Body**（可选）：
```json
{
  "throughMessage": 3,           // 可选：分叉截断到的消息索引（从 0 开始）；不传默认分叉整条历史
  "title": "分支 · 方案对比"    // 可选：新分支标题，不传自动命名为 "分支 · 原标题"
}
```
- **Response**: 返回新创建的独立子会话对象（HTTP 201）。

#### 6. 删除会话
- **Endpoint**: `DELETE /api/sessions/{id}`
- **Response**: `{"ok": true}`

---

### 3.2 轮次提交与控制

#### 1. 发送消息/指令
- **Endpoint**: `POST /api/sessions/{id}/submit`
- **Request Body**:
```json
{
  "text": "帮我用 React 写一个计数器组件",
  "clientRef": "msg_local_123456", // 可选，前端本地临时消息引用
  "idempotencyKey": "uuid-..."     // 可选，幂等键
}
```
- **Response**:
```json
{
  "submissionId": "sub_xxxx",
  "turnId": "turn_xxxx", // 如果当前空闲直接起跑，返回 turnId
  "queued": false        // 如果当前会话上一轮正在跑，则返回 queued: true
}
```

#### 2. 中断当前运行轮次
- **Endpoint**: `POST /api/sessions/{id}/interrupt`
- **Request Body**: `{}`
- **Response**: `{"interrupted": true}`
- **说明**: 立即通知内核 cancel 上下文，保留已生成的半轮文字与已调用的工具结果，并追加 `[Request interrupted by user]`。

#### 3. 重试最后一轮
- **Endpoint**: `POST /api/sessions/{id}/retry`
- **Request Body**: `{}`
- **Response**: 返回与 submit 相同的结构。

---

### 3.3 实时 SSE 事件流协议 (核心交互)

- **Endpoint**: `GET /api/sessions/{id}/events?fromSeq={lastSeq}`
- **协议头**: `Content-Type: text/event-stream`
- **说明**:
  - 前端连接时，传 `fromSeq`（取自 Snapshot 中的 `lastSeq`），内核会从环形缓冲区自动重放断线期间的事件，确保无缝续接。
  - 每条 SSE 数据包含 `id`, `event`, `data`，`data` 为 `TurnEvent` 的 JSON 字符串。

```typescript
interface TurnEvent {
  sessionId: string;
  turnId: string;
  seq: number;
  at: string;
  kind: EventKind;
  payload: any;
}
```

#### 事件类型字典与 Payload

| `kind` (事件类型) | Payload 字段说明 | 前端 LobeHub 处理推荐 |
| :--- | :--- | :--- |
| `turn.started` | `{ modelId: string, providerId: string }` | 开启打字机状态，初始化 Assistant 气泡 |
| `reasoning.delta` | `{ text: string }` | 追加到折叠的“思考过程 (Thinking)”容器中 |
| `text.delta` | `{ text: string }` | 追加到消息正文气泡中，进行实时 Markdown 渲染 |
| `tool.start` | `{ step: number, callId: string, name: string, input: any }` | 渲染或激活“工具调用卡片”，状态为“执行中” |
| `tool.end` | `{ step: number, callId: string, name: string, output: string, err?: string, durationMs: number }` | 更新“工具调用卡片”为完成状态，支持折叠查看入参与输出 |
| `permission.asked` | `{ requestId: string, toolName: string, risk: string, reason: string, input: any }` | **阻塞型卡片**：弹出权限审批（见下文交互说明） |
| `question.asked` | `{ requestId: string, questions: Array<{ question: string, header?: string, options?: any[] }> }` | **阻塞型卡片**：弹出 Agent 澄清提问选项或输入框 |
| `plan.approval.asked` | `{ requestId: string, plan: string, allowedPrompts: any[] }` | **阻塞型卡片**：弹出实施方案确认与权限授权卡片 |
| `permission.settled` | `{ requestId: string, sessionId: string, outcome: "answered"\|"declined"\|"auto"\|"cancelled", reason?: string }` | **撤卡**：按 `requestId` 从待办里移除。与 `permission.asked` 成对落在同一 `(sessionId, turnId)` 事件环，断线重放按 seq 顺序自然抵消（旧卡不复活） |
| `question.settled` | 同上 | **撤卡**：澄清提问已作答 / 被忽略 / 超时自动继续 / 轮次被取消 |
| `plan.approval.settled` | 同上 | **撤卡**：方案已批准 / 驳回 / 取消 |
| `turn.finished` | `{ status: "completed"\|"error"\|"cancelled", usage?: any, errTitle?: string, errDetail?: string }` | 结束打字机状态，展示 Token 消耗或错误提示条 |

---

### 3.4 交互卡片决断响应 (解除内核阻塞)

当收到 `permission.asked`、`question.asked` 或 `plan.approval.asked` 时，Agent 内核处于阻塞等待状态，直到前端调用对应接口决断：

#### 1. 工具权限审批决断
- **Endpoint**: `POST /api/interactions/permission`
- **Request Body**:
```json
{
  "requestId": "req_xxxx",          // 事件中的 requestId
  "kind": "allow",                 // "allow" (允许) | "deny" (拒绝)
  "scope": "once",                 // "once" (仅本次) | "session" (本次会话后续不再询问)
  "reason": ""                     // 可选，拒绝理由
}
```
- **Response**: `{"ok": true}`

#### 2. Agent 澄清提问回答
- **Endpoint**: `POST /api/interactions/questions`
- **Request Body**:
```json
{
  "sessionId": "sess_xxxx",
  "requestId": "req_xxxx",
  "answers": {
    "您想使用哪种状态管理方案？": "Zustand"
  }
}
```
- **Response**: `{"ok": true}`

#### 3. Plan 实施方案批准/驳回
- **Endpoint**: `POST /api/interactions/plan-approval`
- **Request Body**:
```json
{
  "sessionId": "sess_xxxx",
  "requestId": "req_xxxx",
  "approved": true,               // true 为批准实施，false 为驳回修改
  "reason": ""                    // 驳回时填写的修改建议
}
```
- **Response**: `{"ok": true}`

---

### 3.5 配置管理

#### 1. 获取全局配置
- **Endpoint**: `GET /api/config`
- **Response**:
```json
{
  "appName": "CoFellow",
  "workspacePath": "/home/user/VSCode/ZCode",
  "appHome": "/home/user/.cofellow",
  "config": {
    "model": {
      "baseUrl": "https://api.openai.com/v1",
      "modelName": "gpt-4o",
      "temperature": 0.2
    },
    "providers": [ /* 内置与自定义供应商列表 */ ]
  }
}
```

#### 2. 保存全局配置
- **Endpoint**: `POST /api/config`
- **Request Body**: 提交完整的 `AppConfig` 对象，后端原子写入 `~/.cofellow/config.json`。

---

### 3.6 模型与供应商管理 (v1.1)

#### 1. 获取所有可用供应商与模型清单
- **Endpoint**: `GET /api/models`
- **Response**:
```json
{
  "providers": [
    {
      "id": "anthropic",
      "name": "Anthropic",
      "logo": "anthropic",
      "protocol": "anthropic",
      "baseUrl": "https://api.anthropic.com/v1",
      "disabled": false,
      "builtin": true,
      "models": [
        {
          "id": "claude-3-7-sonnet",
          "name": "Claude 3.7 Sonnet",
          "contextWindow": 200000,
          "maxOutputTokens": 64000,
          "supportsVision": true,
          "supportsTools": true,
          "reasoningLevels": ["low", "medium", "high", "max"]
        }
      ]
    }
  ],
  "selection": {
    "providerId": "anthropic",
    "modelId": "claude-3-7-sonnet",
    "reasoningLevel": "high"
  },
  "reasoningLevels": ["none", "minimal", "low", "medium", "high", "xhigh", "max"]
}
```

#### 2. 切换全局默认模型与思考强度
- **Endpoint**: `POST /api/models`
- **Request Body**:
```json
{
  "providerId": "anthropic",
  "modelId": "claude-3-7-sonnet",
  "reasoningLevel": "high"
}
```
- **Response**: `{"ok": true, "selection": { ... }}`

#### 3. 针对特定会话单独切换模型与思考强度
- **Endpoint**: `POST /api/sessions/{id}/model`
- **Request Body**:
```json
{
  "providerId": "deepseek",         // 可选
  "modelId": "deepseek-reasoner",   // 可选
  "reasoningLevel": "medium"        // 可选
}
```
- **Response**: 返回该会话更新后的最新 `SnapshotResponse`。

---

### 3.7 技能 (Skills) 与工具 (Tools) 查询 (v1.1)

#### 1. 获取可用技能列表
- **Endpoint**: `GET /api/skills`
- **Response**:
```json
{
  "skills": [
    {
      "name": "agent-browser",
      "description": "Browser automation CLI for AI agents",
      "path": "/home/user/VSCode/ZCode/.agents/skills/agent-browser/SKILL.md"
    }
  ],
  "count": 1
}
```

#### 2. 获取可用工具清单与基础风险级别
- **Endpoint**: `GET /api/tools`
- **Response**:
```json
{
  "tools": [
    {
      "name": "bash",
      "description": "Execute a bash command in workspace",
      "baseRisk": "dangerous"
    },
    {
      "name": "read_file",
      "description": "Read file contents",
      "baseRisk": "normal"
    }
  ],
  "count": 2
}
```

---

### 3.8 工作区文件树与文件安全读取 (v1.1)

#### 1. 递归获取工作区目录树
- **Endpoint**: `GET /api/workspace/tree?path=&maxDepth=3`
- **Query Params**:
  - `path` (string, 可选): 子路径，为空时代表工作区根目录；
  - `maxDepth` (number, 可选): 遍历最大深度（默认 3，最大 6），防止超大目录卡死。自动排除 `node_modules`、`.git`、`dist` 等缓存目录。
- **Response**:
```json
{
  "root": {
    "name": "ZCode",
    "path": "",
    "isDir": true,
    "children": [
      {
        "name": "src",
        "path": "src",
        "isDir": true,
        "children": [
          {
            "name": "main.tsx",
            "path": "src/main.tsx",
            "isDir": false,
            "size": 1420
          }
        ]
      }
    ]
  },
  "workspacePath": "/home/user/VSCode/ZCode"
}
```

#### 2. 安全读取工作区内指定文件
- **Endpoint**: `GET /api/workspace/file?path=src/main.tsx`
- **Query Params**:
  - `path` (string, 必需): 相对工作区的文件路径（后端带严格防目录越界沙箱，拒绝 `../` 越界攻击）。
- **Response**:
```json
{
  "path": "src/main.tsx",
  "name": "main.tsx",
  "size": 1420,
  "content": "import React from 'react'...",
  "truncated": false
}
```

---

### 3.9 Git 状态与变更差异 (v1.2)

#### 1. 查询工作区 Git 仓库状态
- **Endpoint**: `GET /api/git/status`
- **Response**:
```json
{
  "isRepo": true,
  "branch": "feat/mygo-agent-core",
  "clean": false,
  "files": [
    {
      "path": "src/App.tsx",
      "status": "modified",        // "modified" | "added" | "deleted" | "untracked" | "renamed"
      "staged": false
    }
  ],
  "summary": {
    "modified": 1,
    "added": 0,
    "deleted": 0,
    "untracked": 0,
    "renamed": 0
  }
}
```

#### 2. 获取 Git 差异 (Diff)
- **Endpoint**: `GET /api/git/diff?path=&staged=false`
- **Query Params**:
  - `path` (string, 可选): 指定单个文件相对路径，不传时返回工作区全量 diff；
  - `staged` (boolean, 可选): 是否仅对比暂存区。
- **Response**:
```json
{
  "path": "src/App.tsx",
  "staged": false,
  "diff": "diff --git a/src/App.tsx b/src/App.tsx\n--- a/src/App.tsx\n+++ b/src/App.tsx\n@@ -10,1 +10,2 @@..."
}
```

---

### 3.10 多模态附件上传与下载 (v1.2)

#### 1. 上传多模态图片或文件
- **Endpoint**: `POST /api/attachments`
- **Content-Type**: `multipart/form-data`
- **Form Fields**: `file` 或 `files` (文件流，最大 32MB)
- **Response** (HTTP 201):
```json
{
  "attachments": [
    {
      "id": "att_1795340123_8a9f3b",
      "name": "design_mock.png",
      "size": 245100,
      "mimeType": "image/png",
      "path": "/home/user/.cofellow/attachments/att_1795340123_8a9f3b_design_mock.png",
      "url": "/api/attachments/att_1795340123_8a9f3b",
      "createdAt": "2026-11-22T18:15:00+08:00"
    }
  ],
  "count": 1
}
```

#### 2. 预览与读取附件内容
- **Endpoint**: `GET /api/attachments/{id}`
- **Response**: 二进制图片或文件流（带自动识别的 Content-Type，可在 `<img src="..." />` 直接渲染）。

---

### 3.11 系统诊断与健康探针 (v1.2)

#### 1. 极简健康检查
- **Endpoint**: `GET /api/health`
- **Response**:
```json
{
  "status": "ok",
  "time": "2026-11-22T18:15:00+08:00",
  "appName": "CoFellow"
}
```

#### 2. 系统指标与诊断信息
- **Endpoint**: `GET /api/system`
- **Response**:
```json
{
  "appName": "CoFellow",
  "version": "1.0.0",
  "goVersion": "go1.23.0",
  "os": "linux",
  "arch": "amd64",
  "numCPU": 16,
  "numGoroutines": 28,
  "memoryMB": {
    "alloc": 18.5,
    "totalAlloc": 45.2,
    "sys": 32.1
  },
  "uptimeSeconds": 120,
  "workspacePath": "/home/user/VSCode/ZCode",
  "appHome": "/home/user/.cofellow"
}
```

---

### 3.12 使用量聚合统计 (v1.4)

CoFellow 会把每轮对话的 Token 消耗、模型归属、工具调用与耗时逐轮落盘。本接口由纯函数 `internal/usage` 聚合，无额外 IO 开销。

#### 使用量统计快照
- **Endpoint**: `GET /api/usage?range=7d|30d|all`
- **Query Params**:
  - `range` (string, 可选): `7d`（默认，最近 7 个自然日）| `30d`（最近 30 天）| `all`（全部历史记录）
- **Response**:
```json
{
  "Range": "7d",
  "TimeZone": "Local",
  "GeneratedAt": "2026-11-22T19:00:00+08:00",
  "Summary": {
    "TotalTokens": 128450,
    "InputTokens": 110200,
    "OutputTokens": 18250,
    "CacheHitRate": 0.34,
    "TotalSessions": 6,
    "TotalTurns": 42,
    "ToolCallCount": 128,
    "ToolErrorRate": 0.03,
    "ActiveDays": 4,
    "CurrentStreakDays": 2,
    "LongestStreakDays": 5
  },
  "Heatmap": {
    "Days": [
      { "Date": "2026-11-22", "Tokens": 30210, "Turns": 9 },
      { "Date": "2026-11-21", "Tokens": 41220, "Turns": 14 }
    ],
    "MaxTokens": 41220
  },
  "DailyModelUsage": [
    { "Date": "2026-11-22", "Models": [ { "Model": "claude-3-7-sonnet", "Tokens": 30210, "Requests": 9 } ] }
  ],
  "Models": [
    { "Model": "claude-3-7-sonnet", "Tokens": 86000, "Input": 72000, "Output": 14000, "Requests": 26 }
  ],
  "Tools": [
    { "Name": "bash", "Calls": 58, "Errors": 1, "TotalTimeMs": 42100 }
  ],
  "HasEstimated": false,
  "HasData": true
}
```

---

### 3.13 计划与自动化任务 (v1.4)

自动化任务沉淀在统一 SQLite 的 `automations` 表中，由内核 `automation.Scheduler` 驱动执行。
**当前仅为基础 CRUD 与最后状态展示**，不是完整调度契约；调度 owner、cron 语义、run 台账、
生命周期、归档联动和工作区绑定见
[automation-parity-spec.md](../kernel/automation-parity-spec.md)。前端不要据本接口推断“定时任务已可用”。

#### 1. 获取所有计划任务
- **Endpoint**: `GET /api/automations`
- **Response**:
```json
{
  "automations": [
    {
      "id": "auto_1795350123",
      "title": "Hourly Code Lint",
      "prompt": "Run pnpm lint and fix minor warnings",
      "recurring": true,
      "interval_minutes": 60,
      "cron": "",
      "max_runs": 0,
      "run_count": 3,
      "next_run": "2026-11-22T20:00:00+08:00",
      "last_run": "2026-11-22T19:00:00+08:00",
      "last_output": "No lint errors found.",
      "last_error": "",
      "status": "active",
      "created_at": "2026-11-22T16:00:00+08:00",
      "workspace_path": "/home/user/VSCode/ZCode",
      "session_id": "sess_1795350999",
      "origin_session_id": "sess_1795350123",
      "timeout_minutes": 15
    }
  ],
  "count": 1
}
```

#### 2. 创建计划任务
- **Endpoint**: `POST /api/automations`
- **Request Body**:
```json
{
  "title": "每日依赖体检",
  "prompt": "检查依赖是否有安全更新并生成报告",
  "recurring": true,
  "interval_minutes": 1440,   // 周期任务：每 24 小时
  "delay_minutes": 0,         // 或指定延迟一次性任务
  "max_runs": 0,              // 0 表示持续循环
  "workspace_path": "/home/user/VSCode/ZCode",
  "permission_mode": "guarded",
  "timeout_minutes": 15
}
```
- **Response**: 返回新建任务完整实体（HTTP 201）。

#### 3. 获取任务详情
- **Endpoint**: `GET /api/automations/{id}`

#### 4. 启用 / 暂停切换
- **Endpoint**: `POST /api/automations/{id}/toggle`
- **Response**:
```json
{ "id": "auto_1795350123", "status": "paused" }
```

#### 5. 删除任务
- **Endpoint**: `DELETE /api/automations/{id}`
- **Response**: `{"ok": true}`

> 端点现状：以上字段只描述“基础任务记录 + 最后输出”，不包含每次运行历史、认领/重试状态、
> 调度版本或幂等 runId；请求体还允许调用方自填 `origin_session_id`，不能作为归属授权依据。
> 完整目标契约见 [automation-parity-spec.md](../kernel/automation-parity-spec.md) §4。

---

### 3.14 长期记忆与经验库 (v1.4)

记忆以 Markdown 文件形式存放于 `~/.cofellow/memories/` 下，带 YAML Frontmatter，并与 `MEMORY.md` 索引双向同步。

#### 1. 查询记忆列表 / 关键字检索
- **Endpoint**: `GET /api/memory?query=`
- **Query Params**:
  - `query` (string, 可选): 按标题、描述、slug 名称或分类模糊匹配（不区分大小写）
- **Response**:
```json
{
  "memories": [
    {
      "filename": "prefer-pure-go.md",
      "name": "prefer-pure-go",
      "title": "优先使用纯 Go 零 CGO 实现",
      "description": "对于核心后台模块，优先使用无第三方 C 依赖的标准实现",
      "type": "feedback",
      "updatedAt": "2026-11-22T18:00:00+08:00",
      "path": "/home/user/.cofellow/memories/prefer-pure-go.md"
    }
  ],
  "count": 1
}
```

#### 2. 获取单条记忆详情
- **Endpoint**: `GET /api/memory/{name}`
- **路径说明**: `{name}` 可传 slug（如 `prefer-pure-go`）或文件名（如 `prefer-pure-go.md`），后端自动补全 `.md`。
- **Response**:
```json
{
  "Filename": "prefer-pure-go.md",
  "Name": "prefer-pure-go",
  "Description": "对于核心后台模块，优先使用无第三方 C 依赖的标准实现",
  "Type": "feedback",
  "Content": "## 规则细节\n必须保持交叉编译友好。",
  "Title": "优先使用纯 Go 零 CGO 实现"
}
```

#### 3. 遗忘 / 删除记忆
- **Endpoint**: `DELETE /api/memory/{name}`
- **行为**: 删除磁盘记忆文件，并同步清理 `MEMORY.md` 索引中的对应指针行（不会残留死链）。
- **Response**: `{"ok": true}`

---

### 3.15 消息编辑回退与跨会话检索 (v1.5)

#### 1. 截断历史（编辑消息 / 回退重发）
- **Endpoint**: `POST /api/sessions/{id}/truncate`
- **Request Body**:
```json
{ "index": 3 }   // 保留 [0, index) 的消息；index = 用户消息所在下标时，该消息本身被移除
```
- **行为**: 由内核 `service.TruncateAt` 执行并按序落盘（Web 端不直写 `Messages`）。
- **Response**: 截断后的新 `SnapshotResponse`（HTTP 200）。
- **典型用法（编辑后重发）**: 先 truncate 到该条用户消息的 index，再 `POST /submit` 新的文本。
- **错误**: 取值为负或超过消息条数返回 400。

#### 2. 跨会话检索
- **Endpoint**: `GET /api/sessions/search?q=<keyword>&limit=30`
- **Query Params**:
  - `q` (string, 必填): 关键字（不区分大小写）；
  - `limit` (number, 可选): 命中上限，默认 30，最大 200。
- **匹配顺序**: 标题命中优先，其后按会话 ID 稳定顺序匹配历史正文；同一会话只出现一次。
- **Response**:
```json
{
  "query": "zustand",
  "hits": [
    {
      "id": "sess_1795336166896835875",
      "title": "无关标题",
      "projectId": "proj_1795350123",
      "updatedAt": "2026-11-22T20:00:00+08:00",
      "snippet": "…请帮我检查 zustand 状态管理…",
      "matchedIn": "body",          // "title" | "body"
      "messageCount": 2
    }
  ],
  "count": 1
}
```
- **说明**: `snippet` 按 UTF-8 rune 边界截取命中前后各 60 字节窗口，并压缩换行为空格；`q` 为空返回 400。

---

### 3.16 技能详情、个性化指令与 MCP 清单 (v1.5)

#### 1. 单个技能详情
- **Endpoint**: `GET /api/skills/{name}`
- **Response**:
```json
{
  "name": "agent-browser",
  "description": "Browser automation CLI for AI agents",
  "path": "/home/user/VSCode/ZCode/.agents/skills/agent-browser/SKILL.md",
  "dir": "/home/user/VSCode/ZCode/.agents/skills/agent-browser",
  "content": "# Agent Browser\n...",
  "metadata": { "category": "browser" }
}
```
- **错误**: 未知技能返回 404。

#### 2. 读取个性化指令
- **Endpoint**: `GET /api/settings/user-instructions`
- **Response**:
```json
{
  "content": "- 优先使用纯 Go 实现",
  "filePath": "/home/user/.cofellow/AGENTS.md",
  "truncated": false,
  "maxBytes": 102400,
  "fileName": "AGENTS.md"
}
```
- **说明**: 该文件在每轮组装系统提示词时被注入，保存后对后续轮次即时生效；`truncated=true` 表示文件被外部改超限、读取侧已截断。

#### 3. 保存个性化指令
- **Endpoint**: `PUT /api/settings/user-instructions`（接受 `POST` 别名）
- **Request Body**:
```json
{ "content": "- 优先使用纯 Go 实现\n- 不要引入 CGO" }
```
- **Response**: `{"ok": true, "content": "...", "filePath": "..."}`
- **错误**: 内容超过 100 KiB 返回 **413**；其余写盘失败返回 500。

#### 4. MCP 服务器清单
- **Endpoint**: `GET /api/mcp/servers`
- **Response**:
```json
{
  "servers": [
    {
      "name": "filesystem",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/home/user"],
      "envKeys": ["API_KEY"],
      "disabled": false
    }
  ],
  "count": 1
}
```
- **安全约定**: **只返回环境变量键名**，绝不返回值 —— MCP 环境常放 API Key，经 Web 端泄露等同凭据外泄。

---

## 4. 后续接口迭代节奏 (Roadmap)

我们采用“小步快跑、按需对接”的开发策略：

1. **已就绪阶段 (v1.0 ~ v1.5)**：
   - 会话生命周期 CRUD、Submit/Interrupt/Retry、SSE 实时事件流；
   - 消息编辑回退（Truncate）与跨会话检索（Search）；
   - 三大交互卡片（权限审批、澄清提问、Plan 方案批准）；
   - 项目容器 CRUD 与会话项目联动（偏好继承、项目过滤）；
   - 模型列表拉取、全局模型切换、会话级模型/思考等级独立切换；
   - 会话从任意历史节点安全分叉（Fork）；
   - 技能与工具集查询（含单技能详情）；
   - 工作区安全目录树与文件只读查看；
   - Git 仓库状态检查与文件 Diff 对比；
   - 多模态图片/文件上传与静态预览回显；
   - 健康探针与运行时系统指标；
   - 使用量聚合统计（含热力图与排行）；
   - 计划与自动化任务基础 CRUD（全生命周期管理仍待调度语义对齐）；
   - 长期记忆检索与管理；
   - 个性化指令读写与 MCP 服务器清单。
2. **下一阶段 (v1.6 规划中)**：
   - 增加：内置终端 PTY 流式 WebSocket 转发（网页内置终端）；
   - 增加：供应商与 MCP 服务器的写入管理（新增/编辑/删除，密钥写入需二次确认）。
   - 后端每实现一组新接口，本规范文档将第一时间更新并同步状态！

---

## 5. 前端独立工程与构建产物对接约定 (Monorepo 协作标准)

为保证前端与后端独立解耦开发，前端工程采用完全独立的目录与构建流：

### 5.1 目录组织约定
- **前端源码根目录**：建议设为 `apps/zcode-go/web`（完全独立的 Node.js/pnpm 工程，自带 `package.json`、`vite.config.ts`）。
- **生产构建产物目录**：`apps/zcode-go/internal/web/dist`
  - 前端 `vite.config.ts` 构建配置推荐：
    ```ts
    export default defineConfig({
      build: {
        outDir: '../internal/web/dist', // 直接输出到 Go 后端静态挂载目录
        emptyOutDir: true,
      }
    });
    ```

### 5.2 Go 后端双模挂载机制 (开发态 + 生产态)
Go 后端（`internal/web`）现已支持双模自动检测：
1. **开发态实时代理**：前端通过 `pnpm dev` 启动，使用 Vite 代理将 `/api` 指向 `http://127.0.0.1:5735`，享受极速 HMR 热更新。
2. **构建态与独立二进制运行**：
   - 方式 A（动态挂载外部静态目录）：启动后端时指定 `--static-dir`（例如 `/tmp/cofellow-web --static-dir ./web/dist`），修改前端产物无需重新编译 Go！
   - 方式 B（Go `embed.FS` 单二进制嵌入）：将构建产物放在 `internal/web/static` 或 `internal/web/dist` 下，通过 `CGO_ENABLED=0 go build ./cmd/web` 编译出完全自包含的 20MB 生产二进制！

---

## 6. 更新日志与同步提醒机制 (Change Log)

每次后端新增或调整接口，均在此处登记变更，并在回答中明确提醒用户：

- **2026-11-23 (v1.6 插件生态体系与嵌入式 PTY 终端)**：
  - 🧩 **插件市场全套接口**：
    - `GET /api/plugins/marketplaces`：融合官方 CDN（55 插件）与 Claude 官方（317 插件）目录，支持关键词 `q`、分类 `category`、安装状态 `installed` 过滤，返回包含 `installed/enabled/builtin` 状态的全景条目；
    - `POST /api/plugins/marketplaces/refresh`：从远端拉取最新市场清单；
    - `GET /api/plugins/installed`：列出当前所有已安装与生效的插件清单；
    - `POST /api/plugins/install`：在线安装目录源/GitHub 归档插件（免本地 git），安装完成后自动调用内核 `ReprojectPlugins` 实时装配技能与 MCP 工具；
    - `POST /api/plugins/{id}/toggle`：切换插件启用/禁用状态，持久化落盘并热重载；
    - `DELETE /api/plugins/{id}`：卸载已安装插件（或禁用内置插件）并热重载；
    - `GET /api/plugins/diagnostics`：提供插件投影器运行与错误排查快照。
  - 🖥️ **嵌入式 PTY 终端 (WebSocket)**：
    - `/api/sessions/{id}/terminal` (WS)：会话工作区对齐终端；
    - `/api/terminal/ws?dir=...&cols=120&rows=30` (WS)：独立/项目工作区终端；
    - 协议支持双向帧：客户端发送 `{"type":"stdin","data":"..."}`、`{"type":"resize","cols":N,"rows":N}`、`{"type":"ping"}` 或原始输入流；服务端推送 `{"type":"connected"}`、`{"type":"stdout","data":"..."}` 与 `{"type":"exit"}`；
    - `internal/terminal/session.go` 新增 `AddOutputListener` 实现无锁低延迟流式广播；连接断开时优雅关闭 PTY 避免僵尸进程。
  - 🛡️ **会话创建项目校验对齐**：`POST /api/sessions` 补充 `projectId` 存在性校验，若指向不存在的项目返回 **400**（与 PATCH 对齐，防止拼错 id 产生孤儿分组）。
- **2026-11-22 (v1.5 编辑回退、检索与设置项)**：
  - 🔀 **会话移动项目**：`PATCH /api/sessions/{id}` 新增 `projectId` / `groupId`。`projectId` 指向不存在项目返回 400（防拼错产生孤儿分组），传 `""` 移回「任务」组（未归类）。这是侧栏分组规范「移动走 PATCH」的唯一入口，前端不要自造分组字段。
  - ✂️ **消息编辑回退**：新增 `POST /api/sessions/{id}/truncate`（入参 `{index}`），走内核 `service.TruncateAt` 截断并落盘，返回新快照；配合 `/submit` 即可实现「编辑后重发」。
  - 🔎 **跨会话检索**：新增 `GET /api/sessions/search?q=&limit=`，标题命中优先、正文命中给 UTF-8 安全摘要窗口。
  - 🧩 **单技能详情**：新增 `GET /api/skills/{name}`（含 SKILL.md 正文与目录）。
  - 🛠️ **设置项**：新增 `GET/PUT /api/settings/user-instructions`（读写 `~/.cofellow/AGENTS.md`，超 100 KiB 返回 413）与 `GET /api/mcp/servers`（只暴露环境变量键名，绝不返回值）。
- **2026-11-22 (v1.4 统计、自动化与长期记忆)**：
  - 📊 **使用量聚合统计**：新增 `GET /api/usage?range=7d|30d|all`，由纯函数 `internal/usage` 聚合全会话逐轮账单，返回摘要指标、自然日热力图、模型开销排行与工具调用/错误率排行；
  - ⏰ **计划与自动化任务**：新增 `GET /api/automations`（列表）、`POST /api/automations`（创建）、`GET /api/automations/{id}`（详情）、`DELETE /api/automations/{id}`（删除）、`POST /api/automations/{id}/toggle`（启停切换），统一沉淀在 SQLite `automations` 表；
  - 🧠 **长期记忆与经验库**：新增 `GET /api/memory`（列表 + `?query=` 模糊检索）、`GET /api/memory/{name}`（详情）、`DELETE /api/memory/{name}`（遗忘，同步清理 MEMORY.md 索引）。
- **2026-11-22 (v1.3 项目管理与会话详情联动)**：
  - 🏗️ **项目管理 CRUD**：新增 `/api/projects` 与 `/api/projects/{id}`，支持项目创建、列表（含各项目会话计数 `sessionCount`）、重命名、工作区路径绑定、置顶与项目级执行模型预设；
  - 🔗 **会话联动增强**：`GET /api/sessions` 增加 `?projectId=...` 过滤；`POST /api/sessions` 传入 `projectId` 时自动继承项目的物理工作区根路径与专属模型/思考档位；
  - 📊 **会话详情模型对齐**：快照接口 `SnapshotResponse` 完整暴露 `messages` 历史全量数组、`turnUsages` 逐轮消耗记录、`lastBreakdown` 上下文分类拆解与父会话分支关联。
- **2026-11-22 (v1.2 差异对比、多模态与系统诊断)**：
  - 🔍 **Git 状态与 Diff**：新增 `GET /api/git/status` 与 `GET /api/git/diff`，支持查看仓库分支、文件修改/暂存汇总与代码差异；
  - 📎 **多模态附件存储**：新增 `POST /api/attachments`（32MB Multipart 上传）与 `GET /api/attachments/{id}`（图片直连预览）；
  - 🩺 **系统健康与指标**：新增 `GET /api/health` 与 `GET /api/system`（展示内存使用 MB、Goroutines、系统架构与运行时间）。
- **2026-11-22 (v1.1 特性升级)**：
  - 🧠 **模型管理**：新增 `GET /api/models`（拉取全部供应商与模型）与 `POST /api/models`（切换全局默认）。
  - 🔀 **会话专属配置与分叉**：
    - `PATCH /api/sessions/{id}` 扩展支持直接更新会话的 `modelId`、`providerId`、`reasoningLevel`、`permissionMode` 与 `planEnabled`；
    - 新增 `POST /api/sessions/{id}/model` 会话级模型切换接口；
    - 新增 `POST /api/sessions/{id}/fork` 会话分叉接口（支持从任意历史索引处分叉分支）。
  - 🧩 **能力集查询**：新增 `GET /api/skills`（Agent 技能列表）与 `GET /api/tools`（可用工具与风险级别）。
  - 📁 **工作区文件接口**：新增 `GET /api/workspace/tree`（目录树）与 `GET /api/workspace/file`（文件读取，内置防越界路径沙箱）。
- **2026-11-22 (v1.0 基线)**：
  - 🔄 **端口变更**：专属默认端口正式确立为 **`5735`**（替代原 8080，避免冲突），可通过 `--port` 或 `COFELLOW_PORT` 环境变量覆盖。
  - 🚀 **静态挂载增强**：新增 `--static-dir` 参数与 `COFELLOW_STATIC_DIR` 环境变量，支持实时挂载前端工程构建出的外部产物目录。
  - 📋 **v1.0 接口基线发布**：会话生命周期 CRUD、Submit/Interrupt/Retry、SSE 实时事件流与三大交互决断接口已稳定就绪。

