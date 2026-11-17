package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"zcode-go/internal/agent"
	"zcode-go/internal/config"
	"zcode-go/internal/memory/store"
	internalui "zcode-go/internal/ui"
)

func main() {
	var win *mygo.Window
	var chatApp *internalui.ChatApp

	dispatcher := func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			fn()
		}
	}

	callbacks := &agent.StreamCallbacks{
		OnReasoning: func(chunk string) {
			if chatApp != nil {
				chatApp.AppendReasoningStream(chunk)
			}
		},
		OnText: func(chunk string) {
			if chatApp != nil {
				chatApp.AppendTextStream(chunk)
			}
		},
		// 工具生命周期：让工具卡在执行过程中就能显示 Running/Success/Failed。
		OnToolStart: func(ev agent.ToolEvent) {
			if chatApp != nil {
				chatApp.AppendToolStart(ev.CallID, ev.Name, ev.Input)
			}
		},
		OnToolEnd: func(ev agent.ToolEvent) {
			if chatApp != nil {
				chatApp.AppendToolEnd(ev.CallID, ev.Name, ev.Output, ev.Err != nil)
			}
		},
	}

	ctx := context.Background()
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{
		WorkspacePath: ".",
		Callbacks:     callbacks,
	})
	if err != nil {
		log.Fatalf("Failed to initialize CoFellow agent runtime: %v", err)
	}
	defer rt.Close()

	sess, err := rt.EnsureDefaultSession(".")
	if err != nil {
		log.Printf("Warning: failed to ensure default session: %v", err)
	}

	chatApp = internalui.NewChatApp(rt.TurnLoop, rt.SessStore, rt.MemStore, dispatcher)
	chatApp.PlanCtrl = rt.PlanCtrl
	chatApp.Scheduler = rt.Scheduler
	// 新建项目时可调起系统文件夹选择器（原生对话框，走 mygo Dialog 模块）。
	chatApp.OnPickFolder = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:     "选择源文件夹",
			Directory: true,
		})
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", nil
		}
		return paths[0], nil
	}
	// 附件：多选文件；是否内联由文件大小/类型决定（见 internal/ui/attachments.go）。
	chatApp.OnPickFiles = func() ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    "添加附件",
			Multiple: true,
		})
	}
	// 剪贴板图片（PNG）；没有图片时返回空。
	chatApp.OnPasteImage = func() ([]byte, error) {
		data := mygo.Clipboard.ReadImage()
		if len(data) == 0 {
			return nil, nil
		}
		return data, nil
	}
	// / 菜单技能快照：UI 只读副本，不持有 skills.Registry 指针。
	chatApp.SkillCatalog = func() []internalui.SkillItem {
		if rt.SkillReg == nil {
			return nil
		}
		list := rt.SkillReg.List()
		out := make([]internalui.SkillItem, 0, len(list))
		for _, s := range list {
			out = append(out, internalui.SkillItem{
				Name:        s.Name,
				Description: s.Description,
				Path:        s.Path,
				Content:     s.Content,
			})
		}
		return out
	}
	chatApp.OffPeakQueue = rt.OffPeakQueue
	// 启动时套用已保存的外观偏好（主题/字号），避免每次打开都回到默认值。
	if rt.Config != nil {
		chatApp.Appearance = rt.Config.Appearance
	}
	// 提问工具现在会阻塞等待用户作答：挂起/撤销时通知 UI 重绘卡片。
	if rt.PlanCtrl != nil {
		rt.PlanCtrl.SetNotify(func() {
			if chatApp != nil {
				chatApp.RefreshFromAgent()
			}
		})
	}
	chatApp.OnModelConfigUpdated = func(modelCfg config.ModelConfig) {
		_ = rt.UpdateModelConfig(modelCfg)
	}
	// 记忆总开关：初始状态来自磁盘配置（Runtime 已 Normalize，缺失字段按开启），
	// 用户在设置里切换时由 UI 先写盘，再回调这里热应用召回/提炼。
	chatApp.MemoryEnabled = rt.MemoryEnabled()
	chatApp.OnMemoryEnabledChanged = func(enabled bool) {
		rt.SetMemoryEnabled(enabled)
	}
	// 会话/项目切换：把运行时的工具根、提示词与记忆库绑到新工作区。
	chatApp.OnWorkspaceChanged = func(path string) *store.MemoryStore {
		if err := rt.SetWorkspace(path); err != nil {
			log.Printf("set workspace %q: %v", path, err)
			return nil
		}
		return rt.MemStore
	}
	// NewChatApp 启动时会自动加载最新会话；EnsureDefaultSession 可能选中另一个同工作区会话。
	// 这里显式再选一次，保证 CurrentSession 与 UI Messages/SourceIndex 指向同一个会话，
	// 并在 OnWorkspaceChanged 注入后完成工作区重绑（不能直接覆盖 CurrentSession）。
	if sess != nil {
		chatApp.SelectSession(sess.ID)
	}
	// 插件安装/启停后重建 skills 与 MCP 投影，保证开关立刻生效。
	chatApp.OnPluginsChanged = func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := rt.ReprojectPlugins(ctx); err != nil {
				log.Printf("reproject plugins: %v", err)
			}
		}()
	}
	// 插件投影诊断：详情页/管理页据此显示 MCP 启动失败、缺依赖、缺配置等真实原因。
	chatApp.PluginDiagnostics = rt.PluginDiagnostics
	// 退出时结束所有 PTY 会话，避免遗留 shell 进程。
	defer chatApp.CloseAllTerminals()

	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     fmt.Sprintf("%s - AI Work Partner (Pure Go Native)", config.AppName),
			Width:     1180,
			Height:    800,
			MinWidth:  960,
			MinHeight: 600,
			// 无边框一体化：去掉系统标题栏与边框，由自绘顶栏承担窗口拖拽、
			// 侧栏开关、底部终端与右侧面板控制（对齐原版 ZCode 的窗口观感，
			// 同时避开 KWin 在边框上放窗口菜单导致的空间浪费）。
			Frameless:            true,
			HideWindowButtons:    true,
			TrafficLightPosition: &mygo.Point{X: 12, Y: 12},
			Vibrancy:             mygo.VibrancySidebar,
			BackgroundColor:      "light-dark(#f8f8f8, #161616)",
			StateKey:             "main-window",
			Content:              ui.View(chatApp.View),
		})

		// 把原生窗口控制能力注入 UI 层：自绘顶栏的 — ▢ ✕ 直接驱动窗口。
		chatApp.OnMinimize = func() {
			win.Minimize()
		}
		chatApp.OnMaximize = func() {
			win.ToggleMaximize()
		}
		chatApp.OnClose = func() {
			// 按会话草稿：自绘关闭按钮退出前落盘，下次启动恢复每个会话自己的输入。
			chatApp.SaveDrafts()
			win.Close()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatalf("MyGo App runtime error: %v", err)
	}
}
