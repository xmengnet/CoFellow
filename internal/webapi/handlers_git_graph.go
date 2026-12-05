package webapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/pkg/gitgraph"
)

// 本文件提供 Git 图谱的 JSON 接口，供手机端与 Web 端读取。
//
// 桌面端不走这里：它直接调 pkg/gitgraph（同一份读取与布局代码），
// 所以两边看到的提交、泳道语义必然一致。

// GitGraphCommitJSON 是 /api/git/graph 返回的单条提交。
type GitGraphCommitJSON struct {
	Hash       string            `json:"hash"`
	Parents    []string          `json:"parents"`
	Refs       []GitGraphRefJSON `json:"refs"`
	Subject    string            `json:"subject"`
	AuthorName string            `json:"authorName,omitempty"`
	// AuthoredAtMs 是作者时间的 Unix 毫秒；0 表示未知。
	AuthoredAtMs int64 `json:"authoredAtMs"`
}

// GitGraphRefJSON 是提交上附着的引用。
type GitGraphRefJSON struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // branch | remote | tag | head
}

// GitGraphResponse 是 /api/git/graph 的响应。
type GitGraphResponse struct {
	IsRepo  bool                 `json:"isRepo"`
	Commits []GitGraphCommitJSON `json:"commits"`
	HasMore bool                 `json:"hasMore"`
}

// handleGitGraph 返回一页提交图谱。
//
// 查询参数：workspace（目录，缺省用会话/配置工作区）、skip、max。
// 布局不在这里算：泳道排布取决于整段提交序列与展示行高，
// 由客户端按自己的渲染尺寸调用等价的布局算法（桌面端即 pkg/gitgraph.Layout）。
func (s *Server) handleGitGraph(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	wsDir := s.resolveRequestWorkspace(r)
	if override := strings.TrimSpace(r.URL.Query().Get("workspace")); override != "" {
		wsDir = override
	}

	skip := parsePositiveInt(r.URL.Query().Get("skip"), 0)
	max := parsePositiveInt(r.URL.Query().Get("max"), 50)

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	result, err := gitgraph.Load(ctx, wsDir, skip, max)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	commits := make([]GitGraphCommitJSON, 0, len(result.Commits))
	for _, c := range result.Commits {
		refs := make([]GitGraphRefJSON, 0, len(c.Refs))
		for _, ref := range c.Refs {
			refs = append(refs, GitGraphRefJSON{Name: ref.Name, Kind: string(ref.Kind)})
		}
		var authoredAtMs int64
		if !c.AuthoredAt.IsZero() {
			authoredAtMs = c.AuthoredAt.UnixMilli()
		}
		commits = append(commits, GitGraphCommitJSON{
			Hash:         c.Hash,
			Parents:      c.Parents,
			Refs:         refs,
			Subject:      c.Subject,
			AuthorName:   c.AuthorName,
			AuthoredAtMs: authoredAtMs,
		})
	}

	writeJSON(w, http.StatusOK, GitGraphResponse{
		IsRepo:  result.IsRepo,
		Commits: commits,
		HasMore: result.HasMore,
	})
}

// parsePositiveInt 解析非负整数，非法或负数回落到 fallback。
func parsePositiveInt(raw string, fallback int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}
