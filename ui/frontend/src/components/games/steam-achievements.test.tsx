import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { beforeEach, describe, it, expect, vi } from 'vitest';
import { api, ApiErrorException } from '@/api/client';
import { localStorageMock } from '@/test/setup';
import { SteamAchievements } from './steam-achievements';

vi.mock('@/api/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/client')>()),
  api: { get: vi.fn() },
}));
vi.mock('@/hooks/use-date-format', () => ({
  useDateFormat: () => ({
    formatDate: (date: string) => date.slice(0, 10),
    formatDateTime: (date: string) => date.slice(0, 16).replace('T', ' '),
  }),
}));

const locked = {
  id: 'B',
  title: 'Find the cache',
  description: 'Explore the hidden room',
  unlocked: false,
  unlocked_at: null,
  icon: '',
  icon_gray: 'https://example.test/locked.jpg',
};
const unlocked = {
  id: 'A',
  title: 'First win',
  description: 'Win a game',
  unlocked: true,
  unlocked_at: '2026-10-28T11:00:00Z',
  icon: 'https://example.test/unlocked.jpg',
  icon_gray: '',
};
const snapshot = {
  available: true,
  platform: 'Windows',
  achievements_unlocked: 1,
  achievements_total: 2,
  achievements_observed_at: '2026-10-29T12:00:00Z',
  filtered_total: 2,
  has_more: false,
  achievements: [unlocked, locked],
};

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <SteamAchievements gameId="game" />
    </QueryClientProvider>,
  );
}

describe('Steam achievements', () => {
  beforeEach(() => {
    localStorageMock.getItem.mockReturnValue(null);
    localStorageMock.setItem.mockClear();
    vi.mocked(api.get).mockReset().mockResolvedValue(snapshot);
  });

  it('shows the source, totals, remaining count, completion and successful sync date', async () => {
    mount();
    expect(await screen.findByText('Windows · Steam')).toBeInTheDocument();
    expect(screen.getByText('Remaining').parentElement).toHaveTextContent('Remaining1');
    expect(screen.getByText('Total').parentElement).toHaveTextContent('Total2');
    expect(screen.getByText('50.0%')).toBeInTheDocument();
    expect(screen.getByRole('progressbar', { name: 'Achievement completion' })).toHaveAttribute(
      'aria-valuenow',
      '50',
    );
    expect(screen.getByText('2026-10-29 12:00')).toHaveAttribute(
      'datetime',
      snapshot.achievements_observed_at,
    );
  });

  it('keeps known zero progress separate from unavailable data and a confirmed empty schema', async () => {
    vi.mocked(api.get).mockResolvedValue({
      ...snapshot,
      achievements_unlocked: 0,
      achievements: [locked],
    });
    const first = mount();
    expect(await screen.findByText('0.0%')).toBeInTheDocument();
    first.unmount();

    vi.mocked(api.get).mockResolvedValue({ available: true, achievements: [] });
    const unknown = mount();
    expect(await screen.findByText(/Achievements unavailable/)).toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
    unknown.unmount();

    vi.mocked(api.get).mockResolvedValue({
      ...snapshot,
      achievements_unlocked: 0,
      achievements_total: 0,
      filtered_total: 0,
      achievements: [],
    });
    mount();
    expect(await screen.findByText('This game has no achievements.')).toBeInTheDocument();
    expect(screen.getByText('Total').parentElement).toHaveTextContent('Total0');
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
  });

  it('uses the real icons in both views and falls back on missing or broken images', async () => {
    const user = userEvent.setup();
    vi.mocked(api.get).mockResolvedValue({
      ...snapshot,
      achievements: [
        unlocked,
        locked,
        { ...locked, id: 'C', title: 'No picture', description: '', icon_gray: '' },
      ],
    });
    mount();
    const grid = await screen.findByRole('list', { name: 'Achievements grid' });
    const [first, second, third] = within(grid).getAllByRole('listitem');
    expect(within(first).getByText('Unlocked')).toBeVisible();
    expect(within(first).getByText('2026-10-28')).toBeVisible();
    expect(within(second).getByText('Locked')).toBeVisible();
    expect(second.querySelector('time')).toBeNull();
    expect(first.querySelector('img')).toHaveAttribute('src', unlocked.icon);
    expect(second.querySelector('img')).toHaveAttribute('src', locked.icon_gray);
    expect(third.querySelector('img')).toBeNull();
    expect(third.querySelector('svg.lucide-trophy')).toBeInTheDocument();
    fireEvent.error(second.querySelector('img')!);
    expect(second.querySelector('img')).toBeNull();
    expect(second.querySelector('svg.lucide-trophy')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'List', pressed: false }));
    const list = screen.getByRole('list', { name: 'Achievements list' });
    expect(within(list).getByText(locked.description)).toBeVisible();
    expect(within(list).getByText(unlocked.description)).toBeVisible();
  });

  it('sends search, status and sort to the API and resets pagination when they change', async () => {
    const user = userEvent.setup();
    vi.mocked(api.get).mockImplementation(async (_path, opts) => {
      const params = opts?.params;
      if (params?.q === 'missing') return { ...snapshot, filtered_total: 0, achievements: [] };
      if (params?.status === 'locked') {
        return { ...snapshot, filtered_total: 1, achievements: [locked] };
      }
      return {
        ...snapshot,
        achievements_total: 25,
        filtered_total: 25,
        has_more: params?.offset === 0,
        achievements: params?.offset ? [locked] : [unlocked],
      };
    });
    mount();
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    expect(await screen.findByRole('heading', { name: locked.title })).toBeVisible();
    expect(api.get).toHaveBeenLastCalledWith(
      '/user-games/game/steam-progress',
      expect.objectContaining({ params: expect.objectContaining({ offset: 24, limit: 24 }) }),
    );

    await user.click(screen.getByRole('button', { name: 'Locked' }));
    expect(screen.getByRole('button', { name: 'Locked', pressed: true })).toBeVisible();
    await user.selectOptions(screen.getByRole('combobox', { name: 'Sort achievements' }), 'date');
    const search = screen.getByRole('searchbox', { name: 'Search achievements' });
    await user.type(search, 'missing');
    expect(await screen.findByText(/No achievements match/)).toBeVisible();
    expect(api.get).toHaveBeenLastCalledWith(
      '/user-games/game/steam-progress',
      expect.objectContaining({
        params: { offset: 0, limit: 24, q: 'missing', status: 'locked', sort: 'date' },
      }),
    );
  });

  it('opens and collapses by keyboard and restores layout, sort and open state locally', async () => {
    const user = userEvent.setup();
    const first = mount();
    const trigger = screen.getByRole('button', { name: 'Achievements' });
    await user.tab();
    expect(trigger).toHaveFocus();
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    await user.click(await screen.findByRole('button', { name: 'List' }));
    await user.selectOptions(screen.getByRole('combobox', { name: 'Sort achievements' }), 'status');
    trigger.focus();
    await user.keyboard('{Enter}');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');

    const saved = localStorageMock.setItem.mock.lastCall?.[1];
    expect(JSON.parse(saved!)).toEqual({ layout: 'list', sort: 'status', open: false });
    first.unmount();
    localStorageMock.getItem.mockReturnValue(saved);
    mount();
    const restored = screen.getByRole('button', { name: 'Achievements' });
    expect(restored).toHaveAttribute('aria-expanded', 'false');
    restored.focus();
    await user.keyboard(' ');
    expect(await screen.findByRole('list', { name: 'Achievements list' })).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Sort achievements' })).toHaveValue('status');
  });

  it('treats a game with no Steam link as unavailable', async () => {
    vi.mocked(api.get).mockRejectedValue(new ApiErrorException('Steam game not found', 404));
    mount();
    expect(await screen.findByText(/Achievements unavailable/)).toBeInTheDocument();
  });

  it('reports API failures and retries', async () => {
    const user = userEvent.setup();
    vi.mocked(api.get).mockRejectedValueOnce(new Error('offline'));
    mount();
    expect(await screen.findByRole('alert')).toHaveTextContent('Achievements could not be loaded');
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(screen.getByRole('progressbar')).toBeInTheDocument());
  });
});
