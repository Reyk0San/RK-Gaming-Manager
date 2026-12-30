import { durationLabel, readSource } from './activity';
import { readFileSync } from 'node:fs';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { nintendo, type Item, type Result } from '@/api/nintendo';
import { NintendoImport } from './index';
import { NintendoGameActivity } from './observations';

const fixture = (file: string) =>
  readFileSync('../../internal/services/nintendoimport/testdata/' + file, 'utf8');
const doom = fixture('NIM-14-ambiguite.json');
const profile = JSON.parse(doom).profile_key;
const game: Item = {
  ...JSON.parse(doom).activities[0],
  profile_key: profile,
  platform: 'nintendo-switch',
  included: true,
  manual_hours: null,
  effective_hours: null,
  revisions: [
    {
      observation: { duration: { presence: 'value', precision: 'exact', minutes: 15 } },
      state: 'active',
      from_csv: false,
      from_json: true,
      outcome: 'new',
    },
  ],
};
const result: Result = { profile_key: profile, activities: [game], counts: { new: 1 } };
function file(name: string, raw: string) {
  const f = new File([raw], name);
  Object.defineProperty(f, 'text', { value: async () => raw });
  return f;
}
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <NintendoImport userId="u" />
    </QueryClientProvider>,
  );
  return client;
}
function upload() {
  fireEvent.change(screen.getByLabelText('Activity JSON or games CSV'), {
    target: { files: [file('activity.json', doom)] },
  });
  fireEvent.click(screen.getByText('Preview import'));
}
afterEach(() => vi.restoreAllMocks());

it('reads both historical CSV files, JSON and rejects empty or broken files', async () => {
  const csv = fixture('games.csv'),
    daily = fixture('daily.csv');
  expect(await readSource(file('games.csv', csv), file('daily.csv', daily))).toEqual({
    games_csv: csv,
    daily_csv: daily,
  });
  expect(await readSource(file('activity.json', doom))).toEqual({ document: JSON.parse(doom) });
  await expect(readSource(file('a.json', ''))).rejects.toThrow('Empty');
  await expect(readSource(file('a.json', '{'))).rejects.toThrow('Invalid');
});
it('keeps zero, absent, null, lower bounds and approximate times distinct', () => {
  const d = { presence: 'value', precision: 'exact', minutes: 0 } as const;
  expect(durationLabel(d)).toBe('0 h');
  expect(durationLabel({ ...d, presence: 'missing', minutes: null })).toBe('Not reported');
  expect(durationLabel({ ...d, presence: 'null', minutes: null })).toBe('Unknown (null)');
  expect(durationLabel({ ...d, precision: 'lower_bound', minutes: 12600 })).toBe('At least 210 h');
  expect(durationLabel({ ...d, precision: 'approximate', minutes: 75 })).toBe('About 1 h 15 min');
});
it('requires explicit selection among DOOM candidates and a verified choice before ownership', async () => {
  const history = vi.spyOn(nintendo, 'history').mockResolvedValue([]);
  const submit = vi.spyOn(nintendo, 'submit').mockResolvedValue(result);
  vi.spyOn(nintendo, 'search').mockResolvedValue(
    [1, 2].map((IgdbID) => ({ IgdbID, Title: 'DOOM', ReleaseDate: '1993-01-01' })),
  );
  mount();
  upload();
  fireEvent.click(await screen.findByText('Search IGDB'));
  expect(await screen.findByText(/Multiple matches/)).toBeVisible();
  fireEvent.click(screen.getByLabelText('Choose IGDB 1'));
  expect(screen.getByLabelText(/I own/)).not.toBeChecked();
  fireEvent.click(screen.getByText('Change match'));
  fireEvent.click(screen.getByText('Search IGDB'));
  fireEvent.click(await screen.findByLabelText('Choose IGDB 2'));
  fireEvent.click(screen.getByLabelText(/I own/));
  expect(screen.queryByText('Confirm import')).toBeNull();
  fireEvent.click(screen.getByText('Verify choices'));
  fireEvent.click(await screen.findByText('Confirm import'));
  expect(await screen.findByText(/Import complete/)).toBeVisible();
  expect(submit).toHaveBeenLastCalledWith(
    'confirm',
    { document: JSON.parse(doom) },
    { [game.activity_key]: { include: true, igdb_id: 2, storefront: 'physical' } },
  );
  expect(history).toHaveBeenCalledTimes(2);
});
it('does not silently switch profiles or confirm after a conflict', async () => {
  vi.spyOn(nintendo, 'history').mockResolvedValue([{ ...game, profile_key: 'another' }]);
  const submit = vi.spyOn(nintendo, 'submit').mockResolvedValue(result);
  mount();
  await screen.findByRole('option', { name: 'another' });
  fireEvent.change(screen.getByLabelText('Nintendo profile'), { target: { value: 'another' } });
  upload();
  expect(await screen.findByRole('alert')).toHaveTextContent('belongs to profile');
  fireEvent.change(screen.getByLabelText('Nintendo profile'), { target: { value: '' } });
  upload();
  await screen.findByText('Confirm import');
  submit.mockRejectedValueOnce(new Error('Link conflict'));
  fireEvent.click(screen.getByText('Confirm import'));
  expect(await screen.findByRole('alert')).toHaveTextContent('Link conflict');
  expect(screen.getByText('Verify choices')).toBeVisible();
});
it('filters system apps and includes them as activity only', async () => {
  const system: Item = {
    ...game,
    title: 'System settings',
    activity_key: 'system',
    software_type: 'system_app',
    included: false,
    revisions: null,
  };
  vi.spyOn(nintendo, 'history').mockResolvedValue([]);
  vi.spyOn(nintendo, 'submit').mockResolvedValue({ ...result, activities: [game, system] });
  mount();
  upload();
  await screen.findByText('Excluded');
  fireEvent.change(screen.getByLabelText('Classification'), { target: { value: 'system_app' } });
  expect(screen.queryByText('Search IGDB')).toBeNull();
  fireEvent.click(screen.getByLabelText('System settings'));
  expect(screen.queryByText('Excluded')).toBeNull();
  expect(screen.getByText(/No library copy/)).toBeVisible();
});
it('refreshes game observations with the game query after manual changes', async () => {
  const client = new QueryClient();
  const history = vi
    .spyOn(nintendo, 'history')
    .mockResolvedValueOnce([{ ...game, manual_hours: 0, platform_id: 'p', effective_hours: 0 }])
    .mockResolvedValue([
      { ...game, platform_id: 'p', effective_hours: null, continuity_group_key: 'shared' },
    ]);
  render(
    <QueryClientProvider client={client}>
      <NintendoGameActivity gameId="g" platformId="p" />
    </QueryClientProvider>,
  );
  expect(await screen.findByText('Manual time kept · 0 h')).toBeVisible();
  await client.invalidateQueries({ queryKey: ['userGames', 'detail', 'g'] });
  await waitFor(() => expect(screen.getByText('Effective time · Unavailable')).toBeVisible());
  expect(screen.getByText(/double counting/)).toBeVisible();
  expect(history).toHaveBeenCalledTimes(2);
});

it('shows only measured Switch 2 days and warns once per shared group', async () => {
  const sample = JSON.parse(fixture('qualification.json'));
  const totk = sample.activities.find((a: Item) => a.activity_key === 'totk-ns2');
  const row: Item = {
    ...game,
    ...totk,
    platform: 'nintendo-switch-2',
    revisions: [totk.cumulative, ...totk.daily].map((observation) => ({
      observation,
      state: 'active',
      from_json: true,
      from_csv: false,
    })),
  };
  vi.spyOn(nintendo, 'history').mockResolvedValue([]);
  vi.spyOn(nintendo, 'submit').mockResolvedValue({
    ...result,
    activities: [row, { ...row, activity_key: 'shared2', revisions: null }, game],
  });
  mount();
  upload();
  expect(await screen.findAllByText(/double counting/)).toHaveLength(1);
  expect(screen.getByText('At least 210 h')).toBeVisible();
  fireEvent.click(screen.getByText('Daily observations (10)'));
  expect(screen.getByText(/4 h 15 min displayed · 2 without a measured duration/)).toBeVisible();
  expect(screen.getAllByText(/Console unknown/)).toHaveLength(3);
  fireEvent.change(screen.getByLabelText('Console'), { target: { value: 'nintendo-switch' } });
  expect(screen.queryByText('At least 210 h')).toBeNull();
  fireEvent.change(screen.getByLabelText('Match status'), { target: { value: 'matched' } });
  expect(screen.getByText('No activities match these filters.')).toBeVisible();
  expect(screen.getByText(/3 of 3 selected/)).toBeVisible();
});

it('keeps already matched games unowned until explicitly requested', async () => {
  vi.spyOn(nintendo, 'history').mockResolvedValue([]);
  const submit = vi
    .spyOn(nintendo, 'submit')
    .mockResolvedValue({ ...result, activities: [{ ...game, igdb_id: 42 }] });
  mount();
  upload();
  expect(await screen.findByLabelText(/I own/)).not.toBeChecked();
  fireEvent.click(screen.getByText('Confirm import'));
  await screen.findByText(/Import complete/);
  expect(submit).toHaveBeenLastCalledWith('confirm', { document: JSON.parse(doom) }, {});
});
