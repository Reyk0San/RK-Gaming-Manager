import { useCallback, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiErrorException } from '@/api/client';
import { isXboxVerificationUri, xboxApi, type XboxChallenge } from '@/api/xbox';
import { gameKeys } from './use-games';

export const xboxAccountKey = (userId: string) => ['xbox', userId] as const;
const pollDelay = 5_000;
const maxRetryDelay = 30_000;

type Action = 'starting' | 'cancelling' | 'disconnecting' | 'refreshing';
type Notice = {
  text: string;
  error?: boolean;
};

const outcomes: Record<string, Notice> = {
  connected: { text: 'Xbox Network connected.' },
  denied: { text: 'Microsoft denied the authorization. You can try again.', error: true },
  cancelled: { text: 'Xbox authorization cancelled.' },
  expired: { text: 'Your Xbox authorization code expired. Start a new connection.' },
  failed: { text: 'Xbox authorization failed. Try connecting again.', error: true },
  replaced: { text: 'This Xbox authorization is no longer available. Start a new connection.' },
};

interface Session extends Omit<XboxChallenge, 'expires_at'> {
  expiresAt: number;
}

export function useXboxAccount(userId: string) {
  const client = useQueryClient();
  const connection = useQuery({
    queryKey: xboxAccountKey(userId),
    queryFn: ({ signal }) => xboxApi.connection(signal),
    retry: false,
    gcTime: 0,
    refetchOnMount: 'always',
  });
  const [session, setSession] = useState<Session | null>(null);
  const [action, setAction] = useState<Action>();
  const [notice, setNotice] = useState<Notice>();
  const [pollUnavailable, setPollUnavailable] = useState(false);
  const [secondsRemaining, setSecondsRemaining] = useState(0);
  const operation = useRef<AbortController | null>(null);
  const polling = useRef<AbortController | null>(null);

  useEffect(() => () => operation.current?.abort(), []);

  const perform = useCallback(
    async (action: Action, work: (signal: AbortSignal) => Promise<void>) => {
      if (operation.current) return;
      const controller = new AbortController();
      operation.current = controller;
      setAction(action);
      try {
        await work(controller.signal);
      } finally {
        operation.current = null;
        if (!controller.signal.aborted) setAction(undefined);
      }
    },
    [],
  );

  const refreshAccount = useCallback(async () => {
    const queryKey = xboxAccountKey(userId);
    await client.cancelQueries({ queryKey });
    // Reset the previous account before reading the new connection snapshot.
    await Promise.all([
      client.resetQueries({ queryKey }),
      client.invalidateQueries({ queryKey: gameKeys.all }),
    ]);
  }, [client, userId]);

  useEffect(() => {
    if (!session || action) return;
    const { id, expiresAt } = session;
    const controller = new AbortController();
    polling.current = controller;
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    let delay = pollDelay;

    function finish(state: string) {
      controller.abort();
      setSession(null);
      setPollUnavailable(false);
      setNotice(Object.hasOwn(outcomes, state) ? outcomes[state] : outcomes.failed);
      // A server-side connection can win a race against local expiry.
      if (state === 'connected' || state === 'expired' || state === 'replaced') {
        void perform('refreshing', refreshAccount);
      }
    }

    async function poll() {
      if (signal.aborted) return;
      try {
        const { state } = await xboxApi.status(id, signal);
        if (signal.aborted) return;
        if (state !== 'pending' && state !== 'starting') {
          finish(state);
          return;
        }
        setPollUnavailable(false);
        delay = pollDelay;
      } catch (error) {
        if (signal.aborted) return;
        if (
          error instanceof ApiErrorException &&
          error.status < 500 &&
          ![408, 429].includes(error.status)
        ) {
          finish(error.status === 404 ? 'replaced' : 'failed');
          return;
        }
        setPollUnavailable(true);
        delay = Math.min(delay * 2, maxRetryDelay);
      }
      timer = setTimeout(poll, delay);
    }

    const countdown = setInterval(() => {
      setSecondsRemaining(Math.max(0, Math.ceil((expiresAt - Date.now()) / 1000)));
    }, 1000);
    const expiry = setTimeout(() => finish('expired'), Math.max(0, expiresAt - Date.now()));
    timer = setTimeout(poll, pollDelay);
    return () => {
      controller.abort();
      polling.current = null;
      clearTimeout(timer);
      clearTimeout(expiry);
      clearInterval(countdown);
    };
  }, [session, action, perform, refreshAccount]);

  async function connect() {
    if (session) return;
    await perform('starting', async (signal) => {
      setNotice(undefined);
      try {
        const challenge = await xboxApi.start(signal);
        if (signal.aborted) return;
        const expiresAt = Date.parse(challenge.expires_at);
        if (
          typeof challenge.id !== 'string' ||
          !challenge.id ||
          typeof challenge.user_code !== 'string' ||
          !/^[A-Z0-9-]{4,24}$/.test(challenge.user_code) ||
          !isXboxVerificationUri(challenge.verification_uri) ||
          !Number.isFinite(expiresAt)
        ) {
          setNotice({ text: 'Xbox returned an invalid authorization challenge.', error: true });
          return;
        }
        if (expiresAt <= Date.now()) {
          setNotice(outcomes.expired);
          return;
        }
        setSecondsRemaining(Math.ceil((expiresAt - Date.now()) / 1000));
        setSession({
          id: challenge.id,
          verification_uri: challenge.verification_uri,
          user_code: challenge.user_code,
          expiresAt,
        });
      } catch {
        if (!signal.aborted) {
          setNotice({ text: 'Xbox authorization could not be started. Try again.', error: true });
        }
      }
    });
  }

  async function cancel() {
    if (!session) return;
    await perform('cancelling', async (signal) => {
      polling.current?.abort();
      setNotice(undefined);
      try {
        await xboxApi.cancel(session.id, signal);
      } catch {
        if (!signal.aborted) {
          setNotice({ text: 'Xbox authorization could not be cancelled. Try again.', error: true });
        }
        return;
      }
      if (signal.aborted) return;
      setSession(null);
      setPollUnavailable(false);

      // DELETE is idempotent and can lose to a completed authorization.
      // Confirm its actual outcome when the session is still readable.
      try {
        const { state } = await xboxApi.status(session.id, signal);
        if (!signal.aborted && Object.hasOwn(outcomes, state)) setNotice(outcomes[state]);
      } catch {
        if (!signal.aborted) setNotice({ text: 'Xbox authorization closed.' });
      }
      if (!signal.aborted) await refreshAccount();
    });
  }

  async function disconnect() {
    await perform('disconnecting', async (signal) => {
      setNotice(undefined);
      try {
        await xboxApi.disconnect(signal);
      } catch {
        if (!signal.aborted) {
          setNotice({ text: 'Xbox Network could not be disconnected. Try again.', error: true });
        }
        return;
      }
      if (!signal.aborted) {
        await refreshAccount();
        if (!signal.aborted) setNotice({ text: 'Xbox Network disconnected.' });
      }
    });
  }

  return {
    connection,
    session,
    action,
    notice,
    pollUnavailable,
    secondsRemaining,
    connect,
    cancel,
    disconnect,
  };
}
