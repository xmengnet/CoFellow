# 知识库与资料库设计规范

> 状态：**P0 + P1 + P2 已落地**（2026-12-09 复核）：FTS5 + 嵌入混合检索（RRF）、DOCX/PDF 解析、
> 异步导入与崩溃恢复、可选 rerank、桌面 UI + HTTP 管理面 + 手机端入口。剩余打磨项见 §11.5。
> 参考实现：`~/VSCode/cherry-studio`（存储与检索骨架）、`~/VSCode/lobehub`（产品分层与 Agent 接入）
> 适用范围：`internal/knowledge`、知识库工具、设置页与资源管理器

---

## 1. 背景与目标

CoFellow 目前只有「记忆」：由模型自动提炼事实，面向跨会话偏好与约束。
用户还需要另一类资料：**用户主动导入、可反复检索、需要引用来源的文档**。
两者不能混用：

| 子系统 | 内容来源 | 写入者 | 典型用途 |
| --- | --- | --- | --- |
| 记忆 | 模型提炼 | Agent | 用户偏好、项目约束、纠偏 |
| 知识库 | 用户导入 | 用户/工具 | 手册、规范、论文、笔记、代码资料 |

### 1.1 目标

1. 用户可以把文件、目录、笔记、URL 导入知识库；
2. 不配置嵌入模型也能检索（纯 BM25）；
3. 配置嵌入模型后自动升级为「BM25 + 向量」混合检索；
4. 检索结果带来源与精确位置，模型可以继续读取全文或精确 grep；
5. 全链路纯 Go、无 CGO、数据落在本地 SQLite 与文件系统；
6. 单机可离线使用，不依赖服务端数据库或对象存储。

### 1.2 非目标（当前阶段）

- 多用户/工作区权限模型；
- 分布式向量数据库、ANN 索引；
- 云端文档解析服务作为必需依赖；
- 自动网页爬取与增量同步（后续可选）；
- 与 ZCode 记忆目录格式互操作（知识库是独立子系统）。

---

## 2. 参考实现与取舍

### 2.1 Cherry Studio 可借鉴

| 设计 | 说明 |
| --- | --- |
| per-base 索引 | 每个知识库一份 `index.sqlite`，索引是可重建的派生数据 |
| 主库权威 | 条目、状态、来源存主数据库；索引只负责检索 |
| FTS5 trigram | 中文检索不依赖分词器，短词回退 LIKE |
| 暴力向量 | 不建 ANN，直接余弦扫描；桌面规模足够 |
| RRF 融合 | 按排名融合 BM25 与向量，避免分数归一化 |
| 结构感知分块 | 按 Markdown 标题/代码围栏/段落切，保精确偏移 |
| 嵌入可选 | 不配嵌入模型时纯 BM25 可用 |
| 模型不可变 | 每个库的 `embedding_model + dims` 固定，换模型必须重建 |
| 哈希去重 | 同一段文本只嵌入一次 |
| 任务恢复 | 重启后中断任务置 failed，不自动重试付费调用 |
| 工具面 | `kb_search / kb_read / kb_list / kb_manage`，Concept ID 寻址 |

### 2.2 lobehub 可借鉴

| 设计 | 说明 |
| --- | --- |
| 资源库与知识库分离 | 大多数文件在资源库；只有用户明确需要语义检索才进知识库 |
| Agent 绑定 | 只有绑定了启用知识库的 Agent 才注入知识库工具 |
| 异步两阶段 | 解析/分块与嵌入解耦，失败隔离 |
| 结果按文件聚合 | 每个文件保留 top3 片段，避免同一文件刷屏 |
| search → read | 先召回片段，再按 ID 读全文，控制上下文 |

### 2.3 不照搬

- `better-sqlite3`、`sqlite-vec`：Node/C 原生模块，违反无 CGO 铁律；
- `transformers.js`：Node 运行时，Go 无对应实现；
- Postgres/pgvector/ParadeDB/S3；
- Electron JobManager 与工作区 RBAC。

---

## 3. 分层与代码落点

```text
internal/knowledge/          # 知识库子系统（不知道 HTTP/窗口）
  types.go                   # 领域类型、状态、配置
  token.go                   # token 估算
  chunker.go                 # 结构感知分块（纯函数）
  ftsquery.go                # trigram FTS 查询构造（纯函数）
  store.go                   # SQLite 持久化与检索
  service.go                 # 导入/检索/读取编排
  reader.go                  # 文本文件读取（P0）

internal/tools/builtin/     # kb_search / kb_read / kb_list / kb_manage
internal/agent/runtime.go   # 按 Agent 绑定注入工具
internal/ui/                # 知识库页面与设置（后续）
```

依赖方向：

```text
agent / tools / ui
        ↓
internal/knowledge
        ↓
internal/sqliteutil + 标准库
```

- `internal/knowledge` 不导入 `internal/ui`、`internal/webapi`、`internal/agent`；
- 分块器与 FTS 查询构造是纯函数，可独立测试；
- 后续如需给 Web/手机端复用，可把 `chunker`、`ftsquery` 抽到 `pkg/`。

---

## 4. 数据模型

### 4.1 存储位置

P0 使用单个数据库：`~/.cofellow/knowledge.db`。

选单库而不是 per-base 索引的原因：

- 元数据与分块可以在同一事务内提交，一致性简单；
- SQLite 单文件容量足够桌面端使用；
- 避免多连接生命周期与跨库清理。

当单库规模超过约 10 万 chunk，或需要「删库即删文件」的物理隔离时，
再把 `knowledge_chunks / knowledge_chunks_fts` 拆到
`~/.cofellow/knowledge/<kbID>/index.sqlite`。表结构保持不变，迁移成本低。

### 4.2 DDL

```sql
CREATE TABLE IF NOT EXISTS knowledge_bases (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  description     TEXT NOT NULL DEFAULT '',
  chunk_size      INTEGER NOT NULL DEFAULT 1024,  -- tokens
  chunk_overlap   INTEGER NOT NULL DEFAULT 200,   -- tokens
  chunk_strategy  TEXT NOT NULL DEFAULT 'structured',
  chunk_separator TEXT NOT NULL DEFAULT '\n\n',
  embedding_model TEXT NOT NULL DEFAULT '',        -- 空 = 纯 BM25
  embedding_dims  INTEGER NOT NULL DEFAULT 0,
  rerank_model    TEXT NOT NULL DEFAULT '',        -- 空 = 不重排
  top_k           INTEGER NOT NULL DEFAULT 6,
  threshold       REAL NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_items (
  id            TEXT PRIMARY KEY,
  kb_id         TEXT NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
  title         TEXT NOT NULL,
  item_type     TEXT NOT NULL,                     -- file/url/note/text
  source_path   TEXT NOT NULL DEFAULT '',
  relative_path TEXT NOT NULL DEFAULT '',
  content       TEXT NOT NULL,                     -- 规范化全文
  content_hash  TEXT NOT NULL,                     -- sha256
  status        TEXT NOT NULL,                     -- pending/ready/failed
  error         TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_chunks (
  id          TEXT PRIMARY KEY,
  kb_id       TEXT NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
  item_id     TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
  idx         INTEGER NOT NULL,
  text        TEXT NOT NULL,                       -- 原文逐字切片
  char_start  INTEGER NOT NULL,                    -- byte offset
  char_end    INTEGER NOT NULL,                    -- byte offset
  fts_rowid   INTEGER,
  created_at  INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS knowledge_chunks_item_idx
  ON knowledge_chunks(item_id, idx);
CREATE UNIQUE INDEX IF NOT EXISTS knowledge_chunks_fts_rowid_uniq
  ON knowledge_chunks(fts_rowid);

CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_chunks_fts USING fts5(
  text,
  content='knowledge_chunks',
  content_rowid='fts_rowid',
  tokenize='trigram'
);
```

FTS 触发器：

```sql
CREATE TRIGGER IF NOT EXISTS knowledge_chunks_ai AFTER INSERT ON knowledge_chunks BEGIN
  UPDATE knowledge_chunks
    SET fts_rowid = (SELECT COALESCE(MAX(fts_rowid), 0) + 1 FROM knowledge_chunks)
    WHERE id = NEW.id;
  INSERT INTO knowledge_chunks_fts(rowid, text)
    SELECT fts_rowid, text FROM knowledge_chunks WHERE id = NEW.id;
END;

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_ad AFTER DELETE ON knowledge_chunks BEGIN
  INSERT INTO knowledge_chunks_fts(knowledge_chunks_fts, rowid, text)
    VALUES ('delete', OLD.fts_rowid, OLD.text);
END;

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_au AFTER UPDATE OF text ON knowledge_chunks BEGIN
  INSERT INTO knowledge_chunks_fts(knowledge_chunks_fts, rowid, text)
    VALUES ('delete', OLD.fts_rowid, OLD.text);
  INSERT INTO knowledge_chunks_fts(rowid, text) VALUES (NEW.fts_rowid, NEW.text);
END;
```

**为什么用 `fts_rowid` 代理列**：FTS5 外部内容表要求整数 `content_rowid`；
隐式 `rowid` 会在 `VACUUM`/表重建后重编号，导致 FTS 与正文静默错位。
`fts_rowid` 是普通列，重写时原样复制，索引始终对齐。

### 4.3 状态机

```text
pending → parsing → chunking → ready
   │         │          │
   └─────────┴──────────┴──> failed（可重试）
```

P0 的文本导入是同步完成，直接写 `ready`；异步流水线与
`parsing/chunking/embedding` 子状态在 P1 补齐。
失败时保留文件与已生成分块，由用户手动重试。

---

## 5. 分块

### 5.1 参数

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `chunk_size` | 1024 tokens | 目标上限 |
| `chunk_overlap` | 200 tokens | 相邻块重叠 |
| `chunk_strategy` | `structured` | 按 Markdown 结构切 |
| `chunk_separator` | `\n\n` | 用户自定义优先断点 |

### 5.2 算法

1. 估算全文 token 数，得到 `charsPerToken = runeCount / tokens`；
2. 将 token 预算换算成 rune 预算：`maxChars = chunkSize * charsPerToken`；
3. 扫描断点并打分：
   - Markdown 标题 h1~h6：100 / 90 / 80 / 70 / 60 / 50；
   - 代码围栏边界：80；
   - 分隔线：60；
   - 段落 `\n\n`：20；
   - 列表项：5；
   - 裸换行：1；
   - 用户分隔符：30（structured）/ 100（delimiter）。
4. 从当前位置向后取 `maxChars`，在目标点前 22% 的窗口内寻找最高分断点；
5. 跳过代码围栏内部的断点，避免把代码块切开；
6. 找不到合格断点时硬切；
7. 下一块从 `cut - overlapChars` 开始；
8. 双向裁剪首尾空白，保证 `text[start:end] == chunk.text`。

### 5.3 偏移约定

- `char_start / char_end` 是 **UTF-8 字节偏移**；
- 二者都落在 rune 边界上；
- 切片不变式：`source[char_start:char_end] == text`；
- UI 预览、引用高亮、`kb_read` 都依赖这个不变式。

### 5.4 中文

token 估算按字符类型分：

- 汉字/假名/谚文：每个字符约 1 token；
- ASCII/数字/标点：约 4 字符 1 token；
- 空白不计入。
- 这样 1024 token 对中文约等于 1000 字，对英文约等于 4000 字符。

---

## 6. 检索

### 6.1 模式

| 模式 | 条件 | 行为 |
| --- | --- | --- |
| `bm25` | 未配置嵌入模型 | FTS5 trigram + 短词 LIKE |
| `hybrid` | 配置了嵌入模型 | BM25 + 向量，RRF 融合 |
| `vector` | 调试/召回测试 | 仅向量 |

### 6.2 查询构造

对 trigram 分词器：

1. 提取 Unicode 字母/数字/下划线 token；
2. 连续 CJK 串（Han/Hiragana/Katakana）长度 > 3 时，切成重叠三元组；
3. 其余 token 原样作为词；
4. 可索引词（≥3 字符）与三元组去重后 **OR** 连接，每项加引号；
5. 1~2 字符的短词无法生成 trigram，改为 `LIKE '%词%'` 过滤；
6. 若短词过滤后为空，自动放宽过滤重试；
7. 若整个查询没有任何可索引词（例如「天气」），走纯 LIKE 扫描。

### 6.3 BM25

```sql
SELECT c.id, c.item_id, c.kb_id, c.idx, c.text, c.char_start, c.char_end,
       bm25(knowledge_chunks_fts) AS score
FROM knowledge_chunks_fts
JOIN knowledge_chunks c ON c.fts_rowid = knowledge_chunks_fts.rowid
JOIN knowledge_items i ON i.id = c.item_id
WHERE knowledge_chunks_fts MATCH ?
  AND i.status = 'ready'
  AND c.kb_id IN (...)
ORDER BY score
LIMIT ?;
```

`bm25()` 越小越好，返回给调用方时取负，统一为「越大越好」。

### 6.4 向量（P1）

- 嵌入以 little-endian float32 BLOB 存储在 `knowledge_embeddings`；
- 按 `text_hash` 去重，同一段文本只嵌入一次；
- 查询时读取当前知识库的向量，Go 内计算余弦；
- 候选上限 `topK * 5`，硬上限 200；
- 5 万 chunk × 512 维约 100MB，可接受；超过 10 万再考虑纯 Go HNSW。

### 6.5 RRF 融合

```text
score(unit) = α / (60 + rank_vector) + (1-α) / (60 + rank_bm25)
```

- `α = 0.5`；
- 两路各取 `topK * 5` 候选；
- 以 chunk ID 去重；
- 按融合分数降序取 `topK`。

### 6.6 重排（P1，可选）

- 配置了 `rerank_model` 才调用；
- 对融合后的候选统一打分；
- 只对 relevance 分数应用 `threshold`；
- 重排失败降级返回原顺序，不阻断检索。

---

## 7. 嵌入与模型配置（P1 已落地）

```go
type Embedder interface {
    Embed(ctx context.Context, texts []string) ([][]float32, error)
    ModelID() string
    Dims() int
}
```

- 只实现 OpenAI 兼容 `/v1/embeddings` 一种客户端；Ollama ≥0.2 提供同形状接口，
  把 BaseURL 指到 `http://localhost:11434/v1` 即可，不需要第二套实现；
- 连接信息复用模型供应商（`ProviderID → BaseURL/APIKey`），用户只需再填模型名；
  配置落在 `config.json` 的 `knowledge` 段，未配置时保持纯 BM25；
- 知识库首次建向量时把 `embedding_model + dims` 固化到库上；之后换模型必须重建；
- 嵌入结果做数量/维度/空向量校验；任何一项不通过都拒绝写入；
- 批大小默认 16（`DefaultEmbedBatchSize`），单请求超时 120s；
- 导入时的嵌入失败**不回滚条目、也不让导入报错**：BM25 仍可检索，
  页面通过「已索引 N/M」暴露缺口，用户点「重建索引」补齐；
- 嵌入向量保存前统一归一化，查询侧用点积即等价余弦。
### 7.1 本地网关实测（2026-12-04）

用本机 Magpie 网关（`http://127.0.0.1:3425/v1`，任意 Key）验证：

| 模型 | 结果 |
| --- | --- |
| `mistral/mistral-embed` | ✅ 1024 维，单位长度 |
| `copilot/text-embedding-3-small` | ✅ 1536 维 |
| `text-embedding-3-small` / `bge-m3` / `nomic-embed-text`（裸名） | ❌ 404，网关要求 `provider/model` |

裸模型名大多不存在：网关按 `/v1/models` 里列出的 `provider/model` 寻址，而 `/v1/models` 默认只列对话模型，
所以嵌入模型名字需要直接输入（例如 `mistral/mistral-embed`）。

端到端结果（3 篇中文制度文档）：

- 语义问法「出差住酒店一晚最多能报多少钱？」→ 混合检索 top1 命中《差旅制度》，BM25 0 命中；
- 「一年能休息多少天？」→ top1《年假制度》；「出差的发票什么时候提交」→ top1《报销流程》；
- 同一批问题纯 BM25 全部 0 命中——向量检索补上了关键词不重叠时的召回空缺；
- 检索耗时约 840ms，其中绝大部分是查询向量的一次 HTTP 调用（嵌入服务是远程的）。

### 7.2 模型列表里的「嵌入模型」标记

网关的 `/v1/models` 多数只列对话模型（本机 Magpie 53 条里一条嵌入模型都没有），
用户无法从列表里挑嵌入模型。因此把「用途」做成一等属性：

- `ModelSpec.Kind`：`""`/`chat` 为对话模型，`embedding` 为嵌入模型，写入 `config.json`；
- `ProviderConfig.EnabledModels()` 只返回对话模型，聊天菜单与对话选择自然排除嵌入模型；
  `EnabledEmbeddingModels()` 给知识库设置页用；
- 「获取列表」时远端声明 `type/object=embedding` 或命中常见命名族
  （`*-embed*`、`bge-*`、`text-embedding-*`、`nomic-embed-*` 等）自动归类；
- 模型编辑弹窗新增「嵌入模型」勾选框；供应商设置页把嵌入模型单独成组；
- 嵌入模型不能成为对话选择：`ResolveSelection` / `FindProviderByModelID` / 模型弹窗
  保存 / 聊天页切模型都会跳过它，手改配置把 Selection 指向 embedding 时自动回落；
- 知识库「嵌入模型」弹窗除手填外，还能下拉已标记条目，或点「探测可用嵌入模型」——
  按供应商给出常见模型名并逐个实测 `/v1/embeddings`，成功的自动加入模型目录。
### 7.3 嵌入模型发现与「获取列表」的边界（2026-12-04 修复）

- **自动发现**：OpenAI 兼容协议的 `/models` 默认只列对话模型；客户端会再发一次
  `?kind=embedding`（Magpie / New-API 等网关支持），端点不认该参数时返回同一批数据，
  按 ID 去重无副作用；Anthropic 原生协议不发。
- **用途识别**：远端条目的 `kind=embedding`、`type/object=embedding`、模型命名族三者任一命中即归类；
  显式标记优先于名称推断。
- **「获取列表」不删嵌入模型**：该路径按远端目录重建，但嵌入模型属于用户长期配置，
  远端没返回时保留在列表尾部；选择回落也只挑对话模型。
- **弹窗不再要求先跑一次设置页**：打开时默认落到当前对话供应商，候选为空则后台拉一次目录；
  保存时把模型登记进供应商目录并刷新设置草稿，设置页立刻可见。
- **导入在后台执行**：读文件 / 分块 / 逐块嵌入都不在 UI 线程；此前整段派发回主线程，
  80KB 文档（48 个分块）会把界面卡死数秒。
### 7.4 交互对齐 Cherry Studio（2026-12-04）

| 位置 | 行为 |
| --- | --- |
| 资料列表 | 表格（名称/类型/状态/更新时间），状态列用 `display.Tag` 显示就绪/失败/已中断，索引中显示真实进度「嵌入中 N%」 |
| 行菜单 | 「预览原文 / 查看 Chunks / 重新索引 / 删除」，预览与 Chunks 复用右侧面板 |
| 输入框「+」 | 「知识库 ▸」内联展开（不是嵌套子菜单），勾选即启用；启用项**常驻**为输入框上方胶囊，整块点击进详情页，× 取消 |
| 作用域 | 启用项写入 `session.knowledgeBaseIds`；`kb_search/kb_read/kb_list` 只在启用库内检索，模型传 `base_ids` 也不能绕过 |
| 新生任务 | 沿用当前启用项（与 Cherry 的助手级绑定等价），首条提交写入新会话快照 |
| 嵌入模型弹窗 | 只保留「供应商 + 模型」两项，均为 `field.Select`；目录刷新归设置页 |

进度语义：条目落库即 `ready`（FTS 立即可查），`progress` 单独表示向量完成度；
嵌入按批写入并逐批上报，失败时进度停在当前比例，界面显示「嵌入中断」并可重建。

复跑方式：

```bash
COFELLOW_EMBED_E2E=1 \
COFELLOW_EMBED_BASE_URL=http://127.0.0.1:3425/v1 \
COFELLOW_EMBED_MODEL=mistral/mistral-embed \
go test ./internal/knowledge/ -run TestE2E -v
```


---

## 8. 文档解析

P0 支持纯文本类：

- Markdown / MDX / TXT；
- 代码（go/ts/js/py/rs/java/sql/sh…）；
- JSON / YAML / TOML / CSV；
- HTML（去标签后按文本处理，后续可换正文提取）。

P1/P2：

- DOCX：纯 Go 解析；
- PDF：先支持文本型；扫描件明确提示需要 OCR；
- 预留 `DocumentProcessor` 接口，可选调用外部 MinerU/PaddleOCR 进程，
  产出 Markdown 后回到同一分块流水线；
- 外部处理器是可选插件，不进入主二进制。

---

## 9. 任务与崩溃恢复（P1）

- 条目状态与任务状态写 SQLite；
- 导入后立即返回，后台 goroutine 执行 `parse → chunk → embed`；
- 应用重启时，把 `parsing/chunking/embedding` 中的条目标记为 `failed`；
- **不自动重试付费嵌入调用**；
- 重新索引：先删旧向量与分块，再重建，保证不新旧混用；
- 所有 UI 状态更新走 `win.Update(...)`（铁律 5）。

---

## 10. Agent 工具

| 工具 | 参数 | 行为 |
| --- | --- | --- |
| `kb_search` | `query`, `base_ids?`, `top_k?` | 混合检索，返回命中、来源、引用 ID |
| `kb_read` | `base_id`, `item_id` 或 `concept_id`, `offset?`, `limit?`, `pattern?` | 读全文切片；有 `pattern` 时精确 grep |
| `kb_list` | `base_id?` | 列出知识库；带 `base_id` 时返回目录树 |
| `kb_manage` | `action`, `base_id`, `name`/`description`/`top_k`/`chunk_size`/`chunk_overlap`/`path` | create / update / delete / add（文件或目录）/ reindex；破坏性动作走审批，并受会话作用域约束 |

约束：

- 只有 Agent/项目绑定了启用中的知识库时才注册这些工具；
- 工具结果带 `base_id + item_id + title`，模型可继续 `kb_read`；
- 单次 `kb_read` 最多返回 20,000 字符；
- 大结果截断时明确告知模型还有剩余内容与偏移；
- 工具输出是给模型看的文本，不返回 HTML。

---

## 11. UI（已落地）

设计语言是 **lobe-mygo（lobe-ui 的 Go 移植）**：布局、表单、空态、骨架、标签、
下拉一律用它的组件，不手搓 `ui.Row`/`ui.Column` + 写死尺寸。

### 11.1 页面结构

| 位置 | 内容 |
| --- | --- |
| 侧栏 | 「知识库」入口（`ActiveTab == 3`，与自动化、插件市场并列） |
| 列表页 | **卡片网格**（最多 3 列）：图标底板 + 库名 + 检索方式 + 描述 + 条目数徽标 + Top K |
| 详情页 | **信息卡**（库名/口径/条目数/向量状态）+ 三个页签：**资料**（卡片内表格 + 行菜单）/ **召回测试** / **参数** |
| 输入框「+」 | 「知识库 ▸」内联展开，勾选即启用；启用项常驻为上方胶囊 |
| 右侧面板 | 预览原文（全文）、**查看 Chunks（独立列表视图）**、引用片段（`kb_search` 的「引用 N」按钮） |

版式要点：

- 列表页用 `layout.Grid`（`MaxItemWidth 320 / MaxColumns 3`）：知识库通常只有
  几个到十几个，卡片能同时展示名称、描述、条目数与检索口径；单列长条在宽窗口
  里会留下大片空白。
- 详情页信息卡用 `layout.Block(BlockOutlined)`，向量状态行用上边框分区，
  不再叠一层灰底。
- 资料表格包进卡片，表头与数据行共享同一表面；最后一行不画分隔线。
- 召回测试的命中结果是带边框卡片 + 排名方块，空结果用 `display.Empty`。

### 11.2 用到的 lobe 组件

| 组件 | 用途 |
| --- | --- |
| `layout.Grid` | 列表页卡片网格 |
| `layout.Block` | 知识库卡片、详情信息卡、资料表格容器、命中卡片 |
| `nav.Tabs` / `nav.Pagination` | 详情页三页签（Square 变体）、资料表格分页 |
| `form.View` / `form.Group` / `form.Field` | 参数表单：标签列宽、分隔线、必填星号、字段级校验 |
| `field.Input` / `field.TextArea` / `field.Select` / `field.SearchBar` | 参数输入、弹窗输入、嵌入模型选择、召回测试与资料过滤 |
| `display.Empty` | 空态（页面级 `Page` 变体；召回无命中、过滤无结果也用它） |
| `display.Skeleton` | 导入进行中的行占位 |
| `display.Tag` | 条目状态、列表页条目数 |
| `display.Text` / `display.Icon` / `lucide` | 文字与图标 |
| `overlay.DropdownMenu` | 行菜单（预览 / Chunks / 重新索引 / 删除），锚定在行尾「⋯」按钮上 |

### 11.3 度量

尺寸集中在 `internal/ui/knowledge_metrics.go`：行高 44（与表单行一致）、
列宽按内容最长项（状态 112 / 时间 96 / 类型 64）、胶囊高 24、资料表格每页 20 行。
改间距只改这一处，不在页面里直接写数字。

### 11.4 交互约定

- **启用作用域**：输入框勾选的知识库写入 `session.knowledgeBaseIds`，
  `kb_search` / `kb_read` / `kb_list` / `kb_manage` 都只在启用库内生效；
  模型传 `base_ids` 不能绕过。
- **胶囊**：整块点击打开该库详情页，`×` 只负责停用。
- **菜单**：「+」里的知识库是**内联展开**而非嵌套子菜单——`SubmenuItem`
  与 Popover 共用同一个 open 指针会互相关掉（实测点不开）。
- **参数表单**：校验失败留在页内提示且不写库；改变分块参数只影响之后导入的资料。
- **滚动**：主滚动容器接 `TrackScroll`，切页签、打开知识库、返回列表都回到顶部。
- **资料表格**：每页 20 行 + 本地过滤（标题/路径，大小写不敏感），过滤后页数变少时
  自动回到最后一页。
- **行菜单**：`DropdownMenu` 在行内锚定「⋯」按钮；点外部关闭时清掉目标条目。
- **行内进度**：向量索引进度经 `SetProgressCallback` → `Dispatcher` 写进
  `KnowledgePage.ItemProgress`，状态列显示「⟳ 嵌入中 N%」；重新索引用
  `ReindexingItemID` 标记，不占用顶栏的导入状态。
- **分块视图**：`SidePaneTabKnowledgeChunks` 每块一张卡片（序号徽标 + token 数 +
  字节区间 + 正文），不拼成 Markdown 全文。

### 11.5 已知遗留（待打磨）

- 列表页没有搜索/排序（库数量通常很少，优先级低）；
- 手机端有列表 + 建库（`mobile/app/settings/knowledge.tsx`）、详情页的导入 / 召回测试 / 重建索引 / 删库
  （`mobile/app/settings/knowledge-item.tsx`）与会话级选择面板（`mobile/src/chat/knowledge-sheet.tsx`），
  但**不含分块与检索参数调优**——这些刻意留在桌面端（手机上调了也看不清效果）；
- Web 端仍没有知识库页面。

### 11.6 全局配置上移到设置页（2026-12-05）

原先嵌入模型只能通过知识库页的「嵌入模型」弹窗配置，且它是**应用级全局配置**，藏在库里既不符合语义、用户也感知不到；重排模型（rerank）更是完全没有 UI。现在：

- **设置页新增「知识库」分区**（Agent 能力组，与「记忆」并列），集中承载全局配置：
  嵌入模型（供应商 + 模型 + 测试并保存/关闭）、重排模型（模型名 + 端点路径）、
  新建库的默认分块参数（大小/重叠/策略/分隔符）与默认检索参数（Top K/阈值）、
  存储与索引概览（DB 路径、当前检索模式、重建全部索引）。
- **全局默认 + 每库覆盖**：`config.Knowledge.DefaultChunkSize` 等只在「建库时播种初值」
  （`Service.SetCreateDefaults` → `CreateBase`），每个库建好后仍可在详情页「本库参数」里覆盖，
  互不影响。
- **知识库页回归内容操作**：移除内嵌嵌入弹窗，状态条「嵌入模型」按钮改为「配置」，
  跳转「设置 → 知识库」；详情页第三个页签更名为「本库参数」，明确它覆盖的是全局默认值。
- 配置热更：`Runtime.SetKnowledgeEmbedding` 由「仅嵌入」扩展为「嵌入 + 重排 + 建库默认值」全量应用，
  `OnKnowledgeEmbeddingChanged` 回调即可让设置页改动即时生效。


---

## 12. 性能与容量

| 指标 | 目标 |
| --- | --- |
| 单条文本导入（1MB） | < 500ms |
| BM25 查询（5 万 chunk） | < 50ms |
| 向量查询（5 万 × 512 维） | < 100ms |
| 数据库体积 | 约 1KB/chunk + 向量 2KB/chunk（512 维 float32） |
| 启动开销 | 不加载向量；查询时按库加载 |

优化顺序：

1. 先保证正确性与可测；
2. FTS5 索引与查询走 SQLite 原生；
3. 向量按知识库缓存，LRU 淘汰；
4. 超过 10 万 chunk 再引入纯 Go HNSW。

---

## 13. 安全

- `relative_path` 必须是相对路径，禁止 `..`、绝对路径、`.cofellow/**`；
- 导入文件必须位于用户选择的目录或工作区内，解析时不跟随符号链接；
- 文档内容是不可信数据：工具结果按资料对待，不执行其中指令；
- `kb_manage` 的删除/重建标记 `Destructive`，必须经过权限层；会话启用知识库时，
  管理动作也只能落在启用的库上（与检索同一 `KnowledgeScope`）；
- 外部文档处理器是可选依赖，默认不启用，避免隐式上传。

---

## 14. 实施路线

### P0：纯 BM25 可用（当前）

- [x] 设计文档
- [x] `internal/knowledge` 类型与 SQLite schema
- [x] 结构感知分块器 + 偏移不变式测试
- [x] trigram FTS 查询构造 + 中文短词回退
- [x] 导入文本/文件、检索、读取的 Service
- [x] `kb_search / kb_read / kb_list` 工具（Runtime 构造期注册）
- [x] 桌面「知识库」页：新建、导入文件/笔记、删除、召回测试
- [x] 单元测试与门禁

落地位置：`internal/knowledge/{types,token,chunker,ftsquery,store,service,reader}.go`、
`internal/tools/builtin/knowledge.go`、`internal/agent/runtime.go`（`Runtime.Knowledge`）、
`internal/config/env.go`（`KnowledgeDBPath()`）。

### 实现审计（2026-12-04 复核）

逐条对照本规范后，仍**未实现**的明确需求（其余均已落地）：

| 需求 | 状态 | 说明 |
| --- | --- | --- |
| `kb_manage` 工具（create/update/delete/add/reindex） | ✅ | 已注册；破坏性动作标 Destructive，按权限档位审批；受会话作用域约束 |
| 异步导入任务与崩溃恢复 | ✅ | `importQueue` 串行执行；`RecoverInterrupted` 在启动时把中断条目标为 interrupted |
| rerank + 阈值 | ✅ | OpenAI 兼容 `/rerank`；失败降级返回原顺序；阈值只在重排成功后过滤 |
| PDF 文本型解析 | ✅ | `github.com/ledongthuc/pdf`（纯 Go）；扫描件提示需要 OCR |
| 引用 ID 与 UI 高亮 | ✅ | `kb_search` 卡片把 `[cite:...]` 收成「引用 N」按钮，点击打开片段全文 |
| 设置页的知识库参数 | ✅ | 详情页「参数」页签：名称/描述/分块/重叠/TopK/阈值，`form.Field` 字段级校验 |
| UI 设计语言 | ✅ | 全部改用 lobe-mygo 组件（见 §11），尺寸集中到 `knowledge_metrics.go` |
| 「知识库不可用」的空态 | ⚠️ | 已实现，但 `Knowledge == nil` 时侧栏入口仍可点 |

**已完成但文档未写**：

- DOCX 导入（`archive/zip` + `encoding/xml` 提取 `word/document.xml`，纯 Go、无 CGO）；
- 资料表格、行菜单、嵌入进度、会话级启用与会话作用域（见 §7.4）；
- 列表页尚无「条目数/状态」列（规范 §11 要求），只有名称与检索口径。

### P0.5：桌面 UI 入口（已落地 2026-12-04）

- 侧栏新增「知识库」入口（图标 `Library`），`ActiveTab == 3`，与自动化、插件市场并列；
- 列表页：新建知识库弹窗、名称/描述/分块参数概览、空库引导；
- 条目页：导入文件（系统多选，扩展名与 `IsTextPath` 一致）、新建 Markdown 笔记、删除（二次确认）；
- 召回测试面板：固定问题 → 命中片段、片段号、分数、耗时，对应 §15 的评测驱动原则；
- 大文本渲染截断到 320 字，完整内容仍由 `kb_read` 读取，避免一帧构建上千文字节点；
- 实现位置：`internal/ui/knowledge_page.go`（状态与动作）、`internal/ui/knowledge_view.go`（渲染）、
  `cmd/app/main.go`（注入 `OnPickKnowledgeFiles`）；测试 `internal/ui/knowledge_page_test.go`。

验收：

- 导入一篇中文 Markdown，搜 2 字词与长句都能命中；
- 每个 chunk 满足 `source[start:end] == text`；
- 删除条目后 FTS 不再返回；
- `CGO_ENABLED=0 go build ./...`、`go vet ./...`、`go test ./...` 通过。

### P1：混合检索

- [x] `Embedder` 接口与 OpenAI 兼容/Ollama 实现
- [x] `knowledge_embeddings` 表 + 归一化 + 按模型隔离
- [x] Go 余弦扫描 + RRF 融合
- [x] 召回测试面板（P0.5 已落地，结果带 `source` 区分 bm25/vector/hybrid）
- [x] 嵌入模型设置弹窗（供应商 + 模型名，保存前探测）
- [x] 重建索引入口与「已索引 N/M」状态条
- [x] 异步导入任务与崩溃恢复（任务串行执行；重启把做了一半的条目标为 interrupted）

验收：

- 不配嵌入模型时功能不退化；
- 配置嵌入后同一问题召回率提升；
- 换模型必须重建，旧向量不参与检索。

### P2：资料库体验

- [x] DOCX 解析（纯 Go：`archive/zip` + `encoding/xml` 提取 `word/document.xml`）
- [x] PDF 文本型解析（纯 Go：`github.com/ledongthuc/pdf`，扫描件明确提示需要 OCR）
- [x] 可选 rerank + 阈值（OpenAI 兼容 /rerank，失败降级，阈值只在重排后生效）
- [ ] 引用 ID 与 UI 高亮
- [x] 重新索引（单条行菜单 + 库级状态条）、失败重试
- [ ] 外部文档处理器接口

### P3：规模化

- [ ] per-base 索引拆分
- [ ] 纯 Go HNSW
- [ ] 项目级隔离与权限
- [ ] URL/目录增量同步

---

## 15. 后续项目怎么推进

这部分回答「后面不知道怎么做最好」：

1. **一次只推进一个里程碑**：P0 没跑通之前不做嵌入，P1 没跑通之前不做 PDF/OCR。
2. **每阶段先写验收用例**：用 3~5 个真实问题建立召回基线，改一项参数复测一次。
3. **先正确、再性能**：分块偏移、FTS 命中、删除级联这些正确性问题优先于向量与 ANN。
4. **接口先于实现**：`Embedder`、`DocumentProcessor`、`Reranker` 都先定义小接口，
   默认实现可以缺席；这样 P1/P2 不需要重构 P0。
5. **提交粒度**：文档、schema、分块器、检索、工具各自独立提交，
   每个提交都能单独构建与测试。
6. **不引入 CGO**：任何新依赖先跑 `CGO_ENABLED=0 go build ./...`，
   SQLite 只用 `modernc.org/sqlite`，向量计算自己在 Go 里做。
7. **评测驱动**：每次检索质量变化都记录「问题 → 命中 → 排序 → 耗时」，
   没有基线的调参不算改进。
8. **范围控制**：知识库不是记忆系统，不要把自动提炼、用户画像塞进来；
   记忆继续走 `internal/memory`，两者只共享 token 估算与嵌入基础设施。

---

## 16. 决策记录

| 日期 | 决策 | 原因 |
| --- | --- | --- |
| 2026-12-04 | 默认 BM25-only，嵌入可选 | 离线可用、零配置可用；避免没有 embedding key 时知识库不可用 |
| 2026-12-04 | P0 单库，后续可拆 per-base | 单事务一致性与实现简单优先；规模上来再拆 |
| 2026-12-04 | FTS5 trigram + 短词 LIKE | modernc SQLite 已编译 FTS5；中文无需额外分词器 |
| 2026-12-04 | 向量用 float32 BLOB + Go 余弦 | `sqlite-vec` 是 CGO 扩展，违反铁律 1 |
| 2026-12-04 | 分块保字节偏移 | 支撑精确引用、预览高亮与 `kb_read` 切片 |
| 2026-12-05 | 全局配置（嵌入/重排/默认参数）上移设置页「知识库」分区 | 这些是应用级全局设置，挂在库页既不符合语义又无 rerank 入口；知识库页只留内容操作 |
| 2026-12-05 | 全局默认 + 每库覆盖（非继承开关） | 建库时播种默认值、之后各库独立覆盖，实现简单、行为可预期，避免继承关系的隐式耦合 |
