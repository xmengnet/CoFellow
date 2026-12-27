package browser

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// SnapshotJS 给可交互元素打上 data-cofellow-ref 编号并输出页面文本。
// 编号是临时的：每次 snapshot 重新分配，页面导航后旧编号失效。
//
// chromedp 后端与 WebView 后端共用同一份脚本，避免两套编号规则漂移。
const SnapshotJS = `(() => {
  const maxOutlines = 120;
  const maxText = 6000;
  const visible = (el) => {
    const style = getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false;
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const clean = (s, max) => (s || '').replace(/\s+/g, ' ').trim().slice(0, max);
  const selector = 'a,button,input,textarea,select,[role="button"],[role="link"],[role="textbox"],[role="checkbox"],[role="menuitem"],[contenteditable="true"],summary';
  const nodes = Array.from(document.querySelectorAll(selector));
  let ref = 0;
  const lines = [];
  for (const el of nodes) {
    if (lines.length >= maxOutlines) break;
    if (!visible(el)) continue;
    ref += 1;
    el.setAttribute('data-cofellow-ref', String(ref));
    const tag = el.tagName.toLowerCase();
    const type = el.getAttribute('type');
    const name = clean(
      el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('name') ||
      el.innerText || (el.value !== undefined ? el.value : '') || el.getAttribute('title') || '', 100);
    const href = tag === 'a' ? el.getAttribute('href') || '' : '';
    let line = '[' + ref + '] <' + tag + (type ? ' type=' + type : '') + '>' + (name ? ' ' + name : '');
    if (href) line += ' -> ' + clean(href, 100);
    if (el.disabled) line += ' (disabled)';
    lines.push(line);
  }
  const text = clean(document.body ? document.body.innerText : '', maxText);
  return JSON.stringify({ title: document.title || '', url: location.href || '', outline: lines.join('\n'), text });
})()`

// FormatSnapshot 把 SnapshotJS 的 JSON 输出格式化成模型可读文本。
func FormatSnapshot(raw string) (string, error) {
	var snap struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Outline string `json:"outline"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return "", fmt.Errorf("解析页面快照失败：%w", err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "URL: %s\nTitle: %s\n\n", snap.URL, snap.Title)
	if strings.TrimSpace(snap.Outline) != "" {
		sb.WriteString("可交互元素（click/type 用方括号里的编号）：\n")
		sb.WriteString(snap.Outline)
		sb.WriteString("\n\n")
	}
	if strings.TrimSpace(snap.Text) != "" {
		sb.WriteString("页面文本：\n")
		sb.WriteString(snap.Text)
	}
	return ClampOutput(sb.String()), nil
}

// ClampOutput 截断过长的页面输出，避免一次 snapshot 撑爆上下文。
func ClampOutput(s string) string {
	const max = 12000
	if len(s) <= max {
		return s
	}
	end := max
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "\n…（输出过长已截断；可用 scroll 或更精确的 snapshot 继续）"
}
