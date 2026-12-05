package webapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/plugin"
)

// PluginMarketplaceItem 呈现给前端市场的插件全景条目，融合了目录声明与本地安装/启用状态
type PluginMarketplaceItem struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	DisplayName    string               `json:"displayName"`
	Description    string               `json:"description"`
	Category       string               `json:"category,omitempty"`
	Marketplace    string               `json:"marketplace"`
	Version        string               `json:"version,omitempty"`
	Icon           string               `json:"icon,omitempty"`
	ComponentTypes []string             `json:"componentTypes,omitempty"`
	Tags           []string             `json:"tags,omitempty"`
	PublisherType  string               `json:"publisherType,omitempty"`
	Installed      bool                 `json:"installed"`
	Enabled        bool                 `json:"enabled"`
	Builtin        bool                 `json:"builtin"`
	InstallPath    string               `json:"installPath,omitempty"`
	Listing        *plugin.StoreListing `json:"listing,omitempty"`
}

// handleMarketplaces 处理插件市场目录查询与刷新
func (s *Server) handleMarketplaces(w http.ResponseWriter, r *http.Request) {
	store := s.runtime.PluginStore
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin store not available")
		return
	}

	switch r.Method {
	case http.MethodGet:
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		if q == "" {
			q = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("query")))
		}
		marketplaceFilter := strings.TrimSpace(r.URL.Query().Get("marketplace"))
		categoryFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
		installedFilter := strings.TrimSpace(r.URL.Query().Get("installed"))

		// 1. 获取本地已生效/安装插件映射
		effectiveList := store.EffectivePlugins()
		effectiveMap := make(map[string]plugin.EffectivePlugin, len(effectiveList))
		for _, ep := range effectiveList {
			effectiveMap[ep.ID] = ep
			// 兼容不带 @marketplace 的纯 name 查找
			if ep.Name != "" && !strings.Contains(ep.Name, "@") {
				effectiveMap[ep.Name] = ep
			}
		}

		// 2. 装载所有市场目录
		catalogs := store.LoadAllCatalogs()
		marketplaces := store.ListMarketplaces()

		items := make([]PluginMarketplaceItem, 0)
		for _, cat := range catalogs {
			if marketplaceFilter != "" && cat.ID != marketplaceFilter {
				continue
			}
			if cat.Catalog == nil {
				continue
			}

			for _, entry := range cat.Catalog.Plugins {
				fullID := entry.Name + "@" + cat.ID
				eff, isInstalled := effectiveMap[fullID]
				if !isInstalled {
					eff, isInstalled = effectiveMap[entry.Name]
				}

				// 过滤: installed
				if installedFilter != "" {
					wantInstalled := installedFilter == "true"
					if isInstalled != wantInstalled {
						continue
					}
				}

				// 过滤: category
				if categoryFilter != "" && strings.ToLower(entry.Category) != categoryFilter {
					continue
				}

				// 过滤: keyword
				if q != "" {
					matched := strings.Contains(strings.ToLower(entry.Name), q) ||
						strings.Contains(strings.ToLower(entry.DisplayName), q) ||
						strings.Contains(strings.ToLower(entry.Description), q) ||
						strings.Contains(strings.ToLower(entry.Category), q)
					if !matched {
						for _, t := range entry.Tags {
							if strings.Contains(strings.ToLower(t), q) {
								matched = true
								break
							}
						}
					}
					if !matched {
						continue
					}
				}

				item := PluginMarketplaceItem{
					ID:             fullID,
					Name:           entry.Name,
					DisplayName:    entry.DisplayName,
					Description:    entry.Description,
					Category:       entry.Category,
					Marketplace:    cat.ID,
					Version:        entry.Version,
					Icon:           webIconURL(entry.Icon, r),
					ComponentTypes: entry.ComponentTypes,
					Tags:           entry.Tags,
					PublisherType:  entry.PublisherType,
					Installed:      isInstalled,
					Enabled:        isInstalled && eff.Enabled,
					Builtin:        isInstalled && eff.Builtin,
					InstallPath:    eff.InstallPath,
					Listing:        webListing(entry.Listing, r),
				}
				if item.DisplayName == "" {
					item.DisplayName = item.Name
				}
				items = append(items, item)
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"count":        len(items),
			"marketplaces": marketplaces,
			"plugins":      items,
		})

	case http.MethodPost:
		// POST /api/plugins/marketplaces/refresh
		refreshed, err := store.RefreshAllCatalogs(r.Context())
		if err != nil && refreshed == 0 {
			writeError(w, http.StatusInternalServerError, "refresh catalogs failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"refreshed": refreshed,
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// pluginScopeQuery 从 query 读取插件 Scope 定位参数。
func pluginScopeQuery(r *http.Request) (scope, projectID, sessionID, workspacePath string) {
	q := r.URL.Query()
	return q.Get("scope"), q.Get("projectId"), q.Get("sessionId"), firstNonEmpty(
		q.Get("workspacePath"), q.Get("workspace"), q.Get("dir"),
	)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// resolvePluginScope 把请求里的 Scope 定位参数解析成 (scope, workspaceKey)。
// 用户 Scope 的 key 为空；workspace 优先项目路径，其次会话项目主目录/工作区，
// 再次显式目录，最后服务默认工作区。
func (s *Server) resolvePluginScope(scope, projectID, sessionID, workspacePath string) (string, string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" {
		scope = "user"
	}
	switch scope {
	case "user":
		return "user", "", nil
	case "workspace":
	default:
		return "", "", fmt.Errorf("invalid plugin scope %q", scope)
	}

	if id := strings.TrimSpace(projectID); id != "" {
		proj, err := s.projects.GetProject(id)
		if err != nil || proj == nil {
			return "", "", fmt.Errorf("project %q not found", id)
		}
		return "workspace", plugin.NormalizeWorkspaceKey(proj.Path), nil
	}
	if id := strings.TrimSpace(sessionID); id != "" {
		sess, err := s.store.LoadSession(id)
		if err != nil || sess == nil {
			return "", "", fmt.Errorf("session %q not found", id)
		}
		root := strings.TrimSpace(sess.ProjectRoot)
		if root == "" {
			root = sess.WorkspacePath
		}
		return "workspace", plugin.NormalizeWorkspaceKey(root), nil
	}
	if p := strings.TrimSpace(workspacePath); p != "" {
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", "", fmt.Errorf("invalid workspace path: %w", err)
		}
		return "workspace", plugin.NormalizeWorkspaceKey(abs), nil
	}
	return "workspace", plugin.NormalizeWorkspaceKey(s.cfg.WorkspacePath), nil
}

// handleInstalledPlugins 返回当前已安装与生效的插件列表。
//
// 默认用户视图；scope=workspace 时需带 projectId / sessionId / workspacePath
// 之一，返回该项目叠加启停覆盖后的视图。
func (s *Server) handleInstalledPlugins(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	store := s.runtime.PluginStore
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin store not available")
		return
	}

	scope, projectID, sessionID, workspacePath := pluginScopeQuery(r)
	resolvedScope, key, err := s.resolvePluginScope(scope, projectID, sessionID, workspacePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	plugins := store.EffectivePluginsForWorkspace(key)
	writeJSON(w, http.StatusOK, map[string]any{
		"count":        len(plugins),
		"scope":        resolvedScope,
		"workspaceKey": key,
		"plugins":      plugins,
	})
}

// handleInstallPlugin 安装指定插件并热重载投影
func (s *Server) handleInstallPlugin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	store := s.runtime.PluginStore
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin store not available")
		return
	}

	var req struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Marketplace string `json:"marketplace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	marketplace := strings.TrimSpace(req.Marketplace)
	if req.ID != "" && (name == "" || marketplace == "") {
		parts := strings.SplitN(req.ID, "@", 2)
		if len(parts) == 2 {
			name = parts[0]
			marketplace = parts[1]
		} else {
			name = req.ID
		}
	}

	if name == "" {
		writeError(w, http.StatusBadRequest, "plugin name is required")
		return
	}
	if marketplace == "" {
		marketplace = plugin.OfficialMarketplaceID
	}

	// 1. 从目标市场清单中检索条目
	catalog, err := store.LoadMarketplaceCatalog(marketplace)
	if err != nil || catalog == nil {
		writeError(w, http.StatusBadRequest, "marketplace catalog not found: "+marketplace)
		return
	}

	var targetEntry *plugin.MarketplaceEntry
	for _, p := range catalog.Plugins {
		if p.Name == name {
			copied := p
			targetEntry = &copied
			break
		}
	}
	if targetEntry == nil {
		writeError(w, http.StatusNotFound, "plugin not found in marketplace: "+name)
		return
	}

	// 2. 执行安装
	outcome, err := plugin.InstallFromCatalog(r.Context(), store, marketplace, *targetEntry, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "install plugin failed: "+err.Error())
		return
	}

	// 3. 热重载插件投影
	_ = s.runtime.ReprojectPlugins(r.Context())

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"mode":    outcome.Mode,
		"plugin":  outcome.Record,
		"message": "插件安装成功并已生效",
	})
}

// handlePluginByID 处理单个插件的启用/禁用切换与卸载
func (s *Server) handlePluginByID(w http.ResponseWriter, r *http.Request) {
	store := s.runtime.PluginStore
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin store not available")
		return
	}

	path := r.URL.Path
	// 去除前缀 /api/plugins/
	rest := strings.TrimPrefix(path, "/api/plugins/")
	isToggle := strings.HasSuffix(rest, "/toggle")
	isReset := strings.HasSuffix(rest, "/reset")
	pluginID := strings.TrimSuffix(strings.TrimSuffix(rest, "/toggle"), "/reset")
	pluginID = strings.Trim(pluginID, "/")

	if pluginID == "" {
		writeError(w, http.StatusBadRequest, "plugin id is required")
		return
	}

	if isToggle {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		var req struct {
			Enabled       *bool  `json:"enabled"`
			Scope         string `json:"scope"`
			ProjectID     string `json:"projectId"`
			SessionID     string `json:"sessionId"`
			WorkspacePath string `json:"workspacePath"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		qScope, qProjectID, qSessionID, qWorkspacePath := pluginScopeQuery(r)
		resolvedScope, workspaceKey, err := s.resolvePluginScope(
			firstNonEmpty(req.Scope, qScope),
			firstNonEmpty(req.ProjectID, qProjectID),
			firstNonEmpty(req.SessionID, qSessionID),
			firstNonEmpty(req.WorkspacePath, qWorkspacePath),
		)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		// 兼容调用方传 plugin name 而不是完整 ID：覆盖文件与 user 配置都按完整 ID 落键。
		canonicalID := pluginID
		for _, p := range store.EffectivePluginsForWorkspace(workspaceKey) {
			if p.ID == pluginID || p.Name == pluginID {
				canonicalID = p.ID
				break
			}
		}

		targetEnabled := true
		if req.Enabled != nil {
			targetEnabled = *req.Enabled
		} else {
			// 未显式指定时取反
			for _, p := range store.EffectivePluginsForWorkspace(workspaceKey) {
				if p.ID == canonicalID {
					targetEnabled = !p.Enabled
					break
				}
			}
		}

		if resolvedScope == "workspace" {
			if err := store.SetPluginEnabledForWorkspace(workspaceKey, canonicalID, targetEnabled); err != nil {
				writeError(w, http.StatusInternalServerError, "toggle workspace plugin state failed: "+err.Error())
				return
			}
		} else if err := store.SetPluginEnabledPersistent(canonicalID, targetEnabled); err != nil {
			writeError(w, http.StatusInternalServerError, "toggle plugin state failed: "+err.Error())
			return
		}

		_ = s.runtime.ReprojectPlugins(r.Context())

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"id":           canonicalID,
			"enabled":      targetEnabled,
			"scope":        resolvedScope,
			"workspaceKey": workspaceKey,
		})
		return
	}

	// 项目级启停恢复用户默认。仅 workspace scope 支持；安装包本身不受影响。
	if isReset {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Scope         string `json:"scope"`
			ProjectID     string `json:"projectId"`
			SessionID     string `json:"sessionId"`
			WorkspacePath string `json:"workspacePath"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		qScope, qProjectID, qSessionID, qWorkspacePath := pluginScopeQuery(r)
		resolvedScope, workspaceKey, err := s.resolvePluginScope(
			firstNonEmpty(req.Scope, qScope),
			firstNonEmpty(req.ProjectID, qProjectID),
			firstNonEmpty(req.SessionID, qSessionID),
			firstNonEmpty(req.WorkspacePath, qWorkspacePath),
		)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if resolvedScope != "workspace" {
			writeError(w, http.StatusBadRequest, "reset is only supported for workspace scope")
			return
		}
		canonicalID := pluginID
		for _, p := range store.EffectivePluginsForWorkspace(workspaceKey) {
			if p.ID == pluginID || p.Name == pluginID {
				canonicalID = p.ID
				break
			}
		}
		if err := store.ClearPluginWorkspaceOverrides(workspaceKey, canonicalID); err != nil {
			writeError(w, http.StatusInternalServerError, "reset workspace plugin state failed: "+err.Error())
			return
		}
		_ = s.runtime.ReprojectPlugins(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"id":           canonicalID,
			"scope":        resolvedScope,
			"workspaceKey": workspaceKey,
		})
		return
	}

	// 单插件路由 (DELETE)
	switch r.Method {
	case http.MethodDelete:
		// 1. 若有已安装记录，物理移除记录
		_ = store.RemoveInstalled(pluginID)
		// 2. 停用该插件（内置插件也一并停用持久化）
		_ = store.SetPluginEnabledPersistent(pluginID, false)
		// 3. 热重载
		_ = s.runtime.ReprojectPlugins(r.Context())

		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"id": pluginID,
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handlePluginDiagnostics 返回当前插件投影器的诊断信息
func (s *Server) handlePluginDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	diag := s.runtime.PluginDiagnostics()
	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(diag),
		"items": diag,
	})
}

// handlePluginBuiltinIcon 返回内置插件的品牌图标（二进制内嵌 PNG）。
//
// 目录条目里内置插件的 icon 是 builtin:<name> —— 桌面端自己解析成内嵌资源，
// 浏览器不能，所以 Web 端需要这个端点把伪 URL 换成真实字节。
// 图标很小且随版本固定，给长缓存；URL 里带插件名，换图标必然换 URL。
func (s *Server) handlePluginBuiltinIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/plugins/icon/"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "missing plugin name")
		return
	}
	data, ok := plugin.BuiltinIconBytes(name)
	if !ok {
		writeError(w, http.StatusNotFound, "icon not found")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

// webIconURL 把内置插件的 builtin:<name> 伪 URL 换成 Web 可访问的图标端点。
//
// 桌面端在内核里直接读内嵌资源，浏览器读不到；Web 端统一走 /api/plugins/icon/<name>。
// 外部 URL（第三方插件）原样返回。
func webIconURL(icon string, r *http.Request) string {
	name := plugin.BuiltinIconName(icon)
	if name == "" {
		return icon
	}
	scheme := "http"
	if r != nil && r.TLS != nil {
		scheme = "https"
	}
	host := ""
	if r != nil {
		host = r.Host
	}
	return scheme + "://" + host + "/api/plugins/icon/" + name
}

// webListing 复制清单并把其中的内置图标引用一并改写。
//
// 返回副本而不是原地改：entry.Listing 指向市场目录快照里的结构，改它会污染
// 后续请求与桌面端读到的数据。
func webListing(listing *plugin.StoreListing, r *http.Request) *plugin.StoreListing {
	if listing == nil {
		return nil
	}
	clone := *listing
	clone.Icon = webIconURL(clone.Icon, r)
	return &clone
}
