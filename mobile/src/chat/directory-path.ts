// 目录浏览器的纯路径工具。
//
// 单独拆成不依赖 React Native 的模块，才能进 vitest（组件本身不在 node 里跑）。
// 路径一律按桌面侧的**POSIX 风格**处理：手机端浏览的是电脑目录，Windows 桌面
// 由 Go 侧统一成正斜杠（filepath.ToSlash 之外的 api 输出目前就是原生分隔符，
// 这里只做展示层缩写，不参与真实路径拼接——真实路径始终用服务端回传的绝对值）。

/** abbreviateHome 把家目录前缀缩成 `~`，让路径栏不至于被开头吃掉半屏。 */
export function abbreviateHome(path: string, home: string): string {
  const p = path.trim();
  const h = home.trim();
  if (!p || !h) return p;
  // 去掉末尾分隔符再比，避免 `/home/u` 与 `/home/u/` 被当成不同前缀。
  const hTrim = h.replace(/[\\/]+$/, '');
  const pTrim = p.replace(/[\\/]+$/, '') || p;
  if (pTrim === hTrim) return '~';
  if (pTrim.startsWith(hTrim + '/') || pTrim.startsWith(hTrim + '\\')) {
    return '~' + pTrim.slice(hTrim.length);
  }
  return p;
}

/**
 * expandHome 把用户输入的 `~` / `~/xxx` 还原成绝对路径。
 *
 * 服务端也认 `~`，这里仍展开一次是为了：路径栏里用户手敲 `~/VSCode` 后，
 * 「进入」按钮能立刻显示成绝对路径，且判断「是否已在家目录」时不用两份口径。
 */
export function expandHome(path: string, home: string): string {
  const p = path.trim();
  const h = home.trim();
  if (!p.startsWith('~')) return p;
  if (!h) return p;
  const rest = p.slice(1); // "" / "/xxx" / "\xxx"
  if (!rest) return h;
  return h.replace(/[\\/]+$/, '') + rest;
}

/** parentDirectory 取上一级目录；已是根时返回空串（与服务端口径一致）。 */
export function parentDirectory(path: string): string {
  const p = path.trim();
  if (!p) return '';
  const normalized = p.replace(/[\\/]+$/, '');
  if (!normalized) return ''; // 输入就是 "/"
  const idx = Math.max(normalized.lastIndexOf('/'), normalized.lastIndexOf('\\'));
  if (idx < 0) return '';
  // 盘符根（C:\ / C:/）再上一级就没有了，与服务端「parent 为空」对齐。
  if (idx === 1 && normalized[1] === ':') return '';
  if (idx === 0) return ''; // POSIX 根 "/xxx"
  return normalized.slice(0, idx);
}

/** directoryBaseName 取目录最后一级名（新建项目时用它预填项目名称）。 */
export function directoryBaseName(path: string): string {
  const p = path.trim().replace(/[\\/]+$/, '');
  if (!p) return '';
  const idx = Math.max(p.lastIndexOf('/'), p.lastIndexOf('\\'));
  return idx >= 0 ? p.slice(idx + 1) : p;
}

/**
 * canGoUp 判断是否还能「上一级」。
 *
 * 服务端已经算好 parent（根目录为空串），但用户可能在路径栏里手动改过
 * 尚未提交的文本，展示层要用同一套规则实时判断，避免根目录还亮着「上一级」。
 */
export function canGoUp(path: string): boolean {
  return parentDirectory(path) !== '';
}
