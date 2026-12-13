import { useRef, useState } from 'react';
import { Link } from '@tanstack/react-router';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, ChevronLeft, ChevronRight, ExternalLink, Gamepad2, Search } from 'lucide-react';
import { xboxDiscoveryApi, type XboxDiscovery, type XboxTitle } from '@/api/xbox';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { gameKeys } from '@/hooks/use-games';
import { xboxAccountKey } from '@/hooks/use-xbox-account';
import { useAuth } from '@/providers/auth-provider';
import { Route, type XboxFilters } from '@/routes/_authenticated/sync/xbox';
import { XboxImportDialog } from './import-dialog';
import { XboxMatchDialog } from './match-dialog';
import {
  canImport,
  categoryNames,
  importRestriction,
  matchNames,
  platformNames,
  selectClass,
} from './presentation';
import { XboxCover, XboxMeasurements } from './shared';

const pageSize = 24;
const maxSelection = 50;
const labels = {
  total: 'Detected',
  confirmed: 'Confirmed',
  probable: 'Probable',
  ambiguous: 'Ambiguous',
  unmatched: 'Unmatched',
  linked: 'Linked',
} as const;

export function XboxDiscoveryRoute() {
  const { user } = useAuth();
  const filters = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    user && (
      <XboxDiscoveryPage
        key={user.id}
        userId={user.id}
        filters={filters}
        onChange={(next) => void navigate({ search: next })}
      />
    )
  );
}

export function XboxDiscoveryPage({
  userId,
  filters,
  onChange,
}: {
  userId: string;
  filters: XboxFilters;
  onChange: (filters: XboxFilters) => void;
}) {
  const page = Number(filters.page ?? 1);
  const query = useQuery({
    queryKey: [...xboxAccountKey(userId), 'discovery', filters],
    queryFn: ({ signal }) =>
      xboxDiscoveryApi.titles(
        { ...filters, offset: (page - 1) * pageSize, limit: pageSize },
        signal,
      ),
    retry: false,
    gcTime: 0,
    refetchOnMount: 'always',
    placeholderData: keepPreviousData,
  });
  const data = query.data;
  return (
    <div className="mx-auto w-full max-w-7xl min-w-0 space-y-5">
      <Link
        to="/sync"
        className="inline-flex items-center gap-2 text-sm text-muted-foreground hover:text-foreground"
      >
        <ArrowLeft className="size-4" aria-hidden="true" /> Back to Sync
      </Link>
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <div className="rounded-xl border bg-primary/10 p-2.5 text-primary">
            <Gamepad2 className="size-6" aria-hidden="true" />
          </div>
          <div>
            <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">Xbox Discovery</h1>
            <p className="text-sm text-muted-foreground">Review titles detected by Xbox Network.</p>
          </div>
        </div>
        {!query.isError && data?.connection.connected && <Badge>Xbox Network connected</Badge>}
      </header>
      {query.isPending ? (
        <p role="status" className="rounded-lg border p-4 text-sm">
          Loading Xbox titles…
        </p>
      ) : query.isError ? (
        <Card className="gap-3 p-4">
          <p role="alert">Xbox Discovery is temporarily unavailable.</p>
          <Button className="w-fit" variant="outline" onClick={() => void query.refetch()}>
            Retry
          </Button>
        </Card>
      ) : !data ? null : !data.connection.connected ? (
        <Card className="gap-2 p-4">
          <h2 className="font-semibold">
            {data.connection.reauth_required
              ? 'Reauthentication required'
              : data.connection.configured
                ? 'Xbox Network disconnected'
                : 'Xbox Network is not configured'}
          </h2>
          <p className="text-sm text-muted-foreground">
            Manage your Microsoft connection on the Sync page.
          </p>
          <Button asChild variant="outline" className="w-fit">
            <Link to="/sync">Go to Sync settings</Link>
          </Button>
        </Card>
      ) : (
        <DiscoveryResults
          key={data.epoch}
          data={data}
          filters={filters}
          onChange={onChange}
          userId={userId}
          loading={query.isPlaceholderData}
        />
      )}
    </div>
  );
}

function DiscoveryResults({
  data,
  filters,
  onChange,
  userId,
  loading,
}: {
  data: XboxDiscovery;
  filters: XboxFilters;
  onChange: (filters: XboxFilters) => void;
  userId: string;
  loading: boolean;
}) {
  const client = useQueryClient();
  const [selected, setSelected] = useState<XboxTitle[]>([]);
  const [review, setReview] = useState<XboxTitle>();
  const [imports, setImports] = useState<XboxTitle[]>([]);
  const [notice, setNotice] = useState('');
  const opener = useRef<HTMLElement | null>(null);
  const page = Number(filters.page ?? 1);
  const totalPages = Math.max(1, Math.ceil(data.filtered / pageSize));
  const eligible = data.titles.filter(canImport);
  const selectedIds = new Set(selected.map((title) => title.title_id));
  const allSelected =
    eligible.length > 0 && eligible.every((title) => selectedIds.has(title.title_id));
  const epoch = data.epoch!;

  const metadataRefresh = useMutation({
    mutationFn: (title: XboxTitle) => xboxDiscoveryApi.refreshMetadata(title.title_id, epoch),
    onSuccess: (_, title) => {
      refresh();
      setNotice(
        `Metadata refresh accepted for ${title.name}. Check back after the background job runs.`,
      );
    },
    onError: (error) => setNotice(error.message),
  });

  function refresh() {
    void client.invalidateQueries({ queryKey: [...xboxAccountKey(userId), 'discovery'] });
    void client.invalidateQueries({ queryKey: gameKeys.all });
  }
  function toggle(titles: XboxTitle[], checked: boolean) {
    const ids = new Set(titles.map((title) => title.title_id));
    if (!checked) return setSelected(selected.filter((title) => !ids.has(title.title_id)));
    const next = [...selected, ...titles.filter((title) => !selectedIds.has(title.title_id))];
    if (next.length > maxSelection)
      return setNotice(`Select up to ${maxSelection} titles at a time.`);
    setNotice('');
    setSelected(next);
  }
  function close() {
    setReview(undefined);
    setImports([]);
    requestAnimationFrame(() => opener.current?.focus());
  }

  return (
    <>
      {data.coverage !== 'complete' && (
        <p role="status" className="rounded-lg border bg-muted/50 px-4 py-3 text-sm">
          {data.coverage === 'running'
            ? 'Xbox sync is running. Results may change as titles are checked.'
            : data.coverage === 'partial'
              ? 'Partial Xbox data. Some playtime or achievement totals may be unavailable.'
              : 'Xbox coverage is unknown until a sync completes.'}
        </p>
      )}
      <dl aria-label="Xbox library totals" className="grid grid-cols-3 gap-2 md:grid-cols-6">
        {Object.entries(labels).map(([key, label]) => (
          <div key={key} className="rounded-lg border bg-card px-3 py-2 sm:px-4 sm:py-3">
            <dt className="text-xs text-muted-foreground sm:text-sm">{label}</dt>
            <dd className="text-lg font-semibold tabular-nums sm:text-2xl">
              {data.counts[key as keyof typeof labels]}
            </dd>
          </div>
        ))}
      </dl>
      <DiscoveryFilters key={filters.search} filters={filters} onChange={onChange} />
      <div className="flex flex-wrap items-center justify-between gap-3 border-b pb-3">
        <p role="status" className="text-sm text-muted-foreground">
          {loading
            ? 'Updating results…'
            : `${data.filtered} ${data.filtered === 1 ? 'result' : 'results'}`}
        </p>
        <div className="flex flex-wrap items-center gap-3">
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 accent-primary"
              checked={allSelected}
              disabled={loading || !eligible.length}
              onChange={(event) => toggle(eligible, event.target.checked)}
            />
            Select eligible titles on this page
          </label>
          {selected.length > 0 && (
            <>
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setSelected([]);
                  setNotice('');
                }}
              >
                Clear selection
              </Button>
              <Button
                size="sm"
                disabled={loading}
                onClick={(event) => {
                  opener.current = event.currentTarget;
                  setImports(selected);
                }}
              >
                Review selected ({selected.length})
              </Button>
            </>
          )}
        </div>
      </div>
      {notice && (
        <p role="status" className="text-sm">
          {notice}
        </p>
      )}
      {!loading && data.filtered === 0 && (
        <p className="rounded-lg border p-4 text-sm text-muted-foreground">
          {data.counts.total
            ? 'No Xbox titles match these filters.'
            : 'No Xbox titles have been detected yet.'}
        </p>
      )}
      <ul
        className="grid gap-3 lg:grid-cols-2"
        aria-label="Detected Xbox titles"
        aria-busy={loading}
      >
        {!loading &&
          data.titles.map((title) => (
            <li key={title.title_id} className="min-w-0">
              <TitleCard
                title={title}
                refreshDisabled={
                  metadataRefresh.isPending ||
                  (metadataRefresh.isSuccess &&
                    metadataRefresh.variables?.title_id === title.title_id)
                }
                onRefreshMetadata={() => metadataRefresh.mutate(title)}
                selected={selectedIds.has(title.title_id)}
                onToggle={(value) => toggle([title], value)}
                onReview={(element) => {
                  opener.current = element;
                  setReview(title);
                }}
                onImport={(element) => {
                  opener.current = element;
                  setImports([title]);
                }}
              />
            </li>
          ))}
      </ul>
      {(totalPages > 1 || page > 1) && (
        <nav
          aria-label="Xbox result pages"
          className="flex flex-wrap items-center justify-center gap-3"
        >
          <Button
            size="sm"
            variant="outline"
            disabled={loading || page === 1}
            onClick={() => onChange({ ...filters, page: String(Math.min(page - 1, totalPages)) })}
          >
            <ChevronLeft aria-hidden="true" /> Previous
          </Button>
          <span className="text-sm">
            Page {page} of {totalPages}
          </span>
          <Button
            size="sm"
            variant="outline"
            disabled={loading || page >= totalPages}
            onClick={() => onChange({ ...filters, page: String(page + 1) })}
          >
            Next <ChevronRight aria-hidden="true" />
          </Button>
        </nav>
      )}
      {review && (
        <XboxMatchDialog
          title={review}
          epoch={epoch}
          onClose={close}
          onSaved={() => {
            close();
            refresh();
            setNotice(`IGDB match confirmed for ${review.name}.`);
          }}
        />
      )}
      {imports.length > 0 && (
        <XboxImportDialog
          titles={imports}
          epoch={epoch}
          onClose={close}
          onChanged={(completedIds) => {
            setSelected((previous) =>
              previous.filter((title) => !completedIds.includes(title.title_id)),
            );
            refresh();
          }}
        />
      )}
    </>
  );
}

const filterOptions = {
  platform: { label: 'Platform', options: platformNames, empty: 'All platforms' },
  category: { label: 'Category', options: categoryNames, empty: 'All categories' },
  match: {
    label: 'IGDB match',
    options: {
      confirmed: 'Confirmed',
      probable: 'Probable',
      ambiguous: 'Ambiguous',
      none: 'Unmatched',
    },
    empty: 'All matches',
  },
  linked: {
    label: 'Collection link',
    options: { yes: 'Linked', no: 'Not linked' },
    empty: 'All titles',
  },
  conflict: {
    label: 'Platform conflict',
    options: { yes: 'Has conflict', no: 'No conflict' },
    empty: 'All titles',
  },
  sort: {
    label: 'Sort by',
    options: { playtime: 'Most playtime', achievements: 'Achievement completion' },
    empty: 'Name A–Z',
  },
} as const;

function DiscoveryFilters({
  filters,
  onChange,
}: {
  filters: XboxFilters;
  onChange: (filters: XboxFilters) => void;
}) {
  const [text, setText] = useState(filters.search ?? '');
  return (
    <section
      aria-label="Search and filters"
      className="space-y-3 rounded-xl border bg-card p-3 sm:p-4"
    >
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          onChange({ ...filters, search: text.trim() || undefined, page: undefined });
        }}
      >
        <Input
          aria-label="Search Xbox titles"
          value={text}
          onChange={(event) => setText(event.target.value)}
          placeholder="Search Xbox titles…"
          maxLength={100}
        />
        <Button type="submit" variant="secondary">
          <Search aria-hidden="true" /> Search
        </Button>
      </form>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        {(Object.keys(filterOptions) as (keyof typeof filterOptions)[]).map((field) => {
          const { label, empty, options } = filterOptions[field];
          return (
            <label
              key={field}
              className="min-w-0 space-y-1 text-xs font-medium text-muted-foreground"
            >
              <span>{label}</span>
              <select
                className={selectClass + ' text-foreground'}
                value={filters[field] ?? ''}
                onChange={(event) =>
                  onChange({
                    ...filters,
                    [field]: event.target.value || undefined,
                    page: undefined,
                  })
                }
              >
                <option value="">{empty}</option>
                {Object.entries(options).map(([key, option]) => (
                  <option key={key} value={key}>
                    {option}
                  </option>
                ))}
              </select>
            </label>
          );
        })}
      </div>
      {Object.values(filters).some(Boolean) && (
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            setText('');
            onChange({});
          }}
        >
          Reset filters
        </Button>
      )}
    </section>
  );
}

function TitleCard({
  title,
  refreshDisabled,
  onRefreshMetadata,
  selected,
  onToggle,
  onReview,
  onImport,
}: {
  title: XboxTitle;
  refreshDisabled: boolean;
  onRefreshMetadata: () => void;
  selected: boolean;
  onToggle: (checked: boolean) => void;
  onReview: (element: HTMLElement) => void;
  onImport: (element: HTMLElement) => void;
}) {
  const restriction = importRestriction(title);
  const sources = [
    title.from_activity && 'Activity',
    title.from_achievements && 'Achievement history',
  ]
    .filter(Boolean)
    .join(' · ');
  const known = title.reported_platforms
    ?.map((platform) => platformNames[platform] ?? platform)
    .join(', ');
  const matched = ['manual', 'certain'].includes(title.match_level) && !title.match_diagnostic;
  const verifiedStore =
    title.store_diagnostic === 'verified_fr' &&
    title.verified_store_url &&
    /^https:\/\/www\.xbox\.com\/fr-FR\/games\/store\/-\/[A-Z0-9]{12}$/.test(
      title.verified_store_url,
    );
  return (
    <Card className="h-full gap-3 p-3 sm:p-4">
      <div className="flex min-w-0 items-start gap-3">
        <XboxCover key={title.cover_art_url} url={title.cover_art_url} />
        <div className="min-w-0 flex-1 space-y-1.5">
          <h2 className="break-words font-semibold leading-tight">{title.name}</h2>
          <div className="flex flex-wrap gap-1">
            <Badge variant={matched ? 'secondary' : 'outline'}>
              {matchNames[title.match_level] ?? 'Unmatched'}
            </Badge>
            <Badge variant="outline">{categoryNames[title.category] ?? 'Unknown category'}</Badge>
            {title.platform_conflict && <Badge variant="destructive">Platform conflict</Badge>}
          </div>
          <p className="break-words text-xs text-muted-foreground">
            {known || 'No platform reported'}
            {sources && ` · ${sources}`}
          </p>
          {restriction && <p className="text-xs text-muted-foreground">{restriction}</p>}
        </div>
        {canImport(title) && (
          <input
            type="checkbox"
            aria-label={`Select ${title.name}`}
            className="mt-1 size-4 shrink-0 accent-primary"
            checked={selected}
            onChange={(event) => onToggle(event.target.checked)}
          />
        )}
      </div>
      <XboxMeasurements title={title} />
      {!!title.raw_devices?.length && (
        <details className="text-xs text-muted-foreground">
          <summary className="cursor-pointer">Reported Xbox devices</summary>
          <p className="mt-1 break-words">{title.raw_devices.join(', ')}</p>
        </details>
      )}
      <div className="mt-auto flex flex-wrap items-center gap-2 border-t pt-2">
        {title.collection_linked && (
          <span className="mr-auto text-xs text-muted-foreground">
            Linked
            {title.collection_platform &&
              ` · ${platformNames[title.collection_platform] ?? title.collection_platform}`}
          </span>
        )}
        {!title.collection_linked && title.in_collection && (
          <span className="mr-auto text-xs text-muted-foreground">In your collection</span>
        )}
        {verifiedStore && (
          <Button asChild variant="ghost" size="sm">
            <a href={title.verified_store_url!} target="_blank" rel="noopener noreferrer">
              Microsoft Store <ExternalLink aria-hidden="true" />
            </a>
          </Button>
        )}
        {!matched && title.category !== 'application' && (
          <Button size="sm" variant="outline" onClick={(event) => onReview(event.currentTarget)}>
            {title.match_candidates?.length ? 'Review' : 'Match'}
          </Button>
        )}
        {matched && title.metadata_needs_enrichment && (
          <Button size="sm" variant="ghost" disabled={refreshDisabled} onClick={onRefreshMetadata}>
            Refresh game metadata
          </Button>
        )}
        {canImport(title) && (
          <Button size="sm" variant="outline" onClick={(event) => onImport(event.currentTarget)}>
            {title.collection_linked ? 'Review link' : title.in_collection ? 'Link' : 'Import'}
          </Button>
        )}
      </div>
    </Card>
  );
}
