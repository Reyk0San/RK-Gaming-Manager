import { AchievementSummary } from './achievement-summary';
import type { AchievementPage } from './types';

export function XboxAchievementSummary({
  details,
  formatDateTime,
}: {
  details: NonNullable<AchievementPage['xbox']>;
  formatDateTime: (date: string) => string;
}) {
  return (
    <div className="space-y-3">
      {details.historical && (
        <p role="status" className="text-sm text-muted-foreground">
          Latest sync did not confirm a complete snapshot. Showing the last complete observation.
        </p>
      )}
      <p className="text-sm text-muted-foreground">
        Collection sync {details.syncEnabled ? 'enabled' : 'disabled'}
      </p>
      {(details.manualUnlocked != null || details.manualTotal != null) && (
        <dl className="grid gap-2 rounded-md border p-3 text-sm sm:grid-cols-2">
          <div>
            <dt>Manual override</dt>
            <dd>
              {details.manualUnlocked ?? '—'} / {details.manualTotal ?? '—'}
            </dd>
          </div>
          <div>
            <dt>Effective collection progress</dt>
            <dd>
              {details.effectiveUnlocked ?? '—'} / {details.effectiveTotal ?? '—'}
            </dd>
          </div>
        </dl>
      )}
      {details.earnedScore != null && details.totalScore != null ? (
        <AchievementSummary
          xbox
          gamerscore
          unlocked={details.earnedScore}
          total={details.totalScore}
          formatDateTime={formatDateTime}
        />
      ) : (
        <div className="rounded-lg border p-4 text-sm">
          <h3 className="font-semibold">Gamerscore</h3>
          <p className="mt-1 text-muted-foreground">
            {details.earnedScore == null && details.totalScore == null
              ? 'Unavailable'
              : `Earned ${details.earnedScore == null ? 'unavailable' : `${details.earnedScore.toLocaleString()} G`} · Total ${details.totalScore == null ? 'unavailable' : `${details.totalScore.toLocaleString()} G`}`}
          </p>
        </div>
      )}
    </div>
  );
}
