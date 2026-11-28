// Mermaid 的纯函数部分：语言识别与 HTML 模板。
//
// 独立成无 RN 依赖的模块，供 vitest 直接测试注入边界；组件在 mermaid.tsx。

const MERMAID_CDN = 'https://cdn.jsdelivr.net/npm/mermaid@11.4.1/dist/mermaid.min.js';

/** isMermaidLang 识别围栏语言别名。 */
export function isMermaidLang(lang: string | undefined): boolean {
  const value = (lang ?? '').trim().toLowerCase();
  return value === 'mermaid' || value === 'mmd';
}

/**
 * mermaidHtml 生成 WebView 文档。
 *
 * 源码以 JSON 字面量注入并通过 textContent 写入，避免 `</script>` / HTML
 * 被当成结构解析；纯函数便于单测钉住注入边界。
 */
export function mermaidHtml(code: string, dark: boolean): string {
  const literal = JSON.stringify(code).replace(/</g, '\\u003c');
  const theme = dark ? 'dark' : 'default';
  return `<!doctype html>
<html>
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=1" />
<style>
  html, body { margin: 0; padding: 0; background: transparent; width: 100%; }
  #box { width: 100%; box-sizing: border-box; padding: 8px; }
  #src { margin: 0; visibility: hidden; height: 0; overflow: hidden; }
  #out { width: 100%; display: flex; justify-content: center; }
  #out svg { display: block; width: 100% !important; height: auto !important; max-width: 100% !important; }
  .error { font: 12px/1.5 monospace; color: #c4342b; white-space: pre-wrap; padding: 4px; width: 100%; }
</style>
<script src="${MERMAID_CDN}"></script>
</head>
<body>
<div id="box"><pre id="src"></pre><div id="out"></div></div>
<script>
(function () {
  var code = ${literal};
  var source = document.getElementById('src');
  source.textContent = code;
  function post(value) {
    if (window.ReactNativeWebView) window.ReactNativeWebView.postMessage(String(value));
  }
  function reportHeight() {
    var box = document.getElementById('box');
    var height = box ? box.getBoundingClientRect().height : document.documentElement.scrollHeight;
    post(Math.ceil(height));
  }
  function showSource(message) {
    var out = document.getElementById('out');
    out.innerHTML = '';
    var pre = document.createElement('pre');
    pre.className = 'error';
    pre.textContent = 'Mermaid 渲染失败：' + message + '\\n\\n' + code;
    out.appendChild(pre);
    reportHeight();
    post('err:' + message);
  }
  if (!window.mermaid) {
    showSource('渲染库加载失败（可能离线）');
    return;
  }
  try {
    mermaid.initialize({
      startOnLoad: false,
      theme: ${JSON.stringify(theme)},
      securityLevel: 'strict',
      themeVariables: { background: 'transparent' },
    });
    // 用 render() 输出到独立容器：源码节点保持隐藏，不能把 SVG 写回它
    // （visibility:hidden 会把图一起藏掉，这是首版空白的原因）。
    mermaid.render('mmd_' + Math.random().toString(36).slice(2), code)
      .then(function (result) {
        var out = document.getElementById('out');
        out.innerHTML = result.svg;
        if (result.bindFunctions) result.bindFunctions(out);
        reportHeight();
      })
      .catch(function (e) { showSource(e && e.message ? e.message : String(e)); });
  } catch (e) {
    showSource(e && e.message ? e.message : String(e));
  }
  window.addEventListener('load', reportHeight);
  setTimeout(reportHeight, 400);
  setTimeout(reportHeight, 1500);
})();
</script>
</body>
</html>`;
}

