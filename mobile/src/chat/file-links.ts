// Markdown 本地链接解析：只接管工作区文件，不接管 http(s)/mailto 等外链。

export function localPathFromHref(href: string): string | null {
  const raw = (href ?? '').trim();
  if (!raw || raw.startsWith('#')) return null;
  if (/^(https?:|mailto:|tel:|data:|blob:)/i.test(raw)) return null;
  if (raw.startsWith('//')) return null;

  let path = raw;
  if (/^file:\/\//i.test(path)) {
    path = path.replace(/^file:\/\//i, '');
    try {
      path = decodeURIComponent(path);
    } catch {
      // 保留原串，交给服务端报路径不存在。
    }
  }
  // 去掉 query / fragment；代码链接常见 `chat.go#L12`、`chat.go?plain=1`。
  path = path.split('#')[0].split('?')[0];
  // 去掉 `:12` / `:12:3` 行号后缀（只在看起来像文件路径时）。
  const lineSuffix = /^(.*\.[^./\\]+):\d+(?::\d+)?$/.exec(path);
  if (lineSuffix) path = lineSuffix[1];
  return path.trim() || null;
}
