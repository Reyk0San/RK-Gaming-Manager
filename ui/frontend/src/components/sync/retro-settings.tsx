import { useState, useEffect, useRef } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { HardDrive, Trophy } from 'lucide-react';
import { api, ApiErrorException } from '@/api/client';
import { providers, useRetro, type Connection } from '@/api/retro';
import { Card, CardHeader, CardTitle, CardContent, CardDescription } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { RetroReview, Retry } from './retro-titles';

function errorText(error: unknown, sync: boolean) {
  if (sync && error instanceof ApiErrorException && error.status === 409)
    return 'Another sync is active or the connection has changed. Check sync status.';
  switch (error instanceof ApiErrorException ? error.status : 0) {
    case 400:
      return 'Check the account, secret and read permissions.';
    case 409:
      return 'Reconnect the original account and server to preserve imported history.';
    case 429:
      return 'Request limit reached. Try again later.';
    default:
      return 'Service unavailable. Check your connection and try again.';
  }
}
function result(c: Connection) {
  if (c.status === 'pending') return 'Waiting for the provider. Retry scheduled.';
  if (c.status === 'processing') return 'Sync in progress…';
  if (c.status === 'completed') return 'Sync completed';
  if (c.status !== 'failed') return 'No sync yet';
  switch (c.problem) {
    case 'credentials':
      return 'Sync failed. Check your credentials and permissions.';
    case 'quota':
      return 'Request limit reached. Try later.';
    case 'partial':
      return 'Incomplete sync. Retry to fetch missing data.';
    default:
      return 'Sync failed. Check the provider and retry.';
  }
}

export function RetroSettings({ user }: { user: string }) {
  const lock = useRef(false);
  const [posting, setPosting] = useState(false);
  const waiting = useRef(false);
  const query = useRetro<Connection>(user, 'status');
  const refresh = query.refetch;
  const cache = useQueryClient();
  const [queued, setQueued] = useState<Record<string, string>>({});
  const busy = query.data?.some(
    (c) =>
      c.status === 'pending' ||
      c.status === 'processing' ||
      (queued[c.provider] && queued[c.provider] !== c.job_id),
  );
  useEffect(() => {
    if (busy === undefined) return;
    if (waiting.current && !busy) {
      void cache.invalidateQueries({ queryKey: ['userGames'] });
      void cache.invalidateQueries({ queryKey: ['retro', user, 'titles'] });
      void cache.invalidateQueries({ queryKey: ['retro', user, 'achievements'] });
    }
    waiting.current = busy;
    if (!busy) return;
    const timer = window.setInterval(async () => {
      const { data } = await refresh({ cancelRefetch: false });
      if (data)
        setQueued((old) =>
          Object.fromEntries(
            Object.entries(old).filter(
              ([key, id]) => !data.some((c) => key === c.provider && c.job_id === id),
            ),
          ),
        );
    }, 3000);
    return () => window.clearInterval(timer);
  }, [busy, refresh, cache, user]);
  if (query.isError || query.isPaused) return <Retry retry={query.refetch} />;
  if (!query.data) return <p role="status">Loading retro connections…</p>;
  return (
    <>
      {query.data.map((c) => (
        <ProviderCard
          key={user + c.provider}
          blocked={!!busy || posting}
          acquire={() => {
            if (lock.current || busy) return false;
            lock.current = true;
            setPosting(true);
            return true;
          }}
          release={() => {
            lock.current = false;
            setPosting(false);
          }}
          c={c}
          user={user}
          queued={!!queued[c.provider] && queued[c.provider] !== c.job_id}
          onQueue={(job) => setQueued((old) => ({ ...old, [c.provider]: job }))}
          refresh={query.refetch}
        />
      ))}
    </>
  );
}

function ProviderCard({
  blocked,
  acquire,
  release,
  c,
  user,
  queued,
  onQueue,
  refresh,
}: {
  blocked: boolean;
  acquire: () => boolean;
  release: () => void;
  c: Connection;
  user: string;
  queued: boolean;
  onQueue: (job: string) => void;
  refresh: () => unknown;
}) {
  const rom = c.provider === 'romm';
  const Icon = rom ? HardDrive : Trophy;
  const path = '/sync/' + c.provider;
  const [message, setMessage] = useState('');
  const [failure, setFailure] = useState('');
  const [saving, setSaving] = useState(false);
  const [review, setReview] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const busy = blocked || queued || c.status === 'processing' || c.status === 'pending';
  async function run(action: 'test' | 'connect' | 'sync' | 'disconnect') {
    if (
      action === 'disconnect' &&
      !window.confirm('Remove the saved secret? Library data and history will be kept.')
    )
      return;
    if (!acquire()) return;
    setFailure('');
    setMessage('');
    setSaving(true);
    try {
      if (action === 'test' || action === 'connect') {
        const el = form.current!;
        const fields = new FormData(el);
        const secret = String(fields.get('secret')).trim();
        await api.post(
          path + '/connect' + (action === 'test' ? '?test=true' : ''),
          rom
            ? { token: secret, physical_collection_id: Number(fields.get('physical')) }
            : { account: String(fields.get('account')).trim(), api_key: secret },
        );
        if (action === 'test') {
          setMessage('Connection verified. Nothing saved.');
          return;
        }
        el.reset();
        setMessage('Connection saved.');
        if (!fields.has('start')) return;
      }
      if (action === 'disconnect') {
        await api.post('/sync/romm/disconnect?provider=' + c.provider);
        form.current?.reset();
        setMessage('Disconnected. History retained.');
      } else {
        const job = await api.post<{ job_id: string }>(path + '/sync');
        onQueue(job.job_id);
      }
    } catch (err) {
      setFailure(errorText(err, action === 'sync'));
    } finally {
      setSaving(false);
      release();
      void refresh();
    }
  }
  return (
    <Card className="min-w-0 [overflow-wrap:anywhere]">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Icon aria-hidden className="size-5 shrink-0" />
          {providers[c.provider]}
        </CardTitle>
        <CardDescription>
          {rom
            ? 'Import ROMs, collections and recorded sessions.'
            : 'Track achievements and activity independently of ownership.'}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        <div role="status" className="space-y-1 rounded-lg bg-muted/50 p-3">
          <strong>
            {c.connected ? 'Connected' : 'Disconnected'}
            {c.display_name && ' · ' + c.display_name}
          </strong>
          <p>
            {queued ? 'Sync queued…' : result(c)}{' '}
            {!queued && c.completed_at && new Date(c.completed_at).toLocaleString()}
          </p>
          <p>
            Last successful sync ·{' '}
            {c.last_success_at ? new Date(c.last_success_at).toLocaleString() : 'Never'}
          </p>
          {c.sessions_available === false && (
            <p>Session data unavailable. Previous measurements retained.</p>
          )}
          {c.hardcore_points != null && <p>Hardcore · {c.hardcore_points} points</p>}
          {c.softcore_points != null && <p>Softcore · {c.softcore_points} points</p>}
        </div>
        {c.connected && (
          <div className="flex flex-wrap gap-2">
            <Button disabled={busy || saving} onClick={() => void run('sync')}>
              Sync now
            </Button>
            <Button
              variant="outline"
              disabled={saving || busy}
              onClick={() => void run('disconnect')}
            >
              Disconnect
            </Button>
          </div>
        )}
        <details open={!c.connected}>
          <summary className="cursor-pointer py-3 font-medium">Connection & sync settings</summary>
          <form
            key={String(c.connected) + c.display_name + c.physical_collection_id}
            ref={form}
            onSubmit={(event) => {
              event.preventDefault();
              void run(
                (event.nativeEvent as SubmitEvent).submitter?.getAttribute('value') === 'test'
                  ? 'test'
                  : 'connect',
              );
            }}
            autoComplete="off"
          >
            <fieldset className="min-w-0 space-y-3" disabled={saving || busy}>
              {rom ? (
                <>
                  <label className="block">
                    Server URL
                    <Input type="url" readOnly value={c.server ?? ''} />
                  </label>
                  <p className="text-xs text-muted-foreground">
                    Managed by RK_ROMM_URL on the server and worker.
                  </p>
                  <label className="block">
                    Physical collection ID (optional)
                    <Input
                      name="physical"
                      type="number"
                      min="1"
                      step="1"
                      inputMode="numeric"
                      defaultValue={c.physical_collection_id ?? ''}
                    />
                  </label>
                </>
              ) : (
                <label className="block">
                  Username
                  <Input
                    name="account"
                    autoCapitalize="none"
                    autoCorrect="off"
                    spellCheck={false}
                    required
                    defaultValue={c.display_name ?? ''}
                  />
                </label>
              )}
              <label className="block">
                {rom ? 'Personal access token' : 'API key'}
                <Input
                  name="secret"
                  type="password"
                  autoComplete="off"
                  required
                  maxLength={2048}
                  autoCapitalize="none"
                  spellCheck={false}
                />
              </label>
              <label className="flex min-h-11 items-center gap-2">
                <input name="start" type="checkbox" className="size-5 shrink-0" />
                Sync after saving
              </label>
              <div className="flex flex-wrap gap-2">
                <Button disabled={rom && !c.server} type="submit" variant="outline" value="test">
                  Test connection
                </Button>
                <Button disabled={rom && !c.server} type="submit">
                  Save connection
                </Button>
              </div>
            </fieldset>
          </form>
        </details>
        {saving && <p role="status">Contacting provider…</p>}
        {failure && (
          <p role="alert" className="text-destructive">
            {failure}
          </p>
        )}
        {message && <p role="status">{message}</p>}
        <Button variant="outline" aria-expanded={review} onClick={() => setReview(!review)}>
          Review matches
        </Button>
        {review && <RetroReview user={user} provider={c.provider} />}
      </CardContent>
    </Card>
  );
}
