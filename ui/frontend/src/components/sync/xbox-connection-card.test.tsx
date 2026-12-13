import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, within } from '@/test/test-utils';
import { ApiErrorException } from '@/api/client';
import { xboxApi, type XboxAuthorizationState, type XboxChallenge } from '@/api/xbox';
import { gameKeys } from '@/hooks/use-games';
import { xboxAccountKey } from '@/hooks/use-xbox-account';
import { XboxConnectionCard } from './xbox-connection-card';

vi.mock('@/api/xbox', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/xbox')>()),
  xboxApi: {
    connection: vi.fn(),
    start: vi.fn(),
    status: vi.fn(),
    cancel: vi.fn(),
    disconnect: vi.fn(),
  },
}));

const api = vi.mocked(xboxApi);
const disconnected = { configured: true, connected: false, reauth_required: false };
const connected = {
  ...disconnected,
  connected: true,
  profile: { gamertag: 'Fixture Player', gamerscore: 0 },
};

function challenge(overrides: Partial<XboxChallenge> = {}) {
  return {
    id: 'fixture-session',
    user_code: 'TEST-CODE',
    verification_uri: 'https://microsoft.com/devicelogin',
    expires_at: new Date(Date.now() + 60_000).toISOString(),
    ...overrides,
  };
}

async function advance(ms = 20) {
  await act(async () => vi.advanceTimersByTimeAsync(ms));
}

async function mount() {
  const view = render(<XboxConnectionCard userId="rk-user" />);
  await advance();
  return view;
}

async function start(button = 'Connect Xbox Network') {
  fireEvent.click(screen.getByRole('button', { name: button }));
  await advance();
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetAllMocks();
  api.connection.mockResolvedValue(disconnected);
  api.start.mockImplementation(async () => challenge());
  api.status.mockResolvedValue({ state: 'pending' });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

it('distinguishes an integration without a Client ID from a disconnected account', async () => {
  api.connection.mockResolvedValueOnce({ ...disconnected, configured: false });
  const first = await mount();
  expect(screen.getByText('Integration not configured')).toBeVisible();
  expect(screen.getByText('RK_XBOX_CLIENT_ID')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Connect Xbox Network' })).toBeNull();
  first.unmount();
  await mount();
  expect(screen.getByText('Disconnected', { exact: true })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Connect Xbox Network' })).toBeEnabled();
});

it('retains the connected state through a temporary account read failure', async () => {
  api.connection.mockResolvedValueOnce(connected).mockRejectedValue(new Error('offline'));
  const { queryClient } = await mount();
  await act(async () => {
    await queryClient.invalidateQueries({ queryKey: xboxAccountKey('rk-user') });
  });
  await advance();
  expect(screen.getByText('Connected', { exact: true })).toBeVisible();
  expect(screen.getByText('Fixture Player')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Retry connection check' })).toBeEnabled();
  expect(screen.queryByText('Disconnected', { exact: true })).toBeNull();
});

it('starts exactly once, copies the temporary code and opens the returned URI safely', async () => {
  const pending = deferred<XboxChallenge>();
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  api.start.mockReturnValue(pending.promise);
  const { queryClient } = await mount();
  const button = screen.getByRole('button', { name: 'Connect Xbox Network' });
  fireEvent.click(button);
  fireEvent.click(button);
  expect(api.start).toHaveBeenCalledTimes(1);
  expect(screen.getByText('Starting authorization…')).toBeVisible();
  pending.resolve(challenge());
  await advance();
  expect(screen.getByText('TEST-CODE')).toBeVisible();
  const link = screen.getByRole('link', { name: 'Open Microsoft' });
  expect(link).toHaveAttribute('href', 'https://microsoft.com/devicelogin');
  expect(link).toHaveAttribute('target', '_blank');
  expect(link).toHaveAttribute('rel', 'noopener noreferrer');
  fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));
  await advance();
  expect(writeText).toHaveBeenCalledWith('TEST-CODE');
  expect(screen.getByText('Code copied.')).toBeVisible();
  expect(localStorage.setItem).not.toHaveBeenCalled();
  expect(sessionStorage.setItem).not.toHaveBeenCalled();
  expect(queryClient.getMutationCache().getAll()).toEqual([]);
  expect(JSON.stringify(queryClient.getQueryData(xboxAccountKey('rk-user')))).not.toContain(
    'TEST-CODE',
  );
});

it('refuses an unsafe challenge without displaying its code or polling', async () => {
  api.start.mockResolvedValue(
    challenge({ verification_uri: 'https://microsoft.com.attacker.test/link' }),
  );
  await mount();
  await start();
  expect(screen.getByRole('alert')).toHaveTextContent('invalid authorization challenge');
  expect(screen.queryByText('TEST-CODE')).toBeNull();
  expect(screen.queryByRole('link', { name: 'Open Microsoft' })).toBeNull();
  await advance(15_000);
  expect(api.status).not.toHaveBeenCalled();
});

it('refreshes the saved connection and invalidates collection data after authorization', async () => {
  api.connection.mockResolvedValueOnce(disconnected).mockResolvedValue(connected);
  api.status.mockResolvedValue({ state: 'connected' });
  const { queryClient } = await mount();
  queryClient.setQueryDefaults(gameKeys.all, { gcTime: Infinity });
  queryClient.setQueryData(gameKeys.details(), { fixture: true });
  await start();
  await advance(5_020);
  expect(screen.getByText('Xbox Network connected.')).toBeVisible();
  expect(screen.getByText('Fixture Player')).toBeVisible();
  expect(screen.getByText('0 G Gamerscore')).toBeVisible();
  expect(screen.queryByText('TEST-CODE')).toBeNull();
  expect(queryClient.getQueryState(gameKeys.details())?.isInvalidated).toBe(true);
  await advance(30_000);
  expect(api.status).toHaveBeenCalledTimes(1);
});

it.each([
  ['denied', /denied/],
  ['failed', /authorization failed/],
  ['cancelled', /authorization cancelled/],
  ['expired', /code expired/],
] as const)('shows a terminal %s outcome and stops polling', async (state, text) => {
  api.status.mockResolvedValue({ state });
  await mount();
  await start();
  await advance(5_020);
  expect(screen.getByText(text)).toBeVisible();
  expect(screen.queryByText('TEST-CODE')).toBeNull();
  await advance(30_000);
  expect(api.status).toHaveBeenCalledTimes(1);
});

it('stops at the local deadline even when a poll stalls', async () => {
  api.start.mockResolvedValue(
    challenge({ expires_at: new Date(Date.now() + 9_000).toISOString() }),
  );
  api.status.mockReturnValue(new Promise(() => {}));
  await mount();
  await start();
  await advance(5_020);
  const signal = api.status.mock.calls[0][1];
  expect(signal.aborted).toBe(false);
  await advance(4_000);
  expect(signal.aborted).toBe(true);
  expect(screen.getByText(/code expired/)).toBeVisible();
  expect(screen.queryByText('TEST-CODE')).toBeNull();
  expect(api.status).toHaveBeenCalledTimes(1);
});

it('backs off after a temporary failure and never overlaps polls', async () => {
  const pending = deferred<{ state: XboxAuthorizationState }>();
  api.status
    .mockReturnValueOnce(pending.promise)
    .mockRejectedValueOnce(new ApiErrorException('temporary', 503));
  await mount();
  await start();
  await advance(16_000);
  expect(api.status).toHaveBeenCalledTimes(1);
  pending.resolve({ state: 'pending' });
  await advance();
  await advance(5_020);
  expect(screen.getByText(/temporarily unavailable. Retrying/)).toBeVisible();
  expect(api.status).toHaveBeenCalledTimes(2);
  await advance(8_000);
  expect(api.status).toHaveBeenCalledTimes(2);
  await advance(2_020);
  expect(api.status).toHaveBeenCalledTimes(3);
  expect(screen.queryByText(/temporarily unavailable. Retrying/)).toBeNull();
});

it('cancels explicitly and ignores a late result from a replaced session', async () => {
  const previous = deferred<{ state: XboxAuthorizationState }>();
  api.status.mockReturnValueOnce(previous.promise).mockResolvedValueOnce({ state: 'cancelled' });
  await mount();
  await start();
  await advance(5_020);
  fireEvent.click(screen.getByRole('button', { name: 'Cancel authorization' }));
  await advance();
  expect(api.cancel).toHaveBeenCalledWith('fixture-session', expect.any(AbortSignal));
  expect(screen.getByText('Xbox authorization cancelled.')).toBeVisible();
  api.start.mockResolvedValue(challenge({ id: 'next-session', user_code: 'NEW-CODE' }));
  await start();
  previous.resolve({ state: 'connected' });
  await advance();
  expect(screen.getByText('NEW-CODE')).toBeVisible();
  expect(screen.queryByText('Xbox Network connected.')).toBeNull();
});

it('stops polling on unmount without sending a cancellation', async () => {
  const pending = deferred<{ state: XboxAuthorizationState }>();
  api.status.mockReturnValueOnce(pending.promise);
  const view = await mount();
  await start();
  await advance(5_020);
  view.unmount();
  expect(api.status.mock.calls[0][1].aborted).toBe(true);
  pending.resolve({ state: 'connected' });
  await advance(10_000);
  expect(api.status).toHaveBeenCalledTimes(1);
  expect(api.cancel).not.toHaveBeenCalled();
  expect(api.connection).toHaveBeenCalledTimes(1);
});

it('offers a retry when starting authorization fails', async () => {
  api.start.mockRejectedValueOnce(new Error('unavailable'));
  await mount();
  await start();
  expect(screen.getByRole('alert')).toHaveTextContent('could not be started');
  expect(screen.getByRole('button', { name: 'Connect Xbox Network' })).toBeEnabled();
});

it('hides the old profile during reauthorization and shows only the new account', async () => {
  api.connection
    .mockResolvedValueOnce({ ...connected, connected: false, reauth_required: true })
    .mockResolvedValue({
      ...connected,
      profile: { gamertag: 'New Fixture', avatar: 'https://invalid.test/image' },
    });
  api.status.mockResolvedValue({ state: 'connected' });
  await mount();
  expect(screen.getByText('Reauthentication required')).toBeVisible();
  expect(screen.queryByText('Fixture Player')).toBeNull();
  await start('Reauthenticate Xbox Network');
  await advance(5_020);
  expect(screen.getByText('New Fixture')).toBeVisible();
  expect(screen.getByText('Gamerscore unavailable')).toBeVisible();
  expect(screen.getByLabelText('Default Xbox avatar')).toBeVisible();
  expect(screen.queryByText('Fixture Player')).toBeNull();
});

it('confirms disconnection, preserves the profile on failure and clears it on success', async () => {
  api.connection.mockResolvedValue(connected);
  api.disconnect.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(undefined);
  const { queryClient } = await mount();
  queryClient.setQueryDefaults(gameKeys.all, { gcTime: Infinity });
  queryClient.setQueryData(gameKeys.details(), { fixture: true });
  fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
  let dialog = screen.getByRole('alertdialog');
  expect(within(dialog).getByText(/Your games and manual edits will stay/)).toBeVisible();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(api.disconnect).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
  dialog = screen.getByRole('alertdialog');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
  await advance();
  expect(screen.getByRole('alert')).toHaveTextContent('could not be disconnected');
  expect(screen.getByText('Fixture Player')).toBeVisible();

  api.connection.mockResolvedValue(disconnected);
  fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
  fireEvent.click(
    within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Disconnect' }),
  );
  await advance();
  expect(screen.getByText('Xbox Network disconnected.')).toBeVisible();
  expect(screen.queryByText('Fixture Player')).toBeNull();
  expect(queryClient.getQueryState(gameKeys.details())?.isInvalidated).toBe(true);
  expect(queryClient.getQueryData(xboxAccountKey('rk-user'))).toEqual(disconnected);
});

it('identifies an unavailable service and allows another connection check', async () => {
  api.connection.mockRejectedValueOnce(new ApiErrorException('temporary', 503));
  await mount();
  expect(screen.getByText('Service unavailable', { exact: true })).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Retry connection check' }));
  await advance();
  expect(screen.getByText('Disconnected', { exact: true })).toBeVisible();
});
