package extraction

// quality.go：提炼结果的耐久性闸门。
//
// 提示词里已经写了「不要记进度日志」，但那太软：模型看见「今天修了 A」
// 就想记一笔。实测本仓库 126 条记忆里 project 占 82 条，其中 21 条描述
// 以日期开头 —— 典型的逐次开发日志，把索引撑到两倍上限。
//
// 所以在 Go 侧再加一道闸：拦形态上明确不是耐久事实的条目。判定刻意保守，
// 宁可漏拦（多留一条）也不误杀（丢掉真约束）。

import (
	"regexp"
	"strings"

	"liyp.cc/cofellow/internal/memory/store"
)

var (
	// datePrefixRe 匹配「2026-12-01 …」「12/01 …」这类以日期开头的描述。
	datePrefixRe = regexp.MustCompile(`^\s*(20\d\d[-/年]\d{1,2}[-/月]\d{1,2}|\d{1,2}/\d{1,2})\s*[日]?\s*[：:，,\s]`)

	// progressVerbRe 匹配「完成 / 落地 / 修复了 / 新增了 / 已实现」这类
	// 描述「做过什么」的动词。只作为辅助信号，单独出现不构成拦截理由。
	progressVerbRe = regexp.MustCompile(`(完成|落地|实现|修复|新增|提交|合入|删除|重构|上线|跑通|接上|改好|调整了|更新了)`)

	// sessionScopeRe 匹配「本次 / 今天 / 刚刚 / 本轮」这类会话作用域词。
	sessionScopeRe = regexp.MustCompile(`(本次会话|本轮|今天|今日|昨天|刚刚|刚才|这次)`)

	// durableSignalRe 匹配「耐久约束」的信号词：出现即放行。
	//
	// 为什么用白名单而不是黑名单：记忆的价值在于「以后怎么做」，
	// 而「为什么 / 必须 / 禁止 / 约定 / 口径」正是这类知识的语言标记。
	// leadingProgressRe 匹配以「已完成 / 已实现 / 刚刚 / 已落地」起手的描述。
	leadingProgressRe = regexp.MustCompile(`^\s*(已完成|已实现|已落地|已修复|已合并|刚刚|刚才|本次|本轮)`)

	durableSignalRe = regexp.MustCompile(`(为什么|因为|必须|禁止|不得|约定|口径|规则|约束|默认|应该|不要|一律|始终|Always|Never)`)
)

// looksLikeProgressLog 报告一段文本是否像「逐次开发日志」。
//
// 判据是组合而非单点：
//   - 以日期开头 且 带进度动词 → 日志；
//   - 带会话作用域词 且 带进度动词 → 日志。
//
// 单看日期或单看动词都会误伤（「2026-12-01 确立：索引必须压缩」是真约束），
// 所以要求两个信号同时出现，并且正文里没有耐久信号词。
func looksLikeProgressLog(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if durableSignalRe.MatchString(t) {
		return false
	}

	hasVerb := progressVerbRe.MatchString(t)
	if !hasVerb {
		return false
	}
	// 「已完成：…」这种起手式本身就是日志形态，不需要日期或会话词。
	if leadingProgressRe.MatchString(t) {
		return true
	}
	return datePrefixRe.MatchString(t) || sessionScopeRe.MatchString(t)
}

// shouldSkipEntry 决定一条提炼结果是否应当丢弃。
//
// 只拦 project：user / feedback 本身就是「用户是谁、希望你怎样工作」，
// 天然是耐久事实，哪怕表述里带日期也不该被这条规则误杀。
func shouldSkipEntry(entry *store.MemoryEntry) bool {
	if entry == nil {
		return true
	}
	if entry.Type != store.TypeProject {
		return false
	}
	// 描述与正文都像日志才拦：正文里常有「为什么」的说明，
	// 只要正文给出约束就不该丢。
	return looksLikeProgressLog(entry.Description) && looksLikeProgressLog(entry.Content)
}
