import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { xboxDiscoveryApi, type XboxCandidate, type XboxTitle } from '@/api/xbox';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { useSearchIGDB } from '@/hooks/use-games';
import { usePlatforms } from '@/hooks/use-platforms';
import { platformNames } from './presentation';
import { XboxCover } from './shared';

const igdbPlatforms: Record<number, string> = {
  48: 'PlayStation 4',
  167: 'PlayStation 5',
  6: platformNames['pc-windows'],
  49: platformNames['xbox-one'],
  169: platformNames['xbox-series'],
};

export function XboxMatchDialog({
  title,
  epoch,
  onClose,
  onSaved,
}: {
  title: XboxTitle;
  epoch: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [text, setText] = useState('');
  const [search, setSearch] = useState('');
  const [choice, setChoice] = useState<{ candidate: XboxCandidate; manual: boolean }>();
  const manual = useSearchIGDB(search, { limit: 10 });
  const { data: platformCatalog } = usePlatforms({ source: 'official' });
  const registeredPlatformNames = new Map(
    platformCatalog?.platforms.map((platform) => [
      platform.igdb_platform_id,
      platform.display_name,
    ]),
  );
  const confirm = useMutation({
    mutationFn: ({ candidate, manual }: NonNullable<typeof choice>) =>
      xboxDiscoveryApi.confirm(title.title_id, epoch, candidate.id, manual),
    onSuccess: onSaved,
  });
  const manualResults: XboxCandidate[] =
    manual.data?.map((row) => ({
      id: Number(row.igdb_id),
      name: row.title,
      cover_art_url: row.cover_art_url,
      release_year: row.release_date?.slice(0, 4),
      platform_names: row.platforms,
      platform_ids: row.platform_ids,
    })) ?? [];

  function candidates(rows: XboxCandidate[], manual: boolean) {
    return rows.map((candidate) => {
      const platforms = candidate.platform_names?.length
        ? candidate.platform_names
        : candidate.platform_ids?.map(
            (id) => igdbPlatforms[id] ?? registeredPlatformNames.get(id) ?? `IGDB platform ${id}`,
          );
      const reasons = [
        candidate.title_evidence === 'exact' && 'Exact title',
        candidate.title_evidence === 'normalized' && 'Normalized title',
        candidate.title_evidence === 'alias' && 'Matching alternate title',
        candidate.platform_coverage
          ? `${candidate.platform_coverage} reported platform(s) match`
          : null,
        candidate.release_year_matches && 'Release year matches',
        candidate.verified_product && 'Verified Store product',
      ].filter(Boolean);
      return (
        <label
          key={candidate.id}
          className="flex min-w-0 cursor-pointer items-start gap-3 rounded-lg border p-3 has-[:checked]:border-primary"
        >
          <input
            type="radio"
            name="igdb-candidate"
            className="mt-1 accent-primary"
            disabled={confirm.isPending}
            checked={choice?.candidate.id === candidate.id && choice.manual === manual}
            onChange={() => {
              confirm.reset();
              setChoice({ candidate, manual });
            }}
          />
          <XboxCover url={candidate.cover_art_url} />
          <span className="min-w-0 break-words text-sm">
            <span className="block font-semibold">{candidate.name}</span>
            <span className="block text-muted-foreground">
              {[candidate.release_year, candidate.game_type, `IGDB #${candidate.id}`]
                .filter(Boolean)
                .join(' · ')}
            </span>
            {!!platforms?.length && <span className="block">{platforms.join(', ')}</span>}
            {!!reasons.length && (
              <span className="mt-1 block text-muted-foreground">{reasons.join(' · ')}</span>
            )}
          </span>
        </label>
      );
    });
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !confirm.isPending) onClose();
      }}
    >
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Review IGDB match</DialogTitle>
          <DialogDescription>
            Choose the IGDB edition that corresponds to {title.name}.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2" role="group" aria-label="Suggested IGDB candidates">
          {title.match_candidates?.length ? (
            candidates(title.match_candidates, false)
          ) : (
            <p className="text-sm text-muted-foreground">No suggested matches.</p>
          )}
        </div>
        <form
          className="space-y-2"
          onSubmit={(event) => {
            event.preventDefault();
            setSearch(text.trim());
            if (choice?.manual) setChoice(undefined);
          }}
        >
          <label htmlFor="xbox-igdb-search" className="text-sm font-medium">
            Search IGDB manually
          </label>
          <div className="flex gap-2">
            <Input
              id="xbox-igdb-search"
              value={text}
              onChange={(event) => setText(event.target.value)}
              placeholder="Game name or IGDB ID"
              maxLength={100}
            />
            <Button
              type="submit"
              variant="outline"
              disabled={confirm.isPending || (text.trim().length < 3 && !/^\d+$/.test(text.trim()))}
            >
              Search
            </Button>
          </div>
        </form>
        {search && manual.isFetching && (
          <p role="status" className="text-sm">
            Searching IGDB…
          </p>
        )}
        {search && manual.isError && (
          <p role="alert" className="text-sm text-destructive">
            IGDB search failed.{' '}
            <button className="underline" onClick={() => void manual.refetch()}>
              Retry
            </button>
          </p>
        )}
        {search && manual.isSuccess && !manualResults.length && (
          <p className="text-sm text-muted-foreground">No IGDB results.</p>
        )}
        <div className="space-y-2" role="group" aria-label="Manual IGDB search results">
          {candidates(manualResults, true)}
        </div>
        {confirm.isError && (
          <p role="alert" className="text-sm text-destructive">
            {confirm.error.message}
          </p>
        )}
        {choice && (
          <p className="text-sm">
            Selected IGDB game: <strong>{choice.candidate.name}</strong>
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={confirm.isPending}>
            Cancel
          </Button>
          <Button
            disabled={!choice || confirm.isPending}
            onClick={() => {
              if (choice) confirm.mutate(choice);
            }}
          >
            {confirm.isPending ? 'Confirming…' : 'Confirm match'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
