import { useEffect, useState } from 'react';

interface WorkingStatusRowProps {
  startedAt?: string | number;
}

export function WorkingStatusRow({ startedAt }: WorkingStatusRowProps) {
  const [elapsedMs, setElapsedMs] = useState(0);

  useEffect(() => {
    const start =
      typeof startedAt === 'number'
        ? startedAt
        : startedAt
        ? new Date(startedAt).getTime()
        : Date.now();

    const update = () => {
      setElapsedMs(Math.max(0, Date.now() - start));
    };
    update();
    const timer = setInterval(update, 100);
    return () => clearInterval(timer);
  }, [startedAt]);

  const seconds = (elapsedMs / 1000).toFixed(1);

  return (
    <div className="chat-working-status">
      <span className="chat-working-status__grid" aria-hidden="true">
        <svg width="13" height="13" viewBox="0 0 14 14" fill="currentColor">
          <rect x="2" y="1.5" width="2.8" height="2.8" rx="0.6" />
          <rect x="8.2" y="1.5" width="2.8" height="2.8" rx="0.6" />
          <rect x="2" y="5.6" width="2.8" height="2.8" rx="0.6" />
          <rect x="8.2" y="5.6" width="2.8" height="2.8" rx="0.6" />
          <rect x="2" y="9.7" width="2.8" height="2.8" rx="0.6" />
          <rect x="8.2" y="9.7" width="2.8" height="2.8" rx="0.6" />
        </svg>
      </span>
      <span className="chat-working-status__label">工作中 {seconds} 秒</span>
    </div>
  );
}
