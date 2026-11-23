package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"zcode-go/internal/plugin"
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
					Icon:           entry.Icon,
					ComponentTypes: entry.ComponentTypes,
					Tags:           entry.Tags,
					PublisherType:  entry.PublisherType,
					Installed:      isInstalled,
					Enabled:        isInstalled && eff.Enabled,
					Builtin:        isInstalled && eff.Builtin,
					InstallPath:    eff.InstallPath,
					Listing:        entry.Listing,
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

// handleInstalledPlugins 返回当前已安装与生效的插件列表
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

	plugins := store.EffectivePlugins()
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(plugins),
		"plugins": plugins,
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
	pluginID := strings.TrimSuffix(rest, "/toggle")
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
			Enabled *bool `json:"enabled"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		targetEnabled := true
		if req.Enabled != nil {
			targetEnabled = *req.Enabled
		} else {
			// 未显式指定时取反
			for _, p := range store.EffectivePlugins() {
				if p.ID == pluginID || p.Name == pluginID {
					targetEnabled = !p.Enabled
					break
				}
			}
		}

		if err := store.SetPluginEnabledPersistent(pluginID, targetEnabled); err != nil {
			writeError(w, http.StatusInternalServerError, "toggle plugin state failed: "+err.Error())
			return
		}

		_ = s.runtime.ReprojectPlugins(r.Context())

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"id":      pluginID,
			"enabled": targetEnabled,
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
