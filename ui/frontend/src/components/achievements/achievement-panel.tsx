import { useId, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  LayoutGrid,
  List,
  Search,
  Trophy,
} from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Input } from '@/components/ui/input';
import { useDateFormat } from '@/hooks/use-date-format';
import { cn } from '@/lib/utils';
import { AchievementEntry } from './achievement-entry';
import { AchievementSummary } from './achievement-summary';
import { XboxAchievementSummary } from './xbox-summary';
import type {
  AchievementChoice,
  AchievementPage,
  AchievementQuery,
  AchievementSort,
  AchievementStatus,
} from './types';

const PAGE_SIZE = 24;
const PREFERENCES_KEY = 'rk-achievements-display';
const statuses: { value: AchievementStatus; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'unlocked', label: 'Unlocked' },
  { value: 'locked', label: 'Locked' },
];
const sorts: { value: AchievementSort; label: string }[] = [
  { value: 'name', label: 'Name (A–Z)' },
  { value: 'date', label: 'Unlock date (newest)' },
  { value: 'status', label: 'Status (unlocked first)' },
];

interface DisplayPreferences {
  open: boolean;
  layout: 'grid' | 'list';
  sort: AchievementSort;
}

function readPreferences(key: string, trophies: boolean, xbox: boolean): DisplayPreferences {
  const defaults: DisplayPreferences = {
    open: true,
    layout: 'grid',
    sort: xbox ? 'provider' : 'name',
  };
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? 'null');
    return {
      open: saved?.open !== false,
      layout: saved?.layout === 'list' ? 'list' : 'grid',
      sort: (xbox
        ? ['provider', 'name', 'date', 'gamerscore', 'rarity']
        : ['name', 'date', 'status', ...(trophies ? ['category'] : [])]
      ).includes(saved?.sort)
        ? saved.sort
        : defaults.sort,
    };
  } catch {
    return defaults;
  }
}

interface AchievementPanelProps {
  source: string;
  platform?: string;
  trophies?: boolean;
  xbox?: boolean;
  queryKey: readonly string[];
  loadPage: (query: AchievementQuery, signal: AbortSignal) => Promise<AchievementPage>;
}

function ChoiceSelect({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: AchievementChoice[];
  onChange: (value: string) => void;
}) {
  return (
    <select
      aria-label={label}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      className="h-11 min-w-0 w-full rounded-md border border-input bg-background px-3 text-base shadow-xs focus-visible:outline-2 focus-visible:outline-ring sm:text-sm"
    >
      {options.map((option) => (
        <option key={option.id} value={option.id}>
          {option.name || option.id}
        </option>
      ))}
    </select>
  );
}

export function AchievementPanel({
  source,
  platform,
  trophies = false,
  xbox = false,
  queryKey,
  loadPage,
}: AchievementPanelProps) {
  const headingId = useId();
  const { formatDate, formatDateTime } = useDateFormat();
  const preferenceKey = trophies || xbox ? `${PREFERENCES_KEY}:${source}` : PREFERENCES_KEY;
  const heading = trophies ? 'Trophies' : 'Achievements';
  const noun = heading.toLowerCase();
  const providerPlatform = (value?: string) => value || platform;
  const [preferences, setPreferences] = useState(() =>
    readPreferences(preferenceKey, trophies, xbox),
  );
  const [set, setSet] = useState('');
  const [group, setGroup] = useState('');
  const [category, setCategory] = useState('');
  const [status, setStatus] = useState<AchievementStatus>('all');
  const [search, setSearch] = useState('');
  const [offset, setOffset] = useState(0);
  const request = {
    status,
    sort: preferences.sort,
    search: search.trim(),
    offset,
    limit: PAGE_SIZE,
    ...(trophies && { set, group, category }),
  };

  const { data, isPending, isError, isPlaceholderData, refetch } = useQuery({
    queryKey: [...queryKey, request],
    queryFn: ({ signal }) => loadPage(request, signal),
    enabled: preferences.open,
    placeholderData: keepPreviousData,
  });
  const hasProgress = data?.unlocked != null && data.total != null;
  const loading = isPending || isPlaceholderData;

  function updatePreferences(changes: Partial<DisplayPreferences>) {
    const next = { ...preferences, ...changes };
    setPreferences(next);
    try {
      localStorage.setItem(preferenceKey, JSON.stringify(next));
    } catch {
      // The current view still works when storage is disabled.
    }
  }

  return (
    <Card>
      <Collapsible open={preferences.open} onOpenChange={(open) => updatePreferences({ open })}>
        <section aria-labelledby={headingId}>
          <div className="px-4 pt-4 sm:px-6">
            <h2>
              <CollapsibleTrigger
                aria-labelledby={headingId}
                aria-describedby={`${headingId}-source`}
                className="group flex min-h-11 w-full items-center gap-3 rounded-md py-1 text-left focus-visible:outline-2 focus-visible:outline-ring"
              >
                <span className="grid size-10 shrink-0 place-items-center rounded-lg border bg-muted/50">
                  <Trophy aria-hidden="true" className="size-5" />
                </span>
                <span className="min-w-0 flex-1">
                  <span id={headingId} className="block text-lg font-semibold leading-tight">
                    {heading}
                  </span>
                  <span
                    id={`${headingId}-source`}
                    className="block text-sm font-normal text-muted-foreground"
                  >
                    {providerPlatform(data?.platform)
                      ? `${providerPlatform(data?.platform)} · ${source}`
                      : source}
                  </span>
                </span>
                <ChevronDown
                  aria-hidden="true"
                  className="size-5 shrink-0 text-muted-foreground group-data-[state=open]:rotate-180"
                />
              </CollapsibleTrigger>
            </h2>
          </div>
          <CollapsibleContent>
            <CardContent className="space-y-4 px-4 pt-4 sm:px-6">
              {data?.unlocked != null && data.total != null && (
                <AchievementSummary
                  xbox={xbox}
                  unlocked={data.unlocked}
                  total={data.total}
                  syncedAt={data.syncedAt}
                  counts={data.counts}
                  officialPercent={data.officialPercent}
                  formatDateTime={formatDateTime}
                />
              )}
              {data?.xbox && (
                <XboxAchievementSummary details={data.xbox} formatDateTime={formatDateTime} />
              )}
              {(hasProgress || isPending || isError) && (
                <div className="space-y-3">
                  <div className="flex flex-col gap-2 sm:flex-row">
                    <div className="relative min-w-0 flex-1">
                      <Search
                        aria-hidden="true"
                        className="pointer-events-none absolute top-3.5 left-3 size-4 text-muted-foreground"
                      />
                      <Input
                        type="search"
                        aria-label={`Search ${noun}`}
                        placeholder={`Search ${noun}`}
                        className="h-11 pl-9 text-base sm:text-sm"
                        maxLength={xbox ? 100 : undefined}
                        value={search}
                        onChange={(event) => {
                          setSearch(event.target.value);
                          setOffset(0);
                        }}
                      />
                    </div>
                    <select
                      aria-label={`Sort ${noun}`}
                      className="h-11 min-w-0 rounded-md border border-input bg-background px-3 text-base shadow-xs focus-visible:outline-2 focus-visible:outline-ring sm:text-sm"
                      value={
                        xbox && preferences.sort === 'rarity' && !data?.xbox?.hasRarity
                          ? 'provider'
                          : preferences.sort
                      }
                      onChange={(event) => {
                        updatePreferences({ sort: event.target.value as AchievementSort });
                        setOffset(0);
                      }}
                    >
                      {trophies && <option value="category">Category (platinum first)</option>}
                      {xbox && <option value="provider">Snapshot order</option>}
                      {xbox && <option value="gamerscore">Gamerscore (highest first)</option>}
                      {xbox && data?.xbox?.hasRarity && (
                        <option value="rarity">Rarity (rarest first)</option>
                      )}
                      {sorts
                        .filter(({ value }) => !xbox || value !== 'status')
                        .map(({ value, label }) => (
                          <option key={value} value={value}>
                            {label}
                          </option>
                        ))}
                    </select>
                  </div>
                  {trophies && data && (
                    <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                      {data.sets && data.sets.length > 1 && (
                        <ChoiceSelect
                          label="Trophy set"
                          value={data.set ?? set}
                          options={data.sets}
                          onChange={(value) => {
                            setSet(value);
                            setGroup('');
                            setOffset(0);
                          }}
                        />
                      )}
                      {data.groups && data.groups.length > 1 && (
                        <ChoiceSelect
                          label="Trophy group"
                          value={group}
                          options={[
                            { id: '', name: 'All trophy groups' },
                            ...data.groups.map((option) => ({
                              ...option,
                              name: option.id === 'default' ? 'Base game' : option.name,
                            })),
                          ]}
                          onChange={(value) => {
                            setGroup(value);
                            setOffset(0);
                          }}
                        />
                      )}
                      {data.counts && (
                        <ChoiceSelect
                          label="Trophy category"
                          value={category}
                          options={[
                            { id: '', name: 'All categories' },
                            ...data.counts.map(({ category }) => ({
                              id: category,
                              name: category.charAt(0).toUpperCase() + category.slice(1),
                            })),
                          ]}
                          onChange={(value) => {
                            setCategory(value);
                            setOffset(0);
                          }}
                        />
                      )}
                    </div>
                  )}
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div
                      role="group"
                      aria-label="Achievement status"
                      className="flex flex-wrap gap-1"
                    >
                      {(xbox
                        ? [...statuses, { value: 'secret' as const, label: 'Secret' }]
                        : statuses
                      ).map(({ value, label }) => (
                        <Button
                          key={value}
                          type="button"
                          variant={status === value ? 'secondary' : 'ghost'}
                          size="sm"
                          className="min-h-11"
                          aria-pressed={status === value}
                          onClick={() => {
                            setStatus(value);
                            setOffset(0);
                          }}
                        >
                          {label}
                        </Button>
                      ))}
                    </div>
                    <div
                      role="group"
                      aria-label="Achievement layout"
                      className="flex rounded-lg border p-0.5"
                    >
                      {(
                        [
                          { value: 'grid', label: 'Grid', Icon: LayoutGrid },
                          { value: 'list', label: 'List', Icon: List },
                        ] as const
                      ).map(({ value, label, Icon }) => (
                        <Button
                          key={value}
                          type="button"
                          variant={preferences.layout === value ? 'secondary' : 'ghost'}
                          size="sm"
                          className="min-h-11"
                          aria-pressed={preferences.layout === value}
                          onClick={() => updatePreferences({ layout: value })}
                        >
                          <Icon aria-hidden="true" />
                          {label}
                        </Button>
                      ))}
                    </div>
                  </div>
                </div>
              )}

              <div aria-busy={loading}>
                {loading ? (
                  <p
                    role="status"
                    className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground"
                  >
                    Loading {noun}…
                  </p>
                ) : isError ? (
                  <div role="alert" className="space-y-3 rounded-lg border p-4 text-sm">
                    <p>{heading} could not be loaded.</p>
                    <Button type="button" variant="outline" onClick={() => void refetch()}>
                      Retry
                    </Button>
                  </div>
                ) : !hasProgress ? (
                  <p
                    role="status"
                    className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground"
                  >
                    {heading} unavailable. They will appear after a successful sync.
                  </p>
                ) : data.items.length === 0 ? (
                  <p
                    role="status"
                    className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground"
                  >
                    {data.total === 0
                      ? `This game has no ${noun}.`
                      : data.filteredTotal === 0
                        ? `No ${noun} match your search and filters.`
                        : `This page has no ${noun}.`}
                  </p>
                ) : (
                  <ul
                    aria-label={`${heading} ${preferences.layout}`}
                    role="list"
                    className={cn(
                      preferences.layout === 'grid'
                        ? 'grid gap-2 sm:grid-cols-2 lg:grid-cols-3'
                        : 'divide-y overflow-hidden rounded-lg border',
                    )}
                  >
                    {data.items.map((achievement) => (
                      <AchievementEntry
                        key={achievement.id}
                        achievement={achievement}
                        layout={preferences.layout}
                        formatDate={formatDate}
                      />
                    ))}
                  </ul>
                )}
              </div>

              {hasProgress && !isError && (data.filteredTotal > PAGE_SIZE || offset > 0) && (
                <nav
                  aria-label={`${heading} pagination`}
                  className="flex flex-wrap items-center justify-between gap-2 border-t pt-3"
                >
                  <p role="status" className="text-sm text-muted-foreground">
                    {!loading &&
                      data.items.length > 0 &&
                      `${offset + 1}–${offset + data.items.length} of ${data.filteredTotal}`}
                  </p>
                  <div className="flex gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="min-h-11 aria-disabled:opacity-50"
                      aria-disabled={offset === 0 || loading}
                      onClick={() => {
                        if (offset > 0 && !loading)
                          setOffset((value) => Math.max(0, value - PAGE_SIZE));
                      }}
                    >
                      <ChevronLeft aria-hidden="true" /> Previous
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="min-h-11 aria-disabled:opacity-50"
                      aria-disabled={!data.hasMore || loading}
                      onClick={() => {
                        if (data.hasMore && !loading) setOffset((value) => value + PAGE_SIZE);
                      }}
                    >
                      Next <ChevronRight aria-hidden="true" />
                    </Button>
                  </div>
                </nav>
              )}
            </CardContent>
          </CollapsibleContent>
        </section>
      </Collapsible>
    </Card>
  );
}
