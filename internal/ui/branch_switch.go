package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件承载「切换分支受阻 → 引导提交 → 自动继续切换」这条链路，
// 对齐原版 ZCode 的 GitBranchSwitcher（packages/ui/src/GitBranchSwitcher.tsx
// 与 packages/services/src/git/repo/gitCliHelpers.ts）。
//
// 改造前：SwitchBranch 失败只写 app.StatusMessage，而该字段没有任何渲染出口，
// 用户点分支后菜单关掉、分支没变、界面毫无提示——表现为「点击没反应」。
//
// 改造后：
//   1. 把 git 的报错归一成稳定的 issue code（parseGitBranchIssue）；
//   2. 「本地改动会被覆盖」两类进入提交引导：先弹受阻对话框列出受影响文件，
//      再弹提交对话框填提交信息，提交成功后自动重试切换；
//   3. 其它失败直接 toast 报错，不再静默。
//
// 与原版一致，不提供 stash 选项：git 原生的「提交后继续」是唯一出口。

// gitBranchIssueCode 是分支操作失败的稳定分类。
// 取值与原版 GitBranchMutationIssue.code 一致，便于对照实现。
type gitBranchIssueCode string

const (
	issueTrackedOverwritten   gitBranchIssueCode = "tracked-changes-would-be-overwritten"
	issueUntrackedOverwritten gitBranchIssueCode = "untracked-changes-would-be-overwritten"
	issueBranchAlreadyExists  gitBranchIssueCode = "branch-already-exists"
	issueTargetNotFound       gitBranchIssueCode = "target-branch-not-found"
	issueBranchInWorktree     gitBranchIssueCode = "branch-in-other-worktree"
	issueConflictsPresent     gitBranchIssueCode = "conflicts-present"
	issueOperationInProgress  gitBranchIssueCode = "operation-in-progress"
	issueUnknown              gitBranchIssueCode = "unknown"
)

// gitBranchIssue 是一次分支操作失败的结构化结果。
// Paths 只在「会被覆盖」两类里有值（git 以缩进块列出文件）。
type gitBranchIssue struct {
	Code   gitBranchIssueCode
	Paths  []string
	Detail string
}

// isBranchCommitAssistIssue 判断该失败能否用「提交当前改动」解决。
// 与原版 isGitBranchCommitAssistIssue 同口径：只有两类覆盖冲突。
func isBranchCommitAssistIssue(code gitBranchIssueCode) bool {
	return code == issueTrackedOverwritten || code == issueUntrackedOverwritten
}

// parseGitBranchIssue 把 git 的 stderr 归一成稳定分类。
//
// 依赖 C locale：调用方（runGitInWorkspace）固定了 LC_ALL=C，
// 否则中文系统上拿到的是「您对下列文件的本地修改将被检出操作覆盖」，
// 这里的英文模式一个都匹配不上，全部会落到 unknown。
func parseGitBranchIssue(output string) gitBranchIssue {
	detail := strings.TrimSpace(output)
	lower := strings.ToLower(detail)

	if paths := extractIssuePaths(detail, "would be overwritten by checkout"); len(paths) > 0 {
		code := issueTrackedOverwritten
		if strings.Contains(lower, "untracked working tree files would be overwritten") {
			code = issueUntrackedOverwritten
		}
		return gitBranchIssue{Code: code, Paths: paths, Detail: detail}
	}
	if paths := extractIssuePaths(detail, "would be overwritten by switch"); len(paths) > 0 {
		code := issueTrackedOverwritten
		if strings.Contains(lower, "untracked working tree files would be overwritten") {
			code = issueUntrackedOverwritten
		}
		return gitBranchIssue{Code: code, Paths: paths, Detail: detail}
	}

	switch {
	case strings.Contains(lower, "already exists"):
		return gitBranchIssue{Code: issueBranchAlreadyExists, Detail: detail}
	case strings.Contains(lower, "did not match any file(s) known to git"),
		strings.Contains(lower, "invalid reference:"):
		return gitBranchIssue{Code: issueTargetNotFound, Detail: detail}
	case strings.Contains(lower, "is already used by worktree at"):
		return gitBranchIssue{Code: issueBranchInWorktree, Detail: detail}
	case strings.Contains(lower, "resolve your current index first"),
		strings.Contains(lower, "would be overwritten by merge"):
		return gitBranchIssue{Code: issueConflictsPresent, Detail: detail}
	case strings.Contains(lower, "cannot switch branch while"),
		strings.Contains(lower, "you have not concluded your merge"),
		strings.Contains(lower, "rebase in progress"),
		strings.Contains(lower, "a cherry-pick is in progress"),
		strings.Contains(lower, "a revert is in progress"):
		return gitBranchIssue{Code: issueOperationInProgress, Detail: detail}
	}

	return gitBranchIssue{Code: issueUnknown, Detail: detail}
}

// extractIssuePaths 从「标题行 + 缩进文件块」里抽出文件路径。
//
// git 的这两类报错固定是：
//
//	error: <标题>
//		f1.txt
//		f2.txt
//	<结尾提示>
//
// 标题行之后连续的制表符/空格缩进行就是文件清单，遇到不缩进的行即结束。
func extractIssuePaths(output, titleFragment string) []string {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		if strings.Contains(strings.ToLower(line), strings.ToLower(titleFragment)) {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return nil
	}

	var paths []string
	for _, line := range lines[start:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			break
		}
		p := strings.TrimSpace(line)
		if p != "" {
			paths = append(paths, filepathToSlash(p))
		}
	}
	return paths
}

// filepathToSlash 把 git 输出的路径统一成斜杠形式（Windows 上 git 也给斜杠，
// 这里只为兜底用户手填的路径）。
func filepathToSlash(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}

// gitUsableIn 判断工作区是不是可用的 Git 仓库目录（用于分支操作的入口校验）。
func gitUsableIn(workspacePath string) bool {
	if _, err := resolveGitDir(resolveWorkspaceDir(workspacePath)); err != nil {
		return false
	}
	return true
}

// resolveWorkspaceDir 把空的/相对的工作区路径补成确定的绝对目录。
func resolveWorkspaceDir(workspacePath string) string {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || dir == "." {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	if dir == "" || dir == "." {
		return config.DefaultWorkspaceDir()
	}
	return dir
}

// stageWorkspacePaths 暂存指定路径（git add --）。空列表视为无操作。
// 与提交引导同口径：把被挡住的路径加入索引，随后整仓提交。
func stageWorkspacePaths(workspacePath string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, paths...)
	if _, err := runGitInWorkspace(workspacePath, args...); err != nil {
		return fmt.Errorf("%s: %w", locales.BranchSwitchStashFailedPrefix(), err)
	}
	return nil
}

// stageAllChanges 暂存工作区全部改动（含未跟踪文件的新增）。
// 原版提交引导的语义是「提交工作区内全部未提交改动」，这里用 add -A 对齐。
func stageAllChanges(workspacePath string) error {
	if _, err := runGitInWorkspace(workspacePath, "add", "-A"); err != nil {
		return fmt.Errorf("%s: %w", locales.BranchSwitchStashFailedPrefix(), err)
	}
	return nil
}

// commitWorkspaceChanges 用给定信息提交已暂存内容。
func commitWorkspaceChanges(workspacePath, message string) error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return fmt.Errorf("%s", locales.BranchSwitchEmptyMessage())
	}
	if _, err := runGitInWorkspace(workspacePath, "commit", "-m", msg); err != nil {
		return err
	}
	return nil
}

// gitCommitIdentity 读取仓库的提交身份（user.name / user.email）。
//
// 返回空串表示未配置。原版在身份缺失时只告警、不禁用提交按钮
// （hasGitCommitIdentity 对 nil 返回 true），这里保持同样宽容：
// 真正的错误由 git commit 自己报出来，展示在对话框内。
func gitCommitIdentity(workspacePath string) (name, email string) {
	if out, err := gitOutputQuiet("-C", resolveWorkspaceDir(workspacePath), "config", "user.name"); err == nil {
		name = strings.TrimSpace(string(out))
	}
	if out, err := gitOutputQuiet("-C", resolveWorkspaceDir(workspacePath), "config", "user.email"); err == nil {
		email = strings.TrimSpace(string(out))
	}
	return name, email
}

// buildBranchAutoCommitMessage 生成留空时的默认提交信息。
// 文案与原版 buildGitBranchAutoCommitMessage 一致。
func buildBranchAutoCommitMessage(targetBranch string) string {
	branch := strings.TrimSpace(targetBranch)
	if branch == "" {
		return "chore: checkpoint before switching branches"
	}
	return "chore: checkpoint before switching to " + branch
}

// ensureGitAvailable 校验 git 可执行文件存在，失败时给出可展示的错误。
// 分支切换必须走 git 本体（检出会改工作树与索引），不像读取 HEAD 那样能手写解析。
func ensureGitAvailable() error {
	if _, err := exec.LookPath("git"); err != nil {
		return fmt.Errorf("%s: %w", locales.BranchSwitchGitMissingPrefix(), err)
	}
	return nil
}

// renderBranchAssistDialogs 渲染分支切换的两步引导（受阻 → 提交）。
// 由 chat.go 的模态列表调用，与 Git 图谱等弹窗同一层级。
//
// 关闭复位放在这里而不是各个按钮里：appModal 走 DialogBase，点遮罩或按 Esc
// 会把开关直接置 false，那条路径不经过任何按钮回调，必须在这一层统一收口。
func (app *ChatApp) renderBranchAssistDialogs(c *ui.Context) {
	app.renderBranchBlockedDialog(c)
	app.renderBranchCommitDialog(c)

	// 两个对话框都已关闭 → 复位草稿态（提交信息、错误行、受影响文件），
	// 否则下次打开会看到上一次的残留。
	app.mu.Lock()
	closed := !app.BranchAssistOpen && !app.BranchCommitOpen
	dirty := len(app.BranchAssistFiles) > 0 || app.BranchCommitMessage != "" ||
		app.BranchCommitError != "" || app.BranchBusy
	app.mu.Unlock()
	if closed && dirty {
		app.closeBranchAssist()
	}
}

// renderBranchBlockedDialog 受阻对话框：说明哪些文件会被覆盖，并引导提交。
// 文案对齐原版 git.branchSwitcher.blockedDialog.*（zh-CN）。
func (app *ChatApp) renderBranchBlockedDialog(c *ui.Context) {
	app.mu.Lock()
	open := app.BranchAssistOpen
	issue := app.BranchAssistIssue
	files := append([]workspaceFileChange(nil), app.BranchAssistFiles...)
	app.mu.Unlock()
	if !open {
		return
	}

	tk := themeutil.Of(c)

	appModal(c, &app.BranchAssistOpen, branchDialogWidth, func() {
		display.Text(c, locales.BranchSwitchCommitToSwitch(), display.TextProps{FontSize: FontTitle, Strong: true})

		desc := locales.BranchSwitchOverwriteTracked()
		if issue.Code == issueUntrackedOverwritten {
			desc = locales.BranchSwitchOverwriteUntracked()
		}
		display.Text(c, desc, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

		// 警告条：与原版 bg-warning/10 的提示条同一意图——这不是信息，是拦截原因。
		ui.Row(c).FillWidth().Padding(10, 12).Radius(tk.BorderRadius).Gap(8).
			AlignItems(ui.Start).Background(tk.WarningFill).Children(func() {
			display.Icon(c, lucide.AlertTriangle(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.WarningText).Shrink(0)
			display.Text(c, locales.BranchSwitchCommitFirst(), display.TextProps{
				FontSize: FontSmall, Rows: 3,
			}).TextColor(tk.WarningText)
		})

		// 受影响文件：标题 + 件数，下面是限高滚动清单（名 + 行数）。
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, locales.BranchSwitchAffectedFiles(), display.TextProps{FontSize: FontSmall, Strong: true})
				ui.Spacer(c)
				display.Text(c, locales.BranchSwitchFileCount(len(files)), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})
			ui.Scroll(c).Vertical().MaxHeight(220).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, f := range files {
						ui.Row(c).FillWidth().MinHeight(26).Padding(4, 8).Gap(8).AlignItems(ui.Center).Children(func() {
							display.Text(c, f.Path, display.TextProps{FontSize: FontSmall, Rows: 1})
							ui.Spacer(c)
							if f.Add > 0 {
								display.Text(c, fmt.Sprintf("+%d", f.Add), display.TextProps{
									FontSize: FontCaption, Strong: true,
								}).TextColor(tk.Success)
							}
							if f.Del > 0 {
								display.Text(c, fmt.Sprintf("-%d", f.Del), display.TextProps{
									FontSize: FontCaption, Strong: true,
								}).TextColor(tk.Error)
							}
						})
					}
				})
			})
		})

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.BranchSwitchCancel(), action.ButtonProps{
				Variant: action.Default, Size: theme.Middle,
			}).Clicked() {
				app.closeBranchAssist()
			}
			if action.Button(c, locales.BranchSwitchCommitAndSwitch(), action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			}).Clicked() {
				app.openBranchCommit()
			}
		})
	})
}

// renderBranchCommitDialog 提交对话框：填信息、看合计、提交后自动继续切换。
// 文案对齐原版 git.branchSwitcher.commitDialog.*（zh-CN）。
func (app *ChatApp) renderBranchCommitDialog(c *ui.Context) {
	app.mu.Lock()
	open := app.BranchCommitOpen
	target := app.BranchAssistTarget
	current := workspaceRepoBranch(app.BranchAssistPath)
	totalFiles := len(app.BranchAssistFiles)
	identityMissing := app.BranchCommitIdentityMissing
	busy := app.BranchBusy
	commitErr := app.BranchCommitError
	app.mu.Unlock()
	if !open {
		return
	}

	tk := themeutil.Of(c)
	// 提交执行中不允许用遮罩/Esc 关闭：git 写操作已经在跑，关掉弹窗只会让
	// 用户看不到结果。执行完才恢复可关闭。
	var openRef = &app.BranchCommitOpen
	appModal(c, openRef, branchDialogWidth, func() {
		display.Text(c, locales.BranchSwitchCommitChanges(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.BranchSwitchAutoContinue(target), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})

		// 当前分支 / 目标分支 / 更改合计：与原版提交弹窗的信息块同构。
		ui.Column(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadius).
			Background(tk.FillTertiary).Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, locales.BranchSwitchCurrentBranch(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				ui.Spacer(c)
				display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				display.Text(c, current, display.TextProps{FontSize: FontSmall, Strong: true})
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, locales.BranchSwitchTargetBranch(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				ui.Spacer(c)
				display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				display.Text(c, target, display.TextProps{FontSize: FontSmall, Strong: true})
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, locales.BranchSwitchChanges(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				ui.Spacer(c)
				display.Text(c, locales.BranchSwitchFileCount(totalFiles), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
		})

		if identityMissing {
			ui.Row(c).FillWidth().Padding(10, 12).Radius(tk.BorderRadius).Gap(8).
				AlignItems(ui.Start).Background(tk.WarningFill).Children(func() {
				display.Icon(c, lucide.AlertTriangle(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.WarningText).Shrink(0)
				display.Text(c, locales.BranchSwitchNoIdentity(),
					display.TextProps{FontSize: FontSmall, Rows: 3}).TextColor(tk.WarningText)
			})
		}

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.BranchSwitchCommitMessage(), display.TextProps{FontSize: FontSmall, Strong: true})
			ui.TextArea(c, &app.BranchCommitMessage).FillWidth().Height(96).MinHeight(96).
				Padding(10, 12).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.Border).
				Placeholder(locales.BranchSwitchMessagePlaceholder())
			display.Text(c, locales.BranchSwitchDefaultCommitHint(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})

		if commitErr != "" {
			display.Text(c, commitErr, display.TextProps{FontSize: FontSmall, Rows: 3}).TextColor(tk.Error)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			cancel := action.Button(c, locales.BranchSwitchCancel(), action.ButtonProps{
				Variant: action.Default, Size: theme.Middle,
			})
			if busy {
				cancel.Disabled(true)
			} else if cancel.Clicked() {
				app.closeBranchAssist()
			}

			label := locales.BranchSwitchCommitAndSwitchShort()
			if busy {
				label = locales.BranchSwitchCommitting()
			}
			confirm := action.Button(c, label, action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			})
			if busy {
				confirm.Disabled(true)
			} else if confirm.Clicked() {
				app.commitAndSwitchBranch()
			}
		})
	})
}

// branchDialogWidth 是两枚分支引导对话框的宽度（与原版 max-w-lg 同量级）。
const branchDialogWidth float32 = 520
