import { describe, expect, it } from 'vitest';

import { isMermaidLang, mermaidHtml } from './mermaid-html';

describe('isMermaidLang', () => {
  it('识别 mermaid / mmd 别名', () => {
    expect(isMermaidLang('mermaid')).toBe(true);
    expect(isMermaidLang(' Mermaid ')).toBe(true);
    expect(isMermaidLang('mmd')).toBe(true);
    expect(isMermaidLang('js')).toBe(false);
    expect(isMermaidLang(undefined)).toBe(false);
  });
});

describe('mermaidHtml', () => {
  it('源码以 JSON 字面量注入，不破坏脚本结构', () => {
    const code = 'graph TD\nA[开始] --> B{"判断"}\nB --> C[结束]';
    const html = mermaidHtml(code, true);
    expect(html).toContain('cdn.jsdelivr.net/npm/mermaid');
    expect(html).toContain('"dark"');
    expect(html).toContain(JSON.stringify(code));
    // 渲染到独立容器，不能写回隐藏的源码节点（否则图也一起被隐藏）。
    expect(html).toContain('mermaid.render(');
    expect(html).not.toContain('mermaid.run(');
  });

  it('`</script>` 注入被转义', () => {
    const html = mermaidHtml('graph TD\nA["</script><script>alert(1)</script>"]', true);
    expect(html).not.toContain('</script><script>alert(1)');
    expect(html).toContain('\\u003c/script>');
  });

  it('浅色主题使用 default', () => {
    expect(mermaidHtml('graph TD\nA-->B', false)).toContain('"default"');
  });
});
