import type { AchievementCategoryCount } from './types';
import { cn } from '@/lib/utils';
import { Progress } from '@/components/ui/progress';

interface AchievementSummaryProps {
  unlocked: number;
  xbox?: boolean;
  gamerscore?: boolean;
  total: number;
  syncedAt?: string | null;
  counts?: AchievementCategoryCount[];
  officialPercent?: number | null;
  formatDateTime: (date: string) => string;
}

export function AchievementSummary({
  unlocked,
  total,
  xbox,
  gamerscore,
  syncedAt,
  counts,
  officialPercent,
  formatDateTime,
}: AchievementSummaryProps) {
  const progress = total > 0 ? (unlocked / total) * 100 : null;
  const stats = [
    { label: gamerscore ? 'Earned' : 'Unlocked', value: unlocked },
    { label: 'Total', value: total },
    { label: 'Remaining', value: total - unlocked },
  ];

  const displayPercent = progress?.toFixed(xbox ? 2 : 1);
  const formatValue = (value: number) => (gamerscore ? `${value.toLocaleString()} G` : value);
  return (
    <div className="space-y-4 rounded-lg border bg-muted/30 p-4 sm:p-5">
      {gamerscore && <h3 className="text-sm font-semibold">Gamerscore</h3>}
      <dl className="grid grid-cols-3 gap-3">
        {stats.map(({ label, value }) => (
          <div key={label} className="flex flex-col-reverse gap-0.5">
            <dt className="text-xs text-muted-foreground sm:text-sm">{label}</dt>
            <dd
              className={cn(
                'font-semibold tabular-nums',
                xbox ? 'break-words text-lg sm:text-2xl' : 'text-2xl',
              )}
            >
              {formatValue(value)}
            </dd>
          </div>
        ))}
      </dl>
      {progress !== null && (
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2 text-sm">
            <span className="text-muted-foreground">
              {gamerscore ? 'Gamerscore earned' : counts ? 'Trophies unlocked' : 'Completion'}
            </span>
            <span className="font-semibold tabular-nums">{displayPercent}%</span>
          </div>
          <Progress
            className={xbox ? 'h-2 [&>div]:bg-green-700 dark:[&>div]:bg-green-400' : 'h-2'}
            value={progress}
            aria-label={gamerscore ? 'Gamerscore completion' : 'Achievement completion'}
            getValueLabel={() => `${displayPercent}%`}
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
          {xbox ? 'Last achievement observation' : 'Last successful sync'}{' '}
          <time dateTime={syncedAt}>{formatDateTime(syncedAt)}</time>
        </p>
      )}
    </div>
  );
}
