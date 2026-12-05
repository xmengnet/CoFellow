package webapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/config"
)

// handleModels 提供所有可用模型与当前全局选中的模型列表
//
// 思考档位按「每个模型自己的声明」返回，不再返回一份全局固定列表：
// 全局七档会让前端认为所有模型都能选 max，而实际多数模型只有两三档，
// 甚至只能开关（toggle）——点下去要么 400，要么切了没效果。
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}
		// 加载路径已经补全过一回，这里再跑一次是为了覆盖「进程启动后才改的配置」
		// 以及直接从 SaveConfig 落盘、没走 EnsureProviders 的场景。
		cfg.EnrichReasoning()

		writeJSON(w, http.StatusOK, map[string]any{
			"providers": cfg.Providers,
			"selection": cfg.Selection,
			// reasoningLevels 保留给旧前端：取所有模型的档位并集，
			// 仅作「已知档位词汇表」，不再当作「当前模型可用档位」。
			// 新前端应当读每个模型的 reasoningLevels / reasoningMode。
			"reasoningLevels": knownReasoningLevels(cfg),
		})

	case http.MethodPost:
		// 切换全局默认模型。
		//
		// 用指针区分「未提供」与「显式清空」：换到一个没有思考档位的模型时，
		// 客户端需要把旧档位清掉，否则会继续下发上一个模型的值。
		var req struct {
			ProviderID     *string `json:"providerId"`
			ModelID        *string `json:"modelId"`
			ReasoningLevel *string `json:"reasoningLevel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}

		if req.ProviderID != nil {
			cfg.Selection.ProviderID = *req.ProviderID
		}
		if req.ModelID != nil {
			cfg.Selection.ModelID = *req.ModelID
		}
		if req.ReasoningLevel != nil {
			cfg.Selection.ReasoningLevel = *req.ReasoningLevel
		}

		if err := config.SaveConfig(cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"selection": cfg.Selection,
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// knownReasoningLevels 汇总配置里所有模型声明过的档位，按强度排序。
//
// 它回答的是「这套配置里出现过哪些档位词」，不是「当前模型能用哪些」。
// 保留它是为了旧前端与调试工具（例如手动拼请求）仍能找到合法取值；
// 真正可选的档位必须以每个模型自己的 reasoningLevels 为准。
func knownReasoningLevels(cfg *config.AppConfig) []string {
	var all []string
	for _, p := range cfg.Providers {
		for _, m := range p.Models {
			all = append(all, m.ReasoningLevels...)
		}
	}
	merged := config.MergeReasoningLevels(all)
	if len(merged) == 0 {
		// 没有任何模型声明档位时返回空数组而不是空 nil：
		// JSON 里 null 会让前端 `levels.map` 直接崩。
		return []string{}
	}
	return merged
}

// handleSessionModel 针对特定会话切换绑定的模型和思考强度
func (s *Server) handleSessionModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/model")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		ProviderID     *string `json:"providerId"`
		ModelID        *string `json:"modelId"`
		ReasoningLevel *string `json:"reasoningLevel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	sess, err := s.store.LoadSession(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	if req.ProviderID != nil {
		sess.ProviderID = *req.ProviderID
	}
	if req.ModelID != nil {
		sess.ModelID = *req.ModelID
	}
	if req.ReasoningLevel != nil {
		sess.ReasoningLevel = *req.ReasoningLevel
	}

	if err := s.store.SaveSession(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	snap, err := s.service.Snapshot(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, snap)
}
