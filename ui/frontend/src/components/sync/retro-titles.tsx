import { useState } from 'react';
import { getGameByIGDBId } from '@/api/games';
import { formatHoursPlayed } from '@/lib/game-utils';
import type { IGDBGameCandidate } from '@/types';
import { useQueryClient } from '@tanstack/react-query';
import { api, ApiErrorException } from '@/api/client';
import {
  providers,
  useRetro,
  type Provider,
  type Title,
  type Copy,
  type Unlock,
} from '@/api/retro';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Card, CardHeader, CardTitle, CardContent } from '@/components/ui/card';
import { AchievementSummary } from '@/components/achievements/achievement-summary';
import { AchievementEntry } from '@/components/achievements/achievement-entry';

export function Retry({ retry }: { retry: () => unknown }) {
  return (
    <div role="alert">
      Could not load retro data.{' '}
      <Button variant="outline" onClick={() => void retry()}>
        Retry
      </Button>
    </div>
  );
}

function pager(offset: number, set: (page: number) => void, length: number) {
  return (
    (offset > 0 || length > 25) && (
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" disabled={!offset} onClick={() => set(offset - 25)}>
          Previous
        </Button>
        <Button variant="outline" disabled={length <= 25} onClick={() => set(offset + 25)}>
          Next
        </Button>
      </div>
    )
  );
}
function Search({ label, onChange }: { label: string; onChange: (text: string) => void }) {
  return (
    <label className="block">
      {label}
      <Input
        type="search"
        autoCapitalize="none"
        onChange={(event) => onChange(event.target.value)}
      />
    </label>
  );
}
function Match({ user, item }: { user: string; item: Title }) {
  const [search, setSearch] = useState('');
  const [offset, setOffset] = useState(0);
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState('');
  const [input, setInput] = useState(item.source_igdb?.toString() ?? '');
  const [candidate, setCandidate] = useState<IGDBGameCandidate>();
  async function preview() {
    setCandidate(undefined);
    setSaving(true);
    setMessage('');
    try {
      const id = Number(input);
      const results = await getGameByIGDBId(id);
      const match = results.find((g) => Number(g.igdb_id) === id);
      if (match && match.platforms?.length) setCandidate(match);
      else setMessage('IGDB game unavailable.');
    } catch {
      setMessage('Could not verify this IGDB ID.');
    } finally {
      setSaving(false);
    }
  }
  const cache = useQueryClient();
  const { provider, external_id } = item;
  const copies = useRetro<Copy>(user, 'copies', { provider, id: external_id, search, offset });
  async function decide(id?: string, storefront?: 'romm' | 'physical') {
    setSaving(true);
    setMessage('');
    try {
      await api.post('/sync/romm/association', {
        provider,
        external_id,
        ...(storefront && candidate
          ? { create_igdb_id: Number(candidate.igdb_id), storefront }
          : id
            ? { user_game_platform_id: id }
            : { exclude: true }),
      });
      setCandidate(undefined);
      setMessage('Association saved.');
      await Promise.all([
        cache.invalidateQueries({ queryKey: ['retro', user, 'titles'] }),
        cache.invalidateQueries({ queryKey: ['retro', user, 'copies'] }),
        cache.invalidateQueries({ queryKey: ['userGames'] }),
      ]);
    } catch (error) {
      setMessage(
        error instanceof ApiErrorException && error.status === 409
          ? 'Incompatible copy or conflicting manual match.'
          : 'Could not save this association. Try again.',
      );
    } finally {
      setSaving(false);
    }
  }
  return (
    <div className="space-y-2">
      <Search
        label="Find a compatible library copy"
        onChange={(value) => {
          setSearch(value);
          setOffset(0);
        }}
      />
      {copies.isError ? (
        <Retry retry={copies.refetch} />
      ) : !copies.data ? (
        <p role="status">Loading copies…</p>
      ) : (
        <>
          {!copies.data.length && (
            <p>No compatible copies. Check platform mappings and your library.</p>
          )}
          {copies.data.slice(0, 25).map((copy) => (
            <Button
              variant="outline"
              className="h-auto min-h-11 w-full whitespace-normal text-left"
              key={copy.id}
              disabled={saving || item.copy_id === copy.id}
              onClick={() => void decide(copy.id)}
            >
              Link to {copy.title} · IGDB {copy.game_id} · {copy.platform} ·{' '}
              {copy.storefront ?? 'Unknown'} · {copy.id.slice(-6)}
            </Button>
          ))}
          {pager(offset, setOffset, copies.data.length)}
        </>
      )}
      {item.available &&
        !item.copy_id &&
        item.match_method !== 'subset' &&
        !item.variant_data.parent_game_id && (
          <details className="space-y-2">
            <summary className="cursor-pointer">Add a missing library copy</summary>
            <label className="block">
              IGDB game ID
              <Input
                inputMode="numeric"
                disabled={saving}
                value={input}
                onChange={(e) => {
                  setInput(e.target.value);
                  setCandidate(undefined);
                }}
              />
            </label>
            <Button
              variant="outline"
              disabled={saving || !/^[1-9]\d{0,9}$/.test(input) || Number(input) > 2147483647}
              onClick={() => void preview()}
            >
              Verify IGDB ID
            </Button>
            {candidate && (
              <div className="space-y-2 [overflow-wrap:anywhere]">
                <p>
                  {candidate.title} · IGDB {candidate.igdb_id} · {candidate.platforms.join(', ')}
                </p>
                <p>
                  Confirm the edition and ownership. This adds a copy to your library and links this
                  source.
                </p>
                {provider === 'romm' && (
                  <Button disabled={saving} onClick={() => void decide(undefined, 'romm')}>
                    Add owned RomM copy
                  </Button>
                )}
                <Button disabled={saving} onClick={() => void decide(undefined, 'physical')}>
                  Add owned physical copy
                </Button>
              </div>
            )}
          </details>
        )}
      {provider === 'romm' && (
        <p className="text-sm text-muted-foreground">
          Excluding this source keeps the library copy and leaves RomM unchanged. Link it again to
          restore the association.
        </p>
      )}
      <Button
        disabled={saving || item.match_method === 'excluded'}
        variant="secondary"
        onClick={() => void decide()}
      >
        Exclude link
      </Button>
      <p role="status">{message}</p>
    </div>
  );
}
function associationStatus(item: Title) {
  if (item.match_method === 'excluded') return 'Excluded';
  if (item.match_method === 'ancillary') return 'Ancillary file · Not a playable ROM';
  if (item.match_state === 'conflict') return 'Conflicting identifiers';
  if (item.match_method === 'igdb_unavailable')
    return 'IGDB ' + item.source_igdb + ' unavailable · Needs review';
  return item.copy_id ? 'Matched' : 'Needs review';
}

function Variant({ item }: { item: Title }) {
  const v = item.variant_data;
  return (
    <p className="text-sm text-muted-foreground">
      {[v.file, v.regions?.join(', '), v.languages?.join(', '), v.revision, v.version]
        .filter(Boolean)
        .join(' · ')}
      {!item.available && ' · Unavailable'}
    </p>
  );
}
export function RetroReview({ user, provider }: { user: string; provider: Provider }) {
  const [search, setSearch] = useState('');
  const [offset, setOffset] = useState(0);
  const [editing, setEditing] = useState<number>();
  const query = useRetro<Title>(user, 'titles', { provider, search, offset });
  return (
    <div className="space-y-3">
      <Search
        label="Search source titles"
        onChange={(v) => {
          setSearch(v);
          setOffset(0);
        }}
      />
      {query.isError ? (
        <Retry retry={query.refetch} />
      ) : !query.data ? (
        <p role="status">Loading titles…</p>
      ) : (
        <>
          {!query.data.length && <p>No source titles here.</p>}
          {query.data.slice(0, 25).map((item) => (
            <div key={item.external_id} className="space-y-2 border-t pt-3">
              <strong>
                {item.title} · #{item.external_id}
              </strong>
              <p>
                {item.platform} · {associationStatus(item)}
              </p>
              {item.provider === 'retroachievements' &&
                (item.match_method === 'subset' || !!item.variant_data.parent_game_id) && (
                  <p>
                    Subset
                    {item.variant_data.parent_game_id
                      ? ' · Parent #' + item.variant_data.parent_game_id
                      : ''}
                  </p>
                )}
              {item.provider === 'romm' && (
                <p className="text-sm [overflow-wrap:anywhere]">
                  IGDB {item.source_igdb ?? '—'} · RA {item.ra_id ?? '—'} · Hash{' '}
                  {item.ra_hash ?? '—'}
                </p>
              )}
              <Variant item={item} />
              {item.copy_id && (
                <p>
                  Linked to {item.target} · IGDB {item.game_id} · {item.storefront} ·{' '}
                  {item.copy_id.slice(-6)}
                </p>
              )}
              {item.provider === 'retroachievements' && (
                <p>
                  Activity only · {item.earned}/{item.total} achievements
                </p>
              )}
              {item.match_method !== 'ancillary' && (
                <Button
                  variant="outline"
                  aria-expanded={editing === item.external_id}
                  onClick={() =>
                    setEditing(editing === item.external_id ? undefined : item.external_id)
                  }
                >
                  Review association
                </Button>
              )}
              {item.match_method !== 'ancillary' && editing === item.external_id && (
                <Match user={user} item={item} />
              )}
            </div>
          ))}
          {pager(offset, setOffset, query.data.length)}
        </>
      )}
    </div>
  );
}

type Format = (value: string) => string;
const media = 'https://media.retroachievements.org';

function GameIcon({ path }: { path?: string }) {
  const [failed, setFailed] = useState(false);
  if (!path || failed || !/^\/Images\/\d{1,12}\.png$/.test(path)) return null;
  return (
    <img
      src={media + path}
      width={32}
      height={32}
      alt=""
      className="size-8 shrink-0 rounded object-contain"
      loading="lazy"
      referrerPolicy="no-referrer"
      onError={() => setFailed(true)}
    />
  );
}

function Unlocks({ user, id, format }: { user: string; id: number; format: Format }) {
  const [offset, setOffset] = useState(0);
  const query = useRetro<Unlock>(user, 'achievements', { id, offset });
  if (query.isError) return <Retry retry={query.refetch} />;
  if (!query.data) return <p role="status">Loading achievements…</p>;
  return (
    <>
      {!query.data.length && <p>No achievement details available.</p>}
      <ul className="grid gap-3 lg:grid-cols-2">
        {query.data.slice(0, 25).map((a) => {
          const unlocked = !!(a.earned_at || a.hardcore_at);
          const iconUrl =
            a.badge && /^\d{1,12}$/.test(a.badge)
              ? media + '/Badge/' + a.badge + (unlocked ? '.png' : '_lock.png')
              : undefined;
          const soft =
            a.earned_at && (!a.hardcore_at || Date.parse(a.earned_at) < Date.parse(a.hardcore_at));
          const modes = [
            a.points + ' points',
            soft && a.earned_at && 'Softcore · ' + format(a.earned_at),
            a.hardcore_at && 'Hardcore · ' + format(a.hardcore_at),
          ];
          return (
            <AchievementEntry
              key={a.achievement_id}
              layout="grid"
              formatDate={format}
              achievement={{
                id: String(a.achievement_id),
                title: a.title,
                description: a.description,
                unlocked,
                iconUrl,
                group: modes.filter(Boolean).join(' · '),
              }}
            />
          );
        })}
      </ul>
      {pager(offset, setOffset, query.data.length)}
    </>
  );
}
function Progress({ item, user, format }: { item: Title; user: string; format: Format }) {
  const [open, setOpen] = useState(false);
  if (item.total == null || item.earned == null) return null;
  return (
    <div className="space-y-3">
      <div className="flex items-center gap-2">
        <GameIcon key={item.variant_data.image_icon} path={item.variant_data.image_icon} />
        <h4 className="min-w-0 font-semibold [overflow-wrap:anywhere]">
          RetroAchievements · {item.title}
        </h4>
      </div>
      <AchievementSummary
        unlocked={item.earned}
        total={item.total}
        formatDateTime={format}
        syncedAt={item.fetched_at}
      />
      <p>
        Hardcore {item.hardcore} · Softcore only {item.softcore_only}
      </p>
      {item.award && (
        <p>
          RetroAchievements award · {item.award} {item.award_at && format(item.award_at)}
        </p>
      )}
      {item.last_unlock && <p>Last unlock · {format(item.last_unlock)}</p>}
      {item.total > 0 && (
        <Button variant="outline" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? 'Hide achievements' : 'Show achievements'}
        </Button>
      )}
      {open && <Unlocks id={item.external_id} user={user} format={format} />}
    </div>
  );
}
function duration(item: Title) {
  if (item.selected_ms == null || !item.time_source || item.time_source === 'unknown')
    return 'Playtime unavailable';
  const labels = {
    ra_cumulative: 'RetroAchievements cumulative',
    retro_combined: 'RetroAchievements and non-overlapping RomM time',
    romm_measured: 'RomM measured',
    romm_estimated: 'RomM estimated',
  };
  const ms = item.selected_ms;
  // Match the hundredths of an hour used by the library projection.
  const value =
    ms === 0 ? '0 s' : ms < 18000 ? '<1 min' : formatHoursPlayed(Math.round(ms / 36000) / 100);
  return value + ' · ' + labels[item.time_source];
}
export function RetroDetails({
  user,
  game,
  format,
}: {
  user: string;
  game: string;
  format: Format;
}) {
  const query = useRetro<Title>(user, 'titles', { game });
  if (query.isError) return <Retry retry={query.refetch} />;
  if (!query.data) return <p role="status">Loading sources…</p>;
  if (!query.data.length) return null;
  const groups = new Map<string, Title[]>();
  for (const item of query.data) {
    if (item.copy_id) groups.set(item.copy_id, [...(groups.get(item.copy_id) ?? []), item]);
  }
  return (
    <Card className="min-w-0 [overflow-wrap:anywhere]">
      <CardHeader>
        <CardTitle>Retro sources</CardTitle>
      </CardHeader>
      <CardContent className="divide-y">
        {[...groups].map(([id, items]) => {
          const first = items[0]!;
          const played = items
            .map((x) => x.last_played)
            .filter((v): v is string => !!v)
            .sort((a, b) => Date.parse(b) - Date.parse(a))[0];
          return (
            <section key={id} className="space-y-3 py-4 text-sm">
              <h3 className="text-base font-semibold">
                {first.platform} · {first.storefront} ·{' '}
                {[...new Set(items.map((x) => providers[x.provider]))].join(' + ')}
              </h3>
              <p>{duration(first)}</p>
              {first.session_ms != null && first.cumulative_seconds != null && (
                <p className="text-sm text-muted-foreground">
                  RomM sessions{first.session_estimated ? ' (estimated)' : ''} ·{' '}
                  {first.session_ms / 1000} s
                  {first.first_session &&
                    first.last_session &&
                    ' · ' + format(first.first_session) + ' – ' + format(first.last_session)}
                  <br />
                  RetroAchievements cumulative · {first.cumulative_seconds} s
                  {first.captured_at && ' · Observed ' + format(first.captured_at)}
                </p>
              )}
              {(first.duration_state === 'absent' || first.duration_state === 'null') && (
                <p>
                  Latest RA duration{' '}
                  {first.duration_state === 'absent' ? 'not reported' : 'unavailable'}.
                </p>
              )}
              <p>Last played · {played ? format(played) : 'Unavailable'}</p>
              {items.map((item) =>
                item.provider === 'romm' ? (
                  <div key={'rom' + item.external_id}>
                    RomM #{item.external_id} · {item.title}
                    {item.completion != null &&
                    item.completion > 0 &&
                    item.variant_data.completion_state !== 'absent'
                      ? ' · ' + item.completion + '%'
                      : ' · Progress unknown'}
                    <Variant item={item} />
                  </div>
                ) : (
                  <Progress key={item.external_id} item={item} user={user} format={format} />
                ),
              )}
            </section>
          );
        })}
      </CardContent>
    </Card>
  );
}
