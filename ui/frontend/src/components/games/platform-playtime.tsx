import { Button } from '@/components/ui/button';
import { formatHoursPlayed } from '@/lib/game-utils';
import type { UserGamePlatform } from '@/types';

interface PlatformPlaytimeProps {
  platform: UserGamePlatform;
  onRestore: () => void;
  formatDateTime: (value: string) => string;
  disabled?: boolean;
}

/** Present the effective value and its two inputs for any storefront. */
export function PlatformPlaytime({
  platform,
  onRestore,
  formatDateTime,
  disabled,
}: PlatformPlaytimeProps) {
  const manual = platform.playtime?.manual_hours;
  const observed = platform.playtime?.observed_hours;
  const observedAt = platform.playtime?.observed_at;
  const isPlayStation = platform.storefront === 'playstation-store';
  const source = isPlayStation
    ? 'PlayStation Network'
    : (platform.storefront_details?.display_name ??
      (platform.storefront === 'steam' ? 'Steam' : platform.storefront));
  const unknown =
    isPlayStation && manual == null && observed == null && platform.hours_played === 0;

  return (
    <div className="space-y-2 text-sm">
      <dl className="space-y-1">
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>Effective playtime</dt>
          <dd className="font-medium">
            {unknown ? 'Unavailable' : formatHoursPlayed(platform.hours_played)}
          </dd>
        </div>
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>Active source</dt>
          <dd>{manual == null ? 'Automatic' : 'Manual'}</dd>
        </div>
        {(source || observed != null) && (
          <div className="flex flex-wrap justify-between gap-x-3">
            <dt>{source ? `${source} playtime` : 'Synced playtime'}</dt>
            <dd>{observed == null ? 'Unavailable' : formatHoursPlayed(observed)}</dd>
          </div>
        )}
        {manual != null && (
          <div className="flex flex-wrap justify-between gap-x-3">
            <dt>Manual playtime</dt>
            <dd>{formatHoursPlayed(manual)}</dd>
          </div>
        )}
        {observedAt && (
          <div className="flex flex-wrap justify-between gap-x-3">
            <dt>Last playtime sync</dt>
            <dd>
              <time dateTime={observedAt}>{formatDateTime(observedAt)}</time>
            </dd>
          </div>
        )}
      </dl>
      {manual != null && (
        <Button
          type="button"
          variant="outline"
          className="h-auto min-h-11 whitespace-normal"
          disabled={disabled}
          onClick={onRestore}
        >
          {platform.storefront === 'steam' && observed != null
            ? 'Use Steam playtime'
            : 'Restore automatic tracking'}
        </Button>
      )}
    </div>
  );
}
