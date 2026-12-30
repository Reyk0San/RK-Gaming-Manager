import { useState } from 'react';
import { Input } from '@/components/ui/input';
import { Button } from '@/components/ui/button';
import { formatHoursPlayed, progressSourceLabel } from '@/lib/game-utils';
import type { UserGamePlatform } from '@/types';

interface PlatformPlaytimeProps {
  platform: UserGamePlatform;
  onRestore: () => void;
  onSaveManual?: (hours: number) => Promise<void>;
  formatDateTime: (value: string) => string;
  disabled?: boolean;
}

/** Present the effective value and its two inputs for any storefront. */
export function PlatformPlaytime({
  platform,
  onRestore,
  onSaveManual,
  formatDateTime,
  disabled,
}: PlatformPlaytimeProps) {
  const [draft, setDraft] = useState<string | null>(null);
  const manual = platform.playtime?.manual_hours;
  const observed = platform.playtime?.observed_hours;
  const observedAt = platform.playtime?.observed_at;
  const isPlayStation = platform.storefront === 'playstation-store';
  const isXboxLinked =
    platform.storefront === 'microsoft-store' && platform.external_game_id != null;
  const source = platform.playtime?.retro ? 'Retro sources' : progressSourceLabel(platform);
  const unknown =
    isPlayStation && manual == null && observed == null && platform.hours_played === 0;
  const effective = unknown ? null : platform.hours_played;
  const activeSource =
    manual != null
      ? 'Manual'
      : effective == null
        ? 'Unavailable'
        : observed == null
          ? 'Collection'
          : isXboxLinked && Math.abs(effective - observed) > 1e-8
            ? 'Xbox Network (last projected value)'
            : (source ?? 'Automatic');
  const dates = [
    { label: 'Last playtime observation', value: observedAt },
    { label: 'Manual progress last changed', value: platform.playtime?.manual_updated_at },
    { label: 'Last collection projection', value: platform.playtime?.projected_at },
  ];

  return (
    <div className="space-y-2 text-sm">
      <dl className="space-y-1">
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>Effective playtime</dt>
          <dd className="font-medium">{formatHoursPlayed(effective)}</dd>
        </div>
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>Active source</dt>
          <dd>{activeSource}</dd>
        </div>
        {(source || observed != null) && (
          <div className="flex flex-wrap justify-between gap-x-3">
            <dt>{source ? `${source} playtime` : 'Synced playtime'}</dt>
            <dd>
              {formatHoursPlayed(observed)}
              {platform.playtime?.historical && ' (historical observation)'}
            </dd>
          </div>
        )}
        {isXboxLinked && platform.sync_from_source !== undefined && (
          <div className="flex flex-wrap justify-between gap-x-3">
            <dt>Collection sync</dt>
            <dd>{platform.sync_from_source ? 'Enabled' : 'Disabled'}</dd>
          </div>
        )}
        {manual != null && (
          <div className="flex flex-wrap justify-between gap-x-3">
            <dt>Manual playtime</dt>
            <dd>{formatHoursPlayed(manual)}</dd>
          </div>
        )}
        {dates.map(
          ({ label, value }) =>
            value && (
              <div key={label} className="flex flex-wrap justify-between gap-x-3">
                <dt>{label}</dt>
                <dd>
                  <time dateTime={value}>{formatDateTime(value)}</time>
                </dd>
              </div>
            ),
        )}
      </dl>
      {onSaveManual &&
        (draft === null ? (
          <Button
            type="button"
            variant="outline"
            disabled={disabled}
            onClick={() => setDraft(String(manual ?? observed ?? ''))}
          >
            Edit playtime
          </Button>
        ) : (
          <form
            className="flex flex-wrap items-center gap-2"
            onSubmit={async (event) => {
              event.preventDefault();
              const hours = Number(draft);
              if (draft.trim() === '' || !Number.isFinite(hours) || hours < 0) return;
              try {
                await onSaveManual(hours);
                setDraft(null);
              } catch {
                /* The mutation displays the error and the draft stays editable. */
              }
            }}
          >
            <Input
              className="w-24"
              aria-label="Manual hours"
              type="number"
              min="0"
              step="any"
              required
              autoFocus
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
            />
            <Button type="submit" disabled={disabled || draft === ''}>
              Save playtime
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={disabled}
              onClick={() => setDraft(null)}
            >
              Cancel
            </Button>
          </form>
        ))}
      {manual != null && draft === null && (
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
