package config

import (
	"os"
	"path/filepath"
	"strings"
)

// bots.go：即时通讯平台接入（Telegram / 飞书）的配置段。
//
// 这一段只描述「怎么连上平台」与「消息落在哪个工作区」，
// 不含任何会话/路由状态——路由是纯函数 + 绑定表（internal/im.RouteKey、
// session_routes），不写进 config.json，否则手改配置就能把消息路由到别人的会话。
//
// 安全口径：字段含 bot token / app secret，config.json 本身是 0600
// （见 SaveConfig），这些值**不进日志**。诊断日志只打平台名与启用状态。

// BotsConfig 是 IM 平台接入的总配置。
//
// 两个平台各自的字段完全独立：关掉 telegram 不影响 feishu，
// 也不会因为某平台缺凭据就让进程起不来（只跳过该平台并记一条日志）。
type BotsConfig struct {
	Telegram BotPlatformConfig `json:"telegram,omitempty"`
	Feishu   BotPlatformConfig `json:"feishu,omitempty"`
}

// BotPlatformConfig 是单个平台的接入配置。
//
// 两个平台共用同一个结构体而不是各写一份：
// 字段少、语义重合（开关 / 凭据 / 工作区 / 审批开关），
// 各平台用不到的字段留空即可。分成两份只会让 Normalize 与 UI 各写两遍。
//
// 凭据字段的平台差异：
//   - Telegram：Token（getMe 与 sendMessage 都用它）；
//   - 飞书：AppID + AppSecret（换 tenant_access_token），事件订阅另需
//     VerificationToken 校验来源。
//
// Token / AppSecret 只在这里持久化，运行期由 adapter 从内存读，
// 不写日志、不进事件、不回投给客户端。
type BotPlatformConfig struct {
	// Enabled 是总开关。缺省 false：新装用户不会因为配了一段 JSON
	// 就意外冒出一个能操作本机的机器人。
	Enabled bool `json:"enabled,omitempty"`
	// Token 是 Telegram bot token（`123456:ABC-DEF…`）。飞书留空。
	Token string `json:"token,omitempty"`
	// AppID / AppSecret 是飞书自建应用的凭据。Telegram 留空。
	AppID     string `json:"appId,omitempty"`
	AppSecret string `json:"appSecret,omitempty"`
	// VerificationToken 是飞书事件订阅的校验 token。
	// 飞书 webhook 会把 token 放在回调里，对不上就丢弃事件（fail-closed）。
	VerificationToken string `json:"verificationToken,omitempty"`
	// WorkspacePath 是该平台新建会话的默认工作区。
	//
	// 空表示「用进程当前目录」——这是单机本地使用的合理默认；
	// 多工作区用户应显式配置，否则 bot 读写的是启动目录而不是他以为的项目。
	// 支持 `~/xxx` 展开（手写配置时最常用的形式）。
	WorkspacePath string `json:"workspacePath,omitempty"`
	// AllowApproval 决定 bot 能否处理权限审批（permission.asked）。
	//
	// 默认 false，且这里是普通 bool 而不是 *bool：本段的默认值就是「不允许」，
	// 零值与默认值一致，不需要用指针区分「缺失」与「显式 false」。
	//
	// 为什么默认关闭：审批等价于「在本机执行任意命令」，一条被伪造的
	// 群消息就能拿到本机控制权。默认只让 bot 回答问题、拒绝审批请求
	// 并在卡片上提示「请在桌面确认」。
	AllowApproval bool `json:"allowApproval,omitempty"`
}

// Normalize 把缺失字段收敛到可执行状态。
//
// 只做三件事，且都不改变用户的显式选择：
//   - 去掉凭据与路径的首尾空白（手写 JSON 常见）；
//   - 展开 WorkspacePath 里的 `~`；
//   - 把「开关打开但凭据不全」收敛为关闭。
//
// 最后一条是有意为之：Enabled=true 而 Token 为空时，宿主若照启动
// 会每 50 秒拿空 token 打一次 getUpdates，被平台 401 反复拒绝，
// 日志刷满却什么也做不了。这里直接关掉，让「没配好」表现为「没启用」。
func (b *BotPlatformConfig) Normalize() {
	b.Token = strings.TrimSpace(b.Token)
	b.AppID = strings.TrimSpace(b.AppID)
	b.AppSecret = strings.TrimSpace(b.AppSecret)
	b.VerificationToken = strings.TrimSpace(b.VerificationToken)
	b.WorkspacePath = expandHomePath(b.WorkspacePath)
	if b.Enabled && !b.hasCredentials() {
		b.Enabled = false
	}
}

// hasCredentials 报告该平台的凭据是否齐全（不区分平台，两套任一齐全即可）。
//
// 不按平台名判断：结构体两个平台共用，平台差异由 BotsConfig 的
// TelegramReady / FeishuReady 负责解释，这里只回答「有没有东西可用」。
func (b BotPlatformConfig) hasCredentials() bool {
	if strings.TrimSpace(b.Token) != "" {
		return true
	}
	return strings.TrimSpace(b.AppID) != "" && strings.TrimSpace(b.AppSecret) != ""
}

// ExpandWorkspace 返回展开 `~` 后的工作区路径；空串表示未配置。
//
// 返回空串而不是 "."：调用方（会话创建）自己决定默认工作区，
// 这里替它决定会把「未配置」和「显式配置为当前目录」混为一谈。
func (b BotPlatformConfig) ExpandWorkspace() string {
	return expandHomePath(b.WorkspacePath)
}

// Normalize 收敛两个子段。
func (b *BotsConfig) Normalize() {
	b.Telegram.Normalize()
	b.Feishu.Normalize()
}

// TelegramReady 报告 Telegram 适配器是否应启动：开关打开且 token 非空。
//
// 宿主按这个判断决定是否拉起 long-poll 循环；false 时**零副作用**
// （不起 goroutine、不建锁文件、不写日志噪音）。
func (b BotsConfig) TelegramReady() bool {
	return b.Telegram.Enabled && strings.TrimSpace(b.Telegram.Token) != ""
}

// FeishuReady 报告飞书适配器是否应启动：开关打开且 appId/appSecret 齐全。
//
// 飞书还要 VerificationToken 才能校验回调来源，那个在注册 webhook 时
// 由调用方判断（缺 token 时可以只发不收，例如只做定时任务回推）。
func (b BotsConfig) FeishuReady() bool {
	return b.Feishu.Enabled &&
		strings.TrimSpace(b.Feishu.AppID) != "" &&
		strings.TrimSpace(b.Feishu.AppSecret) != ""
}

// AnyReady 报告是否至少有一个平台需要启动。
func (b BotsConfig) AnyReady() bool {
	return b.TelegramReady() || b.FeishuReady()
}

// EnabledPlatforms 返回已启用平台的标识（"telegram" / "feishu"），供日志使用。
//
// 只返回名字，不带凭据——调用方拿它打一条「启动了哪些平台」即可。
func (b BotsConfig) EnabledPlatforms() []string {
	out := make([]string, 0, 2)
	if b.TelegramReady() {
		out = append(out, "telegram")
	}
	if b.FeishuReady() {
		out = append(out, "feishu")
	}
	return out
}

// expandHomePath 展开路径开头的 `~` 与 `~/`，其余原样保留。
//
// 不做 filepath.Abs：配置里的相对路径相对**进程工作目录**，
// 在桌面版里就是用户启动应用的目录，这个语义是可预期的；
// 转成绝对路径会把「换目录启动」的行为差异抹平，反而更难排查。
func expandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
		return p
	}
	if !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	return filepath.Join(home, p[2:])
}
