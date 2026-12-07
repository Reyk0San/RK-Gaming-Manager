import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '@/api/client';
import { localStorageMock } from '@/test/setup';
import { PlayStationTrophies } from './playstation-trophies';

vi.mock('@/api/client', () => ({ api: { get: vi.fn() } }));
vi.mock('@/hooks/use-date-format', () => ({
  useDateFormat: () => ({ formatDate: String, formatDateTime: String }),
}));

const snapshot = {
  available: true,
  platform: 'PlayStation 5',
  unlocked: 1,
  total: 2,
  official_percent: 28,
  synced_at: '2026-10-29T12:00:00Z',
  set: 'NPWR00001_00',
  sets: [
    { id: 'NPWR00001_00', name: 'Standard' },
    { id: 'NPWR00009_00', name: 'Separate set' },
  ],
  groups: [
    { id: 'default', name: 'Standard' },
    { id: '001', name: 'Expansion' },
  ],
  counts: [
    { category: 'bronze', unlocked: 1, total: 1 },
    { category: 'silver', unlocked: 0, total: 0 },
    { category: 'gold', unlocked: 0, total: 1 },
    { category: 'platinum', unlocked: 0, total: 0 },
  ],
  filtered_total: 2,
  has_more: false,
  items: [
    { id: 1, title: 'First trophy', category: 'bronze', group: 'default', unlocked: true },
    { id: 2, title: '', category: 'gold', group: '001', hidden: true, unlocked: false },
  ],
};

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <PlayStationTrophies gameId="game" platformId="ps5-row" platform="PlayStation 5" />
    </QueryClientProvider>,
  );
}

describe('PlayStation trophies', () => {
  beforeEach(() => {
    localStorageMock.getItem.mockReturnValue(null);
    vi.mocked(api.get).mockReset().mockResolvedValue(snapshot);
  });

  it('distinguishes official progress from raw counts and shows hidden trophies and zero platinum', async () => {
    mount();
    expect(await screen.findByText('Official PSN progress', { exact: false })).toHaveTextContent(
      '28%',
    );
    expect(screen.getByText('50.0%')).toBeVisible();
    const counts = screen.getByLabelText('Trophy counts by category');
    expect(within(counts).getByText('platinum').parentElement).toHaveTextContent('0 / 0');
    expect(screen.getByText('Hidden trophy')).toBeVisible();
    expect(
      within(screen.getByRole('list', { name: 'Trophies grid' })).getByText('Expansion'),
    ).toBeVisible();
    expect(screen.getByText('PlayStation 5 · PlayStation Network')).toBeVisible();
  });

  it('queries the chosen platform with category, group, sort and set controls', async () => {
    const user = userEvent.setup();
    mount();
    await user.selectOptions(await screen.findByRole('combobox', { name: 'Trophy group' }), '001');
    await user.selectOptions(screen.getByRole('combobox', { name: 'Trophy category' }), 'gold');
    await user.selectOptions(screen.getByRole('combobox', { name: 'Sort trophies' }), 'category');
    expect(api.get).toHaveBeenLastCalledWith(
      '/user-games/game/platforms/ps5-row/playstation-progress',
      expect.objectContaining({
        params: expect.objectContaining({
          group: '001',
          category: 'gold',
          sort: 'category',
          offset: 0,
        }),
      }),
    );
    await user.selectOptions(screen.getByRole('combobox', { name: 'Trophy set' }), 'NPWR00009_00');
    expect(api.get).toHaveBeenLastCalledWith(
      '/user-games/game/platforms/ps5-row/playstation-progress',
      expect.objectContaining({
        params: expect.objectContaining({ set: 'NPWR00009_00', group: '', offset: 0 }),
      }),
    );
  });

  it('renders unavailable trophies without inventing counts', async () => {
    vi.mocked(api.get).mockResolvedValue({
      available: false,
      platform: 'PlayStation 5',
      items: [],
    });
    mount();
    expect(await screen.findByText(/Trophies unavailable/)).toBeVisible();
    expect(screen.queryByRole('progressbar')).toBeNull();
  });
});
