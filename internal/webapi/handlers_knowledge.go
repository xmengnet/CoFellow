package webapi

// handlers_knowledge.go 是知识库的 HTTP 管理面。
//
// 之前知识库只在桌面 UI（internal/ui/knowledge_page.go）里可用：页面直接调
// knowledge.Service，Web 端与手机端无从接起。这里把同一份 Service 暴露成
// REST，让三端看到同一批库与条目（Service 自身是唯一的并发安全数据源）。
//
// 路径设计：
//
//	GET    /api/knowledge/bases                 列表（含条目统计与嵌入状态）
//	POST   /api/knowledge/bases                 新建
//	GET    /api/knowledge/bases/{id}            详情
//	PATCH  /api/knowledge/bases/{id}            改名称/描述/分块/检索参数
//	DELETE /api/knowledge/bases/{id}            删除（连同条目与索引）
//	GET    /api/knowledge/bases/{id}/items      条目列表
//	POST   /api/knowledge/bases/{id}/items      导入（文本 / multipart 文件 / 目录路径）
//	POST   /api/knowledge/bases/{id}/reindex    重建向量索引
//	POST   /api/knowledge/bases/{id}/search     召回测试
//	GET    /api/knowledge/items/{id}            条目全文
//	DELETE /api/knowledge/items/{id}            删除条目
//	GET    /api/knowledge/chunks/{id}           单个分块（引用跳转）
//
// 为什么检索放在 base 子路径而不是 /api/knowledge/search：手机端的召回测试
// 总是从「当前打开的那个库」发起，带上 base 更贴近使用方式，也省掉一次
// 参数校验（库不存在时直接 404）。

import (
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/knowledge"
)

// knowledgeUnavailable 是知识库服务不可用时的统一响应。
//
// 服务为 nil 只可能发生在启动期初始化失败（SQLite 打不开等）；
// 返回 503 而不是 500，客户端据此提示「这台电脑的知识库暂不可用」。
func (s *Server) knowledgeService(w http.ResponseWriter) *knowledge.Service {
	if s.runtime == nil || s.runtime.Knowledge == nil {
		writeError(w, http.StatusServiceUnavailable, "knowledge service is not available")
		return nil
	}
	return s.runtime.Knowledge
}

// handleKnowledge 处理 /api/knowledge/bases 的列表与新建。
func (s *Server) handleKnowledge(w http.ResponseWriter, r *http.Request) {
	svc := s.knowledgeService(w)
	if svc == nil {
		return
	}
	ctx := r.Context()

	switch r.Method {
	case http.MethodGet:
		bases, err := svc.ListBases(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		stats, err := svc.Stats(ctx)
		if err != nil {
			// 统计失败不该让列表整体不可读：退回只有库元数据的响应。
			stats = map[string]knowledge.BaseStats{}
		}
		items := make([]knowledgeBaseEntry, 0, len(bases))
		for _, b := range bases {
			items = append(items, knowledgeBaseEntry{Base: b, Stats: statsJSON(stats[b.ID])})
		}
		writeJSON(w, http.StatusOK, map[string]any{"bases": items, "count": len(items)})

	case http.MethodPost:
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		base, err := svc.CreateBase(ctx, req.Name, req.Description)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, base)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// knowledgeBaseEntry 是列表项：库元数据 + 条目的状态分布。
// Stats 与 Base 平铺而不是嵌套，手机端读起来少一层。
type knowledgeBaseEntry struct {
	knowledge.Base
	Stats knowledgeBaseStats `json:"stats"`
}

// knowledgeBaseStats 是 knowledge.BaseStats 的 JSON 形状。
//
// BaseStats 的字段没有 JSON 标签（它是内核类型，序列化成大写字端对前端不友好），
// 在这里显式转一层，避免为了 HTTP 去改内核结构。
type knowledgeBaseStats struct {
	Total    int `json:"total"`
	Ready    int `json:"ready"`
	Indexing int `json:"indexing"`
	Failed   int `json:"failed"`
}

func statsJSON(st knowledge.BaseStats) knowledgeBaseStats {
	return knowledgeBaseStats{
		Total: st.Total, Ready: st.Ready, Indexing: st.Indexing, Failed: st.Failed,
	}
}

// handleKnowledgeBase 处理 /api/knowledge/bases/{id} 及其子路径。
func (s *Server) handleKnowledgeBase(w http.ResponseWriter, r *http.Request) {
	svc := s.knowledgeService(w)
	if svc == nil {
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/api/knowledge/bases/")
	id, action, _ := strings.Cut(rest, "/")
	// action 是 id 之后的第一段；多段（items/it_1）按未知动作处理——
	// 单条目走 /api/knowledge/items/{id}，那里才是它唯一的路由。
	// 尾斜杠要剥掉，否则 /bases/kb_x/items/ 会被当成未知动作。
	id = strings.TrimSpace(id)
	action = strings.TrimSuffix(action, "/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "knowledge base id is required")
		return
	}

	switch action {
	case "":
		s.handleKnowledgeBaseRoot(w, r, svc, id)
	case "items":
		s.handleKnowledgeItems(w, r, svc, id)
	case "reindex":
		s.handleKnowledgeReindex(w, r, svc, id)
	case "search":
		s.handleKnowledgeSearch(w, r, svc, id)
	default:
		writeError(w, http.StatusNotFound, "unknown knowledge base action: "+action)
	}
}

// handleKnowledgeBaseRoot 处理单个库的读、改、删。
func (s *Server) handleKnowledgeBaseRoot(w http.ResponseWriter, r *http.Request, svc *knowledge.Service, id string) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		base, err := svc.GetBase(ctx, id)
		if err != nil {
			writeError(w, http.StatusNotFound, "knowledge base not found")
			return
		}
		// 嵌入状态随详情一起给：手机端要显示「已建索引 N/M」与「需要重建」。
		state, err := svc.EmbeddingState(ctx, id)
		if err != nil {
			state = knowledge.EmbeddingState{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"base": base, "embedding": state})

	case http.MethodPatch:
		var req knowledgeBasePatchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		base, err := svc.UpdateBase(ctx, id, req.patch())
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, base)

	case http.MethodDelete:
		if err := svc.DeleteBase(ctx, id); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// knowledgeBasePatchRequest 用指针区分「未传」与「传了零值」：
// description 传空串表示清空，chunk_overlap 传 0 表示取消重叠。
// 这也是 Service.UpdateBase 的 BasePatch 契约。
type knowledgeBasePatchRequest struct {
	Name         *string  `json:"name"`
	Description  *string  `json:"description"`
	TopK         *int     `json:"top_k"`
	ChunkSize    *int     `json:"chunk_size"`
	ChunkOverlap *int     `json:"chunk_overlap"`
	Threshold    *float64 `json:"threshold"`
}

func (r knowledgeBasePatchRequest) patch() knowledge.BasePatch {
	return knowledge.BasePatch{
		Name:         r.Name,
		Description:  r.Description,
		TopK:         r.TopK,
		ChunkSize:    r.ChunkSize,
		ChunkOverlap: r.ChunkOverlap,
		Threshold:    r.Threshold,
	}
}

// handleKnowledgeItems 处理某库的条目列表与导入。
func (s *Server) handleKnowledgeItems(w http.ResponseWriter, r *http.Request, svc *knowledge.Service, baseID string) {
	ctx := r.Context()
	if _, err := svc.GetBase(ctx, baseID); err != nil {
		writeError(w, http.StatusNotFound, "knowledge base not found")
		return
	}

	switch r.Method {
	case http.MethodGet:
		items, err := svc.ListItems(ctx, baseID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})

	case http.MethodPost:
		s.handleKnowledgeImport(w, r, svc, baseID)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleKnowledgeImport 支持三种导入：
//
//	application/json       {"title":..,"content":..}  手写笔记
//	multipart/form-data    file=…                     上传文件（手机选文件）
//	application/json       {"path":"…"}               桌面/Web 直接给本地路径
//
// 分派靠 Content-Type：手机端选文件走 multipart，与附件上传同一条路，
// 复用 RN 原生 XHR 对 content:// 的支持。
func (s *Server) handleKnowledgeImport(w http.ResponseWriter, r *http.Request, svc *knowledge.Service, baseID string) {
	ctx := r.Context()
	ct := r.Header.Get("Content-Type")

	if strings.HasPrefix(ct, "multipart/form-data") {
		s.handleKnowledgeImportFile(w, r, svc, baseID)
		return
	}

	var req struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Path    string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if p := strings.TrimSpace(req.Path); p != "" {
		added, failed, err := svc.AddItemFromPath(ctx, baseID, p)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"added": added, "failed": failed, "count": added,
		})
		return
	}

	item, err := svc.ImportText(ctx, baseID, req.Title, req.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// handleKnowledgeImportFile 把上传的文件落到临时目录后按路径导入。
//
// 为什么不直接读 multipart part：Service 的导入链路按路径工作
// （ImportFile 只增文件类型的条目，并记录 source_path 供来源展示），
// 临时文件用完即删，知识库只留正文与来源路径。
func (s *Server) handleKnowledgeImportFile(w http.ResponseWriter, r *http.Request, svc *knowledge.Service, baseID string) {
	const maxUploadSize = 32 * 1024 * 1024
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		writeError(w, http.StatusBadRequest, "file size exceeds 32MB limit or invalid multipart form")
		return
	}
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		files = r.MultipartForm.File["files"]
	}
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "no file provided in form")
		return
	}

	tmpDir, err := os.MkdirTemp("", "cofellow-kb-import-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer os.RemoveAll(tmpDir)

	added := 0
	failed := make([]string, 0)
	for _, fh := range files {
		// 用 Base 名而不是完整路径：来源展示只该看到文件名。
		name := filepath.Base(fh.Filename)
		if name == "" || name == "." || name == string(filepath.Separator) {
			failed = append(failed, "invalid file name")
			continue
		}
		dst := filepath.Join(tmpDir, fmt.Sprintf("%d_%s", added+len(failed), name))
		if err := copyUploadedFile(fh, dst); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		if _, err := svc.ImportFile(r.Context(), baseID, dst); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		added++
	}

	items, _ := svc.ListItems(r.Context(), baseID)
	writeJSON(w, http.StatusOK, map[string]any{
		"added": added, "failed": failed, "count": len(items), "items": items,
	})
}

// copyUploadedFile 把 multipart 文件写到 dst。
func copyUploadedFile(fh *multipart.FileHeader, dst string) error {
	src, err := fh.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, src); err != nil {
		return err
	}
	return out.Sync()
}

// handleKnowledgeReindex 重建某库的向量索引。
func (s *Server) handleKnowledgeReindex(w http.ResponseWriter, r *http.Request, svc *knowledge.Service, baseID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if svc.Embedder() == nil {
		// 与桌面端同一语义：没有嵌入模型时纯 BM25 已经可用，不必重建。
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "skipped": true,
			"message": "尚未配置嵌入模型，当前为纯全文检索；无需重建向量索引。",
		})
		return
	}
	if err := svc.RebuildEmbeddings(r.Context(), baseID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	state, _ := svc.EmbeddingState(r.Context(), baseID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "embedding": state})
}

// handleKnowledgeSearch 是召回测试：只查这一个库，支持纯 BM25 对照。
func (s *Server) handleKnowledgeSearch(w http.ResponseWriter, r *http.Request, svc *knowledge.Service, baseID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Query string `json:"query"`
		TopK  int    `json:"top_k"`
		// Lexical 为 true 时强制纯 BM25，用于对比向量召回的效果。
		Lexical bool `json:"lexical"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeError(w, http.StatusBadRequest, "query cannot be empty")
		return
	}
	if req.TopK <= 0 {
		req.TopK = knowledge.DefaultTopK
	}
	if req.TopK > 50 {
		req.TopK = 50
	}

	hits, err := svc.Search(r.Context(), req.Query, knowledge.SearchOptions{
		BaseIDs:       []string{baseID},
		TopK:          req.TopK,
		DisableVector: req.Lexical,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits, "count": len(hits)})
}

// handleKnowledgeItem 处理 /api/knowledge/items/{id}：读全文与删除。
func (s *Server) handleKnowledgeItem(w http.ResponseWriter, r *http.Request) {
	svc := s.knowledgeService(w)
	if svc == nil {
		return
	}
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/knowledge/items/"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "knowledge item id is required")
		return
	}
	ctx := r.Context()

	switch r.Method {
	case http.MethodGet:
		item, err := svc.ReadItem(ctx, id)
		if err != nil {
			writeError(w, http.StatusNotFound, "knowledge item not found")
			return
		}
		writeJSON(w, http.StatusOK, item)

	case http.MethodDelete:
		if err := svc.DeleteItem(ctx, id); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleKnowledgeChunk 处理 /api/knowledge/chunks/{id}：按分块 ID 取原文，
// 供手机端「引用」点击后跳到命中片段。
func (s *Server) handleKnowledgeChunk(w http.ResponseWriter, r *http.Request) {
	svc := s.knowledgeService(w)
	if svc == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/knowledge/chunks/"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "chunk id is required")
		return
	}
	chunk, err := svc.ChunkByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "knowledge chunk not found")
		return
	}
	writeJSON(w, http.StatusOK, chunk)
}
