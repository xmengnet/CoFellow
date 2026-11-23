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

	"zcode-go/internal/config"
	"zcode-go/internal/tools/mcp"
)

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

	app.settingsScrollBody(c, func() {
		// 1. 页面标题与简述
		settingsPageIntro(c, "MCP 服务器",
			"通过标准 Model Context Protocol 扩展外部工具：支持本地 stdio、Streamable HTTP 与 legacy SSE。")

		// 2. 联网搜索来源与搜索行为：凭证、优先级、MCP 兜底统一在这里配置。
		app.renderWebSearchProviderList(c, tk, d)
		app.renderWebSearchBehaviorCard(c, tk, d)

		// 2. 顶部快捷操作栏：搜索 + 新增 + JSON 导入
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				field.Input(c, &d.MCPManager.SearchQuery, field.InputProps{
					Placeholder: "搜索 MCP 服务器名称或命令...",
					Size:        formFieldSize,
				})
			})

			addBtn := ui.ButtonBase(c).Height(32).Padding(0, 12).Radius(tk.BorderRadius).
				Background(tk.Primary).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label("Add MCP Server")
			addBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Plus(), display.IconProps{Size: 14}).TextColor(tk.PrimaryForeground)
					display.Text(c, "添加服务器", display.TextProps{
						FontSize: FontBody, Strong: true,
					}).TextColor(tk.PrimaryForeground)
				})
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
				d.MCPManager.DraftDisabled = false
				d.MCPManager.DraftJSON = ""
				d.MCPManager.FormError = ""
				d.MCPManager.ShowEnvExpanded = false
				d.MCPManager.TypeMenuOpen = false
				d.MCPManager.ProtocolMenuOpen = false
				d.MCPManager.ScopeMenuOpen = false
			}

			importBtn := ui.ButtonBase(c).Height(32).Padding(0, 12).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
				AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("Import MCP JSON")
			if importBtn.Hovered() {
				importBtn.Background(tk.FillSecondary)
			}
			importBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.FileJson(), display.IconProps{Size: 14}).TextColor(tk.Text)
					display.Text(c, "导入 JSON", display.TextProps{FontSize: FontBody})
				})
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
					ui.Row(c).FillWidth().MinHeight(80).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Text(c, "暂无配置的 MCP 服务器（点击上方「添加服务器」或「导入 JSON」创建）", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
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
								if srv.Disabled {
									display.Tag(c, "已停用", display.TagProps{Size: theme.Small, Color: display.TagGray})
								} else {
									display.Tag(c, "运行中", display.TagProps{Size: theme.Small, Color: display.TagGreen})
								}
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
						})

						// 操作列：启停开关 + 编辑按钮 + 删除按钮
						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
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

		scopeBtn := ui.ButtonBase(c).Height(28).Radius(14).Padding(0, 10).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary).
			AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("MCP Scope Trigger")
		if scopeBtn.Hovered() || m.ScopeMenuOpen {
			scopeBtn.Background(tk.FillSecondary)
		}
		scopeBtn.Children(func() {
			display.Icon(c, scopeIcon(), display.IconProps{Size: 13}).TextColor(tk.TextSecondary)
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
				Margin(6, 0, 0, 0).AttachedOrigin().
				Radius(tk.BorderRadiusLG).Background(tk.BgElevated).
				Border(1, tk.BorderSecondary).Padding(6)
			tk.Elevate(panel, theme.BoxShadowSecondary)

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
						userRow := ui.ButtonBase(c).Height(32).Radius(tk.BorderRadiusSM).Padding(0, 8).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("MCP Scope: User")
						if isUser {
							userRow.Background(tk.FillTertiary)
						} else if userRow.Hovered() {
							userRow.Background(tk.FillQuaternary)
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
							m.ScopeMenuOpen = false
							m.ProjectSubmenuOpen = false
						}

						// 项目
						isProjectActive := m.DraftScope == "workspace" || m.ProjectSubmenuOpen
						projCount := len(app.Projects)
						projRow := ui.ButtonBase(c).Height(32).Radius(tk.BorderRadiusSM).Padding(0, 8).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("MCP Scope: Project")
						if isProjectActive {
							projRow.Background(tk.FillTertiary)
						} else if projRow.Hovered() {
							projRow.Background(tk.FillQuaternary)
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

							ui.Scroll(c).Vertical().MaxHeight(220).Children(func() {
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									matchCount := 0
									for _, p := range app.Projects {
										project := p
										if m.ProjectSearchQuery != "" && !strings.Contains(strings.ToLower(project.Name), strings.ToLower(m.ProjectSearchQuery)) {
											continue
										}
										matchCount++
										isCur := m.DraftProjectID == project.ID
										pRow := ui.ButtonBase(c).Height(30).Radius(tk.BorderRadiusSM).Padding(0, 8).
											AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("Project:" + project.Name)
										if isCur {
											pRow.Background(tk.FillTertiary)
										} else if pRow.Hovered() {
											pRow.Background(tk.FillQuaternary)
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
							})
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
			ProtocolVersion: m.DraftProtocolVersion,
		})
		m.TestingConnection = false
		if err != nil {
			m.TestSuccess = false
			m.TestMessage = fmt.Sprintf("连接测试失败: %v", err)
		} else {
			m.TestSuccess = true
			if len(tools) > 0 {
				m.TestMessage = fmt.Sprintf("连接成功！已发现工具: %s", strings.Join(tools, ", "))
			} else {
				m.TestMessage = "连接成功！初始化握手通过（服务未暴露具体工具）"
			}
		}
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

				// 模式切换胶囊：表单 / JSON
				ui.Row(c).Shrink(0).Height(28).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).
					Padding(2, 2).AlignItems(ui.Center).Children(func() {
					// 表单模式 Tab
					formTab := ui.ButtonBase(c).Height(24).Padding(0, 10).Radius(tk.BorderRadiusSM - 1).
						AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("MCP Form Tab")
					if m.Mode == 0 {
						formTab.Background(tk.BgElevated).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.15))
					}
					formTab.Children(func() {
						txtProps := display.TextProps{FontSize: FontSmall}
						if m.Mode == 0 {
							txtProps.Strong = true
						} else {
							txtProps.Type = display.TextSecondary
						}
						display.Text(c, "表单", txtProps)
					})
					if formTab.Clicked() && m.Mode != 0 {
						if strings.TrimSpace(m.DraftJSON) != "" {
							if err := jsonToForm(m.DraftJSON, m); err != nil {
								m.FormError = fmt.Sprintf("JSON 解析失败: %v", err)
								return
							}
						}
						m.Mode = 0
						m.FormError = ""
					}

					// JSON 模式 Tab
					jsonTab := ui.ButtonBase(c).Height(24).Padding(0, 10).Radius(tk.BorderRadiusSM - 1).
						AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("MCP JSON Tab")
					if m.Mode == 1 {
						jsonTab.Background(tk.BgElevated).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.15))
					}
					jsonTab.Children(func() {
						txtProps := display.TextProps{FontSize: FontSmall}
						if m.Mode == 1 {
							txtProps.Strong = true
						} else {
							txtProps.Type = display.TextSecondary
						}
						display.Text(c, "JSON", txtProps)
					})
					if jsonTab.Clicked() && m.Mode != 1 {
						m.DraftJSON = formToJSON(m)
						m.Mode = 1
						m.FormError = ""
					}
				})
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
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
						for _, option := range mcpTransportOptions {
							item := option
							active := current == item.ID
							chip := ui.ButtonBase(c).Height(28).Padding(0, 10).Radius(tk.BorderRadiusSM).
								Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
								AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("MCP Transport: " + item.ID)
							if active {
								chip.Background(tk.Primary).Border(1, tk.Primary)
							} else if chip.Hovered() {
								chip.Background(tk.FillSecondary)
							}
							chip.Children(func() {
								color := tk.Text
								if active {
									color = tk.PrimaryForeground
								}
								display.Text(c, item.Label, display.TextProps{
									FontSize: FontSmall, Strong: active,
								}).TextColor(color)
							})
							if chip.Clicked() && !active {
								m.DraftType = item.ID
								m.FormError = ""
								m.TestMessage = ""
								m.TestSuccess = false
							}
						}
					})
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
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
							for _, option := range mcpProtocolOptions {
								item := option
								active := currentVersion == item.ID
								chip := ui.ButtonBase(c).Height(26).Padding(0, 9).Radius(tk.BorderRadiusSM).
									Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
									AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("MCP Protocol: " + item.ID)
								if active {
									chip.Background(tk.Primary).Border(1, tk.Primary)
								} else if chip.Hovered() {
									chip.Background(tk.FillSecondary)
								}
								chip.Children(func() {
									color := tk.Text
									if active {
										color = tk.PrimaryForeground
									}
									display.Text(c, item.Label, display.TextProps{
										FontSize: FontCaption, Strong: active,
									}).TextColor(color)
								})
								if chip.Clicked() && !active {
									m.DraftProtocolVersion = item.ID
									m.FormError = ""
								}
							}
						})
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
						delBtn := ui.ButtonBase(c).Height(34).Padding(0, 8).Radius(tk.BorderRadius).
							AlignItems(ui.Center).Gap(4).Cursor(ui.CursorPointer).Label("Delete In Edit Modal")
						if delBtn.Hovered() {
							delBtn.Background(tk.ErrorFill)
						}
						delBtn.Children(func() {
							display.Icon(c, lucide.Trash2(), display.IconProps{Size: 14}).TextColor(tk.ErrorText)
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
					testBtn := ui.ButtonBase(c).Height(34).Padding(0, 12).Radius(tk.BorderRadius).
						Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
						AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("Test Connection")
					if testBtn.Hovered() && !m.TestingConnection {
						testBtn.Background(tk.FillSecondary)
					}
					testBtn.Children(func() {
						iconFn := lucide.Zap
						if m.TestingConnection {
							iconFn = lucide.Loader2
						}
						display.Icon(c, iconFn(), display.IconProps{Size: 13}).TextColor(tk.Primary)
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
					cancelBtn := ui.ButtonBase(c).Height(34).Padding(0, 18).Radius(tk.BorderRadius).
						Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).
						Cursor(ui.CursorPointer).Label("Cancel MCP Edit")
					if cancelBtn.Hovered() {
						cancelBtn.Background(tk.FillSecondary)
					}
					cancelBtn.Children(func() {
						display.Text(c, "取消", display.TextProps{FontSize: FontBody})
					})
					if cancelBtn.Clicked() {
						m.EditModalOpen = false
						m.TestingConnection = false
						m.TestMessage = ""
					}

					saveBtn := ui.ButtonBase(c).Height(34).Padding(0, 24).Radius(tk.BorderRadius).
						Background(tk.Primary).AlignItems(ui.Center).Justify(ui.Center).
						Cursor(ui.CursorPointer).Label("Save MCP")
					saveBtn.Children(func() {
						display.Text(c, "保存", display.TextProps{
							FontSize: FontBody, Strong: true,
						}).TextColor(tk.PrimaryForeground)
					})
					if saveBtn.Clicked() {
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

						d.MCPServers[name] = config.MCPServerConfig{
							Type:            srvType,
							URL:             strings.TrimSpace(m.DraftURL),
							Command:         cmd,
							Args:            args,
							Env:             envMap,
							Headers:         headersMap,
							TimeoutMS:       timeoutMS,
							ProtocolVersion: m.DraftProtocolVersion,
							Scope:           m.DraftScope,
							ProjectID:       m.DraftProjectID,
							ProjectName:     m.DraftProjectName,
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
				cancelBtn := ui.ButtonBase(c).Height(32).Padding(0, 14).Radius(tk.BorderRadius).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Cancel Import")
				cancelBtn.Children(func() {
					display.Text(c, "取消", display.TextProps{FontSize: FontBody})
				})
				if cancelBtn.Clicked() {
					m.ImportModalOpen = false
				}

				importBtn := ui.ButtonBase(c).Height(32).Padding(0, 16).Radius(tk.BorderRadius).
					Background(tk.Primary).Cursor(ui.CursorPointer).Label("Do Import")
				importBtn.Children(func() {
					display.Text(c, "导入并保存", display.TextProps{
						FontSize: FontBody, Strong: true,
					}).TextColor(tk.PrimaryForeground)
				})
				if importBtn.Clicked() {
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
