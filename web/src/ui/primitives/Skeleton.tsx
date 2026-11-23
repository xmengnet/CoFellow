const WIDTHS = [72, 54, 64, 48, 68, 58];

export function SkeletonRows({ rows = 5 }: { rows?: number }) {
  return (
    <div className="ui-skeleton-list" aria-hidden="true">
      {Array.from({ length: rows }, (_, index) => (
        <div className="ui-skeleton-row" key={index}>
          <span
            className="ui-skeleton-bar"
            style={{ width: `${WIDTHS[index % WIDTHS.length]}%` }}
          />
        </div>
      ))}
    </div>
  );
}
