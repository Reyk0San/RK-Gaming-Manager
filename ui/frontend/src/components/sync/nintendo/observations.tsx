import { durationLabel, sharedTotal } from './activity';
import { useQuery } from '@tanstack/react-query';
import { nintendo, type Activity, type Revision } from '@/api/nintendo';
import { formatHoursPlayed } from '@/lib/game-utils';
import { gameKeys } from '@/hooks/use-games';

function Reading({ revision: r }: { revision: Revision }) {
  const o = r.observation;
  return (
    <li className="space-y-1 py-2">
      <div className="flex flex-wrap justify-between gap-x-3">
        <span>
          {o.activity_date
            ? o.activity_date + ' · ' + (o.played_on || 'Console unknown')
            : 'Cumulative'}
        </span>
        <strong title={o.duration.raw}>{durationLabel(o.duration)}</strong>
      </div>
      <div className="text-xs text-muted-foreground">
        {[
          r.outcome,
          r.state === r.outcome || (r.state === 'active' && r.outcome) ? null : r.state,
          r.from_csv && 'CSV',
          r.from_json && 'JSON',
          o.first_played_on && 'First played ' + o.first_played_on,
          o.last_played_on && 'Last played ' + o.last_played_on,
          o.played_days != null && o.played_days + (o.played_days === 1 ? ' day' : ' days'),
          o.source_updated_on &&
            'Updated ' + o.source_updated_on + ' ' + (o.source_updated_time || ''),
        ]
          .filter(Boolean)
          .join(' · ')}
      </div>
    </li>
  );
}

export function Observations({ activity: a }: { activity: Activity }) {
  const rows = a.revisions ?? [];
  const totals = rows.filter((r) => !r.observation.activity_date);
  const daily = rows.filter((r) => r.observation.activity_date);
  const switchDays = daily.filter(
    (r) => r.state === 'active' && r.observation.played_on === 'Nintendo Switch 2',
  );
  const known = switchDays.flatMap((r) => {
    const d = r.observation.duration;
    return d.minutes != null && ['exact', 'displayed'].includes(d.precision) ? [d.minutes] : [];
  });
  return (
    <div className="space-y-2 text-sm">
      {a.manual_hours != null && (
        <p className="font-medium">Manual time kept · {formatHoursPlayed(a.manual_hours)}</p>
      )}
      {a.platform_id && <p>Effective time · {formatHoursPlayed(a.effective_hours)}</p>}
      <ul className="divide-y">
        {totals.map((r, i) => (
          <Reading key={i} revision={r} />
        ))}
      </ul>
      {daily.length > 0 && (
        <details>
          <summary className="cursor-pointer py-2 font-medium">
            Daily observations ({daily.length})
          </summary>
          <p className="text-muted-foreground">Days are separate from the cumulative time.</p>
          {switchDays.length > 0 && (
            <p>
              Switch 2 ·{' '}
              {known.length
                ? formatHoursPlayed(known.reduce((a, b) => a + b, 0) / 60) + ' displayed'
                : 'No measured time'}{' '}
              · {switchDays.length - known.length} without a measured duration
            </p>
          )}
          <ul className="divide-y">
            {daily.map((r, i) => (
              <Reading key={i} revision={r} />
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

export function Continuity() {
  return (
    <p className="rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm">
      Shared playtime across consoles. Switch and Switch 2 can report the same hours. This total is
      not added to your collection to prevent double counting.
    </p>
  );
}

export function NintendoGameActivity({
  gameId,
  platformId,
}: {
  gameId: string;
  platformId: string;
}) {
  const history = useQuery({
    queryKey: [...gameKeys.detail(gameId), 'nintendo', platformId],
    queryFn: ({ signal }) => nintendo.history(signal, platformId),
  });
  if (history.isError)
    return <p role="alert">Nintendo activity unavailable. {history.error.message}</p>;
  return (
    history.data?.map((a) => (
      <section key={a.id} className="space-y-2 border-t pt-3 [overflow-wrap:anywhere]">
        <h5 className="text-sm font-semibold">Nintendo activity · {a.profile_key}</h5>
        {sharedTotal(a) && <Continuity />}
        <Observations activity={a} />
      </section>
    )) ?? null
  );
}
