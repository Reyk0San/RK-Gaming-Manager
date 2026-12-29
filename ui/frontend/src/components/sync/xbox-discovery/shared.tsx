import { useState } from 'react';
import { Gamepad2 } from 'lucide-react';
import type { XboxTitle } from '@/api/xbox';
import { resolveImageUrl } from '@/lib/game-utils';

export function XboxCover({ url }: { url?: string | null }) {
  const [failed, setFailed] = useState(false);
  return (
    <div className="flex aspect-[3/4] w-14 shrink-0 items-center justify-center overflow-hidden rounded-md border bg-muted text-muted-foreground sm:w-16">
      {url && !failed ? (
        <img
          src={resolveImageUrl(url)}
          alt=""
          className="h-full w-full object-cover"
          loading="lazy"
          referrerPolicy="no-referrer"
          onError={() => setFailed(true)}
        />
      ) : (
        <Gamepad2 className="size-5" aria-hidden="true" />
      )}
    </div>
  );
}

export function XboxMeasurements({ title }: { title: XboxTitle }) {
  const seconds = title.observed_seconds;
  const time =
    seconds == null
      ? 'Unavailable'
      : seconds < 3600
        ? `${new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(seconds / 60)} min`
        : `${new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(seconds / 3600)} h`;
  return (
    <dl className="grid grid-cols-3 gap-2 text-xs">
      <div>
        <dt className="text-muted-foreground">Xbox playtime</dt>
        <dd className="mt-1 font-medium">{time}</dd>
      </div>
      <div>
        <dt className="text-muted-foreground">Achievements</dt>
        <dd className="mt-1 font-medium">
          {title.unlocked ?? '—'} / {title.total ?? '—'}
        </dd>
      </div>
      <div>
        <dt className="text-muted-foreground">Gamerscore</dt>
        <dd className="mt-1 font-medium">
          {title.earned_gamerscore ?? '—'} / {title.possible_gamerscore ?? '—'}
        </dd>
      </div>
    </dl>
  );
}
