package webapi

// handlers_knowledge_test.go 覆盖知识库 HTTP 管理面。
//
// 重点是「三端共用同一份数据」这条契约：手机/Web 经 REST 写入的内容，
// 必须与桌面直连 knowledge.Service 看到的完全一致。因此这里刻意绕过
// 处理器直接查 Service，而不是只看 HTTP 回包。

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// knowledgeTestServer 起一个带知识库服务的测试服务器。
func knowledgeTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	server, cleanup := setupTestServer(t)
	t.Cleanup(cleanup)
	if server.runtime == nil || server.runtime.Knowledge == nil {
		t.Fatal("knowledge service not initialized")
	}
	ts := httptest.NewServer(server.mux)
	t.Cleanup(ts.Close)
	return ts, server
}

func doJSON(t *testing.T, method, url string, body any) *http.Response {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

// TestKnowledgeAPI_BaseLifecycle 覆盖建库 → 列表 → 详情 → 改名 → 删除。
func TestKnowledgeAPI_BaseLifecycle(t *testing.T) {
	ts, server := knowledgeTestServer(t)

	// 1. 新建
	resp := doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases", map[string]string{
		"name": "产品手册", "description": "给模型查的规格",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create base status = %d", resp.StatusCode)
	}
	var base struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	decodeJSON(t, resp, &base)
	if base.ID == "" || base.Name != "产品手册" {
		t.Fatalf("created base = %+v", base)
	}

	// 2. 列表带统计
	resp = doJSON(t, http.MethodGet, ts.URL+"/api/knowledge/bases", nil)
	var list struct {
		Bases []struct {
			ID    string `json:"id"`
			Stats struct {
				Total int `json:"total"`
			} `json:"stats"`
		} `json:"bases"`
		Count int `json:"count"`
	}
	decodeJSON(t, resp, &list)
	if list.Count != 1 || list.Bases[0].ID != base.ID {
		t.Fatalf("list = %+v", list)
	}
	// stats 必须是 snake_case 小写字段，手机端按这个读
	if list.Bases[0].Stats.Total != 0 {
		t.Fatalf("new base stats.total = %d, want 0", list.Bases[0].Stats.Total)
	}

	// 3. 详情带嵌入状态
	resp = doJSON(t, http.MethodGet, ts.URL+"/api/knowledge/bases/"+base.ID, nil)
	var detail struct {
		Base struct {
			ID string `json:"id"`
		} `json:"base"`
		Embedding map[string]any `json:"embedding"`
	}
	decodeJSON(t, resp, &detail)
	if detail.Base.ID != base.ID {
		t.Fatalf("detail base id = %q", detail.Base.ID)
	}

	// 4. 改名（值类型零值语义：只改 name）
	newName := "产品手册 v2"
	resp = doJSON(t, http.MethodPatch, ts.URL+"/api/knowledge/bases/"+base.ID,
		map[string]any{"name": newName})
	var patched struct {
		Name string `json:"name"`
	}
	decodeJSON(t, resp, &patched)
	if patched.Name != newName {
		t.Fatalf("patched name = %q, want %q", patched.Name, newName)
	}

	// 5. 删除
	resp = doJSON(t, http.MethodDelete, ts.URL+"/api/knowledge/bases/"+base.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 6. 删除后详情 404，且 Service 侧也确实没有
	resp = doJSON(t, http.MethodGet, ts.URL+"/api/knowledge/bases/"+base.ID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get deleted base status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
	bases, err := server.runtime.Knowledge.ListBases(t.Context())
	if err != nil {
		t.Fatalf("ListBases: %v", err)
	}
	if len(bases) != 0 {
		t.Fatalf("bases after delete = %d, want 0", len(bases))
	}
}

// TestKnowledgeAPI_ImportTextAndSearch 验证手写笔记导入后立即可检索，
// 并且 HTTP 层写入对 Service 可见。
func TestKnowledgeAPI_ImportTextAndSearch(t *testing.T) {
	ts, server := knowledgeTestServer(t)

	resp := doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases",
		map[string]string{"name": "部署手册"})
	var base struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &base)

	resp = doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases/"+base.ID+"/items",
		map[string]string{
			"title":   "回滚步骤",
			"content": "回滚前先确认数据库备份。执行 rollback 脚本并观察 5 分钟健康检查。",
		})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import text status = %d", resp.StatusCode)
	}
	var item struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Status string `json:"status"`
	}
	decodeJSON(t, resp, &item)
	if item.ID == "" || item.Title != "回滚步骤" {
		t.Fatalf("imported item = %+v", item)
	}

	// 条目列表
	resp = doJSON(t, http.MethodGet, ts.URL+"/api/knowledge/bases/"+base.ID+"/items", nil)
	var items struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Count int `json:"count"`
	}
	decodeJSON(t, resp, &items)
	if items.Count != 1 || items.Items[0].ID != item.ID {
		t.Fatalf("items = %+v", items)
	}

	// 检索（纯 BM25，不依赖嵌入模型）
	resp = doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases/"+base.ID+"/search",
		map[string]any{"query": "回滚", "lexical": true})
	var hits struct {
		Hits []struct {
			ItemID string `json:"item_id"`
			Text   string `json:"text"`
		} `json:"hits"`
	}
	decodeJSON(t, resp, &hits)
	if len(hits.Hits) == 0 {
		t.Fatal("search returned no hits for the imported text")
	}
	if hits.Hits[0].ItemID != item.ID {
		t.Fatalf("top hit item = %q, want %q", hits.Hits[0].ItemID, item.ID)
	}

	// Service 侧可见（三端同一份数据）
	svcItems, err := server.runtime.Knowledge.ListItems(t.Context(), base.ID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(svcItems) != 1 {
		t.Fatalf("service items = %d, want 1", len(svcItems))
	}
}

// TestKnowledgeAPI_ImportMultipart 验证手机端选文件走 multipart 这条路。
func TestKnowledgeAPI_ImportMultipart(t *testing.T) {
	ts, _ := knowledgeTestServer(t)

	resp := doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases",
		map[string]string{"name": "文档库"})
	var base struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &base)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "notes.txt")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write([]byte("手机上传的纯文本，用于验证知识库导入链路。")); err != nil {
		t.Fatalf("write part: %v", err)
	}
	mw.Close()

	req, err := http.NewRequest(http.MethodPost,
		ts.URL+"/api/knowledge/bases/"+base.ID+"/items", &body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("multipart import: %v", err)
	}
	var result struct {
		Added  int      `json:"added"`
		Failed []string `json:"failed"`
		Count  int      `json:"count"`
	}
	decodeJSON(t, resp, &result)
	if result.Added != 1 || len(result.Failed) != 0 {
		t.Fatalf("import result = %+v", result)
	}
	if result.Count != 1 {
		t.Fatalf("items count = %d, want 1", result.Count)
	}
}

// TestKnowledgeAPI_ItemReadAndDelete 覆盖条目全文读取与删除。
func TestKnowledgeAPI_ItemReadAndDelete(t *testing.T) {
	ts, _ := knowledgeTestServer(t)

	resp := doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases",
		map[string]string{"name": "临时库"})
	var base struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &base)

	resp = doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases/"+base.ID+"/items",
		map[string]string{"title": "草稿", "content": "一段待删的内容。"})
	var item struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &item)

	resp = doJSON(t, http.MethodGet, ts.URL+"/api/knowledge/items/"+item.ID, nil)
	var full struct {
		Content string `json:"content"`
	}
	decodeJSON(t, resp, &full)
	if full.Content == "" {
		t.Fatal("item content is empty on read")
	}

	resp = doJSON(t, http.MethodDelete, ts.URL+"/api/knowledge/items/"+item.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete item status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = doJSON(t, http.MethodGet, ts.URL+"/api/knowledge/items/"+item.ID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get deleted item status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestKnowledgeAPI_ReindexWithoutEmbedder 验证未配置嵌入模型时的降级语义：
// 200 + skipped，而不是报错——纯 BM25 本来就可检索。
func TestKnowledgeAPI_ReindexWithoutEmbedder(t *testing.T) {
	ts, server := knowledgeTestServer(t)
	if server.runtime.Knowledge.Embedder() != nil {
		t.Skip("embedding model configured; the degraded path can't be reached")
	}

	resp := doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases",
		map[string]string{"name": "无嵌入库"})
	var base struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &base)

	resp = doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases/"+base.ID+"/reindex", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reindex status = %d, want 200", resp.StatusCode)
	}
	var result struct {
		OK      bool `json:"ok"`
		Skipped bool `json:"skipped"`
	}
	decodeJSON(t, resp, &result)
	if !result.OK || !result.Skipped {
		t.Fatalf("reindex result = %+v, want ok+skipped", result)
	}
}

// TestKnowledgeAPI_UnknownBaseIs404 保证拼错 id 时是 404 而不是 500。
func TestKnowledgeAPI_UnknownBaseIs404(t *testing.T) {
	ts, _ := knowledgeTestServer(t)

	for _, path := range []string{
		"/api/knowledge/bases/kb_missing",
		"/api/knowledge/bases/kb_missing/items",
	} {
		resp := doJSON(t, http.MethodGet, ts.URL+path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, resp.StatusCode)
		}
		resp.Body.Close()
	}
}

// TestKnowledgeAPI_PathShapes 锁住子路径解析：
//   - /bases/{id}/ 等价于 /bases/{id}（尾斜杠不是另一个动作）；
//   - /bases/{id}/items/ 也能命中条目列表；
//   - /bases/{id}/items/{其他} 是多段，按未知动作 404（单条目只走 /items/{id}）。
func TestKnowledgeAPI_PathShapes(t *testing.T) {
	ts, _ := knowledgeTestServer(t)

	resp := doJSON(t, http.MethodPost, ts.URL+"/api/knowledge/bases",
		map[string]string{"name": "路径测试"})
	var base struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &base)

	for _, path := range []string{
		"/api/knowledge/bases/" + base.ID + "/",
	} {
		resp = doJSON(t, http.MethodGet, ts.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
		resp.Body.Close()
	}

	for _, path := range []string{
		"/api/knowledge/bases/" + base.ID + "/items",
		"/api/knowledge/bases/" + base.ID + "/items/",
	} {
		resp = doJSON(t, http.MethodGet, ts.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
		resp.Body.Close()
	}

	resp = doJSON(t, http.MethodGet,
		ts.URL+"/api/knowledge/bases/"+base.ID+"/items/some-item", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("multi-segment action status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestKnowledgeAPI_SessionScope 锁住手机端「会话启用知识库」这条链路：
// PATCH /api/sessions/{id} 写入的 knowledgeBaseIds 必须真的被运行时作用域读到，
// 否则 kb_search 会退回「检索全部库」，会话隔离形同虚设。
func TestKnowledgeAPI_SessionScope(t *testing.T) {
	ts, server := knowledgeTestServer(t)

	// 建一个会话
	resp := doJSON(t, http.MethodPost, ts.URL+"/api/sessions", map[string]string{
		"title": "知识库作用域",
	})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("create session status = %d", resp.StatusCode)
	}
	var sess struct {
		ID string `json:"id"`
	}
	decodeJSON(t, resp, &sess)
	if sess.ID == "" {
		t.Fatal("created session has no id")
	}

	// 清空启用列表
	resp = doJSON(t, http.MethodPatch, ts.URL+"/api/sessions/"+sess.ID,
		map[string]any{"knowledgeBaseIds": []string{}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch empty knowledgeBaseIds status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	loaded, err := server.runtime.SessStore.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.KnowledgeBaseIDs) != 0 {
		t.Fatalf("empty patch left %v", loaded.KnowledgeBaseIDs)
	}

	// 启用两个库（含重复与空白，服务端要规范化）
	resp = doJSON(t, http.MethodPatch, ts.URL+"/api/sessions/"+sess.ID,
		map[string]any{"knowledgeBaseIds": []string{" kb_a ", "kb_b", "kb_a", ""}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch knowledgeBaseIds status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	loaded, err = server.runtime.SessStore.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	want := []string{"kb_a", "kb_b"}
	if len(loaded.KnowledgeBaseIDs) != len(want) {
		t.Fatalf("knowledgeBaseIds = %v, want %v", loaded.KnowledgeBaseIDs, want)
	}
	for i, id := range want {
		if loaded.KnowledgeBaseIDs[i] != id {
			t.Fatalf("knowledgeBaseIds[%d] = %q, want %q", i, loaded.KnowledgeBaseIDs[i], id)
		}
	}
}
