import type { AchievementCategoryCount } from './types';
import { Progress } from '@/components/ui/progress';

interface AchievementSummaryProps {
  unlocked: number;
  total: number;
  syncedAt?: string | null;
  counts?: AchievementCategoryCount[];
  officialPercent?: number | null;
  formatDateTime: (date: string) => string;
}

export function AchievementSummary({
  unlocked,
  total,
  syncedAt,
  counts,
  officialPercent,
  formatDateTime,
}: AchievementSummaryProps) {
  const progress = total > 0 ? (unlocked / total) * 100 : null;
  const stats = [
    { label: 'Unlocked', value: unlocked },
    { label: 'Total', value: total },
    { label: 'Remaining', value: total - unlocked },
  ];

  return (
    <div className="space-y-4 rounded-lg border bg-muted/30 p-4 sm:p-5">
      <dl className="grid grid-cols-3 gap-3">
        {stats.map(({ label, value }) => (
          <div key={label} className="flex flex-col-reverse gap-0.5">
            <dt className="text-xs text-muted-foreground sm:text-sm">{label}</dt>
            <dd className="text-2xl font-semibold tabular-nums">{value}</dd>
          </div>
        ))}
      </dl>
      {progress !== null && (
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2 text-sm">
            <span className="text-muted-foreground">
              {counts ? 'Trophies unlocked' : 'Completion'}
            </span>
            <span className="font-semibold tabular-nums">{progress.toFixed(1)}%</span>
          </div>
          <Progress
            className="h-2"
            value={progress}
            aria-label="Achievement completion"
            getValueLabel={() => `${progress.toFixed(1)}%`}
          />
        </div>
      )}
      {officialPercent != null && (
        <p className="text-sm text-muted-foreground">
          Official PSN progress <strong className="text-foreground">{officialPercent}%</strong>
        </p>
      )}
      {counts && (
        <dl
          aria-label="Trophy counts by category"
          className="grid grid-cols-2 gap-2 sm:grid-cols-4"
        >
          {counts.map(({ category, unlocked, total }) => (
            <div key={category} className="rounded-md border bg-background/50 px-3 py-2">
              <dt className="text-xs capitalize text-muted-foreground">{category}</dt>
              <dd className="text-sm font-semibold tabular-nums">
                {unlocked} / {total}
              </dd>
            </div>
          ))}
        </dl>
      )}
      {syncedAt && (
        <p className="text-xs text-muted-foreground">
          Last successful sync <time dateTime={syncedAt}>{formatDateTime(syncedAt)}</time>
        </p>
      )}
    </div>
  );
}
