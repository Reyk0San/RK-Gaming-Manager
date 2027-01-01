import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@/test/test-utils';
import { api, ApiErrorException } from '@/api/client';
import { RetroSettings } from './retro-settings';
import { RetroDetails, RetroReview } from './retro-titles';
import { RetroBadges } from '../games/retro-badges';
import type { UserGame } from '@/types';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const provider = 'retroachievements';
const title = {
  provider,
  title: 'Test RPG',
  external_id: 7,
  variant_data: {},
  available: true,
  copy_id: 'copy',
  platform: 'SNES',
  total: 3,
  earned: 2,
  hardcore: 1,
  softcore_only: 1,
  award: 'mastered',
};
const details = <RetroDetails user="one" game="game" format={(s) => s} />;

it.each(['romm', provider])('tests and saves %s with a masked, transient secret', async (p) => {
  vi.spyOn(api, 'get').mockResolvedValue([{ provider: p, server: 'https://example.invalid' }]);
  const post = vi.spyOn(api, 'post').mockResolvedValue(undefined);
  render(<RetroSettings user="one" />);
  const field = await screen.findByLabelText(p === 'romm' ? 'Personal access token' : 'API key');
  expect(field).toHaveAttribute('type', 'password');
  if (p !== 'romm')
    fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'Fixture' } });
  else expect(screen.getByLabelText('Server URL')).toHaveAttribute('readonly');
  fireEvent.change(field, { target: { value: crypto.randomUUID() } });
  fireEvent.click(screen.getByText('Test connection'));
  await screen.findByText(/Connection verified/);
  expect(post.mock.calls[0]?.[0]).toBe('/sync/' + p + '/connect?test=true');
  fireEvent.click(screen.getByText('Save connection'));
  await screen.findByText('Connection saved.');
  expect(field).toHaveValue('');
  expect(post.mock.calls[1]?.[0]).toBe('/sync/' + p + '/connect');
});
it('queues a manual sync and displays previous results and points', async () => {
  vi.spyOn(api, 'get').mockResolvedValue([
    { provider, connected: true, status: 'completed', hardcore_points: 150 },
  ]);
  vi.spyOn(api, 'post').mockResolvedValue({ job_id: 'ra-4' });
  render(<RetroSettings user="one" />);
  await screen.findByText(/Sync completed/);
  screen.getByText(/150 points/);
  fireEvent.click(screen.getByText('Sync now'));
  await screen.findByText(/Sync queued/);
  expect(screen.getByText('Sync now')).toBeDisabled();
});
it('uses safe feedback for a rate limit', async () => {
  vi.spyOn(api, 'get').mockResolvedValue([{ provider, connected: true }]);
  vi.spyOn(api, 'post').mockRejectedValue(new ApiErrorException('private upstream details', 429));
  render(<RetroSettings user="one" />);
  fireEvent.click(await screen.findByText('Sync now'));
  await screen.findByText(/Request limit/);
  expect(screen.queryByText(/private upstream/)).toBeNull();
});
it('displays both unlock dates once, source progress and missing time', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce([title])
    .mockResolvedValue([
      {
        achievement_id: 10,
        title: 'Boss',
        points: 10,
        earned_at: '2026-01-01',
        hardcore_at: '2026-02-01',
      },
    ]);
  render(details);
  await screen.findByText('Playtime unavailable');
  screen.getByText('Hardcore 1 · Softcore only 1');
  screen.getByText(/award · mastered/);
  screen.getByText('66.7%');
  fireEvent.click(screen.getByText('Show achievements'));
  await screen.findByText(/10 points · Softcore · 2026-01-01 · Hardcore · 2026-02-01/);
  expect(screen.getAllByText('Boss')).toHaveLength(1);
});
it('uses only RA media, switches lock artwork and falls back on load failure', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce([{ ...title, variant_data: { image_icon: '/Images/068578.png' } }])
    .mockResolvedValue([
      { achievement_id: 1, title: 'Locked badge', badge: '001234', points: 1 },
      { achievement_id: 2, title: 'Soft', badge: '001235', points: 2, earned_at: '2026-01-01' },
      { achievement_id: 3, title: 'Hard', badge: '001236', points: 3, hardcore_at: '2026-01-02' },
      { achievement_id: 4, title: 'Invalid', badge: '../bad', points: 4 },
      { achievement_id: 5, title: 'Missing', points: 5 },
    ]);
  const { container } = render(details);
  const show = await screen.findByText('Show achievements');
  const urls = () => Array.from(container.querySelectorAll('img'), (img) => img.src);
  const host = 'https://media.retroachievements.org';
  expect(urls()).toEqual([host + '/Images/068578.png']);
  fireEvent.click(show);
  await screen.findByText('Locked badge');
  expect(urls()).toEqual([
    host + '/Images/068578.png',
    host + '/Badge/001234_lock.png',
    host + '/Badge/001235.png',
    host + '/Badge/001236.png',
  ]);
  const icon = container.querySelector('li img')!;
  expect(icon).toHaveAttribute('loading', 'lazy');
  fireEvent.error(icon);
  expect(urls()).toHaveLength(3);
  expect(screen.getByText('Locked badge').closest('li')?.querySelector('svg')).toBeTruthy();
});
it('groups variants and shows a measured zero only once', async () => {
  const rom = { ...title, provider: 'romm', selected_ms: 0, time_source: 'romm_measured' };
  vi.spyOn(api, 'get').mockResolvedValue(
    ['EU', 'JP'].map((region, id) => ({
      ...rom,
      external_id: id,
      variant_data: { regions: [region] },
    })),
  );
  render(details);
  await screen.findByText('EU');
  screen.getByText('JP');
  screen.getByText('0 s · RomM measured');
});
it.each([
  [1656000, '0 h 28 min'],
  [346000, '0 h 6 min'],
  [46725, '0 h 1 min'],
])('rounds %d ms like the library', async (ms, label) => {
  vi.spyOn(api, 'get').mockResolvedValue([
    { ...title, provider: 'romm', completion: 0, selected_ms: ms, time_source: 'romm_measured' },
  ]);
  render(details);
  await screen.findByText(label + ' · RomM measured');
  screen.getByText(/Progress unknown/);
});
it('keeps measured time, cumulative observations, unknown RomM progress and real RA zero separate', async () => {
  vi.spyOn(api, 'get').mockResolvedValue([
    {
      ...title,
      provider: 'romm',
      completion: 64,
      variant_data: { completion_state: 'absent' },
      session_ms: 5446725,
      cumulative_seconds: 7200,
      selected_ms: 7246725,
      time_source: 'retro_combined',
      duration_state: 'null',
    },
    { ...title, earned: 0, hardcore: 0, softcore_only: 0 },
  ]);
  render(details);
  await screen.findByText(/2 h 1 min · RetroAchievements and non-overlapping RomM time/);
  screen.getByText(/5446.725 s/);
  screen.getByText(/Latest RA duration unavailable/);
  screen.getByText('0.0%');
  screen.getByText(/Progress unknown/);
  expect(screen.queryByText(/64%/)).toBeNull();
});
it('requires a verified ID and explicit ownership confirmation before creating a copy', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce([{ ...title, provider: 'romm', copy_id: null }])
    .mockImplementation(async (path) =>
      String(path).includes('/games/igdb/')
        ? { games: [{ igdb_id: 99901, title: 'Separate', platforms: ['Nintendo DS'] }] }
        : [],
    );
  const post = vi.spyOn(api, 'post').mockResolvedValue(undefined);
  render(<RetroReview user="one" provider="romm" />);
  fireEvent.click(await screen.findByText('Review association'));
  fireEvent.click(screen.getByText('Add a missing library copy'));
  fireEvent.change(screen.getByLabelText('IGDB game ID'), { target: { value: '99901' } });
  fireEvent.click(screen.getByText('Verify IGDB ID'));
  await screen.findByText(/Separate · IGDB 99901/);
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Add owned RomM copy'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/sync/romm/association', {
      provider: 'romm',
      external_id: 7,
      create_igdb_id: 99901,
      storefront: 'romm',
    }),
  );
});
it('explains unavailable IGDB references and keeps sidecars out of playable choices', async () => {
  vi.spyOn(api, 'get').mockResolvedValue([
    {
      ...title,
      provider: 'romm',
      copy_id: null,
      match_method: 'ancillary',
      variant_data: { file: 'Adventure.sav' },
    },
    {
      ...title,
      provider: 'romm',
      copy_id: null,
      external_id: 837,
      match_method: 'igdb_unavailable',
      source_igdb: 8377,
    },
  ]);
  render(<RetroReview user="one" provider="romm" />);
  await screen.findByText(/Ancillary file/);
  screen.getByText(/IGDB 8377 unavailable/);
  expect(screen.getAllByText('Review association')).toHaveLength(1);
});

it('keeps a subset separate from its parent', async () => {
  vi.spyOn(api, 'get').mockResolvedValue([
    { ...title, copy_id: null, match_method: 'subset', variant_data: { parent_game_id: 42 } },
  ]);
  render(<RetroReview user="one" provider={provider} />);
  await screen.findByText(/Subset.*#42/);
});

it('excludes just the selected PS5 source locally', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce([
      { ...title, provider: 'romm', platform: 'playstation-5', storefront: 'physical' },
    ])
    .mockResolvedValue([]);
  const post = vi.spyOn(api, 'post').mockResolvedValue(undefined);
  render(<RetroReview user="one" provider="romm" />);
  fireEvent.click(await screen.findByText('Review association'));
  screen.getByText(/keeps the library copy/);
  fireEvent.click(screen.getByText('Exclude link'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/sync/romm/association', {
      provider: 'romm',
      external_id: 7,
      exclude: true,
    }),
  );
  expect(post).toHaveBeenCalledTimes(1);
});

it('corrects a conflict with an existing library copy', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce([{ ...title, copy_id: null, match_state: 'conflict' }])
    .mockResolvedValue([{ id: 'copy', game_id: 7, title: 'Edition' }]);
  const post = vi.spyOn(api, 'post').mockResolvedValue(undefined);
  render(<RetroReview user="one" provider={provider} />);
  await screen.findByText(/Conflicting identifiers/);
  fireEvent.click(screen.getByText('Review association'));
  fireEvent.click(await screen.findByText(/Link to Edition/));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/sync/romm/association', {
      provider,
      external_id: 7,
      user_game_platform_id: 'copy',
    }),
  );
});
it('labels activity separately on collection cards', () => {
  render(<RetroBadges game={{ retro_sources: ['romm', provider] } as UserGame} />);
  screen.getByText('RomM');
  screen.getByText('RA activity');
});

it('locks both retro imports until the accepted job completes', async () => {
  vi.spyOn(api, 'get').mockResolvedValue([
    { provider: 'romm', connected: true },
    { provider, connected: true },
  ]);
  const post = vi.spyOn(api, 'post').mockResolvedValue({ job_id: 'romm-77' });
  render(<RetroSettings user="one" />);
  const [first, second] = await screen.findAllByText('Sync now');
  fireEvent.click(first!);
  fireEvent.click(second!);
  await screen.findByText(/Sync queued/);
  expect(post).toHaveBeenCalledTimes(1);
  expect(second).toBeDisabled();
});
