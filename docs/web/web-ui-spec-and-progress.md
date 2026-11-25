# CoFellow Web 前端 UI 规范与开发进度 (LobeHub 架构对齐文档)

> **目标受众**：负责 Web 前端（LobeHub 风格实现）与后端联调的工程师。  
> **前端架构**：基于 React 19 + TypeScript + Vite + `@lobehub/ui` + `antd-style` + `zustand`。  
> **后端契约**：直连纯 Go 原生后端（`apps/zcode-go/internal/web`），协议遵循 [web-api-spec-and-progress.md](./web-api-spec-and-progress.md)。  
> **服务联调**：后端默认运行于 `http://127.0.0.1:5735`，前端 Vite 代理自动透传 `/api`。  
> **单包分发**：前端构建产物输出至 `apps/zcode-go/internal/web/static`，通过 Go `//go:embed` 打包为完全自包含的单一二进制文件。

---

## 快速导航与对接进度 (Status Board)

| 前端模块 | 对应后端接口/契约 | 联调状态 | 模块职责与交付要求 |
| :--- | :--- | :--- | :--- |
| **应用底座与壳层** | 静态挂载 / 路由切换 | ✅ 已就绪 (v1.0) | 导航栏、LobeHub 语义化双色主题、响应式栅格、基础弹窗容器 |
| **项目工作区切换器** | `GET/POST/PATCH/DELETE /api/projects` | ✅ 后端已就绪 (v1.3) | 顶栏/侧栏项目切换下拉框、新增项目、物理工作区路径绑定、项目专属模型预设 |
| **会话管理侧边栏** | `GET/POST/PATCH/DELETE /api/sessions` | ✅ 已升级 (v1.3) | 会话列表拉取（支持 `?projectId=` 联动过滤）、新建任务、置顶/归档、重命名与删除 |
| **消息流渲染中枢** | `GET /api/sessions/{id}` 快照 | ✅ 已升级 (v1.3) | 快照还原历史消息、逐轮 Token 用量记录、输入上下文 Breakdown 拆解、Markdown 与代码高亮 |
| **思维链与思考折叠** | `reasoning.delta` SSE 事件 | ✅ 已就绪 (v1.0) | 动态展开/收起模型思考过程，流式游标状态动效 |
| **工具卡片与执行** | `tool.start` / `tool.end` SSE 事件 | ✅ 已就绪 (v1.0) | 工具卡片 Running 骨架动效、Success/Error 状态切换、输入输出折叠 |
| **交互审批拦截卡** | `permission.asked` / `interactions/permission` | ✅ 已就绪 (v1.0) | 拦截高危命令与写操作，提供“单次允许”、“会话始终允许”、“拒绝”交互 |
| **澄清提问交互卡** | `question.asked` / `interactions/questions` | ✅ 已就绪 (v1.0) | 弹出单选/多选或输入框，解除 Agent 澄清阻塞 |
| **方案实施审批卡** | `plan.approval.asked` / `interactions/plan-approval` | ✅ 已就绪 (v1.0) | 呈现 Markdown 计划大纲，支持“批准实施”或“修改建议” |
| **富文本输入控制器** | `POST /api/sessions/{id}/submit` | ⚠️ 待完善 (需专项重构) | 自动增高 TextArea、草稿持久化、模式选择浮层、双列模型与思考强度滑杆（见 02-composer.md） |
| **轮次打断与重试** | `/interrupt` / `/retry` 接口 | ✅ 已就绪 (v1.0) | 正在生成时允许即时打断，错误轮次支持一键重试 |
| **模型切换与元数据**| `GET/POST /api/models` 与 `/model` | ⚠️ 待完善 (需专项重构) | 模型选择器（ModelSelect）与思考档位滑块（需对齐图二、图三及 13 号规范） |
| **会话历史分支分叉**| `POST /api/sessions/{id}/fork` | ✅ 后端已就绪 (v1.1) | 从指定消息截断或整条分叉出独立会话分支 |
| **能力技能与工具集**| `GET /api/skills` 与 `/api/tools` | ✅ 后端已就绪 (v1.1) | 展示 Agent 可用技能（Skills）与核心工具清单及安全级别 |
| **工作区文件浏览器**| `GET /api/workspace/tree` 与 `/file` | ✅ 后端已就绪 (v1.1) | 侧边栏/抽屉代码文件树浏览与只读查看（沙箱安全防越界） |
| **Git 变更与代码Diff**| `GET /api/git/status` 与 `/diff` | ✅ 后端已就绪 (v1.2) | 审查工作区未提交文件变更、单文件/全局代码 Diff 对比视图 |
| **使用统计面板** | `GET /api/usage?range=7d\|30d\|all` | ✅ 已就绪 (v1.4) | 摘要指标卡、52 周 Token 热力图、模型消耗排行、工具调用/失败率/耗时榜 |
| **计划与自动化任务** | `/api/automations` CRUD + `{id}/toggle` | ⚠️ 基础 CRUD (v1.4) | 任务列表与状态徽章、新建表单（周期/延迟、次数、权限模式）、启停切换、删除、最后执行结果展开；编辑、运行历史、失败重排与调度语义待对齐 |
| **长期记忆浏览器** | `GET /api/memory?query=`、`/{name}`、`DELETE` | ✅ 已就绪 (v1.4) | 关键字检索、分类卡片网格、Frontmatter 详情抽屉（Markdown 正文）、遗忘删除 |
| **多模态附件图片上传**| `POST /api/attachments` 与 GET 直连 | ✅ 后端已就绪 (v1.2) | 输入框拖拽/选择图片与文档上传，带图片即时预览回显与模型多模态输入 |
| **系统诊断与运行信息**| `GET /api/health` 与 `/api/system` | ✅ 后端已就绪 (v1.2) | 设置/关于面板展示后端版本、内存占用 MB、Goroutines、运行时间 |
| **跨会话检索** | `GET /api/sessions/search?q=&limit=` | ✅ 已就绪 (v1.5) | 侧栏防抖检索，区分标题/正文命中并展示 UTF-8 安全摘要 |
| **编辑消息与截断重发** | `POST /api/sessions/{id}/truncate` | ✅ 已就绪 (v1.5) | 用户回合内联编辑 → 内核截断 → 自动重发新文本 |
| **设置面板** | `/api/settings/user-instructions`、`/api/mcp/servers`、`/api/skills/{name}` | ✅ 已就绪 (v1.5) | 个性化指令编辑、MCP 服务器清单（仅键名）、技能详情抽屉 |
| **消息编辑与重发**| `POST /api/sessions/{id}/truncate` | ✅ 后端已就绪 (v1.5) | 编辑历史用户消息：先截断到该条下标，再 `/submit` 新文本（不在前端裁剪数组） |
| **全局会话检索**| `GET /api/sessions/search?q=&limit=` | ✅ 后端已就绪 (v1.5) | 跨会话标题/正文检索，返回命中摘要、所属项目与命中位置 |
| **技能详情与设置项**| `GET /api/skills/{name}`、`GET/PUT /api/settings/user-instructions`、`GET /api/mcp/servers` | ✅ 后端已就绪 (v1.5) | 技能详情抽屉（SKILL.md 正文）、个性化指令编辑器（100 KiB 上限）、MCP 服务器清单（仅键名） |

---

## 1. 工程结构与独立目录规划

前端采用完全独立的工程目录 `apps/zcode-go/web`，与后端解耦开发、统一打包：

```plaintext
apps/zcode-go/
├── cmd/web/                      # Go Web 服务入口
├── internal/web/
│   ├── static/                   # 生产静态资源目录 (前端 build 目标，由 Go 嵌入)
│   ├── handlers_*.go             # Go REST API 与 SSE 处理器
│   └── routes.go                 # 路由分发与 embed.FS 静态服务
└── web/                          # ★ 前端独立工程根目录
    ├── package.json              # 独立依赖管理 (React 19, Vite, Lucide, Zustand 等)
    ├── vite.config.ts            # 构建配置 (代理 5735，outDir 输出到 ../internal/web/static)
    ├── tsconfig.json             # 严格 TypeScript 配置
    ├── index.html                # SPA 单页入口模板
    └── src/
        ├── App.tsx               # 根组件 (挂载 ThemeProvider 与主视口)
        ├── main.tsx              # 应用渲染起点
        ├── components/           # 高复用原子组件 (Avatar, ActionIcon, Markdown, Badge)
        ├── features/
        │   ├── NavPanel/         # 1. 左侧全局窄导航条 (56px，四个一级视图)
        │   ├── Sidebar/          # 2. 会话列表管理抽屉 (270px，项目选择器 + 富媒体会话项)
        │   ├── Conversation/     # 3. 对话主舞台 (回合聚合、思考折叠、工具胶囊)
        │   ├── ChatInput/        # 4. 富文本输入控制器 (草稿保存、发送/中断、模型选择)
        │   ├── Interactions/     # 5. 三大交互阻断审批卡片 (权限、提问、Plan方案)
        │   ├── Usage/            # 6. 使用统计面板 (摘要卡 + 热力图 + 排行)
        │   ├── Automations/      # 7. 计划与自动化任务管理
        │   └── Memory/           # 8. 长期记忆浏览器 (检索 + 详情抽屉 + 遗忘)
        ├── services/             # API 请求与 SSE 实时事件订阅器
        ├── store/                # Zustand 全局与会话切片状态机
        ├── styles/               # 主题 Token 与 antd-style 样式助手
        └── types/                # 数据契约类型定义 (完全对齐后端契约)
```

---

## 2. LobeHub UI 设计系统实现规范

### 2.1 语义色彩与 Token 规则
* **禁止硬编码 HEX 颜色**：所有样式必须使用语义变量，如 `var(--color-bg-container)`、`var(--color-text)`、`var(--color-border)`；
* **双色主题自适应**：
  * **主背景**：浅色 `#f8f8f8` / 深色 `#0f172a`；
  * **卡片面板**：浅色 `#ffffff` / 深色 `#1e293b`；
  * **边框层次**：主分割线 `#e2e8f0` / 深色 `#334155`；
  * **强调色**：默认采用极简单色（深色高亮白，浅色沉稳黑），重要操作与状态辅助色（Success `#10b981`，Warning `#f59e0b`，Error `#ef4444`，Info `#3b82f6`）。

### 2.2 消息列表排版与组件层次
* **用户消息 (UserMessage)**：右对齐或清爽底色包裹，展示附件文件标签，支持双击再次编辑；
* **助手消息 (AssistantMessage)**：左对齐，左侧带精致 Avatar，包含三个自上而下层叠区：
  1. **思考过程 (Reasoning)**：磨砂浅色衬底 + 2px 细边框，默认可折叠收起；
  2. **正文内容 (Markdown)**：支持 GFM 表格、TaskList、代码块语法高亮与一键复制；
  3. **工具与状态卡片 (Tool Card)**：显示调用工具名、运行参数、耗时及展开后的输出；
  4. **底部操作栏 (ActionBar)**：复制内容、重新生成、Token 消耗统计展示。

### 2.3 交互阻塞卡片规范 (Human-in-the-loop)
当收到后端的阻塞事件时，对应会话列表与输入框进入“等待交互响应”提示状态，并在消息流末尾渲染显式决策卡片：
1. **Permission Card**：红/黄高危警示标，列出命令与风险等级，提供【允许本次】、【本会话始终允许】与【拒绝】；
2. **Question Card**：列出 Agent 澄清选项（如单选芯片）与自定义输入框，点击即投递答案并唤醒内核；
3. **Plan Approval Card**：渲染 Agent 的方案大纲，提供【批准执行】与【驳回修改】。

---

## 3. 前端与 Go 后端构建集成机制 (Single Binary Release)

### 3.1 开发态体验 (Local Dev)
在 `apps/zcode-go/web/vite.config.ts` 中配置代理：
```ts
server: {
  port: 3000,
  proxy: {
    '/api': {
      target: 'http://127.0.0.1:5735',
      changeOrigin: true,
    }
  }
}
```
前端开发者只需运行 `pnpm dev`，即可直连本地后端，支持毫秒级 HMR 热更新。

### 3.2 生产构建与单二进制打包 (Production Build)
1. 前端构建配置：
   ```ts
   build: {
     outDir: '../internal/web/static',
     emptyOutDir: true,
   }
   ```
2. 执行构建流水线：
   ```bash
   # 1. 编译前端静态产物
   cd apps/zcode-go/web && pnpm build

   # 2. 编译纯 Go 单一可执行文件 (静态文件已内嵌进二进制)
   cd apps/zcode-go && CGO_ENABLED=0 go build -o /tmp/cofellow-web ./cmd/web
   ```
3. 产物交付：仅需分发一个 20MB 左右的 `/tmp/cofellow-web` 二进制文件，在任意机器上运行即可自动启动 Web 界面！

---

## 4. 变更日志与联调记录 (Change Log)

- **2026-11-22 (v1.5 前端检索、编辑重发与设置面板落地)**：
  - 🔎 **跨会话检索（侧栏升级）**：非空关键字走 `GET /api/sessions/search`（260ms 防抖），命中项标注「标题 / 正文」，正文命中展示后端 rune 安全截取的上下文摘要、项目与轮数；清空关键字回到项目分组本地列表，搜索不再只覆盖已加载会话；
  - ✏️ **编辑历史消息并截断重发**：用户回合悬停出现「编辑重发」，内联编辑框确认后调用 `POST /api/sessions/{id}/truncate`（内核 `service.TruncateAt` 执行）再 `submit` 新文本；回合聚合新增 `messageIndex` 精确定位截断点；同时修复后端空历史序列化为 `null` 时前端展开崩溃（`[...(messages || [])]`）；
  - ⚙️ **新增「设置」一级视图 `features/Settings`**：
    - **个性化指令**：读写 `~/.cofellow/AGENTS.md`（`GET/PUT /api/settings/user-instructions`），展示文件路径、KiB 用量与上限、超长截断告警；
    - **MCP 服务器**：`GET /api/mcp/servers` 展示命令、参数与环境变量**键名**（后端不返回值，前端也不反显）；
    - **已装载技能**：复用 `/api/skills` 网格，点击经 `GET /api/skills/{name}` 拉详情，右侧抽屉渲染 SKILL.md 正文；
  - 🧭 **导航扩至五个一级视图**：任务会话 / 使用统计 / 计划与自动化 / 长期记忆 / 设置；
  - ✅ **端到端验证**：单二进制实测 `search`（标题命中 2 条）、`user-instructions`（maxBytes 102400）、`mcp/servers`、`skills/{name}`（正文 25KB）、`truncate`（index=0 成功 / 越界 400 / 缺参 400）均符合前端契约。
- **2026-11-23 (v1.6 后端插件生态全套与内置终端 WebSocket 交付)**：
  - 🧩 **插件市场全套接口就绪**：
    - `GET /api/plugins/marketplaces`：融合官方 CDN（55 插件）与 Claude 官方（317 插件）目录，支持关键词 `q`、分类 `category`、安装状态 `installed` 过滤，返回包含 `installed/enabled/builtin` 状态的全景条目，前端 `PluginMarketView` 可直接替换占位空态并渲染网格；
    - `POST /api/plugins/install`：在线安装插件（支持免 git 安装），安装完成后自动调用内核 `ReprojectPlugins` 实时装配技能与 MCP 工具；
    - `POST /api/plugins/{id}/toggle`：切换插件启用/禁用状态，持久化落盘并热重载；
    - `DELETE /api/plugins/{id}`：卸载已安装插件（或禁用内置插件）并热重载；
    - `GET /api/plugins/diagnostics`：提供插件投影器运行与错误排查快照。
  - 🖥️ **内置终端 PTY (WebSocket) 就绪**：
    - 会话工作区终端：`/api/sessions/{id}/terminal` (WS)，自动对齐会话的物理工作区；
    - 独立/项目工作区终端：`/api/terminal/ws?dir=...&cols=120&rows=30` (WS)；
    - 协议支持双向帧：客户端发送 `{"type":"stdin","data":"..."}`、`{"type":"resize","cols":N,"rows":N}`、`{"type":"ping"}` 或原始输入流；服务端推送 `{"type":"connected"}`、`{"type":"stdout","data":"..."}` 与 `{"type":"exit"}`。前端挂载 xterm.js 即可直接交互。
  - 🛡️ **会话创建项目校验对齐**：`POST /api/sessions` 补充 `projectId` 存在性校验，若指向不存在的项目返回 **400**（与 PATCH 对齐，防止拼错 id 产生孤儿分组）。
- **2026-11-22 (v1.5 后端补齐会话移动项目，侧栏分组待前端落地)**：
  - 🔀 **后端契约**：`PATCH /api/sessions/{id}` 新增 `projectId` / `groupId`；目标项目不存在返回 **400**（防拼错产生孤儿分组），传 `""` 移回「任务」组。这是侧栏分组规范「移动走 PATCH」的唯一入口。
  - ⏳ **前端待实现（分组渲染）**：当前 `features/Sidebar` 只有「项目筛选下拉 + 单列会话」，**尚未**按分组规范 §4.1 渲染：
    1. 顶层「置顶」区（置顶会话从项目组/任务组排除）；
    2. 项目折叠组（组头显示项目名 + 会话数，组内标题去掉 `<项目名> · ` 前缀，仅展示层）；
    3. 「任务」组（`projectId === ""`）；
    4. 孤儿组（`projectId` 非空但 `/api/projects` 中不存在 → 组名 `basename(workspacePath)` 或 projectId 兜底，只读不改盘）；
    5. 空项目也要显示（带「在项目中新建任务」行）；
    6. 归档默认隐藏 + 「显示已归档」开关；
    7. 组内 hover `+` 建任务（`POST /api/sessions` 带 `projectId`），任务组 `+` 建未归类任务。
- **2026-11-22 (v1.5 后端新增编辑回退 / 检索 / 技能详情 / 设置项)**：
  - ✂️ **消息编辑与重发**：`POST /api/sessions/{id}/truncate`（`{index}` 保留 `[0,index)`）→ 返回新快照；前端编辑后重发 = truncate + `/submit`，**不要本地裁剪消息数组**；
  - 🔎 **跨会话检索**：`GET /api/sessions/search?q=&limit=`，标题命中优先，正文命中返回 UTF-8 安全摘要（`matchedIn: "title" | "body"`）；
  - 🧩 **技能详情**：`GET /api/skills/{name}` → `{name, description, path, dir, content, metadata}`，可用于技能详情抽屉；
  - 🛠️ **设置项**：`GET/PUT /api/settings/user-instructions`（`~/.cofellow/AGENTS.md`，超 100 KiB → 413）、`GET /api/mcp/servers`（只返回 `envKeys`，**不含任何密钥值**）。
- **2026-11-22 (v1.4 前端多视图导航与三大新面板落地)**：
  - 🧭 **全局多视图导航（NavPanel 扩展）**：从单一"任务会话"升级为四个一级视图（任务会话 / 使用统计 / 计划与自动化 / 长期记忆），`activeView` 收口在 Zustand，非会话视图自动隐藏侧栏，主内容切换为 1000px 居中列；
  - 📊 **使用统计面板 `features/Usage`**：接入 `GET /api/usage`，支持 7d/30d/all 区间切换与手动刷新；四张摘要指标卡（总 Token、会话/轮次、工具调用、活跃天数）、缓存命中率/峰值日/主力模型信息条、**52 周 × 7 天 CSS 热力图**（悬停显示单日 tokens 与轮次、含分级图例）、模型消耗占比条与工具调用明细表；无数据时给独立空态而不是伪造 0 值；
- ⏰ **计划与自动化面板 `features/Automations`（基础版）**：接入 `/api/automations` 基础 CRUD；列表按状态排序并展示调度描述（每 N 小时/天、延迟一次性）、执行次数、下次/上次时间、工作区与权限模式；支持暂停/启用（`toggle`）、删除（二次确认）与最后执行结果展开（完整提示词、最近输出、最近错误）；新建任务表单支持周期/延迟两种调度、最大次数与权限模式。当前不是完整生命周期管理，编辑、运行历史、失败重排与调度语义见 `automation-parity-spec.md`；
  - 🧠 **长期记忆面板 `features/Memory`**：接入 `GET /api/memory` 检索，分类徽章（行为规范/项目背景/外部引用）卡片网格；点击打开右侧详情抽屉，渲染 Frontmatter 摘要与 Markdown 正文，并支持「遗忘」删除（同步后端清理 MEMORY.md 索引）；
  - 🔌 **契约对齐**：`internal/usage` 结构体无 json tag，前端类型按其 Go 导出字段名（`Summary.Heatmap.Models.Tools` 大写）严格对齐，避免静默空数据；
  - ✅ **端到端验证**：`bun run build` + `CGO_ENABLED=0 go build ./cmd/web` 生成的 21MB 单二进制实测 `/api/usage`（18.5M tokens、52 周热力图、bash/read/grep 排行）、`/api/automations`、`/api/memory` 返回结构均与前端类型一致。
- **2026-11-22 (v1.4 后端扩展接口交付)**：
  - 📊 **使用量统计接口**：交付 `GET /api/usage?range=7d|30d|all`，前端可直接渲染用量摘要卡、自然日热力图、模型 Token 排行与工具调用/错误率排行；
  - ⏰ **自动化任务接口**：交付 `/api/automations` 全套（列表 / 创建 / 详情 / 删除 / `{id}/toggle` 启停切换），前端可实现定时任务管理面板；
  - 🧠 **长期记忆接口**：交付 `GET /api/memory`（含 `?query=` 检索）、`GET /api/memory/{name}`、`DELETE /api/memory/{name}`，前端可实现记忆浏览器与「遗忘」操作。
- **2026-11-22 (v1.3 对齐 LobeHub 设计哲学与回合聚合全景重塑)**：
  - 🔄 **消息提取与聚合彻底破局**：
    - 实现 `extractMessageText` 统一文本提取器，彻底解决后端 JSON 纯字符串与 Block 结构在前端读取为 `undefined` 导致文字完全消失的重大 Bug；
    - 实现 `aggregateMessagesIntoTurns`（对标 LobeHub `AssistantGroup` 机制）：将连续碎片化的流水消息收敛为结构严谨的问答回合（Turn），彻底消除了“左侧一连串 5~6 个机器人头像排排坐”的违和感，一个问答回合只呈现一个带有身份与角色的精致头像；
  - 🗂️ **项目选择器 (ProjectSelector) 与富媒体会话项**：
    - 侧边栏顶部新增 `ProjectSelector` 下拉抽屉，自动聚合并呈现 `zcode-go`、`独立任务` 等项目空间并统计任务数，支持按项目进行快速过滤；
    - 会话列表项全面升级为**双行富媒体呈现**：包含所属项目胶囊 Tag、加粗主标题、自然时间（刚刚/时间/日期）、轮数徽章与模型标识；
  - ⚡ **工具卡片极致紧凑化 (LobeHub Tool Inspector 胶囊)**：
    - 废弃原本占用大半屏的白底大方框，重塑为高度约 **32px** 的深色终端胶囊条；
    - 默认单行截断呈现核心参数摘要（如 `command: grep -a -o ...`），右侧显示精确到毫秒的执行耗时与运行/成功状态小标，仅在用户点击时才以暗色代码抽屉展开查看入参和完整输出；
  - 🎯 **居中对称与空间留白**：
    - 聊天舞台强制设置 `max-width: 860px; margin: 0 auto`，宽屏下完全居中对称，告别失衡空旷感；
    - 重新调校发丝级细边框 `rgba(0,0,0,0.07)` 与多阶卡片阴影，质感完全对标 LobeHub 官方水准。
- **2026-11-22 (v1.2 后端扩展接口交付)**：
  - 🔍 **Git 状态与 Diff 接口**：交付 `GET /api/git/status` 与 `GET /api/git/diff`，前端可随时实现工作区未提交文件列表与差异比对抽屉；
  - 📎 **多模态附件上传与直连**：交付 `POST /api/attachments` 与 `GET /api/attachments/{id}`，前端可在输入框实现拖拽传图并即时渲染预览；
  - 🩺 **系统健康与诊断指标**：交付 `GET /api/health` 与 `GET /api/system`，前端可在关于/设置弹窗中直接展示后端版本与系统内存消耗。
- **2026-11-22 (v1.0 & v1.1 前端工程与单包交付落地)**：
  - 🎨 **前端工程全量交付**：在 `apps/zcode-go/web` 完成 React 19 + TypeScript + Vite + Zustand + LobeHub 设计系统工程建设；
  - 🧩 **五大业务模块落地**：
    1. **NavPanel (56px)**：Brand Logo、Tab 路由、工作区提示、健康呼吸灯与明暗主题即时切换；
    2. **Sidebar (270px)**：置顶与时间线会话列表、实时搜索过滤、新建对话、重命名、置顶与安全删除；
    3. **Conversation**：消息历史渲染、空状态引导、Markdown 与代码高亮、自动滚屏；
    4. **ThinkingBlock & ToolCard**：思考过程折叠、流式呼吸灯动效、工具调用卡片（运行中骨架、成功/失败状态、耗时与入参出参展开）；
    5. **Interactions**：权限审批卡片（单次/会话/拒绝）、Agent 澄清提问卡片（单选/多选/自定义输入）、实施方案审批卡片（方案 Markdown 查看、批准/修改意见）；
    6. **ChatInput**：自适应增高输入框、草稿持久化、一键打断 (Interrupt)、重试 (Retry) 以及**模型选择器浮层 (Model Picker Popover)**；
  - 📦 **单二进制打包打通**：通过 `bun run build` 将生产资源构建到 `internal/web/static`，彻底替代临时测试 HTML；通过 `go build ./cmd/web` 成功生成 20MB 自包含单一二进制文件 `/tmp/cofellow-web` 并完成端到端验证！
- **2026-11-22 (v1.1 后端扩展接口交付)**：
  - 🧠 **模型体系已就绪**：交付 `GET /api/models`、`POST /api/models` 与 `POST /api/sessions/{id}/model`，前端可随时实现会话顶部模型切换与思考档位下拉；
  - 🔀 **会话分叉已就绪**：交付 `POST /api/sessions/{id}/fork`，支持在任意消息处分支对话；
  - 🧩 **能力清单已就绪**：交付 `GET /api/skills` 与 `GET /api/tools`，前端可展示当前可用能力卡片；
  - 📁 **工作区文件已就绪**：交付 `GET /api/workspace/tree` 与 `GET /api/workspace/file`，前端可实现右侧文件树与文件查看器。
- **2026-11-22**：
  - 📝 **文档创立**：完成 Web 前端 UI 规范与模块进度文档立项，与 `web-api-spec-and-progress.md` 建立双向对齐；
  - 📐 **架构定型**：确立前端独立工程目录 `apps/zcode-go/web`，采用 React 19 + TypeScript + Vite + LobeHub UI 栈；
  - 🔄 **产物管道打通**：确立前端构建直接输出到 `apps/zcode-go/internal/web/static`，通过 Go `//go:embed` 实现单二进制自包含分发。
