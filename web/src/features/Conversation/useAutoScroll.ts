import { useCallback, useLayoutEffect, useRef, useState } from 'react';

/**
 * 会话滚动：只有用户仍在底部附近时才跟随新内容；
 * 用户向上阅读时不被强制拉回，底部出现“回到底部”按钮。
 */
export function useAutoScroll(resetKey: string | null, content: unknown, threshold = 80) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const atBottomRef = useRef(true);
  const lastKeyRef = useRef(resetKey);
  const [atBottom, setAtBottom] = useState(true);

  const updateAtBottom = useCallback(() => {
    const element = scrollRef.current;
    if (!element) return;
    const distance = element.scrollHeight - element.scrollTop - element.clientHeight;
    const next = distance <= threshold;
    atBottomRef.current = next;
    setAtBottom(next);
  }, [threshold]);

  useLayoutEffect(() => {
    const element = scrollRef.current;
    if (!element) return;

    if (lastKeyRef.current !== resetKey) {
      lastKeyRef.current = resetKey;
      element.scrollTop = element.scrollHeight;
      atBottomRef.current = true;
      setAtBottom(true);
      return;
    }

    if (atBottomRef.current) {
      element.scrollTop = element.scrollHeight;
    }
  }, [resetKey, content]);

  const scrollToBottom = useCallback(() => {
    const element = scrollRef.current;
    if (!element) return;
    element.scrollTo({ top: element.scrollHeight, behavior: 'smooth' });
    atBottomRef.current = true;
    setAtBottom(true);
  }, []);

  return { scrollRef, atBottom, onScroll: updateAtBottom, scrollToBottom };
}
