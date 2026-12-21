package ui

// buddies.go：伙伴（主助手）在桌面侧的入口。
//
// 第一版只做最小面：
//   - 侧栏「伙伴」区（头像、名字、暂停状态、最近活跃），点击打开主会话；
//   - 「+」创建伙伴（名字 + 简介）；
//   - 任务行显示「由某伙伴开启」的来源标记。
//
// 伙伴身份/技能编辑放在后续设置页，不在这里重复一套编辑器。

import (
	"context"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// ReloadBuddies 从伙伴服务重算侧栏渲染投影。
//
// 同步调用（Sqlite 单连接、几十条量级）：必须在 UI 线程或调度回 UI 线程后调用。
func (app *ChatApp) ReloadBuddies() {
	if app == nil || app.BuddyService == nil {
		return
	}
	ctx := context.Background()
	list, err := app.BuddyService.List(ctx)
	if err != nil {
		return
	}
	owners, _ := app.BuddyService.TaskOwners(ctx)
	app.mu.Lock()
	app.Buddies = list
	app.BuddyTaskOwners = owners
	app.mu.Unlock()
}

// buddyTaskOwner 返回「由哪个伙伴开启」；普通任务返回空串。
func (app *ChatApp) buddyTaskOwner(sessionID string) string {
	if app == nil || sessionID == "" {
		return ""
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.BuddyTaskOwners[sessionID]
}

// currentSessionIsBuddyCanonical 报告当前显示的会话是不是某个伙伴的主会话。
//
// 只读侧栏投影，供每帧渲染的 / 菜单过滤，不做服务层回查；
// 执行入口再用 automationIsAssistantSession 兜底（防手输/快捷键）。
func (app *ChatApp) currentSessionIsBuddyCanonical() bool {
	if app == nil || app.CurrentSession == nil {
		return false
	}
	id := app.CurrentSession.ID
	for _, p := range app.Buddies {
		if p != nil && p.CanonicalSessionID == id {
			return true
		}
	}
	return false
}

// filterBuddyCanonical 把伙伴主会话从普通任务列表里剔除。
//
// 伙伴聊天由侧栏「伙伴」区承载；同一条会话再出现在任务列表里会形成
// 两个入口、两处高亮。委派任务（buddy_task）保留在任务列表，并带来源标记。
func (app *ChatApp) filterBuddyCanonical(sessions []session.SessionMeta) []session.SessionMeta {
	app.mu.Lock()
	buddies := app.Buddies
	app.mu.Unlock()
	if len(buddies) == 0 || len(sessions) == 0 {
		return sessions
	}
	hidden := make(map[string]bool, len(buddies))
	for _, b := range buddies {
		if b != nil && b.CanonicalSessionID != "" {
			hidden[b.CanonicalSessionID] = true
		}
	}
	if len(hidden) == 0 {
		return sessions
	}
	// 每帧都会走到这里，而输入在 sessionMetasCached 的 TTL 内是同一份切片：
	// 命中缓存就不必重建 hidden map 与复制整个列表（pprof 里两分钟累计
	// 分配 460MB）。命中条件：同一底层数组（首元素指针 + 长度）且伙伴
	// 集合摘要不变——测试里传进来的临时切片自然不命中。
	var sig strings.Builder
	for _, b := range buddies {
		if b != nil && b.CanonicalSessionID != "" {
			sig.WriteString(b.CanonicalSessionID)
			sig.WriteByte(';')
		}
	}
	app.sessionMetaMu.Lock()
	if app.buddyFilterBuddies == sig.String() && app.buddyFilterIn == &sessions[0] &&
		app.buddyFilterInLen == len(sessions) && app.buddyFilterOut != nil {
		out := app.buddyFilterOut
		app.sessionMetaMu.Unlock()
		return out
	}
	app.sessionMetaMu.Unlock()

	out := make([]session.SessionMeta, 0, len(sessions))
	for _, m := range sessions {
		if hidden[m.ID] {
			continue
		}
		out = append(out, m)
	}

	app.sessionMetaMu.Lock()
	app.buddyFilterBuddies = sig.String()
	app.buddyFilterIn = &sessions[0]
	app.buddyFilterInLen = len(sessions)
	app.buddyFilterOut = out
	app.sessionMetaMu.Unlock()
	return out
}

// renderBuddySection 渲染侧栏「伙伴」区。
//
// 没有伙伴服务（Web/测试宿主）时整段不渲染，普通任务列表行为不变。
func (app *ChatApp) renderBuddySection(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	if app.BuddyService == nil {
		return
	}
	app.mu.Lock()
	buddies := append([]*buddy.Profile(nil), app.Buddies...)
	expanded := app.BuddySectionExpanded
	running := make(map[string]bool, len(buddies))
	for _, p := range buddies {
		if p != nil && p.CanonicalSessionID != "" {
			running[p.ID] = app.isSessionRunningLocked(p.CanonicalSessionID)
		}
	}
	app.mu.Unlock()

	tk := themeutil.Of(c)
	activity := make(map[string]session.SessionMeta, len(sessions))
	for _, m := range sessions {
		activity[m.ID] = m
	}

	// 分区标题：左侧箭头+标题可折叠，右侧「+」创建；两个热区互不重叠。
	// 「+」只在鼠标悬停到标题行时出现，避免常驻的操作图标把侧栏画得很吵。
	header := ui.Row(c).FillWidth().Height(28).Padding(8, 6, 2, 6).AlignItems(ui.Center).Gap(6)
	hovered := header.Hovered()
	header.Children(func() {
		toggle := ui.Row(c).Grow(1).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
		toggle.Children(func() {
			icon := lucide.ChevronDown()
			if !expanded {
				icon = lucide.ChevronRight()
			}
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
			display.Text(c, locales.BuddiesSectionTitle(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody, Strong: true,
			})
			display.Text(c, strconv.Itoa(len(buddies)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		if toggle.Clicked() {
			app.mu.Lock()
			app.BuddySectionExpanded = !app.BuddySectionExpanded
			app.mu.Unlock()
		}

		if !hovered {
			return
		}
		plus := ui.ButtonBase(c).Size(22, 22).Shrink(0).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label(locales.BuddiesNewBuddy())
		plus.Children(func() {
			display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
		})
		if plus.Hovered() {
			plus.Background(tk.FillTertiary)
		}
		if plus.Clicked() {
			app.OpenCreateBuddyModal()
		}
	})

	if !expanded {
		return
	}

	ui.Column(c).FillWidth().Padding(0, 0, 2, 8).Gap(4).Children(func() {
		if len(buddies) == 0 {
			display.Text(c, locales.BuddiesEmpty(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
			return
		}
		for _, p := range buddies {
			if p == nil {
				continue
			}
			profile := p
			meta, hasMeta := activity[profile.CanonicalSessionID]
			isRunning := running[profile.ID]
			unread := hasMeta && meta.Unread
			paused := profile.Status == buddy.StatusPaused
			archived := profile.Status == buddy.StatusArchived
			selected := currentID != "" && currentID == profile.CanonicalSessionID

			row := ui.Row(c).FillWidth().MinHeight(60).Padding(4, 8).Radius(10).
				AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer).
				Label(locales.BuddiesRowLabel(profile.DisplayName))
			if selected {
				row.Background(tk.FillSecondary)
			} else if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			if paused || archived {
				row.Opacity(0.58)
			}
			// 头像动效只在「用户正看着它」时跑：伙伴行常驻侧栏，若一直动画，
			// mygo 会为了这只 40px 的头像持续重建视图（实测空闲 CPU 30%+）。
			// 悬停或当前会话属于这个伙伴时才播放，否则显示首帧。
			avatarAnimated := !paused && !archived && (selected || row.Hovered())
			openedSettings := false
			row.Children(func() {
				app.renderBuddyAvatarSized(c, profile, tk, 40,
					buddyAvatarState(isRunning, unread, paused || archived), avatarAnimated)

				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						display.Text(c, profile.DisplayName, display.TextProps{
							FontSize: FontBody, Rows: 1, Strong: selected,
						}).TextColor(tk.Text)
						if unread && !paused && !archived && !isRunning {
							ui.Box(c).Width(6).Height(6).Radius(3).Background(tk.Primary)
						}
					})
					subtitle, live := buddySubtitle(profile, meta, hasMeta, isRunning, paused, archived)
					subtitleColor := tk.TextSecondary
					if live {
						subtitleColor = tk.Text
					}
					if paused {
						subtitleColor = tk.Warning
					}
					display.Text(c, subtitle, display.TextProps{
						FontSize: FontCaption, Rows: 1,
					}).TextColor(subtitleColor)
				})

				if row.Hovered() {
					if action.ActionIcon(c, lucide.Settings(), action.ActionIconProps{
						Size: theme.Small, Title: locales.BuddiesSettings(),
					}).Clicked() {
						app.openBuddySettings(profile.ID, profile.DisplayName)
						openedSettings = true
					}
					return
				}
				display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
			})
			if row.Clicked() && !openedSettings && profile.CanonicalSessionID != "" {
				app.SelectSession(profile.CanonicalSessionID)
			}
		}
	})
}

// buddyAvatarState 把侧栏状态映射成 AgentAvatar 的动效状态。
func buddyAvatarState(running, unread, paused bool) display.AgentState {
	switch {
	case paused:
		return display.AgentIdle
	case running:
		return display.AgentThinking
	case unread:
		return display.AgentWaiting
	default:
		return display.AgentIdle
	}
}

// buddySubtitle 返回第二行文案；live 表示这是实时状态（用更强的文字色）。
func buddySubtitle(
	profile *buddy.Profile,
	meta session.SessionMeta,
	hasMeta, running, paused, archived bool,
) (string, bool) {
	if archived {
		return locales.BuddiesStatusArchived(), false
	}
	if paused {
		return locales.BuddiesStatusPaused(), false
	}
	if running {
		return locales.BuddiesStatusThinking(), true
	}
	if hasMeta && meta.Unread {
		return locales.BuddiesStatusUnread(), true
	}
	if desc := strings.TrimSpace(profile.Description); desc != "" {
		return desc, false
	}
	if hasMeta && !meta.UpdatedAt.IsZero() {
		return locales.BuddiesStartChatAt(formatRelativeTime(meta.UpdatedAt)), false
	}
	return locales.BuddiesStartChat(), false
}

// buddyAccentColor 把预设头像的配色映射到主题色，用作头像光晕。
func buddyAccentColor(p *buddy.Profile, tk *theme.Tokens) ui.Color {
	if _, _, ok := buddy.ParseMascot(p.Avatar); ok {
		// mascot 已经是完整插画，光晕用中性底色即可；具体配色由图案自身承担。
		return tk.TextTertiary
	}
	if _, color, ok := buddy.ParseAgentAvatar(p.Avatar); ok {
		switch display.AgentColor(color) {
		case display.AgentOrange:
			return tk.Orange9
		case display.AgentGeekblue:
			return tk.Geekblue9
		case display.AgentVolcano:
			return tk.Volcano9
		case display.AgentMagenta:
			return tk.Magenta9
		case display.AgentInk:
			return tk.Text
		case display.AgentGray:
			return tk.TextSecondary
		default:
			return tk.Purple9
		}
	}
	return tk.TextTertiary
}

// renderBuddyAvatarSized 画带状态动效的伙伴头像。
//
// 头像字段支持四种形态：
//   - "mascot:<palette>[:<state>]": CoFellow 官方吉祥物（多色插画，6 状态）；
//   - "agent:<shape>:<color>"：LobeHub 程序化 AgentAvatar 预设；
//   - "data:image/..."：用户上传的自定义图片；
//   - 其它非空字符串：emoji/字符，旧数据保持原样。
//
// mascot 自带表情，所以状态映射与 agent 不同：running 直接换成 work/think 图，
// 而不是在同一张图上叠加动效。agent 仍走 AgentAvatar 的 pose 动效。
func (app *ChatApp) renderBuddyAvatarSized(
	c *ui.Context,
	p *buddy.Profile,
	tk *theme.Tokens,
	size float32,
	state display.AgentState,
	animated bool,
) {
	avatar := strings.TrimSpace(p.Avatar)
	if pal, mascotState, ok := buddy.ParseMascot(avatar); ok {
		app.renderMascotBuddyAvatar(c, size, pal, mascotState, state, animated)
		return
	}
	halo := tk.FillTertiary
	if _, _, ok := buddy.ParseAgentAvatar(avatar); ok {
		accent := buddyAccentColor(p, tk)
		halo = ui.RGBA(accent.R, accent.G, accent.B, 0.12)
	}
	wrap := ui.Row(c).Size(size+4, size+4).Shrink(0).Radius((size + 4) / 2).
		AlignItems(ui.Center).Justify(ui.Center).Background(halo)
	wrap.Children(func() {
		if shape, color, ok := buddy.ParseAgentAvatar(avatar); ok {
			display.AgentAvatar(c, display.AgentAvatarProps{
				Seed:     p.ID,
				Shape:    display.AgentShape(shape),
				Color:    display.AgentColor(color),
				Size:     size,
				NoTilt:   true,
				State:    state,
				Animated: animated,
			})
			return
		}
		if bmp := app.buddyAvatarBitmap(avatar); bmp != nil {
			renderBuddyAvatarImage(c, bmp, size)
			return
		}
		if avatar == "" {
			avatar = "🤖"
		}
		box := ui.Row(c).Size(size, size).Shrink(0).Radius(size / 2).
			AlignItems(ui.Center).Justify(ui.Center).Background(tk.FillTertiary)
		box.Children(func() {
			display.Text(c, avatar, display.TextProps{FontSize: size * 0.5, Rows: 1})
		})
	})
}

// renderMascotBuddyAvatar 画 mascot 形态的伙伴头像。
//
// token 里显式写了状态（mascot:1:sleep）就尊重它；只写了配色时，
// 按 AgentAvatar 的同一套含义从运行态推导：跑动 → think，有未读 → idle。
func (app *ChatApp) renderMascotBuddyAvatar(
	c *ui.Context,
	size float32,
	pal buddy.MascotPalette,
	tokenState buddy.MascotState,
	state display.AgentState,
	animated bool,
) {
	// token 省略状态段（或写了 idle）时，才允许运行态覆盖。
	effective := tokenState
	if tokenState == buddy.MascotIdle {
		switch state {
		case display.AgentThinking, display.AgentWorking:
			effective = buddy.MascotWork
		case display.AgentBlocked:
			effective = buddy.MascotWow
		case display.AgentDone:
			effective = buddy.MascotHappy
		}
	}
	// mascot 是完整插画（自己带身体与色彩），不再套光晕/底色圆环。
	//
	// 第一版沿用 agent 预设的 wrap（size+4 的圆形底色）是错的：插画本身
	// 就是有轮廓的实心角色，外面再加一圈底色会看起来像「贴了张圆卡片」，
	// 浅色主题下尤其像一圈脏边。直接铺满交给调用方。
	renderMascotAvatar(c, size, pal, effective, animated)
}

// OpenCreateBuddyModal 打开创建弹窗并重置草稿（名字/头像/模型）。
//
// 头像默认用 LobeHub 预设（DefaultAvatar），模型默认跟随全局；
// 供应商目录在这里刷新一次，弹窗里的模型选择不再逐帧读盘。
func (app *ChatApp) OpenCreateBuddyModal() {
	app.mu.Lock()
	app.CreateBuddyModalOpen = true
	app.NewBuddyName = ""
	app.NewBuddyDescription = ""
	app.NewBuddyAvatar = buddy.DefaultAvatar
	app.NewBuddyProviderID = ""
	app.NewBuddyModelID = ""
	app.NewBuddyReasoning = ""
	app.NewBuddyModelMenuOpen = false
	app.BuddyAvatarCropOpen = false
	app.releaseBuddyAvatarCropLocked()
	app.mu.Unlock()
	app.RefreshMenuProviders()
}

// resetCreateBuddyDraftLocked 清空创建草稿（调用方持 app.mu）。
func (app *ChatApp) resetCreateBuddyDraftLocked() {
	app.CreateBuddyModalOpen = false
	app.NewBuddyName = ""
	app.NewBuddyDescription = ""
	app.NewBuddyAvatar = buddy.DefaultAvatar
	app.NewBuddyProviderID = ""
	app.NewBuddyModelID = ""
	app.NewBuddyReasoning = ""
	app.NewBuddyModelMenuOpen = false
	app.BuddyAvatarCropOpen = false
	app.releaseBuddyAvatarCropLocked()
}

// buddyCreateModelLabel 返回创建弹窗模型触发器上的文字。
func (app *ChatApp) buddyCreateModelLabel() string {
	if strings.TrimSpace(app.NewBuddyProviderID) == "" || strings.TrimSpace(app.NewBuddyModelID) == "" {
		if label := strings.TrimSpace(app.CurrentModelLabel); label != "" {
			return locales.BuddiesFollowGlobalWith(label)
		}
		return locales.BuddiesFollowGlobalDefault()
	}
	providerName := app.NewBuddyProviderID
	modelName := app.NewBuddyModelID
	for _, p := range app.MenuProviders {
		if p.ID != app.NewBuddyProviderID {
			continue
		}
		providerName = p.Name
		if spec, ok := p.ModelByID(app.NewBuddyModelID); ok {
			modelName = spec.DisplayName()
		}
		break
	}
	return providerName + " · " + modelName
}

// renderBuddyModelMenu 创建弹窗里的模型下拉：第一项跟随全局，下面是可用模型。
func (app *ChatApp) renderBuddyModelMenu(c *ui.Context, tk *theme.Tokens) {
	ui.Scroll(c).Vertical().Width(300).MaxHeight(320).TrackScroll(&app.ModelProviderScroll).Children(func() {
		ui.Column(c).Width(300).Gap(2).Children(func() {
			follow := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 10).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).Label(locales.BuddiesFollowGlobalDefault())
			if app.NewBuddyProviderID == "" {
				follow.Background(tk.FillSecondary)
			} else if follow.Hovered() {
				follow.Background(tk.FillTertiary)
			}
			follow.Children(func() {
				display.Text(c, locales.BuddiesFollowGlobalDefault(), display.TextProps{FontSize: FontSmall, Strong: app.NewBuddyProviderID == ""})
			})
			if follow.Clicked() {
				app.NewBuddyProviderID = ""
				app.NewBuddyModelID = ""
				app.NewBuddyReasoning = ""
				app.NewBuddyModelMenuOpen = false
			}

			for _, p := range app.MenuProviders {
				if p.Disabled {
					continue
				}
				models := p.EnabledModels()
				if len(models) == 0 {
					continue
				}
				ui.Row(c).Height(24).Padding(0, 10).AlignItems(ui.Center).Children(func() {
					display.Text(c, p.Name, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Strong: true,
					})
				})
				for _, m := range models {
					providerID, modelID := p.ID, m.ID
					selected := app.NewBuddyProviderID == providerID && app.NewBuddyModelID == modelID
					row := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 10).Radius(tk.BorderRadiusSM).
						AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).Label(locales.BuddiesSelectModel(m.DisplayName()))
					if selected {
						row.Background(tk.FillSecondary)
					} else if row.Hovered() {
						row.Background(tk.FillTertiary)
					}
					row.Children(func() {
						display.Text(c, m.DisplayName(), display.TextProps{
							FontSize: FontSmall, Strong: selected, Rows: 1,
						})
					})
					if row.Clicked() {
						app.NewBuddyProviderID = providerID
						app.NewBuddyModelID = modelID
						app.NewBuddyReasoning = ""
						app.NewBuddyModelMenuOpen = false
					}
				}
			}
		})
	})
}

// buddyAvatarPresetLabel 给预设头像生成无障碍/悬停标签。
//
// 直接把 token 暴露给用户（"选择头像 mascot:1"）没有意义；这里翻成
// 「官方头像 · 珊瑚 · 微笑」这类可读说法，鼠标悬停时能看出选的是什么。
func buddyAvatarPresetLabel(p buddy.AvatarPreset) string {
	if pal, state, ok := buddy.ParseMascot(p.Token); ok {
		return locales.BuddiesOfficialAvatar(mascotPaletteName(pal), mascotStateName(state))
	}
	if shape, color, ok := buddy.ParseAgentAvatar(p.Token); ok {
		return locales.BuddiesPresetAvatar(strconv.Itoa(shape), strconv.Itoa(color))
	}
	return p.Token
}

// mascotPaletteName 把配色序号翻成界面用词。
func mascotPaletteName(p buddy.MascotPalette) string {
	switch p {
	case buddy.MascotPaletteForest:
		return locales.BuddiesPaletteForest()
	case buddy.MascotPaletteSky:
		return locales.BuddiesPaletteSky()
	case buddy.MascotPaletteLilac:
		return locales.BuddiesPaletteLilac()
	case buddy.MascotPaletteButter:
		return locales.BuddiesPaletteButter()
	default:
		return locales.BuddiesPaletteCoral()
	}
}

// mascotStateName 把表情序号翻成界面用词。
func mascotStateName(s buddy.MascotState) string {
	switch s {
	case buddy.MascotWork:
		return locales.BuddiesStateWork()
	case buddy.MascotThink:
		return locales.BuddiesStateThink()
	case buddy.MascotWow:
		return locales.BuddiesStateWow()
	case buddy.MascotHappy:
		return locales.BuddiesStateHappy()
	case buddy.MascotSleep:
		return locales.BuddiesStateSleep()
	default:
		return locales.BuddiesStateIdle()
	}
}

// renderBuddyCreateAvatarPreview 画创建弹窗左上角的大头像（预设或 emoji）。
func (app *ChatApp) renderBuddyCreateAvatarPreview(c *ui.Context, tk *theme.Tokens) {
	if pal, state, ok := buddy.ParseMascot(app.NewBuddyAvatar); ok {
		// 预览不带动效：弹窗是配置界面，动起来会分散对表单的注意。
		renderMascotAvatar(c, 56, pal, state, false)
		return
	}
	if shape, color, ok := buddy.ParseAgentAvatar(app.NewBuddyAvatar); ok {
		display.AgentAvatar(c, display.AgentAvatarProps{
			Shape:  display.AgentShape(shape),
			Color:  display.AgentColor(color),
			Size:   56,
			NoTilt: true,
		})
		return
	}
	if bmp := app.buddyAvatarBitmap(app.NewBuddyAvatar); bmp != nil {
		renderBuddyAvatarImage(c, bmp, 56)
		return
	}
	avatar := strings.TrimSpace(app.NewBuddyAvatar)
	if avatar == "" {
		avatar = "🤖"
	}
	ui.Row(c).Size(56, 56).Shrink(0).Radius(28).AlignItems(ui.Center).
		Justify(ui.Center).Background(tk.FillTertiary).Children(func() {
		display.Text(c, avatar, display.TextProps{FontSize: FontPage, Rows: 1})
	})
}

// renderCreateBuddyModal 创建伙伴弹窗：头像、名字、模型；简介可选。
//
// 对齐 Cindy 的创建页：头像用 LobeHub 预设，模型可单独指定或跟随全局；
// 名字是必填项，其余都可以在伙伴设置里继续完善。
func (app *ChatApp) renderCreateBuddyModal(c *ui.Context) {
	if app.BuddyService == nil {
		return
	}
	app.mu.Lock()
	open := app.CreateBuddyModalOpen
	app.mu.Unlock()
	if !open {
		return
	}
	tk := themeutil.Of(c)

	appModal(c, &app.CreateBuddyModalOpen, 480, func() {
		display.Text(c, locales.BuddiesCreateTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.BuddiesCreateIntro(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})

		// 头像预览 + 名字/简介。
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Children(func() {
			app.renderBuddyCreateAvatarPreview(c, tk)
			ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
				display.Text(c, locales.BuddiesNameLabel(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				nameInput := ui.TextInput(c, &app.NewBuddyName).FillWidth().Height(34).
					Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
					Border(1, tk.Border).Placeholder(locales.BuddiesNamePlaceholder()).AutoFocus()
				ui.TextInput(c, &app.NewBuddyDescription).FillWidth().Height(30).
					Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
					Border(1, tk.Border).Placeholder(locales.BuddiesDescriptionPlaceholder())
				if nameInput.Submitted() {
					submitCreateBuddyFromModal(app)
				}
			})
		})

		// 头像是 5 个官方 mascot 配色 + 11 个 LobeHub 预设（形状 × 颜色），
		// 末尾一个「+」上传自定义图片。
		display.Text(c, locales.BuddiesAvatarLabel(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
			customAvatar := buddy.IsDataAvatar(app.NewBuddyAvatar)
			for _, preset := range buddy.AvatarPresets() {
				p := preset
				selected := app.NewBuddyAvatar == p.Token
				btn := ui.ButtonBase(c).Size(30, 30).Radius(15).Shrink(0).
					Cursor(ui.CursorPointer).Label(buddyAvatarPresetLabel(p))
				btn.Children(func() {
					if pal, state, ok := buddy.ParseMascot(p.Token); ok {
						renderMascotAvatar(c, 26, pal, state, false)
						return
					}
					display.AgentAvatar(c, display.AgentAvatarProps{
						Shape:  display.AgentShape(p.Shape),
						Color:  display.AgentColor(p.Color),
						Size:   26,
						NoTilt: true,
					})
				})
				switch {
				case selected:
					btn.Border(2, tk.Primary)
				case btn.Hovered():
					btn.Background(tk.FillTertiary)
					btn.Border(1, tk.Border)
				default:
					btn.Border(1, tk.Border)
				}
				if btn.Clicked() {
					app.NewBuddyAvatar = p.Token
				}
			}

			custom := ui.ButtonBase(c).Size(30, 30).Radius(15).Shrink(0).
				Cursor(ui.CursorPointer).Label(locales.BuddiesUploadAvatar())
			custom.Children(func() {
				if customAvatar {
					if bmp := app.buddyAvatarBitmap(app.NewBuddyAvatar); bmp != nil {
						renderBuddyAvatarImage(c, bmp, 28)
						return
					}
				}
				display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
			})
			switch {
			case customAvatar:
				custom.Border(2, tk.Primary)
			case custom.Hovered():
				custom.Background(tk.FillTertiary)
				custom.Border(1, tk.Border)
			default:
				custom.Border(1, tk.Border)
			}
			if custom.Clicked() {
				app.pickBuddyAvatarImage()
			}
		})

		// 模型：默认跟随全局，也可以只给这位伙伴指定。
		//
		// 「模型」标签必须 Shrink(0)：模型名很长时，触发器会按内容撑开，
		// 可伸缩的标签被挤到只剩一个汉字宽度，中文就会竖排。触发器自己
		// Grow(1)+MinWidth(0)，让长名称在单行内截断而不是挤压邻居。
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.BuddiesModelLabel(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption}).Shrink(0)
			modelLabel := app.buddyCreateModelLabel()
			trigger := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(32).Padding(0, 10).
				Radius(tk.BorderRadiusSM).Justify(ui.Start).
				Cursor(ui.CursorPointer).Label(locales.BuddiesSelectBuddyModel()).Tooltip(modelLabel)
			if trigger.Hovered() {
				trigger.Background(tk.FillTertiary)
			}
			trigger.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Row(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						display.Text(c, modelLabel, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
					})
					display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextTertiary).Shrink(0)
				})
			})
			composerPopover(c, trigger, &app.NewBuddyModelMenuOpen, func() {
				app.renderBuddyModelMenu(c, tk)
			})
		})
		hint := locales.BuddiesModelHintFollow()
		if app.NewBuddyProviderID != "" && app.NewBuddyModelID != "" {
			hint = locales.BuddiesModelHintCustom()
		}
		display.Text(c, hint, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.BuddiesCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.mu.Lock()
				app.resetCreateBuddyDraftLocked()
				app.mu.Unlock()
			}
			if action.Button(c, locales.BuddiesCreateSubmit(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				submitCreateBuddyFromModal(app)
			}
		})
	})
}

// submitCreateBuddyFromModal 读取创建草稿并创建伙伴。
func submitCreateBuddyFromModal(app *ChatApp) {
	name := strings.TrimSpace(app.NewBuddyName)
	if name == "" {
		app.toast(feedback.ToastError, locales.BuddiesCreateFailed(), locales.BuddiesNameRequired())
		return
	}
	profile, err := app.BuddyService.Create(context.Background(), buddy.CreateInput{
		DisplayName:    name,
		Description:    strings.TrimSpace(app.NewBuddyDescription),
		Avatar:         app.NewBuddyAvatar,
		ProviderID:     app.NewBuddyProviderID,
		ModelID:        app.NewBuddyModelID,
		ReasoningLevel: app.NewBuddyReasoning,
	})
	if err != nil {
		app.toast(feedback.ToastError, locales.BuddiesCreateFailed(), err.Error())
		return
	}
	app.mu.Lock()
	app.resetCreateBuddyDraftLocked()
	app.mu.Unlock()
	app.ReloadBuddies()
	app.toast(feedback.ToastSuccess, locales.BuddiesCreated(), profile.DisplayName)
	if profile.CanonicalSessionID != "" {
		app.SelectSession(profile.CanonicalSessionID)
	}
}

// buddySourceBadge 在任务行标题之后画「由伙伴开启」元信息徽标。
// 与分支来源、worktree 共用 taskRowMetaBadge 的 16×16 槽（见 shell_view.go）。
func (app *ChatApp) buddySourceBadge(c *ui.Context, sessionID string, tk *theme.Tokens) {
	owner := app.buddyTaskOwner(sessionID)
	if owner == "" {
		return
	}
	taskRowMetaBadge(c, lucide.Bot(), locales.BuddiesSourceBadge(), locales.BuddiesSourceBadgeTooltip(owner), tk)
}

// openBuddySettings 读取伙伴的三个文本槽并打开编辑弹窗。
//
// 同步读盘（三个小文件）可以接受；失败时用空内容打开，不阻断用户查看。
func (app *ChatApp) openBuddySettings(buddyID, name string) {
	if app.BuddyService == nil {
		return
	}
	ctx := context.Background()
	files, err := app.BuddyService.Files(ctx, buddyID)
	if err != nil {
		app.toast(feedback.ToastError, locales.BuddiesReadIdentityFailed(), err.Error())
		return
	}
	status := buddy.StatusActive
	if profile, err := app.BuddyService.Get(ctx, buddyID); err == nil {
		status = profile.Status
	}
	skills, _ := app.BuddyService.Skills(ctx, buddyID)
	app.mu.Lock()
	app.BuddySettingsOpen = true
	app.BuddySettingsID = buddyID
	app.BuddySettingsName = name
	app.BuddySettingsStatus = status
	app.BuddySoul = files.Soul
	app.BuddyUserProfile = files.UserProfile
	app.BuddyOverlay = files.Overlay
	app.BuddySkills = skills
	app.mu.Unlock()
}

// renderBuddySettingsModal 编辑 SOUL / 用户画像 / prompt overlay。
// 保存走 buddy.Service.UpdateFiles，身份变更在下一轮生效（runner revision 重建）。
func (app *ChatApp) renderBuddySettingsModal(c *ui.Context) {
	if app.BuddyService == nil {
		return
	}
	app.mu.Lock()
	open := app.BuddySettingsOpen
	name := app.BuddySettingsName
	buddyID := app.BuddySettingsID
	app.mu.Unlock()
	if !open {
		return
	}
	tk := themeutil.Of(c)

	appModal(c, &app.BuddySettingsOpen, 660, func() {
		display.Text(c, locales.BuddiesSettingsTitle(name), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.BuddiesIdentityNextTurn(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})

		field := func(label, hint string, value *string, height float32) {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: true})
				if hint != "" {
					display.Text(c, hint, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
					})
				}
				ui.TextArea(c, value).FillWidth().Height(height).MinHeight(height).
					Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
					Border(1, tk.Border)
			})
		}
		field(locales.BuddiesFieldSoul(), locales.BuddiesFieldSoulHint(), &app.BuddySoul, 160)
		field(locales.BuddiesFieldUserProfile(), locales.BuddiesFieldUserProfileHint(), &app.BuddyUserProfile, 96)
		field(locales.BuddiesFieldOverlay(), locales.BuddiesFieldOverlayHint(), &app.BuddyOverlay, 96)

		// 自有技能：对话里保存的技能在这里可见、可停用、可删除。
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.BuddiesOwnSkills(), display.TextProps{FontSize: FontSmall, Strong: true})
			app.mu.Lock()
			skills := append([]buddy.SkillInfo(nil), app.BuddySkills...)
			app.mu.Unlock()
			if len(skills) == 0 {
				display.Text(c, locales.BuddiesNoSkills(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
				})
				return
			}
			for _, sk := range skills {
				item := sk
				row := ui.Row(c).FillWidth().Height(30).AlignItems(ui.Center).Gap(8)
				row.Children(func() {
					display.Text(c, item.Name, display.TextProps{
						FontSize: FontSmall, Strong: true, Rows: 1,
					})
					if item.Description != "" {
						display.Text(c, item.Description, display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
						})
					}
					ui.Spacer(c)
					settingsToggle(c, tk, item.Enabled, locales.BuddiesToggleSkill(item.Name), func() {
						if err := app.BuddyService.SetSkillEnabled(context.Background(), buddyID, item.Slug, !item.Enabled); err != nil {
							app.toast(feedback.ToastError, locales.BuddiesToggleSkillFailed(), err.Error())
							return
						}
						app.mu.Lock()
						for i := range app.BuddySkills {
							if app.BuddySkills[i].Slug == item.Slug {
								app.BuddySkills[i].Enabled = !item.Enabled
							}
						}
						app.mu.Unlock()
					})
					if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
						Size: theme.Small, Title: locales.BuddiesDeleteSkill(),
					}).Clicked() {
						if err := app.BuddyService.DeleteSkill(context.Background(), buddyID, item.Slug); err != nil {
							app.toast(feedback.ToastError, locales.BuddiesDeleteSkillFailed(), err.Error())
							return
						}
						app.mu.Lock()
						kept := app.BuddySkills[:0]
						for _, s := range app.BuddySkills {
							if s.Slug != item.Slug {
								kept = append(kept, s)
							}
						}
						app.BuddySkills = kept
						app.mu.Unlock()
					}
				})
			}
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			// 左：暂停/恢复 + 删除（删除只删 Profile 与关联，Home 保留）。
			statusLabel := locales.BuddiesPause()
			app.mu.Lock()
			status := app.BuddySettingsStatus
			app.mu.Unlock()
			if status == buddy.StatusPaused {
				statusLabel = locales.BuddiesResume()
			}
			if action.Button(c, statusLabel, action.ButtonProps{Variant: action.Default}).Clicked() {
				buddyID := app.BuddySettingsID
				var err error
				if status == buddy.StatusPaused {
					err = app.BuddyService.Resume(context.Background(), buddyID)
					status = buddy.StatusActive
				} else {
					err = app.BuddyService.Pause(context.Background(), buddyID)
					status = buddy.StatusPaused
				}
				if err != nil {
					app.toast(feedback.ToastError, locales.BuddiesToggleStatusFailed(), err.Error())
				} else {
					app.mu.Lock()
					app.BuddySettingsStatus = status
					app.mu.Unlock()
					app.ReloadBuddies()
				}
			}
			del := action.Button(c, locales.BuddiesDelete(), action.ButtonProps{Variant: action.Default})
			del.Background(tk.ErrorFill).Border(1, tk.ErrorBorder).TextColor(tk.ErrorText)
			if del.Clicked() {
				app.mu.Lock()
				app.BuddySettingsOpen = false
				app.DeleteBuddyConfirmOpen = true
				app.DeleteBuddyID = app.BuddySettingsID
				app.DeleteBuddyName = app.BuddySettingsName
				app.mu.Unlock()
			}

			ui.Spacer(c)
			if action.Button(c, locales.BuddiesCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.mu.Lock()
				app.BuddySettingsOpen = false
				app.mu.Unlock()
			}
			if action.Button(c, locales.BuddiesSave(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				buddyID := app.BuddySettingsID
				soul := app.BuddySoul
				userProfile := app.BuddyUserProfile
				overlayText := app.BuddyOverlay
				err := app.BuddyService.UpdateFiles(context.Background(), buddyID, buddy.FilesPatch{
					Soul:        &soul,
					UserProfile: &userProfile,
					Overlay:     &overlayText,
				})
				if err != nil {
					app.toast(feedback.ToastError, locales.BuddiesSaveIdentityFailed(), err.Error())
					return
				}
				app.mu.Lock()
				app.BuddySettingsOpen = false
				app.mu.Unlock()
				app.toast(feedback.ToastSuccess, locales.BuddiesSaved(), locales.BuddiesSavedDetail())
			}
		})
	})
}

// renderDeleteBuddyConfirm 删除伙伴的二次确认。
func (app *ChatApp) renderDeleteBuddyConfirm(c *ui.Context) {
	if app.BuddyService == nil || !app.DeleteBuddyConfirmOpen {
		return
	}
	name := app.DeleteBuddyName
	buddyID := app.DeleteBuddyID
	appConfirm(c, &app.DeleteBuddyConfirmOpen, 460, appConfirmProps{
		Title:        locales.BuddiesDeleteConfirmTitle(name),
		Description:  locales.BuddiesDeleteConfirmDescription(),
		ConfirmLabel: locales.BuddiesDeleteConfirm(),
		Danger:       true,
		OnConfirm: func() {
			res, err := app.BuddyService.Delete(context.Background(), buddyID)
			if err != nil {
				app.toast(feedback.ToastError, locales.BuddiesDeleteFailed(), err.Error())
				return
			}
			app.ReloadBuddies()
			app.toast(feedback.ToastSuccess, locales.BuddiesDeleted(), locales.BuddiesDeletedDetail(res.HomeDir))
			app.mu.Lock()
			app.DeleteBuddyID = ""
			app.DeleteBuddyName = ""
			app.mu.Unlock()
		},
	})
}
