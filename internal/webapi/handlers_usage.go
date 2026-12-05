package webapi

import (
	"net/http"
	"time"

	"liyp.cc/cofellow/internal/usage"
)

// handleUsage 处理使用量统计快照查询
// GET /api/usage?range=7d|30d|all
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	rangeStr := r.URL.Query().Get("range")
	var rng usage.Range
	switch rangeStr {
	case "30d":
		rng = usage.Range30d
	case "all":
		rng = usage.RangeAll
	default:
		rng = usage.Range7d
	}

	metas, err := s.store.ListSessions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	inputs := make([]usage.SessionInput, 0, len(metas))
	for _, m := range metas {
		sess, err := s.store.LoadSession(m.ID)
		if err != nil || sess == nil {
			continue
		}
		if len(sess.TurnUsages) > 0 {
			inputs = append(inputs, usage.SessionInput{
				ID:   sess.ID,
				Turn: sess.TurnUsages,
			})
		}
	}

	snapshot := usage.Aggregate(inputs, usage.Options{
		Range:    rng,
		TimeZone: time.Local,
		Now:      time.Now(),
	})

	writeJSON(w, http.StatusOK, snapshot)
}
