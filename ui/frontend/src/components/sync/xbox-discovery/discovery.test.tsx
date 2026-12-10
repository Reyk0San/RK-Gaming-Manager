import { useState } from 'react';
import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@/test/test-utils';
import { xboxDiscoveryApi, type XboxDiscovery, type XboxTitle } from '@/api/xbox';
import { useSearchIGDB } from '@/hooks/use-games';
import type { XboxFilters } from '@/routes/_authenticated/sync/xbox';
import { XboxDiscoveryPage } from '.';

vi.mock('@/api/xbox', () => ({
  xboxDiscoveryApi: {
    titles: vi.fn(),
    confirm: vi.fn(),
    importTitle: vi.fn(),
    refreshMetadata: vi.fn(),
  },
}));

vi.mock('@/hooks/use-games', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/hooks/use-games')>()),
  useSearchIGDB: vi.fn(),
}));

vi.mock('@/hooks/use-platforms', () => ({
  usePlatforms: () => ({
    data: { platforms: [{ igdb_platform_id: 130, display_name: 'Nintendo Switch' }] },
  }),
}));

const api = vi.mocked(xboxDiscoveryApi);
const search = vi.mocked(useSearchIGDB);
const counts = { total: 26, confirmed: 2, probable: 1, ambiguous: 1, unmatched: 22, linked: 0 };
const defaults: XboxTitle = {
  title_id: '100',
  name: 'Racing',
  category: 'game',
  cover_art_url: null,
  matched_name: 'Racing Deluxe',
  matched_igdb_id: 125,
  match_level: 'manual',
  match_diagnostic: null,
  match_candidates: [],
  raw_devices: ['Durango'],
  reported_platforms: ['xbox-one'],
  platform_conflict: false,
  existing_platforms: [],
  import_platforms: ['xbox-one'],
  collection_linked: false,
  collection_platform: null,
  in_collection: false,
  sync_from_source: null,
  from_activity: true,
  from_achievements: false,
  observed_seconds: 0,
  unlocked: 0,
  total: 12,
  earned_gamerscore: 0,
  possible_gamerscore: 1000,
  percent: 0,
  store_diagnostic: 'existing_link',
  verified_store_url: null,
};

function data(titles: XboxTitle[], overrides: Partial<XboxDiscovery> = {}): XboxDiscovery {
  return {
    titles,
    filtered: 26,
    counts,
    epoch: 'fixture-epoch',
    coverage: 'partial',
    connection: { configured: true, connected: true, reauth_required: false },
    ...overrides,
  };
}

function Page() {
  const [filters, setFilters] = useState<XboxFilters>({});
  return <XboxDiscoveryPage userId="rk-user" filters={filters} onChange={setFilters} />;
}

beforeEach(() => {
  vi.resetAllMocks();
  search.mockReturnValue({ data: [], isSuccess: true } as unknown as ReturnType<typeof search>);
  api.titles.mockResolvedValue(data([defaults]));
});

it('applies search, filters, sorting and pagination by requesting the dataset again', async () => {
  render(<Page />);
  const result = await screen.findByRole('heading', { name: 'Racing' });
  expect(result).toBeVisible();
  expect(screen.getByText('0 min')).toBeVisible();
  expect(screen.getByText(/Partial Xbox data/)).toBeVisible();
  expect(screen.queryByRole('link', { name: 'Microsoft Store' })).not.toBeInTheDocument();

  fireEvent.change(screen.getByRole('textbox', { name: 'Search Xbox titles' }), {
    target: { value: 'Racing' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Search' }));
  await waitFor(() =>
    expect(api.titles).toHaveBeenLastCalledWith(
      expect.objectContaining({ search: 'Racing', offset: 0 }),
      expect.any(AbortSignal),
    ),
  );
  fireEvent.change(screen.getByRole('combobox', { name: 'Platform' }), {
    target: { value: 'xbox-one' },
  });
  fireEvent.change(screen.getByRole('combobox', { name: 'Sort by' }), {
    target: { value: 'playtime' },
  });
  await waitFor(() =>
    expect(api.titles).toHaveBeenLastCalledWith(
      expect.objectContaining({ search: 'Racing', platform: 'xbox-one', sort: 'playtime' }),
      expect.any(AbortSignal),
    ),
  );
  await waitFor(() => expect(screen.getByRole('button', { name: 'Next' })).toBeEnabled());
  fireEvent.click(screen.getByRole('button', { name: 'Next' }));
  await waitFor(() =>
    expect(api.titles).toHaveBeenLastCalledWith(
      expect.objectContaining({ sort: 'playtime', offset: 24, limit: 24 }),
      expect.any(AbortSignal),
    ),
  );
});

it('requires explicit candidate confirmation and supports manual IGDB search', async () => {
  api.titles.mockResolvedValue(
    data([
      {
        ...defaults,
        match_level: 'probable',
        matched_igdb_id: null,
        match_candidates: [
          {
            id: 76,
            name: 'Racing',
            release_year: '2021',
            game_type: 'main game',
            platform_ids: [48, 167, 49, 169, 6, 130, 999],
            cover_art_url: 'https://images.igdb.com/fixture.jpg',
            title_evidence: 'exact',
          },
        ],
      },
    ]),
  );
  api.confirm.mockResolvedValue(undefined);
  render(<Page />);
  fireEvent.click(await screen.findByRole('button', { name: 'Review' }));
  const dialog = screen.getByRole('dialog', { name: 'Review IGDB match' });
  expect(within(dialog).getByRole('button', { name: 'Confirm match' })).toBeDisabled();
  const candidate = within(dialog).getByRole('radio', {
    name: /Racing.*PlayStation 4.*PlayStation 5.*Xbox One.*Xbox Series X\|S.*Windows PC.*Nintendo Switch.*IGDB platform 999.*Exact title/,
  });
  expect(dialog.querySelector('img')).toHaveAttribute('src', 'https://images.igdb.com/fixture.jpg');
  fireEvent.click(candidate);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Confirm match' }));
  await waitFor(() => expect(api.confirm).toHaveBeenCalledWith('100', 'fixture-epoch', 76, false));
  await screen.findByText('IGDB match confirmed for Racing.');
  search.mockImplementation(
    (query) =>
      ({
        isSuccess: true,
        data: query
          ? [{ igdb_id: 987, title: 'Racing Gold', platforms: ['Xbox One'], platform_ids: [49] }]
          : [],
      }) as unknown as ReturnType<typeof search>,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Review' }));
  fireEvent.change(screen.getByRole('textbox', { name: 'Search IGDB manually' }), {
    target: { value: 'Racing Gold' },
  });
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Search' }));
  fireEvent.click(screen.getByRole('radio', { name: /Racing Gold/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Confirm match' }));
  await waitFor(() =>
    expect(api.confirm).toHaveBeenLastCalledWith('100', 'fixture-epoch', 987, true),
  );
});

it('links an existing platform without replacing ownership', async () => {
  api.titles.mockResolvedValue(
    data([
      {
        ...defaults,
        title_id: '210179407',
        name: 'Back 4 Blood',
        matched_name: 'Back 4 Blood',
        matched_igdb_id: 116200,
        in_collection: true,
        existing_platforms: ['xbox-one'],
        import_platforms: ['xbox-one'],
      },
    ]),
  );
  api.importTitle.mockResolvedValue({ outcome: 'linked', platform_id: 'p' });
  render(<Page />);
  fireEvent.click(await screen.findByRole('button', { name: 'Link' }));
  const dialog = screen.getByRole('dialog', { name: 'Link Xbox title' });
  expect(within(dialog).getByRole('combobox', { name: 'Target platform' })).toHaveValue('xbox-one');
  expect(within(dialog).getByText('Existing ownership will be kept.')).toBeVisible();
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Sync Xbox progress/ }));
  fireEvent.click(within(dialog).getByRole('button', { name: 'Confirm link' }));
  await waitFor(() =>
    expect(api.importTitle).toHaveBeenCalledWith('210179407', {
      epoch: 'fixture-epoch',
      igdb_id: 116200,
      platform: 'xbox-one',
      ownership_status: '',
      sync_from_source: true,
    }),
  );
});

it.each([
  ['missing_platform_metadata', /platform data is missing/],
  ['invalid_platform_metadata', /platform data is invalid/],
  ['incompatible_platform', /No reported Xbox platform matches/],
  ['platform_linked_to_another_title', /already linked to another Xbox title/],
  ['provider_platform_conflict', /Xbox reported conflicting platforms/],
  ['match_not_confirmed', /Confirm the IGDB match/],
  ['multiple_collection_links', /linked to multiple collection platforms/],
])('explains why linking is unavailable for %s', async (diagnostic, message) => {
  api.titles.mockResolvedValue(
    data([
      { ...defaults, in_collection: true, import_platforms: [], import_diagnostic: diagnostic },
    ]),
  );
  render(<Page />);
  expect(await screen.findByText(message)).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Link' })).not.toBeInTheDocument();
});

it('asks for new ownership and a platform when there are multiple choices', async () => {
  api.titles.mockResolvedValue(
    data([{ ...defaults, import_platforms: ['xbox-one', 'xbox-series'] }]),
  );
  api.importTitle.mockResolvedValue({ outcome: 'imported', platform_id: 'p' });
  render(<Page />);
  fireEvent.click(await screen.findByRole('button', { name: 'Import' }));
  const confirmation = screen.getByRole('button', { name: 'Confirm import' });
  expect(confirmation).toBeDisabled();
  fireEvent.change(screen.getByRole('combobox', { name: 'Target platform' }), {
    target: { value: 'xbox-series' },
  });
  expect(confirmation).toBeDisabled();
  fireEvent.change(screen.getByRole('combobox', { name: 'Ownership' }), {
    target: { value: 'borrowed' },
  });
  fireEvent.click(confirmation);
  await waitFor(() =>
    expect(api.importTitle).toHaveBeenCalledWith(
      '100',
      expect.objectContaining({
        platform: 'xbox-series',
        ownership_status: 'borrowed',
        sync_from_source: false,
      }),
    ),
  );
});

it('selects eligible titles only and retries only failed imports', async () => {
  api.titles.mockResolvedValue(
    data([
      defaults,
      {
        ...defaults,
        title_id: '200',
        name: 'Puzzle',
        in_collection: true,
        existing_platforms: ['xbox-one'],
      },
      {
        ...defaults,
        title_id: '300',
        name: 'Conflicted',
        platform_conflict: true,
        observed_seconds: null,
      },
    ]),
  );
  api.importTitle
    .mockResolvedValueOnce({ outcome: 'imported', platform_id: 'p' })
    .mockRejectedValueOnce(new Error('Temporarily unavailable'))
    .mockResolvedValueOnce({ outcome: 'linked', platform_id: 'q' });
  render(<Page />);
  expect(await screen.findByText('Unavailable')).toBeVisible();
  expect(screen.queryByRole('checkbox', { name: 'Select Conflicted' })).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole('checkbox', { name: 'Select eligible titles on this page' }));
  fireEvent.click(screen.getByRole('button', { name: 'Review selected (2)' }));
  fireEvent.change(screen.getByRole('combobox', { name: 'Ownership' }), {
    target: { value: 'owned' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Confirm selected titles' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Temporarily unavailable');
  fireEvent.click(await screen.findByRole('button', { name: 'Retry failed titles' }));
  expect(await screen.findByText('2 successful · 0 ignored · 0 failed')).toBeVisible();
  expect(api.importTitle.mock.calls.map(([id]) => id)).toEqual(['100', '200', '200']);
});

it.each([false, true])(
  'shows an inactive connection state (reauthentication %s)',
  async (reauth) => {
    api.titles.mockResolvedValue(
      data([], { connection: { configured: true, connected: false, reauth_required: reauth } }),
    );
    render(<Page />);
    expect(
      await screen.findByRole('heading', {
        name: reauth ? 'Reauthentication required' : 'Xbox Network disconnected',
      }),
    ).toBeVisible();
    expect(screen.queryByRole('textbox', { name: 'Search Xbox titles' })).not.toBeInTheDocument();
  },
);

it('shows a service error and can retry to an empty collection', async () => {
  api.titles
    .mockRejectedValueOnce(new Error('unavailable'))
    .mockResolvedValueOnce(data([], { filtered: 0, counts: { ...counts, total: 0 } }));
  render(<Page />);
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Xbox Discovery is temporarily unavailable',
  );
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  expect(await screen.findByText('No Xbox titles have been detected yet.')).toBeVisible();
});

it('requests a metadata repair for a confirmed title without importing again', async () => {
  api.titles.mockResolvedValue(
    data([
      {
        ...defaults,
        name: 'Grounded',
        title_id: '2105342780',
        metadata_needs_enrichment: true,
        collection_linked: true,
      },
      { ...defaults, title_id: '200', name: 'Complete title', metadata_needs_enrichment: false },
    ]),
  );
  api.refreshMetadata.mockResolvedValue({ status: 'accepted' });
  render(<Page />);

  const refresh = await screen.findByRole('button', { name: 'Refresh game metadata' });
  fireEvent.click(refresh);
  expect(await screen.findByText(/Metadata refresh accepted for Grounded/)).toBeVisible();
  expect(api.refreshMetadata).toHaveBeenCalledWith('2105342780', 'fixture-epoch');
  expect(api.importTitle).not.toHaveBeenCalled();
  expect(refresh).toBeDisabled();
});
