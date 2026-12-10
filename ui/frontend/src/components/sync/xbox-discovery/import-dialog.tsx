import { useRef, useState } from 'react';
import { xboxDiscoveryApi, type XboxTitle } from '@/api/xbox';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { cn } from '@/lib/utils';
import { categoryNames, platformNames, selectClass } from './presentation';
import { XboxMeasurements } from './shared';

interface Choice {
  platform: string;
  ownership: string;
  sync: boolean;
}
interface Result {
  state: 'imported' | 'linked' | 'ignored' | 'failed';
  message?: string;
}
const ownershipChoices = {
  owned: 'Owned',
  borrowed: 'Borrowed',
  rented: 'Rented',
  subscription: 'Subscription',
  no_longer_owned: 'No longer owned',
};
export function XboxImportDialog({
  titles,
  epoch,
  onClose,
  onChanged,
}: {
  titles: XboxTitle[];
  epoch: string;
  onClose: () => void;
  onChanged: (completedIds: string[]) => void;
}) {
  const [choices, setChoices] = useState<Record<string, Choice>>(() =>
    Object.fromEntries(
      titles.map((title) => {
        const preferred =
          title.collection_platform ??
          (title.import_platforms.length === 1 ? title.import_platforms[0] : '');
        return [
          title.title_id,
          { platform: preferred, ownership: '', sync: title.sync_from_source ?? false },
        ];
      }),
    ),
  );
  const [results, setResults] = useState<Record<string, Result>>({});
  const [pending, setPending] = useState(false);
  const busy = useRef(false);
  const outstanding = titles.filter(
    ({ title_id }) => !results[title_id] || results[title_id].state === 'failed',
  );
  const ready = outstanding.every((title) => {
    const choice = choices[title.title_id];
    return (
      choice.platform && (choice.ownership || title.existing_platforms.includes(choice.platform))
    );
  });
  const outcomes = Object.values(results);
  const failed = outcomes.filter((entry) => entry.state === 'failed').length;

  async function submit() {
    if (busy.current || !ready || !outstanding.length) return;
    busy.current = true;
    setPending(true);
    try {
      const completedIds: string[] = [];
      for (const title of outstanding) {
        const choice = choices[title.title_id];
        let result: Result;
        try {
          const value = await xboxDiscoveryApi.importTitle(title.title_id, {
            epoch,
            igdb_id: title.matched_igdb_id!,
            platform: choice.platform,
            ownership_status: choice.ownership,
            sync_from_source: choice.sync,
          });
          result = { state: value.outcome };
          completedIds.push(title.title_id);
        } catch (error) {
          result = {
            state: 'failed',
            message: error instanceof Error ? error.message : 'Import could not be completed.',
          };
        }
        setResults((previous) => ({ ...previous, [title.title_id]: result }));
      }
      onChanged(completedIds);
    } finally {
      busy.current = false;
      setPending(false);
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy.current) onClose();
      }}
    >
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {titles.length > 1
              ? 'Review Xbox imports'
              : titles[0].in_collection
                ? 'Link Xbox title'
                : 'Import Xbox title'}
          </DialogTitle>
          <DialogDescription>
            Choose how each title should appear in your collection. Xbox activity does not establish
            ownership.
          </DialogDescription>
        </DialogHeader>
        {outcomes.length > 0 && (
          <p role="status" className="rounded-md border bg-muted/50 p-3 text-sm">
            {
              outcomes.filter((entry) => entry.state === 'imported' || entry.state === 'linked')
                .length
            }{' '}
            successful · {outcomes.filter((entry) => entry.state === 'ignored').length} ignored ·{' '}
            {failed} failed
          </p>
        )}
        <div className="space-y-3">
          {titles.map((title) => {
            const id = title.title_id;
            const choice = choices[id];
            const result = results[id];
            const existing = title.existing_platforms.includes(choice.platform);
            const disabled = pending || Boolean(result && result.state !== 'failed');
            const platforms = title.collection_platform
              ? [title.collection_platform]
              : title.import_platforms;
            const update = (patch: Partial<Choice>) =>
              setChoices((previous) => ({ ...previous, [id]: { ...previous[id], ...patch } }));
            return (
              <fieldset
                key={id}
                disabled={disabled}
                className="min-w-0 space-y-3 rounded-lg border p-3"
              >
                <legend className="max-w-full break-words px-1 text-sm font-semibold">
                  {title.name}
                </legend>
                <p className="break-words text-sm">
                  {title.matched_name ?? `IGDB #${title.matched_igdb_id}`} · Microsoft Store ·{' '}
                  {categoryNames[title.category] ?? 'Unknown category'}
                </p>
                <p className="text-sm text-muted-foreground">
                  {title.collection_linked
                    ? 'Already linked to your collection.'
                    : title.in_collection
                      ? 'This game is already in your collection.'
                      : 'This game will be added to your collection.'}
                </p>
                <XboxMeasurements title={title} />
                <div className="grid gap-3 sm:grid-cols-2">
                  <label className="space-y-1 text-sm">
                    <span>Target platform</span>
                    <select
                      className={selectClass}
                      value={choice.platform}
                      onChange={(event) => update({ platform: event.target.value, ownership: '' })}
                    >
                      <option value="">Choose a platform</option>
                      {platforms.map((platform) => (
                        <option key={platform} value={platform}>
                          {platformNames[platform] ?? platform}
                          {title.existing_platforms.includes(platform) ? ' (existing)' : ''}
                        </option>
                      ))}
                    </select>
                  </label>
                  {existing ? (
                    <p className="self-end text-sm text-muted-foreground">
                      Existing ownership will be kept.
                    </p>
                  ) : (
                    <label className="space-y-1 text-sm">
                      <span>Ownership</span>
                      <select
                        className={selectClass}
                        value={choice.ownership}
                        onChange={(event) => update({ ownership: event.target.value })}
                      >
                        <option value="">Choose ownership</option>
                        {Object.entries(ownershipChoices).map(([value, name]) => (
                          <option key={value} value={value}>
                            {name}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}
                </div>
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    className="size-4 accent-primary"
                    checked={choice.sync}
                    onChange={(event) => update({ sync: event.target.checked })}
                  />
                  Sync Xbox progress to this platform
                </label>
                {result && (
                  <p
                    role={result.state === 'failed' ? 'alert' : 'status'}
                    className={cn(
                      'text-sm capitalize',
                      result.state === 'failed' && 'text-destructive',
                    )}
                  >
                    {result.state}
                    {result.message && ` · ${result.message}`}
                  </p>
                )}
              </fieldset>
            );
          })}
        </div>
        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            {outcomes.length ? 'Close' : 'Cancel'}
          </Button>
          {outstanding.length > 0 && (
            <Button disabled={pending || !ready} onClick={() => void submit()}>
              {pending
                ? 'Saving…'
                : failed
                  ? 'Retry failed titles'
                  : titles.length > 1
                    ? 'Confirm selected titles'
                    : titles[0].in_collection
                      ? 'Confirm link'
                      : 'Confirm import'}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
