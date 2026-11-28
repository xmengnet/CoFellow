package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/automation"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/ui/components"
)

func TestChatApp_ExportVisualSnapshot(t *testing.T) {
	tmpDir := t.TempDir()
	sessStore, _ := session.NewSessionStore(tmpDir)

	// 创建真实清爽的会话列表用于侧边栏展示
	now := time.Now()
	s1, _ := sessStore.CreateSession(".", "Magpie 远程部署与本地调测")
	s1.UpdatedAt = now.Add(-22 * time.Minute)
	_ = sessStore.SaveSession(s1)

	s2, _ := sessStore.CreateSession(".", "检查 fcitx5 与 rime 词库配置")
	s2.UpdatedAt = now.Add(-23 * time.Minute)
	_ = sessStore.SaveSession(s2)

	s3, _ := sessStore.CreateSession(".", "vps2arch 脚本逐步解析与执行")
	s3.UpdatedAt = now.Add(-23 * time.Minute)
	_ = sessStore.SaveSession(s3)

	s4, _ := sessStore.CreateSession(".", "Computer Use Linux 插件集成")
	s4.UpdatedAt = now.Add(-24 * time.Minute)
	_ = sessStore.SaveSession(s4)

	s5, _ := sessStore.CreateSession(".", "查询 computer-use-linux 文档")
	s5.UpdatedAt = now.Add(-24 * time.Minute)
	_ = sessStore.SaveSession(s5)

	s6, _ := sessStore.CreateSession(".", "探索 AST 规则与架构隔离门禁")
	s6.UpdatedAt = now.Add(-2 * time.Hour)
	_ = sessStore.SaveSession(s6)

	s7, _ := sessStore.CreateSession(".", "自动化工作流配置与定时任务检查")
	s7.UpdatedAt = now.Add(-24 * time.Hour)
	_ = sessStore.SaveSession(s7)

	app := NewChatApp(nil, sessStore, nil, nil)
	// 项目清单没有出厂种子，快照要显式登记项目才能渲染项目区。
	app.AddProject(&ProjectItem{ID: "ZCode", Name: "ZCode", Path: "/home/dev/VSCode/ZCode"})
	app.AddProject(&ProjectItem{ID: "mygo-cloudmusic", Name: "mygo-cloudmusic", Path: "/home/dev/VSCode/mygo-cloudmusic"})
	app.CurrentSession = s1

	// 对话流精简清晰 (User Prompt -> Assistant Response)
	app.Messages = append(app.Messages,
		&ChatMessageItem{
			ID:   1,
			Role: types.RoleUser,
			Text: "请总结当前分支的重构进展与各模块状态",
			Done: true,
		},
		&ChatMessageItem{
			ID:            2,
			Role:          types.RoleAssistant,
			Reasoning:     "已对齐侧栏双分区架构，接入自定义高清应用图标，支持原生右键上下文菜单，移除多余更新标记并精简会话。",
			ReasoningOpen: false,
			Text:          "### 🚀 CoFellow 架构进展汇报\n\n1. **应用图标**：已接入 `/assets/icon/cofellow-icon.png` 原生高清图标并配置至应用标题栏与打包清单。\n2. **侧栏结构**：全面重构为「项目」与「任务」双分区，支持文件夹折叠与独立任务列表。\n3. **右键菜单**：任务项支持置顶/取消置顶、复制会话 ID 与删除等原生上下文操作。\n4. **视觉规范**：移除多余更新提示徽标，界面恢复清爽纯粹。",
			Done:          true,
		},
		&ChatMessageItem{
			ID:   3,
			Role: types.RoleUser,
			Text: "你好",
			Done: true,
		},
		&ChatMessageItem{
			ID:   4,
			Role: types.RoleAssistant,
			Text: "你好！我是 CoFellow 原生智能助手，很高兴为你服务。有什么可以协助的？",
			Done: true,
		},
	)

	// 3. 配置产物列表 (Files & Changes)
	app.AddArtifact(&components.ArtifactItem{
		ID:       "art_diff_01",
		Path:     "internal/tools/diff.go",
		Type:     "diff",
		Title:    "diff.go",
		DiffText: "--- internal/tools/diff.go\n+++ internal/tools/diff.go\n@@ -10,3 +10,4 @@\n-const Version = \"0.9.0\"\n+const Version = \"1.0.0\"\n+const PureGo = true\n",
	})
	app.AddArtifact(&components.ArtifactItem{
		ID:      "art_doc_02",
		Path:    "docs/status/PROGRESS.md",
		Type:    "markdown",
		Title:   "PROGRESS.md",
		Content: "# CoFellow Progress Report\n\n- Pure Go Agent Kernel completed\n- MyGo GPU native rendering verified",
	})

	// 4. 配置自动化任务 (Automations)
	now = time.Now()
	autoStore, _ := automation.NewStore(filepath.Join(tmpDir, "auto.json"))
	sched := automation.NewScheduler(autoStore, nil)
	_ = autoStore.Add(&automation.Automation{
		ID:        "cron_01",
		Title:     "Daily Workspace Scan",
		Status:    automation.StatusActive,
		Cron:      "0 9 * * *",
		NextRun:   now.Add(2 * time.Hour),
		RunCount:  8,
		Recurring: true,
		Prompt:    "Scan codebase for TODO comments and report status",
	})
	app.Scheduler = sched

	offPeak := automation.NewOffPeakQueue()
	_, _ = offPeak.Enqueue("Optimize AST Parser", "Benchmark and reduce allocs in bash AST parser", "yolo")
	app.OffPeakQueue = offPeak

	app.StatusMessage = "Ready"
	app.PlanExpanded = false
	app.ListState.FollowEnd = false

	// 渲染 1: 主对话流 (Tab 0: 💬 Chat)
	app.ActiveTab = 0
	ttChat := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttChat.Frame()
	time.Sleep(50 * time.Millisecond)
	ttChat.Frame()

	imgChat := ttChat.Image()
	if imgChat == nil {
		t.Fatal("expected non-nil framebuffer image from ttChat")
	}
	chatPath := filepath.Join(os.TempDir(), "cofellow_chat_snapshot.png")
	savePNG(t, chatPath, imgChat)
	t.Logf("✨ Chat snapshot exported successfully to: %s", chatPath)

	// 渲染 1b: 触发侧栏任务右键菜单 (Context Menu)
	t.Logf("Sidebar texts: %v", ttChat.Texts())
	if err := ttChat.RightClick("自动化工作流配置与定时任务检查"); err != nil {
		t.Logf("RightClick error: %v", err)
		ttChat.RightClickAt(120, 245)
	}
	ttChat.Advance(100 * time.Millisecond)
	ttChat.Frame()
	imgMenu := ttChat.Image()
	menuPath := filepath.Join(os.TempDir(), "cofellow_context_menu_snapshot.png")
	savePNG(t, menuPath, imgMenu)
	t.Logf("✨ Context menu snapshot exported successfully to: %s", menuPath)

	// 渲染 1b1: 悬停「移动到分组」展开级联子菜单（对齐图一交互）
	if rect, ok := ttChat.Find("移动到分组"); ok {
		ttChat.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		ttChat.Advance(150 * time.Millisecond)
		ttChat.Frame()
		subPath := filepath.Join(os.TempDir(), "cofellow_submenu_snapshot.png")
		savePNG(t, subPath, ttChat.Image())
		t.Logf("✨ Move-to-group submenu snapshot exported to: %s (has 新建分组: %v)", subPath, ttChat.HasText("新建分组…"))
	} else {
		t.Logf("Move-to-group item not found in frame")
	}

	// 渲染 1b2: 触发项目文件夹右键菜单（图二效果）
	app.ProjectsExpanded = true
	ttProjMenu := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttProjMenu.Frame()
	if err := ttProjMenu.RightClick("ZCode"); err != nil {
		t.Logf("Project RightClick error: %v", err)
		ttProjMenu.RightClickAt(120, 180)
	}
	ttProjMenu.Advance(100 * time.Millisecond)
	ttProjMenu.Frame()
	imgProjMenu := ttProjMenu.Image()
	projMenuPath := filepath.Join(os.TempDir(), "cofellow_project_menu_snapshot.png")
	savePNG(t, projMenuPath, imgProjMenu)
	t.Logf("✨ Project context menu snapshot exported successfully to: %s", projMenuPath)
	app.ProjectsExpanded = false

	// 渲染 1b3: 任务重命名弹窗 (Modal)
	app.RenameModalOpen = true
	app.RenamingTaskTitle = "协商不冲突的任务实现"
	ttRename := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttRename.Frame()
	time.Sleep(50 * time.Millisecond)
	ttRename.Frame()
	imgRename := ttRename.Image()
	renamePath := filepath.Join(os.TempDir(), "cofellow_rename_modal_snapshot.png")
	savePNG(t, renamePath, imgRename)
	t.Logf("✨ Rename modal snapshot exported successfully to: %s", renamePath)
	app.RenameModalOpen = false

	// 渲染 1b4: 新建定时任务页（整页，不再是弹窗）
	app.ActiveTab = 2
	app.OpenAutomationCreate()
	app.automationPage.Draft.Title = "每日代码巡检"
	app.automationPage.Draft.Prompt = "检查当前分支的未提交改动与失败测试，输出摘要"
	app.automationPage.Draft.ScheduleKind = AutomationScheduleInterval
	app.automationPage.Draft.IntervalUnit = automation.UnitMinute
	app.automationPage.Draft.Interval = 30
	ttCron := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttCron.Frame()
	time.Sleep(50 * time.Millisecond)
	ttCron.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_create_cron_page_snapshot.png"), ttCron.Image())
	t.Logf("✨ Create cron page snapshot exported")

	// 渲染 1b5: 新建闲时任务页
	app.OpenOffPeakCreate()
	app.automationPage.OffPeakDraft.Title = "重构 utils 目录"
	app.automationPage.OffPeakDraft.Prompt = "在低峰期重构 utils 目录并跑完整回归测试"
	ttOffPeak := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttOffPeak.Frame()
	time.Sleep(50 * time.Millisecond)
	ttOffPeak.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_create_offpeak_page_snapshot.png"), ttOffPeak.Image())
	t.Logf("✨ Create off-peak page snapshot exported")
	app.CloseAutomationEdit()
	app.ActiveTab = 0

	// 渲染 1b6: 新建项目弹窗（名称 + 设备 + 源文件夹）
	app.NewProjectName = ""
	app.NewProjectPath = "/home/dev/VSCode/lobehub"
	app.ProjectFormError = ""
	app.CreateProjectModalOpen = true
	ttCreateProject := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttCreateProject.Frame()
	time.Sleep(50 * time.Millisecond)
	ttCreateProject.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_create_project_modal_snapshot.png"), ttCreateProject.Image())
	t.Logf("✨ Create project modal snapshot exported")
	app.CreateProjectModalOpen = false

	// 渲染 1b7: 信任文件夹确认弹窗
	app.TrustFolderName = "lobehub"
	app.TrustFolderPath = "/home/dev/VSCode/lobehub"
	app.TrustFolderModalOpen = true
	ttTrust := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttTrust.Frame()
	time.Sleep(50 * time.Millisecond)
	ttTrust.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_trust_folder_modal_snapshot.png"), ttTrust.Image())
	t.Logf("✨ Trust folder modal snapshot exported")
	app.TrustFolderModalOpen = false

	// 渲染 1b8: 长标题悬停跑马灯 + 归档二次确认 + 删除确认弹窗
	metas, _ := sessStore.ListSessions()
	archiveID := s1.ID
	if len(metas) > 0 {
		archiveID = metas[0].ID
	}
	app.ArchiveConfirmID = archiveID
	ttHover := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttHover.Frame()
	if rect, ok := ttHover.Find("自动化工作流配置与定时任务检查"); ok {
		ttHover.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		ttHover.Advance(1500 * time.Millisecond)
		ttHover.Frame()
	}
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_marquee_archive_snapshot.png"), ttHover.Image())
	t.Logf("✨ Marquee/archive-confirm snapshot exported")
	app.ArchiveConfirmID = ""

	app.RequestDeleteSession(s1.ID)
	ttDelete := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttDelete.Frame()
	time.Sleep(50 * time.Millisecond)
	ttDelete.Frame()
	savePNG(t, filepath.Join(os.TempDir(), "cofellow_delete_session_modal_snapshot.png"), ttDelete.Image())
	t.Logf("✨ Delete session modal snapshot exported")
	app.DeleteConfirmID = ""

	// 渲染 1c: 开启模式菜单与上下文弹窗状态
	app.ModeMenuOpen = true
	app.ContextMenuOpen = true
	ttPopovers := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttPopovers.Frame()
	time.Sleep(50 * time.Millisecond)
	ttPopovers.Frame()
	imgPopovers := ttPopovers.Image()
	popoversPath := filepath.Join(os.TempDir(), "cofellow_composer_popovers.png")
	savePNG(t, popoversPath, imgPopovers)
	t.Logf("✨ Composer popovers snapshot exported successfully to: %s", popoversPath)
	app.ModeMenuOpen = false
	app.ContextMenuOpen = false

	// 渲染 1d0: 项目草稿态（点项目「新建任务」后的首屏）：问候语 + 项目/Git 分支 context header
	app.NewTaskWithProject("ZCode", "ZCode", "/home/dev/VSCode/ZCode")
	ttProjectDraft := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttProjectDraft.Frame()
	time.Sleep(50 * time.Millisecond)
	ttProjectDraft.Frame()
	projectDraftPath := filepath.Join(os.TempDir(), "cofellow_project_draft_snapshot.png")
	savePNG(t, projectDraftPath, ttProjectDraft.Image())
	t.Logf("✨ Project draft snapshot exported successfully to: %s", projectDraftPath)

	// 渲染 1d: 纯草稿态（无消息）快照，验证输入框宽度与会话态严格同轴一致
	app.Draft = false
	app.DraftProjectID = ""
	app.DraftProjectName = ""
	app.DraftWorkspacePath = ""
	origMsgs := app.Messages
	app.Messages = nil
	ttDraft := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttDraft.Frame()
	time.Sleep(50 * time.Millisecond)
	ttDraft.Frame()
	imgDraft := ttDraft.Image()
	draftPath := filepath.Join(os.TempDir(), "cofellow_empty_draft_snapshot.png")
	savePNG(t, draftPath, imgDraft)
	t.Logf("✨ Empty draft snapshot exported successfully to: %s", draftPath)
	app.Messages = origMsgs

	// 渲染 2: 代码与产物变更视图 (Tab 1: 📑 Files & Changes)
	app.ActiveTab = 1
	ttArtifact := ui.NewTesterWith(app.View, 1150, 750, ui.TesterOptions{Dark: true})
	ttArtifact.Frame()
	time.Sleep(50 * time.Millisecond)
	ttArtifact.Frame()

	imgArtifact := ttArtifact.Image()
	if imgArtifact == nil {
		t.Fatal("expected non-nil framebuffer image from ttArtifact")
	}
	artifactPath := filepath.Join(os.TempDir(), "cofellow_artifacts_snapshot.png")
	savePNG(t, artifactPath, imgArtifact)
	t.Logf("✨ Artifact snapshot exported successfully to: %s", artifactPath)

	// 渲染 3: 自动化管理看板视图 (Tab 2: ⏱ Automations)
	app.ActiveTab = 2
	ttAuto := ui.NewTesterWith(app.View, 1150, 750, ui.TesterOptions{Dark: true})
	ttAuto.Frame()
	time.Sleep(50 * time.Millisecond)
	ttAuto.Frame()

	imgAuto := ttAuto.Image()
	if imgAuto == nil {
		t.Fatal("expected non-nil framebuffer image from ttAuto")
	}
	autoPath := filepath.Join(os.TempDir(), "cofellow_automations_snapshot.png")
	savePNG(t, autoPath, imgAuto)
	t.Logf("✨ Automations snapshot exported successfully to: %s", autoPath)

	// 自动化页不再有「返回对话」按钮（与插件市场头部一致），
	// 返回入口由顶栏视图切换与侧栏会话承担；这里验证侧栏会话切回主对话视图。
	app.ActiveTab = 2
	app.SelectSession(s1.ID)
	if app.ActiveTab != 0 {
		t.Errorf("expected ActiveTab to be 0 after SelectSession, got %d", app.ActiveTab)
	}

	// 渲染 4: 展开 Side Pane（三栏布局：侧栏 + 对话时间线 + 右侧面板 Diff 视图）
	app.ActiveTab = 0
	app.OpenDiffTab("internal/tools/diff.go", "--- internal/tools/diff.go\n+++ internal/tools/diff.go\n@@ -10,3 +10,4 @@\n-const Version = \"0.9.0\"\n+const Version = \"1.0.0\"\n+const PureGo = true\n")
	ttSidePane := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttSidePane.Frame()
	time.Sleep(50 * time.Millisecond)
	ttSidePane.Frame()
	imgSidePane := ttSidePane.Image()
	if imgSidePane != nil {
		sidePanePath := filepath.Join(os.TempDir(), "cofellow_side_pane_snapshot.png")
		savePNG(t, sidePanePath, imgSidePane)
		t.Logf("✨ Side Pane snapshot exported successfully to: %s", sidePanePath)
	}

	// 渲染 5: 设置弹窗 (Settings Modal 860×580 双栏面板)
	app.OpenSettings(SettingsSectionModelProvider)
	ttSettings := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttSettings.Frame()
	time.Sleep(50 * time.Millisecond)
	ttSettings.Frame()
	imgSettings := ttSettings.Image()
	if imgSettings != nil {
		settingsPath := filepath.Join(os.TempDir(), "cofellow_settings_snapshot.png")
		savePNG(t, settingsPath, imgSettings)
		t.Logf("✨ Settings snapshot exported successfully to: %s", settingsPath)
	}
	app.CloseSettings()
}

func savePNG(t *testing.T, path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("failed to create snapshot file %s: %v", path, err)
	}
	defer f.Close()

	if err := png.Encode(f, img); err != nil {
		t.Fatalf("failed to encode png %s: %v", path, err)
	}
}
