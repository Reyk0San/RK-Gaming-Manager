import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, it, vi } from 'vitest';
import { api } from '@/api/client';
import { localStorageMock } from '@/test/setup';
import { XboxAchievements } from './xbox-achievements';

vi.mock('@/api/client', () => ({ api: { get: vi.fn() } }));
vi.mock('@/providers/auth-provider', () => ({ useAuth: () => ({ user: { id: 'owner' } }) }));
vi.mock('@/hooks/use-date-format', () => ({
  useDateFormat: () => ({ formatDate: String, formatDateTime: String }),
}));

const snapshot = {
  available: true,
  historical: true,
  platform: 'Xbox One',
  unlocked: 15,
  total: 93,
  observed_at: '2026-12-11T09:00:00Z',
  sync_from_source: false,
  earned_gamerscore: 220,
  total_gamerscore: 1380,
  manual_unlocked: 0,
  manual_total: null,
  effective_unlocked: 0,
  effective_total: 93,
  has_rarity: true,
  filtered_total: 93,
  has_more: true,
  items: [
    {
      id: 1,
      name: 'Visible achievement',
      description: 'Public',
      unlocked: true,
      secret: true,
      gamerscore: 20,
      rarity: 0,
      unlocked_at: '2026-12-10T09:00:00Z',
      image_url: 'https://dlassets-ssl.xboxlive.com/synthetic',
    },
    {
      id: 2,
      name: 'Hidden name',
      description: 'Hidden description',
      unlocked: false,
      secret: true,
      rarity: 0.123,
      unlocked_at: '2020-01-01T00:00:00Z',
      image_url: 'https://dlassets-ssl.xboxlive.com/private-fixture',
    },
  ],
};

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <XboxAchievements gameId="game" platformId="xbox-one-row" platform="Xbox One" />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  localStorageMock.getItem.mockReturnValue(null);
  vi.mocked(api.get).mockReset().mockResolvedValue(snapshot);
});

it('shows provider and manual progress independently, with a historical observation date', async () => {
  mount();
  expect(await screen.findByText('Xbox One · Xbox Network')).toBeVisible();
  expect(await screen.findByText('16.13%')).toBeVisible();
  expect(screen.getByText('15.94%')).toBeVisible();
  expect(
    screen.getByText(`${(1160).toLocaleString()} G`, {
      collapseWhitespace: false,
    }),
  ).toBeVisible();
  expect(screen.getByText('78')).toBeVisible();
  expect(screen.getByText(/last complete observation/)).toBeVisible();
  expect(screen.getByText(/Last achievement observation/)).toHaveTextContent('2026-12-11');
  expect(screen.getByText('Collection sync disabled')).toBeVisible();
  expect(screen.getByText('Manual override').parentElement).toHaveTextContent('0 / —');
  expect(screen.getByText('Effective collection progress').parentElement).toHaveTextContent(
    '0 / 93',
  );
  expect(screen.getByRole('progressbar', { name: 'Gamerscore completion' })).toBeVisible();
});

it('withholds secret details and falls back when an official icon fails to load', async () => {
  mount();
  const unlocked = (await screen.findByRole('heading', { name: 'Visible achievement' })).closest(
    'li',
  )!;
  expect(within(unlocked).getByText('Secret')).toBeVisible();
  expect(within(unlocked).getByText('0% worldwide')).toBeVisible();
  const icon = unlocked.querySelector('img')!;
  expect(icon).toHaveAttribute('loading', 'lazy');
  expect(icon).toHaveAttribute('referrerpolicy', 'no-referrer');
  fireEvent.error(icon);
  expect(unlocked.querySelector('img')).toBeNull();
  const locked = screen.getByRole('heading', { name: 'Secret achievement' }).closest('li')!;
  expect(locked.querySelector('img, time, [title]')).toBeNull();
  expect(locked).not.toHaveTextContent(/Hidden|0\.123/);
});

it('paginates through the owned platform endpoint and resets offset when filtering or sorting', async () => {
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole('button', { name: 'Next' }));
  const requested = (params: Record<string, unknown>) =>
    expect(api.get).toHaveBeenLastCalledWith(
      '/user-games/game/platforms/xbox-one-row/xbox-progress',
      expect.objectContaining({ cache: 'no-store', params: expect.objectContaining(params) }),
    );
  await waitFor(() => requested({ offset: 24, limit: 24 }));
  await user.click(screen.getByRole('button', { name: 'Secret' }));
  await waitFor(() => requested({ offset: 0, status: 'secret' }));
  await user.type(screen.getByRole('searchbox'), 'Public');
  await waitFor(() => requested({ q: 'Public', offset: 0 }));
  await user.selectOptions(screen.getByRole('combobox', { name: 'Sort achievements' }), 'rarity');
  await waitFor(() => requested({ sort: 'rarity', offset: 0 }));
  await user.click(screen.getByRole('button', { name: 'List' }));
  expect(screen.getByRole('list', { name: 'Achievements list' })).toBeVisible();
  expect(localStorageMock.setItem).toHaveBeenCalledWith(
    'rk-achievements-display:Xbox Network',
    expect.stringContaining('"layout":"list"'),
  );
});

it('distinguishes an unavailable snapshot, unavailable Gamerscore and measured zero', async () => {
  vi.mocked(api.get).mockResolvedValueOnce({
    ...snapshot,
    available: false,
    historical: false,
    total_gamerscore: null,
    earned_gamerscore: null,
    has_rarity: false,
    manual_unlocked: null,
    observed_at: null,
  });
  const first = mount();
  expect(await screen.findByText(/Achievements unavailable/)).toBeVisible();
  expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
  expect(screen.queryByText('Visible achievement')).not.toBeInTheDocument();
  first.unmount();
  vi.mocked(api.get).mockResolvedValue({
    ...snapshot,
    historical: false,
    unlocked: 0,
    earned_gamerscore: 0,
    total_gamerscore: null,
    has_rarity: false,
    items: [],
  });
  mount();
  expect(await screen.findByText('0.00%')).toBeVisible();
  expect(screen.getByText('Earned 0 G · Total unavailable')).toBeVisible();
  expect(screen.queryByRole('option', { name: 'Rarity (rarest first)' })).not.toBeInTheDocument();
});
