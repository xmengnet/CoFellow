package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// MCPStatusItem 是运行时 MCP 状态快照的 UI 视图。
//
// State 取值与 agent.MCPServerStatus 保持一致：connecting/connected/failed/
// disabled/out_of_scope。UI 不直接依赖 agent 包，避免把内核类型带进渲染层。
type MCPStatusItem struct {
	Name      string
	State     string
	ToolCount int
	Tools     []string
	Error     string
}

// NotifyMCPStatusChanged 由宿主在后台连接状态变化时调用，请求一帧重绘。
func (app *ChatApp) NotifyMCPStatusChanged() {
	if app == nil || app.Dispatcher == nil {
		return
	}
	app.Dispatcher(func() {})
}

// mcpStatusFor 返回指定 server 的运行状态。
func (app *ChatApp) mcpStatusFor(name string) (MCPStatusItem, bool) {
	if app == nil || app.MCPStatusProvider == nil {
		return MCPStatusItem{}, false
	}
	for _, st := range app.MCPStatusProvider() {
		if st.Name == name {
			return st, true
		}
	}
	return MCPStatusItem{}, false
}

// mcpStatusTagLabel 把运行态映射成标签文案与颜色。
func mcpStatusTagLabel(st MCPStatusItem, known, disabled bool) (string, display.TagColor) {
	// 配置已停用时先显示「已停用」：热重载约有 1 秒延迟，不能让用户在
	// 关掉开关后还看到「已连接」而以为没生效。
	if disabled {
		return "已停用", display.TagGray
	}
	if !known {
		return "未连接", display.TagGray
	}
	switch st.State {
	case "connected":
		return fmt.Sprintf("已连接 · %d 个工具", st.ToolCount), display.TagGreen
	case "connecting":
		return "连接中…", display.TagBlue
	case "failed":
		return "连接失败", display.TagRed
	case "needs_auth":
		return "需要授权", display.TagWarning
	case "disabled":
		return "已停用", display.TagGray
	case "out_of_scope":
		return "不在当前项目", display.TagGray
	default:
		return "未连接", display.TagGray
	}
}

// mcpTransportOption 是表单里的传输类型选项。HTTP 指 Streamable HTTP，
// SSE 指 legacy HTTP+SSE；两者都需要 URL 与可选鉴权请求头。
type mcpTransportOption struct {
	ID    string
	Label string
	Hint  string
}

var mcpTransportOptions = []mcpTransportOption{
	{ID: "stdio", Label: "本地 stdio", Hint: "通过 Command / Args 启动本地子进程，适合 npx、uvx 与本地二进制。"},
	{ID: "http", Label: "Streamable HTTP", Hint: "直接请求远程 MCP 端点，支持用 Headers 填写 Bearer Token / API Key。"},
	{ID: "sse", Label: "Legacy SSE", Hint: "兼容旧版 HTTP+SSE 服务，鉴权头会同时带到长连接与消息 POST。"},
}

func mcpTransportHint(id string) string {
	for _, option := range mcpTransportOptions {
		if option.ID == id {
			return option.Hint
		}
	}
	return mcpTransportOptions[0].Hint
}

// normalizeMCPTransportType 把配置里的传输别名收敛到表单三选一。
func normalizeMCPTransportType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "stdio":
		return "stdio"
	case "http", "streamable-http", "streamablehttp":
		return "http"
	case "sse":
		return "sse"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

var mcpProtocolOptions = []struct {
	ID    string
	Label string
}{
	{ID: "auto", Label: "自动协商"},
	{ID: "2024-11-05", Label: "2024-11-05"},
	{ID: "2025-03-26", Label: "2025-03-26"},
	{ID: "2025-06-18", Label: "2025-06-18"},
	{ID: "2026-07-28", Label: "2026-07-28"},
}

// renderSettingsMCP 渲染「设置 → MCP 服务器」可视化管理面板
func (app *ChatApp) renderSettingsMCP(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	if d.MCPServers == nil {
		d.MCPServers = make(map[string]config.MCPServerConfig)
	}
	// 每帧只取一次运行态快照：逐行调用 provider 会重复复制整张状态表。
	statusByName := make(map[string]MCPStatusItem, len(d.MCPServers))
	if app.MCPStatusProvider != nil {
		for _, st := range app.MCPStatusProvider() {
			statusByName[st.Name] = st
		}
	}

	app.settingsScrollBody(c, func() {
		// 1. 页面标题与简述
		settingsPageIntro(c, "MCP 服务器",
			"通过标准 Model Context Protocol 扩展外部工具：支持本地 stdio、Streamable HTTP 与 legacy SSE。")

		// 2. 联网搜索已收进内置插件：本页只保留入口，配置统一在插件弹窗里。
		app.renderWebSearchPluginPointer(c, tk)

		// 2. 顶部快捷操作栏：搜索 + 新增 + JSON 导入
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				field.Input(c, &d.MCPManager.SearchQuery, field.InputProps{
					Placeholder: "搜索 MCP 服务器名称或命令...",
					Size:        formFieldSize,
				})
			})

			addBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			}).Label("Add MCP Server")
			addBtn.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall})
				display.Text(c, "添加服务器", display.TextProps{FontSize: FontBody}).
					TextColor(tk.PrimaryForeground)
			})
			if addBtn.Clicked() {
				d.MCPManager.EditModalOpen = true
				d.MCPManager.IsNew = true
				d.MCPManager.EditingKey = ""
				d.MCPManager.Mode = 0
				d.MCPManager.DraftName = ""
				d.MCPManager.DraftType = "stdio"
				d.MCPManager.DraftURL = ""
				d.MCPManager.DraftCommand = ""
				d.MCPManager.DraftArgs = ""
				d.MCPManager.DraftEnv = ""
				d.MCPManager.DraftHeaders = ""
				d.MCPManager.DraftTimeoutMS = 30000
				d.MCPManager.DraftTimeoutStr = "30000"
				d.MCPManager.DraftProtocolVersion = "auto"
				d.MCPManager.DraftScope = "user"
				d.MCPManager.DraftProjectID = ""
				d.MCPManager.DraftProjectName = ""
				d.MCPManager.DraftProjectPath = ""
				d.MCPManager.DraftDisabled = false
				d.MCPManager.DraftJSON = ""
				d.MCPManager.FormError = ""
				d.MCPManager.ShowEnvExpanded = false
				d.MCPManager.TypeMenuOpen = false
				d.MCPManager.ProtocolMenuOpen = false
				d.MCPManager.ScopeMenuOpen = false
			}

			importBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Middle,
			}).Label("Import MCP JSON")
			importBtn.Children(func() {
				display.Icon(c, lucide.FileJson(), display.IconProps{Size: display.IconSmall})
				display.Text(c, "导入 JSON", display.TextProps{FontSize: FontBody})
			})
			if importBtn.Clicked() {
				d.MCPManager.ImportModalOpen = true
				d.MCPManager.ImportJSON = ""
				d.MCPManager.ImportError = ""
			}
		})

		// 3. 服务器列表
		keys := make([]string, 0, len(d.MCPServers))
		query := strings.ToLower(strings.TrimSpace(d.MCPManager.SearchQuery))
		for k, srv := range d.MCPServers {
			if query != "" {
				cmdLine := strings.ToLower(srv.Command + " " + strings.Join(srv.Args, " "))
				if !strings.Contains(strings.ToLower(k), query) && !strings.Contains(cmdLine, query) {
					continue
				}
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)

		settingsCardGroup(c, tk, fmt.Sprintf("已配置服务器 (%d)", len(d.MCPServers)),
			"在此管理已注册的 MCP 进程配置。修改或启停后将即时保存并应用。", func() {
				if len(keys) == 0 {
					display.Empty(c, display.EmptyProps{
						Icon:        lucide.Plug(),
						Title:       "暂无配置的 MCP 服务器",
						Description: "点击上方「添加服务器」或「导入 JSON」创建。",
					})
					return
				}

				for i, k := range keys {
					if i > 0 {
						settingsCardDivider(c, tk)
					}
					srv := d.MCPServers[k]
					serverKey := k

					ui.Row(c).FillWidth().Padding(settingsRowPaddingX, settingsRowPaddingY).
						AlignItems(ui.Center).Gap(12).Children(func() {
						// 图标徽标
						ui.Row(c).Size(36, 36).Radius(tk.BorderRadius).Background(tk.FillTertiary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.Cpu(), display.IconProps{Size: display.IconSmall}).
								TextColor(tk.TextSecondary)
						})

						// 信息列
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							transport := strings.ToLower(strings.TrimSpace(srv.Type))
							if transport == "" {
								if srv.URL != "" && srv.Command == "" {
									transport = "http"
								} else {
									transport = "stdio"
								}
							} else {
								transport = normalizeMCPTransportType(transport)
							}
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								display.Text(c, serverKey, display.TextProps{
									FontSize: FontBody, Strong: true,
								})
								if transport != "stdio" {
									display.Tag(c, strings.ToUpper(transport), display.TagProps{
										Size: theme.Small, Color: display.TagBlue,
									})
								}
								status, hasStatus := statusByName[serverKey]
								label, color := mcpStatusTagLabel(status, hasStatus, srv.Disabled)
								display.Tag(c, label, display.TagProps{Size: theme.Small, Color: color})
								if len(srv.Env) > 0 {
									display.Text(c, fmt.Sprintf("· %d 个环境变量", len(srv.Env)), display.TextProps{
										FontSize: FontCaption, Type: display.TextSecondary,
									})
								}
							})

							// 本地进程显示命令，远程传输显示端点，避免 HTTP MCP 列表只有空白。
							cmdPreview := srv.URL
							if transport == "stdio" {
								cmdPreview = srv.Command
								if len(srv.Args) > 0 {
									cmdPreview += " " + strings.Join(srv.Args, " ")
								}
							}
							display.Text(c, cmdPreview, display.TextProps{
								FontSize: FontSmall, Type: display.TextSecondary, Rows: 1,
							})
							// 连接失败/初始化失败的真实原因必须留在列表里；否则用户只看到
							// 一个「连接失败」标签，不知道该改命令还是改 URL。
							// 401/403 换成可执行的引导：用户要做的是「填 Token」而不是「改命令」。
							if st, ok := statusByName[serverKey]; ok && st.State != "out_of_scope" {
								switch {
								case st.State == "needs_auth":
									display.Text(c, "需要授权：在「请求头」中填写 Authorization / API Key 后重连。",
										display.TextProps{FontSize: FontCaption, Type: display.TextWarning, Rows: 2})
								case strings.TrimSpace(st.Error) != "":
									display.Text(c, st.Error, display.TextProps{
										FontSize: FontCaption, Type: display.TextDanger, Rows: 2,
									})
								}
							}
						})

						// 操作列：工具清单 + 重连 + 启停开关 + 编辑按钮 + 删除按钮
						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
							// 工具清单：只有连接成功且有工具时才展示，避免空弹窗。
							if st, ok := statusByName[serverKey]; ok && st.State == "connected" && st.ToolCount > 0 {
								if action.ActionIcon(c, lucide.Wrench(), action.ActionIconProps{
									Size:  theme.Small,
									Title: "查看 MCP 工具: " + serverKey,
								}).Clicked() {
									d.MCPManager.ToolsModalServer = serverKey
								}
							}

							// 重连：失败/连接中都可手动触发；连接成功也保留，方便服务端换了工具后刷新。
							if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
								Size:  theme.Small,
								Title: "重连 MCP 服务器: " + serverKey,
							}).Clicked() {
								if app.OnMCPReconnect != nil {
									app.OnMCPReconnect(serverKey)
									app.toast(feedback.ToastInfo, "正在重连 MCP 服务器", serverKey)
								}
							}

							// 启停 Switch
							enabled := !srv.Disabled
							prevEnabled := enabled
							choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small})
							if enabled != prevEnabled {
								srv.Disabled = !enabled
								d.MCPServers[serverKey] = srv
								app.SaveSettings()
							}

							// 编辑按钮
							editBtn := action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
								Size:  theme.Small,
								Title: "编辑服务器配置",
							})
							if editBtn.Clicked() {
								d.MCPManager.EditModalOpen = true
								d.MCPManager.IsNew = false
								d.MCPManager.EditingKey = serverKey
								d.MCPManager.Mode = 0
								d.MCPManager.DraftName = serverKey
								srvType := srv.Type
								if srvType == "" {
									if srv.URL != "" {
										srvType = "http"
									} else {
										srvType = "stdio"
									}
								}
								d.MCPManager.DraftType = normalizeMCPTransportType(srvType)
								d.MCPManager.DraftURL = srv.URL
								d.MCPManager.DraftCommand = srv.Command
								d.MCPManager.DraftArgs = strings.Join(srv.Args, " ")
								var envLines []string
								for ek, ev := range srv.Env {
									envLines = append(envLines, ek+"="+ev)
								}
								sort.Strings(envLines)
								d.MCPManager.DraftEnv = strings.Join(envLines, "\n")
								var headerLines []string
								for hk, hv := range srv.Headers {
									headerLines = append(headerLines, hk+": "+hv)
								}
								sort.Strings(headerLines)
								d.MCPManager.DraftHeaders = strings.Join(headerLines, "\n")
								d.MCPManager.DraftTimeoutMS = srv.TimeoutMS
								if d.MCPManager.DraftTimeoutMS <= 0 {
									d.MCPManager.DraftTimeoutMS = 30000
								}
								d.MCPManager.DraftTimeoutStr = strconv.Itoa(d.MCPManager.DraftTimeoutMS)
								d.MCPManager.DraftProtocolVersion = srv.ProtocolVersion
								if d.MCPManager.DraftProtocolVersion == "" {
									d.MCPManager.DraftProtocolVersion = "auto"
								}
								d.MCPManager.DraftScope = srv.Scope
								if d.MCPManager.DraftScope == "" {
									d.MCPManager.DraftScope = "user"
								}
								d.MCPManager.DraftProjectID = srv.ProjectID
								d.MCPManager.DraftProjectName = srv.ProjectName
								d.MCPManager.DraftProjectPath = srv.ProjectPath
								// 旧配置只有 ProjectID：趁编辑时按项目库补齐路径，
								// 运行时只认路径，不能依赖 UI 的项目表。
								if d.MCPManager.DraftProjectPath == "" && srv.ProjectID != "" {
									if p := app.GetProject(srv.ProjectID); p != nil {
										d.MCPManager.DraftProjectPath = p.Path
									}
								}
								d.MCPManager.DraftDisabled = srv.Disabled
								d.MCPManager.DraftJSON = ""
								d.MCPManager.FormError = ""
								d.MCPManager.ShowEnvExpanded = false
								d.MCPManager.TypeMenuOpen = false
								d.MCPManager.ProtocolMenuOpen = false
								d.MCPManager.ScopeMenuOpen = false
								d.MCPManager.TestingConnection = false
								d.MCPManager.TestSuccess = false
								d.MCPManager.TestMessage = ""
							}

							// 删除按钮
							delBtn := action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
								Size:  theme.Small,
								Title: "删除服务器",
							})
							if delBtn.Clicked() {
								d.MCPManager.DeleteConfirm = serverKey
							}
						})
					})
				}
			})
	})

	// 4. 编辑/新建弹窗
	if d.MCPManager.EditModalOpen {
		app.renderMCPEditModal(c, tk)
	}

	// 5. 导入 JSON 弹窗
	if d.MCPManager.ImportModalOpen {
		app.renderMCPImportModal(c, tk)
	}

	// 6. 删除确认弹窗
	if d.MCPManager.DeleteConfirm != "" {
		app.renderMCPDeleteConfirm(c, tk)
	}

	// 7. 工具清单弹窗
	if d.MCPManager.ToolsModalServer != "" {
		app.renderMCPToolsModal(c, tk)
	}

	// 联网搜索插件的配置弹窗也可以从 MCP 页打开（与插件页共用同一份状态）。
	app.renderSearchPluginConfigModal(c, tk)
}

// renderMCPToolsModal 展示单个 server 实际暴露的工具清单（只读）。
//
// 工具名是注册给模型的 mcp__<server>__<tool> 全名，和 ToolSearch/轨迹里的名字一致，
// 用户排查「模型为什么看不到某个工具」时能直接对上号。
func (app *ChatApp) renderMCPToolsModal(c *ui.Context, tk *theme.Tokens) {
	m := &app.SettingsDraft.MCPManager
	serverName := strings.TrimSpace(m.ToolsModalServer)
	if serverName == "" {
		return
	}
	st, ok := app.mcpStatusFor(serverName)
	if !ok {
		m.ToolsModalServer = ""
		return
	}

	open := true
	appModal(c, &open, 560, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					display.Text(c, "MCP 工具", display.TextProps{FontSize: FontTitle, Strong: true})
					display.Text(c, fmt.Sprintf("%s · %d 个工具", serverName, st.ToolCount), display.TextProps{
						FontSize: FontSmall, Type: display.TextSecondary,
					})
				})
				closeBtn := iconButton(c, lucide.X(), iconButtonProps{
					Label: "关闭工具清单", Tip: "关闭", Size: iconBtnSmall,
				})
				if closeBtn.Clicked() {
					open = false
				}
			})

			display.Text(c, "以下是注册给模型的工具全名（mcp__<server>__<tool>）：", display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
			layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, toolName := range st.Tools {
						display.Text(c, toolName, display.TextProps{FontSize: FontSmall, Code: true, Rows: 1})
					}
				})
			}).MaxHeight(420)

			ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
				if action.Button(c, "关闭", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					open = false
				}
			})
		})
	})
	if !open {
		m.ToolsModalServer = ""
	}
}

// renderMCPScopeSelector 渲染弹窗右上角的作用域下拉选择（对齐原版图 4，无 emoji，支持选择具体项目）
func (app *ChatApp) renderMCPScopeSelector(c *ui.Context, tk *theme.Tokens, m *MCPManagerState) {
	scopeLabel := "本机 · 用户"
	scopeIcon := lucide.Monitor
	if m.DraftScope == "workspace" {
		scopeIcon = lucide.Folder
		if m.DraftProjectName != "" {
			scopeLabel = "本机 · " + m.DraftProjectName
		} else {
			scopeLabel = "工作区 · 项目"
		}
	}

	ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Text(c, "作用域", display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

		scopeBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: action.Filled, Size: theme.Middle,
		}).Label("MCP Scope Trigger")
		scopeBtn.Children(func() {
			display.Icon(c, scopeIcon(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, scopeLabel, display.TextProps{FontSize: FontSmall})
			chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
			if m.ScopeMenuOpen {
				chevron.Rotate(180)
			}
		})
		if scopeBtn.Clicked() {
			m.ScopeMenuOpen = !m.ScopeMenuOpen
			if !m.ScopeMenuOpen {
				m.ProjectSubmenuOpen = false
			}
		}

		ui.PopoverBase(c, scopeBtn, &m.ScopeMenuOpen, func(panel ui.Element) {
			panel.AttachTo(scopeBtn, ui.AnchorBottomEnd, ui.AnchorTopEnd).
				Margin(6, 0, 0, 0).AttachedOrigin()
			styleSettingsPopover(panel, tk, settingsPopoverStyle{})

			panel.Children(func() {
				ui.Row(c).Gap(0).Children(func() {
					// 左列：主菜单（本机标签、用户、项目）
					ui.Column(c).Width(150).Gap(2).Children(func() {
						display.Text(c, "本机", display.TextProps{
							Type:     display.TextSecondary,
							FontSize: FontCaption,
						}).Padding(4, 8)

						// 用户
						isUser := m.DraftScope == "user" || m.DraftScope == ""
						userRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
							Variant: action.Text, Size: theme.Middle,
						}).Justify(ui.SpaceBetween).Label("MCP Scope: User")
						if isUser {
							userRow.Background(tk.FillTertiary)
						}
						userRow.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								display.Icon(c, lucide.User(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
								display.Text(c, "用户", display.TextProps{FontSize: FontSmall})
							})
							if isUser {
								display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
							}
						})
						if userRow.Clicked() {
							m.DraftScope = "user"
							m.DraftProjectID = ""
							m.DraftProjectName = ""
							m.DraftProjectPath = ""
							m.ScopeMenuOpen = false
							m.ProjectSubmenuOpen = false
						}

						// 项目
						isProjectActive := m.DraftScope == "workspace" || m.ProjectSubmenuOpen
						projCount := len(app.Projects)
						projRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
							Variant: action.Text, Size: theme.Middle,
						}).Justify(ui.SpaceBetween).Label("MCP Scope: Project")
						if isProjectActive {
							projRow.Background(tk.FillTertiary)
						}
						projRow.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
								display.Text(c, "项目", display.TextProps{FontSize: FontSmall})
							})
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								display.Text(c, fmt.Sprintf("%d", projCount), display.TextProps{
									Type:     display.TextSecondary,
									FontSize: FontSmall,
								})
								display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
							})
						})
						if projRow.Clicked() || projRow.Hovered() {
							m.ProjectSubmenuOpen = true
						}
					})

					// 右列：项目二级菜单
					if m.ProjectSubmenuOpen {
						ui.Box(c).Width(1).FillHeight().Background(tk.FillSecondary).Margin(0, 4)
						ui.Column(c).Width(210).Gap(6).Padding(4).Children(func() {
							field.Input(c, &m.ProjectSearchQuery, field.InputProps{
								Variant:     field.InputFilled,
								Size:        theme.Small,
								Placeholder: "搜索项目",
								Prefix:      lucide.Search(),
							}).Label("搜索项目")

							layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									matchCount := 0
									for _, p := range app.Projects {
										project := p
										if m.ProjectSearchQuery != "" && !strings.Contains(strings.ToLower(project.Name), strings.ToLower(m.ProjectSearchQuery)) {
											continue
										}
										matchCount++
										isCur := m.DraftProjectID == project.ID
										pRow := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
											Variant: action.Text, Size: theme.Middle,
										}).Justify(ui.SpaceBetween).Label("Project:" + project.Name)
										if isCur {
											pRow.Background(tk.FillTertiary)
										}
										pRow.Children(func() {
											ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
												display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
												display.Text(c, project.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
											})
											if isCur {
												display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
											}
										})
										if pRow.Clicked() {
											m.DraftScope = "workspace"
											m.DraftProjectID = project.ID
											m.DraftProjectName = project.Name
											m.DraftProjectPath = project.Path
											m.ScopeMenuOpen = false
											m.ProjectSubmenuOpen = false
										}
									}
									if matchCount == 0 {
										ui.Row(c).Padding(8, 6).Children(func() {
											display.Text(c, "未找到匹配项目", display.TextProps{
												Type: display.TextSecondary, FontSize: FontSmall,
											})
										})
									}
								})
							}).MaxHeight(220)
						})
					}
				})
			})
		})
	})
}

// parseMCPEnvDraft 兼容 JSON 对象与 KEY=VALUE 多行文本两种环境变量输入。
func parseMCPEnvDraft(raw string) map[string]string {
	envMap := make(map[string]string)
	if strings.TrimSpace(raw) == "" {
		return envMap
	}
	var em map[string]string
	if err := json.Unmarshal([]byte(raw), &em); err == nil && len(em) > 0 {
		return em
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			key := strings.TrimSpace(parts[0])
			if key != "" {
				envMap[key] = strings.TrimSpace(parts[1])
			}
		}
	}
	return envMap
}

// parseMCPHeadersDraft 兼容 JSON 对象与 KEY: VALUE 多行文本两种请求头输入。
//
// 测试连接与保存必须共用这份解析，否则会出现“保存成功但测试失败”的链路分叉。
func parseMCPHeadersDraft(raw string) (map[string]string, error) {
	headersMap := make(map[string]string)
	if strings.TrimSpace(raw) == "" {
		return headersMap, nil
	}
	var hm map[string]string
	if err := json.Unmarshal([]byte(raw), &hm); err == nil {
		for key, value := range hm {
			key = strings.TrimSpace(key)
			if key != "" {
				headersMap[key] = strings.TrimSpace(value)
			}
		}
		return headersMap, nil
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("第 %q 行缺少冒号", line)
		}
		key := strings.TrimSpace(parts[0])
		if key == "" {
			return nil, fmt.Errorf("请求头名称不能为空")
		}
		headersMap[key] = strings.TrimSpace(parts[1])
	}
	return headersMap, nil
}

// defaultMCPTimeoutMS 与 internal/agent 的 defaultMCPTimeout 保持一致。
const defaultMCPTimeoutMS = 30000

// parseMCPTimeoutMS 把输入框里的超时字符串收敛为毫秒数。
// 保存与测试连接必须共用这份解析，否则会出现「输入了新超时但测试仍用旧值」的分叉。
func parseMCPTimeoutMS(raw string) int {
	if t, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && t > 0 {
		return t
	}
	return defaultMCPTimeoutMS
}

// executeMCPTestConnection 执行 MCP 连通性测试
func (app *ChatApp) executeMCPTestConnection(m *MCPManagerState) {
	m.TestingConnection = true
	m.TestMessage = ""
	m.TestSuccess = false

	transport := normalizeMCPTransportType(m.DraftType)
	cmd := strings.TrimSpace(m.DraftCommand)
	args := strings.Fields(m.DraftArgs)
	envMap := parseMCPEnvDraft(m.DraftEnv)
	headersMap, err := parseMCPHeadersDraft(m.DraftHeaders)
	if err != nil {
		m.TestingConnection = false
		m.TestSuccess = false
		m.TestMessage = "请求头格式不合法: " + err.Error()
		return
	}
	endpointURL := strings.TrimSpace(m.DraftURL)
	timeoutMS := parseMCPTimeoutMS(m.DraftTimeoutStr)
	m.DraftTimeoutMS = timeoutMS

	// 连接测试在后台协程执行，UI 状态必须切回主线程写（MyGo 铁律 5）。
	// 测试用例没有 Dispatcher 时退化为同步执行，保持无头可测。
	protocolVersion := m.DraftProtocolVersion
	dispatch := app.Dispatcher
	if dispatch == nil {
		dispatch = func(fn func()) { fn() }
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMS)*time.Millisecond)
		defer cancel()

		tools, err := mcp.TestConnection(ctx, mcp.TestOptions{
			Transport:       transport,
			Command:         cmd,
			Args:            args,
			Env:             envMap,
			Headers:         headersMap,
			Endpoint:        endpointURL,
			Timeout:         time.Duration(timeoutMS) * time.Millisecond,
			ProtocolVersion: protocolVersion,
		})
		dispatch(func() {
			m.TestingConnection = false
			if err != nil {
				m.TestSuccess = false
				m.TestMessage = fmt.Sprintf("连接测试失败: %v", err)
				return
			}
			m.TestSuccess = true
			if len(tools) > 0 {
				m.TestMessage = fmt.Sprintf("连接成功！已发现工具: %s", strings.Join(tools, ", "))
			} else {
				m.TestMessage = "连接成功！初始化握手通过（服务未暴露具体工具）"
			}
		})
	}()
}

// renderMCPEditModal 新建/编辑 MCP 服务器弹窗
func (app *ChatApp) renderMCPEditModal(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	m := &d.MCPManager

	title := "编辑 MCP 服务器"
	desc := "修改当前 MCP 配置，保存后返回列表。"
	if m.IsNew {
		title = "新建 MCP 服务器"
		desc = "填写新的 MCP 配置，保存后返回列表。"
	}

	// 统一采用与原版图二一致的居中弹窗：清爽大气、无多余内嵌卡片嵌套
	appModal(c, &m.EditModalOpen, 560, func() {
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			// 1. 顶部标题栏：左侧主副标题，右侧 [表单] [JSON] 切换胶囊
			ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(16).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})
					display.Text(c, desc, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				})

				// 模式切换：表单 / JSON
				prevMode := m.Mode
				action.Segmented(c, &m.Mode, []string{"表单", "JSON"},
					action.SegmentedProps{Size: theme.Small})
				if m.Mode != prevMode {
					switch m.Mode {
					case 0:
						if strings.TrimSpace(m.DraftJSON) != "" {
							if err := jsonToForm(m.DraftJSON, m); err != nil {
								m.Mode = prevMode
								m.FormError = fmt.Sprintf("JSON 解析失败: %v", err)
							}
						}
					case 1:
						m.DraftJSON = formToJSON(m)
					}
					if m.Mode != prevMode {
						m.FormError = ""
					}
				}
			})

			if m.FormError != "" {
				feedback.Alert(c, "无法保存 MCP 服务器", feedback.AlertProps{
					Type:        feedback.Error,
					Variant:     feedback.Soft,
					Description: m.FormError,
					Selectable:  true,
				})
			}

			// 2. 表单主体或 JSON 编辑器（直接平铺于弹窗底色，对齐原版图二）
			if m.Mode == 1 {
				// ---------------- JSON 模式 ----------------
				ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
					app.renderMCPScopeSelector(c, tk, m)
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					display.Text(c, "完整配置 (JSON)", display.TextProps{FontSize: FontSmall, Strong: true})
					field.TextArea(c, &m.DraftJSON, field.TextAreaProps{
						MinRows:     11,
						MaxRows:     16,
						Placeholder: "{\n  \"my-mcp-server\": {\n    \"type\": \"http\",\n    \"url\": \"https://mcp.example.com/mcp\"\n  }\n}",
					})
					display.Text(c, "支持直接粘贴 {\"server-name\": {...}} 或 {\"mcpServers\": {\"server-name\": {...}}}。",
						display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				})
			} else {
				// ---------------- 表单模式（对齐原版图二） ----------------
				// 第一行：服务器标识名 (ID) + 右侧作用域选择器
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						display.Text(c, "服务器标识名 (ID)", display.TextProps{FontSize: FontSmall, Strong: true})
						app.renderMCPScopeSelector(c, tk, m)
					})
					if m.IsNew {
						field.Input(c, &m.DraftName, field.InputProps{
							Placeholder: "例如: filesystem, sqlite, github",
							Size:        formFieldSize,
						})
					} else {
						ui.Row(c).Height(34).Padding(0, 10).Radius(tk.BorderRadiusSM).
							Background(tk.FillTertiary).AlignItems(ui.Center).Children(func() {
							display.Text(c, m.DraftName, display.TextProps{
								FontSize: FontBody, Type: display.TextSecondary,
							})
						})
					}
				})

				// 传输类型：显式三选一，避免 HTTP MCP 只能通过 JSON 模式创建。
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					display.Text(c, "传输类型", display.TextProps{FontSize: FontSmall, Strong: true})
					current := strings.ToLower(strings.TrimSpace(m.DraftType))
					if current == "" {
						current = "stdio"
					}
					transportLabels := make([]string, len(mcpTransportOptions))
					transportSelected := 0
					for i, option := range mcpTransportOptions {
						transportLabels[i] = option.Label
						if option.ID == current {
							transportSelected = i
						}
					}
					action.Segmented(c, &transportSelected, transportLabels,
						action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
					if transportSelected >= 0 && transportSelected < len(mcpTransportOptions) {
						if next := mcpTransportOptions[transportSelected].ID; next != current {
							m.DraftType = next
							m.FormError = ""
							m.TestMessage = ""
							m.TestSuccess = false
						}
					}
					display.Text(c, mcpTransportHint(current), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})

				// 第二行：传输类型切换（若非 stdio 展开 URL）
				if m.DraftType == "http" || m.DraftType == "sse" {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						display.Text(c, "URL 端点", display.TextProps{FontSize: FontSmall, Strong: true})
						field.Input(c, &m.DraftURL, field.InputProps{
							Placeholder: "https://mcp.example.com/mcp",
							Size:        formFieldSize,
						})
					})
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						display.Text(c, "请求头 (每行一个 KEY: VALUE, 可选)", display.TextProps{FontSize: FontSmall, Strong: true})
						field.TextArea(c, &m.DraftHeaders, field.TextAreaProps{
							MinRows:     2,
							MaxRows:     4,
							Placeholder: "Authorization: Bearer your-token\nX-Custom-Header: value",
						})
					})
				} else {
					// stdio: 启动命令 (Command)
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						display.Text(c, "启动命令 (Command)", display.TextProps{FontSize: FontSmall, Strong: true})
						field.Input(c, &m.DraftCommand, field.InputProps{
							Placeholder: "例如: npx, uvx, docker, /usr/local/bin/my-mcp",
							Size:        formFieldSize,
						})
					})

					// stdio: 运行参数 (Arguments, 空格分隔)
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						display.Text(c, "运行参数 (Arguments, 空格分隔)", display.TextProps{FontSize: FontSmall, Strong: true})
						field.Input(c, &m.DraftArgs, field.InputProps{
							Placeholder: "例如: -y @modelcontextprotocol/server-filesystem /path/to/dir",
							Size:        formFieldSize,
						})
					})

					// stdio: 环境变量 (每行一个 KEY=VALUE, 可选)
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						display.Text(c, "环境变量 (每行一个 KEY=VALUE, 可选)", display.TextProps{FontSize: FontSmall, Strong: true})
						field.TextArea(c, &m.DraftEnv, field.TextAreaProps{
							MinRows:     2,
							MaxRows:     4,
							Placeholder: "GITHUB_TOKEN=ghp_xxx\nDEBUG=true",
						})
					})
				}

				// 超时时间：stdio 用于子进程启动与握手，HTTP/SSE 用于建链与单次请求。
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					display.Text(c, "超时时间 (毫秒)", display.TextProps{FontSize: FontSmall, Strong: true})
					field.Input(c, &m.DraftTimeoutStr, field.InputProps{
						Placeholder: "默认 30000",
						Size:        formFieldSize,
					})
					display.Text(c, "默认 30000ms；网络较慢或远程服务启动较久时可调高。", display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})

				// 协议版本：仅远程传输需要，stdio 不参与协商。
				if m.DraftType == "http" || m.DraftType == "sse" {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						display.Text(c, "MCP 协议版本", display.TextProps{FontSize: FontSmall, Strong: true})
						currentVersion := strings.TrimSpace(m.DraftProtocolVersion)
						if currentVersion == "" {
							currentVersion = "auto"
						}
						protocolLabels := make([]string, len(mcpProtocolOptions))
						protocolSelected := 0
						for i, option := range mcpProtocolOptions {
							protocolLabels[i] = option.Label
							if option.ID == currentVersion {
								protocolSelected = i
							}
						}
						action.Segmented(c, &protocolSelected, protocolLabels,
							action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
						if protocolSelected >= 0 && protocolSelected < len(mcpProtocolOptions) {
							if next := mcpProtocolOptions[protocolSelected].ID; next != currentVersion {
								m.DraftProtocolVersion = next
								m.FormError = ""
							}
						}
						display.Text(c, "自动协商会使用 2024-11-05；服务端要求固定版本时再手动选择。", display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary,
						})
					})
				}

				// 启用该服务器 Switch
				ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(2, 0).Children(func() {
					enabled := !m.DraftDisabled
					sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small}).
						Label("切换启用状态")
					if sw.Changed() {
						m.DraftDisabled = !enabled
					}
					display.Text(c, "启用该服务器", display.TextProps{FontSize: FontSmall, Strong: true})
				})
			}

			// 3. 测试状态反馈横幅
			if m.TestingConnection {
				feedback.Alert(c, "正在测试连接", feedback.AlertProps{
					Type:        feedback.Info,
					Variant:     feedback.Soft,
					Description: "正在启动子进程并握手探测工具列表…",
				})
			} else if m.TestMessage != "" {
				alertType := feedback.Success
				title := "连接测试成功"
				if !m.TestSuccess {
					alertType = feedback.Error
					title = "连接测试失败"
				}
				feedback.Alert(c, title, feedback.AlertProps{
					Type:        alertType,
					Variant:     feedback.Soft,
					Description: m.TestMessage,
					Selectable:  true,
				})
			}

			// 4. 底部操作栏：左侧删除按钮（编辑模式）与测试连接，右侧清晰并排的取消与保存（对齐原版图二）
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(16, 0, 0, 0).Children(func() {
				// 左侧操作组：删除（编辑模式）+ 测试连接
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					if !m.IsNew && m.EditingKey != "" {
						delBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
							Variant: action.Text, Size: theme.Middle,
						}).Label("Delete In Edit Modal")
						delBtn.Children(func() {
							display.Icon(c, lucide.Trash2(), display.IconProps{Size: display.IconSmall}).
								TextColor(tk.ErrorText)
							display.Text(c, "删除", display.TextProps{
								FontSize: FontSmall, Type: display.TextDanger,
							})
						})
						if delBtn.Clicked() {
							m.DeleteConfirm = m.EditingKey
							m.EditModalOpen = false
						}
					}

					// 【⚡ 测试连接】按钮
					testBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
						Variant: action.Filled, Size: theme.Middle,
					}).Label("Test Connection")
					testBtn.Children(func() {
						iconFn := lucide.Zap
						if m.TestingConnection {
							iconFn = lucide.Loader2
						}
						display.Icon(c, iconFn(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.Primary)
						testLabel := "测试连接"
						if m.TestingConnection {
							testLabel = "测试中..."
						}
						display.Text(c, testLabel, display.TextProps{FontSize: FontSmall, Strong: true})
					})
					if testBtn.Clicked() && !m.TestingConnection {
						app.executeMCPTestConnection(m)
					}
				})

				// 右侧操作组：取消 与 保存 明确并排，间距 12px
				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					cancelBtn := action.Button(c, "取消", action.ButtonProps{
						Variant: action.Filled, Size: theme.Middle,
					}).Label("Cancel MCP Edit")
					if cancelBtn.Clicked() {
						m.EditModalOpen = false
						m.TestingConnection = false
						m.TestMessage = ""
					}

					if action.Button(c, "保存", action.ButtonProps{
						Variant: action.Primary, Size: theme.Middle,
					}).Label("Save MCP").Clicked() {
						if m.Mode == 1 {
							// JSON 模式：先解析并同步到表单字段
							if err := jsonToForm(m.DraftJSON, m); err != nil {
								m.FormError = fmt.Sprintf("保存失败: %v", err)
								return
							}
						}

						name := strings.TrimSpace(m.DraftName)
						if name == "" {
							m.FormError = "服务器名称不能为空"
							return
						}
						if m.IsNew {
							if _, exists := d.MCPServers[name]; exists {
								m.FormError = fmt.Sprintf("已存在同名服务器 %q", name)
								return
							}
						}

						srvType := normalizeMCPTransportType(m.DraftType)
						cmd := strings.TrimSpace(m.DraftCommand)
						if srvType == "stdio" && cmd == "" {
							m.FormError = "stdio 传输类型下启动命令不能为空"
							return
						}
						if (srvType == "http" || srvType == "sse") && strings.TrimSpace(m.DraftURL) == "" {
							m.FormError = "HTTP/SSE 传输类型下 URL 不能为空"
							return
						}

						timeoutMS := parseMCPTimeoutMS(m.DraftTimeoutStr)
						m.DraftTimeoutMS = timeoutMS

						// 解析 Args
						var args []string
						for _, a := range strings.Fields(m.DraftArgs) {
							if a != "" {
								args = append(args, a)
							}
						}

						// 解析 Env / Headers（与“测试连接”共用同一份解析）
						envMap := parseMCPEnvDraft(m.DraftEnv)
						headersMap, err := parseMCPHeadersDraft(m.DraftHeaders)
						if err != nil {
							m.FormError = "请求头格式不合法: " + err.Error()
							return
						}

						// 作用域归一：user 不保留项目绑定；workspace 必须落 ProjectPath，
						// 运行时只认路径（不能依赖 UI 的项目库）。
						scope := m.DraftScope
						projectID, projectName, projectPath := "", "", ""
						if scope == "workspace" {
							projectID = m.DraftProjectID
							projectName = m.DraftProjectName
							projectPath = strings.TrimSpace(m.DraftProjectPath)
							if projectPath == "" && projectID != "" {
								if p := app.GetProject(projectID); p != nil {
									projectPath = p.Path
								}
							}
						}
						d.MCPServers[name] = config.MCPServerConfig{
							Type:            srvType,
							URL:             strings.TrimSpace(m.DraftURL),
							Command:         cmd,
							Args:            args,
							Env:             envMap,
							Headers:         headersMap,
							TimeoutMS:       timeoutMS,
							ProtocolVersion: m.DraftProtocolVersion,
							Scope:           scope,
							ProjectID:       projectID,
							ProjectName:     projectName,
							ProjectPath:     projectPath,
							Disabled:        m.DraftDisabled,
						}
						app.SaveSettings()
						m.EditModalOpen = false
						m.TestingConnection = false
						m.TestMessage = ""
						app.toast(feedback.ToastSuccess, "MCP 服务器已保存", fmt.Sprintf("已成功保存 %s 配置", name))
					}
				})
			})
		})
	})
}

// formToJSON 将当前表单草稿格式化为标准 JSON 配置文本
func formToJSON(m *MCPManagerState) string {
	srvName := strings.TrimSpace(m.DraftName)
	if srvName == "" {
		srvName = "my-mcp-server"
	}

	cfg := make(map[string]interface{})
	if m.DraftType == "http" || m.DraftType == "sse" {
		cfg["type"] = m.DraftType
		cfg["url"] = m.DraftURL
		if strings.TrimSpace(m.DraftHeaders) != "" {
			var hm map[string]string
			if err := json.Unmarshal([]byte(m.DraftHeaders), &hm); err == nil && len(hm) > 0 {
				cfg["headers"] = hm
			} else {
				parsed := make(map[string]string)
				for _, line := range strings.Split(m.DraftHeaders, "\n") {
					line = strings.TrimSpace(line)
					if line == "" || strings.HasPrefix(line, "#") {
						continue
					}
					parts := strings.SplitN(line, ":", 2)
					if len(parts) == 2 {
						parsed[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
					}
				}
				if len(parsed) > 0 {
					cfg["headers"] = parsed
				}
			}
		}
	} else {
		cfg["type"] = "stdio"
		cfg["command"] = m.DraftCommand
		var args []string
		for _, a := range strings.Fields(m.DraftArgs) {
			if a != "" {
				args = append(args, a)
			}
		}
		if len(args) > 0 {
			cfg["args"] = args
		}
		if strings.TrimSpace(m.DraftEnv) != "" {
			var em map[string]string
			if err := json.Unmarshal([]byte(m.DraftEnv), &em); err == nil && len(em) > 0 {
				cfg["env"] = em
			} else {
				parsed := make(map[string]string)
				for _, line := range strings.Split(m.DraftEnv, "\n") {
					line = strings.TrimSpace(line)
					if line == "" || strings.HasPrefix(line, "#") {
						continue
					}
					parts := strings.SplitN(line, "=", 2)
					if len(parts) == 2 {
						parsed[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
					}
				}
				if len(parsed) > 0 {
					cfg["env"] = parsed
				}
			}
		}
	}

	timeout := parseMCPTimeoutMS(m.DraftTimeoutStr)
	if timeout != defaultMCPTimeoutMS {
		cfg["timeoutMs"] = timeout
	}
	if m.DraftProtocolVersion != "" && m.DraftProtocolVersion != "auto" {
		cfg["protocolVersion"] = m.DraftProtocolVersion
	}
	if m.DraftDisabled {
		cfg["disabled"] = true
	}
	if m.DraftScope == "workspace" {
		cfg["scope"] = "workspace"
		if m.DraftProjectID != "" {
			cfg["projectId"] = m.DraftProjectID
		}
		if m.DraftProjectName != "" {
			cfg["projectName"] = m.DraftProjectName
		}
		if m.DraftProjectPath != "" {
			cfg["projectPath"] = m.DraftProjectPath
		}
	}

	root := map[string]interface{}{
		srvName: cfg,
	}
	bs, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(bs)
}

// jsonToForm 解析标准 MCP JSON 配置并回填至表单草稿中
func jsonToForm(raw string, m *MCPManagerState) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("JSON 配置不能为空")
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return fmt.Errorf("JSON 解析失败: %v", err)
	}

	// 支持外层包裹 {"mcpServers": { ... }}
	if inner, ok := root["mcpServers"]; ok {
		var sub map[string]json.RawMessage
		if err := json.Unmarshal(inner, &sub); err == nil && len(sub) > 0 {
			root = sub
		}
	}

	if len(root) == 0 {
		return fmt.Errorf("未找到有效的 MCP 服务器配置对象")
	}

	var srvName string
	var srvRaw json.RawMessage
	for k, v := range root {
		srvName = k
		srvRaw = v
		break
	}

	var srv config.MCPServerConfig
	if err := json.Unmarshal(srvRaw, &srv); err != nil {
		return fmt.Errorf("配置字段格式不合法: %v", err)
	}

	m.DraftName = srvName
	srvType := srv.Type
	if srvType == "" {
		if srv.URL != "" {
			srvType = "http"
		} else {
			srvType = "stdio"
		}
	}
	m.DraftType = normalizeMCPTransportType(srvType)
	m.DraftURL = srv.URL
	m.DraftCommand = srv.Command
	m.DraftArgs = strings.Join(srv.Args, " ")
	m.DraftDisabled = srv.Disabled
	m.DraftTimeoutMS = srv.TimeoutMS
	if m.DraftTimeoutMS <= 0 {
		m.DraftTimeoutMS = 30000
	}
	m.DraftTimeoutStr = strconv.Itoa(m.DraftTimeoutMS)
	m.DraftProtocolVersion = srv.ProtocolVersion
	if m.DraftProtocolVersion == "" {
		m.DraftProtocolVersion = "auto"
	}
	m.DraftScope = srv.Scope
	if m.DraftScope == "" {
		m.DraftScope = "user"
	}
	m.DraftProjectID = srv.ProjectID
	m.DraftProjectName = srv.ProjectName
	m.DraftProjectPath = srv.ProjectPath

	// 回填环境变量
	if len(srv.Env) > 0 {
		var lines []string
		for k, v := range srv.Env {
			lines = append(lines, k+"="+v)
		}
		sort.Strings(lines)
		m.DraftEnv = strings.Join(lines, "\n")
	} else {
		m.DraftEnv = ""
	}

	// 回填请求头
	if len(srv.Headers) > 0 {
		var lines []string
		for k, v := range srv.Headers {
			lines = append(lines, k+": "+v)
		}
		sort.Strings(lines)
		m.DraftHeaders = strings.Join(lines, "\n")
	} else {
		m.DraftHeaders = ""
	}

	return nil
}

// renderMCPImportModal 导入 JSON 配置弹窗
func (app *ChatApp) renderMCPImportModal(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	m := &d.MCPManager

	appModal(c, &m.ImportModalOpen, 520, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			display.Text(c, "导入 MCP JSON 配置", display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, "粘贴标准 Claude / Cursor / Codex 风格的 MCP JSON 配置，导入后将合并至现有服务器中：",
				display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

			if m.ImportError != "" {
				feedback.Alert(c, "无法导入 MCP 配置", feedback.AlertProps{
					Type:        feedback.Error,
					Variant:     feedback.Soft,
					Description: m.ImportError,
					Selectable:  true,
				})
			}

			field.TextArea(c, &m.ImportJSON, field.TextAreaProps{
				MinRows: 6,
				MaxRows: 12,
				Placeholder: `{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/path"]
    }
  }
}`,
			})

			layout.Divider(c, layout.DividerProps{})

			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				cancelBtn := action.Button(c, "取消", action.ButtonProps{
					Variant: action.Filled, Size: theme.Middle,
				}).Label("Cancel Import")
				if cancelBtn.Clicked() {
					m.ImportModalOpen = false
				}

				if action.Button(c, "导入并保存", action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Label("Do Import").Clicked() {
					raw := strings.TrimSpace(m.ImportJSON)
					if raw == "" {
						m.ImportError = "请粘贴 JSON 配置"
						return
					}

					imported := make(map[string]config.MCPServerConfig)
					// 先尝试解析带包装的 {"mcpServers": { ... }}
					var wrapper struct {
						MCPServers map[string]config.MCPServerConfig `json:"mcpServers"`
					}
					if err := json.Unmarshal([]byte(raw), &wrapper); err == nil && len(wrapper.MCPServers) > 0 {
						imported = wrapper.MCPServers
					} else {
						// 尝试直接解析 map[string]MCPServerConfig
						if err := json.Unmarshal([]byte(raw), &imported); err != nil {
							m.ImportError = fmt.Sprintf("解析 JSON 失败: %v", err)
							return
						}
					}

					if len(imported) == 0 {
						m.ImportError = "未找到有效的 MCP 服务器配置"
						return
					}

					for k, v := range imported {
						d.MCPServers[k] = v
					}
					app.SaveSettings()
					m.ImportModalOpen = false
					app.toast(feedback.ToastSuccess, "MCP 配置导入成功", fmt.Sprintf("成功导入并合并 %d 个 MCP 服务器", len(imported)))
				}
			})
		})
	})
}

// renderMCPDeleteConfirm 删除确认弹窗
func (app *ChatApp) renderMCPDeleteConfirm(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	m := &d.MCPManager
	target := m.DeleteConfirm

	open := target != ""
	appConfirm(c, &open, 400, appConfirmProps{
		Title:        "确认删除 MCP 服务器",
		Description:  fmt.Sprintf("确定要移除 %q 吗？此操作将从配置中删除该服务器定义。", target),
		ConfirmLabel: "确认删除",
		Danger:       true,
		OnConfirm: func() {
			delete(d.MCPServers, target)
			app.SaveSettings()
			app.toast(feedback.ToastSuccess, "已删除 MCP 服务器", fmt.Sprintf("已成功移除 %s", target))
		},
	})
	if !open {
		m.DeleteConfirm = ""
	}
}
