package plan

import (
	"os"
	"path/filepath"
	"strings"
)

// projectPlanDirName 是项目级扩展根（.cofellow）下的方案目录名。
const projectPlanDirName = "plans"

// plansGitignore 让方案快照默认不进版本库。
//
// 用目录级 .gitignore 而不是改项目根 .gitignore：方案是机器生成的本地数据，
// 不应要求用户先改仓库配置；确实想把方案入库时删掉这个文件即可。
const plansGitignore = "# CoFellow 方案快照，按会话生成，不入库\n*\n"

// ProjectPlanDir 返回项目内方案目录 <projectRoot>/.cofellow/plans。
//
// projectRoot 为空时返回空串，调用方回退到全局兜底目录（~/.cofellow/plans）：
// CLI 与无头用例没有项目身份，不能凭空造一个项目目录。
func ProjectPlanDir(projectRoot string) string {
	projectRoot = strings.TrimSpace(projectRoot)
	if projectRoot == "" {
		return ""
	}
	return filepath.Join(projectRoot, ".cofellow", projectPlanDirName)
}

// SessionPlanFileName 返回按会话区分的方案文件名 plan-<session>.md。
// 空会话返回空串：调用方改用时间戳命名（无身份的临时快照）。
func SessionPlanFileName(sessionID string) string {
	name := sanitizePlanName(sessionID)
	if name == "" {
		return ""
	}
	return "plan-" + name + ".md"
}

// SessionPendingPlanFileName 返回待审快照文件名 plan-<session>.pending.md。
//
// 待审与已批准必须分开：压缩后回注只认已批准文件，否则被驳回的方案
// 会被当成「用户已批准、继续做」重新塞回上下文。
func SessionPendingPlanFileName(sessionID string) string {
	name := SessionPlanFileName(sessionID)
	if name == "" {
		return ""
	}
	return strings.TrimSuffix(name, ".md") + ".pending.md"
}

// PlanFilePath 返回项目内已批准方案文件路径。
// projectRoot / sessionID 任一为空时返回空串，调用方走全局兜底或跳过。
func PlanFilePath(projectRoot, sessionID string) string {
	dir := ProjectPlanDir(projectRoot)
	name := SessionPlanFileName(sessionID)
	if dir == "" || name == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

// ensurePlansGitignore 在方案目录里放一份自包含的 .gitignore（尽力而为）。
//
// 写不进去不影响方案落盘：只读 checkout、盘满、目录被占成普通文件时，
// 方案仍应尽量保留可追溯性，与 ExitPlanMode 的既有降级语义一致。
func ensurePlansGitignore(dir string) {
	path := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(path); err == nil {
		return
	}
	_ = os.WriteFile(path, []byte(plansGitignore), 0o644)
}
