import { useMemo } from 'react';
import clsx from 'clsx';
import { parseUnifiedDiff, type DiffLineKind } from '@shared/diff';
import './diff.css';

/**
 * Unified diff 逐行着色渲染。
 *
 * 解析口径来自 shared/diff.ts，与手机端 diff-view.tsx 同源：同一段落
 * 在两端不会一边算增加、一边算上下文。这里只负责把行分类翻译成样式，
 * 不做任何解析判断。
 */
export function DiffView({
  diff,
  className,
  fontSize,
}: {
  diff: string;
  className?: string;
  fontSize?: number;
}) {
  const lines = useMemo(() => parseUnifiedDiff(diff), [diff]);

  if (!diff.trim()) {
    return <div className="diff-view diff-view--empty">没有差异</div>;
  }

  return (
    <div className={clsx('diff-view', className)}>
      <div
        className="diff-view__inner"
        style={fontSize ? { fontSize } : undefined}
      >
        {lines.map((line, index) => (
          <div
            className="diff-view__line"
            data-kind={line.kind satisfies DiffLineKind}
            key={`${index}:${line.kind}`}
          >
            {line.text || ' '}
          </div>
        ))}
      </div>
    </div>
  );
}
