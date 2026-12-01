// 统一 diff 的识别与解析（纯函数）。
//
// 工具输出形态并不统一：edit 会在摘要行后面附一段 unified diff，
// diff 工具则直接返回 diff。手机端只需要判断「这是 diff」并把每行
// 分成 增加/删除/上下文/头部 四类，渲染交给 diff-view.tsx。

export type DiffLineKind = 'meta' | 'hunk' | 'add' | 'del' | 'context';

export interface DiffLine {
  kind: DiffLineKind;
  text: string;
}

const META_PREFIXES = [
  'diff --git ',
  'index ',
  '--- ',
  '+++ ',
  'new file mode ',
  'deleted file mode ',
  'old mode ',
  'new mode ',
  'similarity index ',
  'rename from ',
  'rename to ',
  'Binary files ',
];

/** isUnifiedDiffText 与桌面 isDiffOutput 同口径：diff/edit 工具一律算。 */
export function isUnifiedDiffText(output: string, toolName?: string): boolean {
  const name = (toolName ?? '').toLowerCase();
  if (name === 'diff' || name === 'edit') return true;
  if (!output) return false;
  return output.includes('@@ ') || output.trimStart().startsWith('--- ') || /^diff --git /m.test(output);
}

/** parseUnifiedDiff 按行标注类型；文件头只在 hunk 外向 meta 归类。 */
export function parseUnifiedDiff(text: string): DiffLine[] {
  const lines = text.split(/\r?\n/);
  const out: DiffLine[] = [];
  let inHunk = false;
  for (const raw of lines) {
    if (!inHunk) {
      if (META_PREFIXES.some((prefix) => raw.startsWith(prefix))) {
        out.push({ kind: 'meta', text: raw });
        continue;
      }
      if (raw.startsWith('@@')) {
        inHunk = true;
        out.push({ kind: 'hunk', text: raw });
        continue;
      }
    } else if (raw.startsWith('@@')) {
      out.push({ kind: 'hunk', text: raw });
      continue;
    }
    if (inHunk && raw.startsWith('+')) {
      out.push({ kind: 'add', text: raw });
      continue;
    }
    if (inHunk && raw.startsWith('-')) {
      out.push({ kind: 'del', text: raw });
      continue;
    }
    out.push({ kind: 'context', text: raw });
  }
  return out;
}

/** diffStats 统计增加/删除行；没有 diff 特征时返回 null。 */
export function diffStats(text: string): { added: number; removed: number } | null {
  let added = 0;
  let removed = 0;
  let sawHunk = false;
  for (const line of parseUnifiedDiff(text)) {
    if (line.kind === 'hunk') sawHunk = true;
    else if (line.kind === 'add') added++;
    else if (line.kind === 'del') removed++;
  }
  if (!sawHunk && added === 0 && removed === 0) return null;
  return { added, removed };
}
