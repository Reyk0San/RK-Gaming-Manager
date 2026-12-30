import { readSource, sharedTotal } from './activity';
import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { FileUp, Download } from 'lucide-react';
import { useAuth } from '@/providers/auth-provider';
import { gameKeys } from '@/hooks/use-games';
import { nintendo, kinds, type Choices, type Result, type Source } from '@/api/nintendo';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { selectClass } from './match';
import { Review, Counts } from './review';
import { Observations, Continuity } from './observations';

interface Session {
  source: Source;
  initial: Result;
  checked?: Result;
  choices: Choices;
}

export function NintendoImport({ userId }: { userId: string }) {
  const client = useQueryClient();
  const history = useQuery({
    queryKey: ['nintendo', userId],
    queryFn: ({ signal }) => nintendo.history(signal),
    retry: false,
    staleTime: 0,
  });
  const profiles = Array.from(new Set(history.data?.map((a) => a.profile_key))).sort();
  const [profile, setProfile] = useState('');
  const [main, setMain] = useState<File>();
  const [fileVersion, setFileVersion] = useState(0);
  const [daily, setDaily] = useState<File>();
  const [session, setSession] = useState<Session>();
  const [done, setDone] = useState<Result>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const csv = main && /\.csv$/i.test(main.name);

  function reset() {
    setSession(undefined);
    setDone(undefined);
    setError('');
    setMain(undefined);
    setDaily(undefined);
  }

  async function submit(confirm = false) {
    if (busy || (!main && !session)) return;
    setBusy(true);
    setError('');
    try {
      const source = session?.source ?? (await readSource(main!, daily));
      const choices = session?.choices ?? {};
      if (new Blob([JSON.stringify({ ...source, choices })]).size > 16 * 1024 * 1024)
        throw new Error('Import exceeds 16 MiB. Split it into smaller exports.');
      const result = await nintendo.submit(confirm ? 'confirm' : 'preview', source, choices);
      if (!confirm) {
        if (profile && result.profile_key !== profile)
          throw new Error(
            'The file belongs to profile “' +
              result.profile_key +
              '”. Select that profile or use the file profile.',
          );
        setSession({ source, initial: session?.initial ?? result, checked: result, choices });
      } else {
        setDone(result);
        setSession(undefined);
        setProfile(result.profile_key);
        await Promise.all(
          [['nintendo', userId], gameKeys.all, ['user-games', 'active']].map((queryKey) =>
            client.invalidateQueries({ queryKey }),
          ),
        );
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Import failed. Check your file and try again.');
      if (session) setSession({ ...session, checked: undefined });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto min-w-0 max-w-4xl space-y-6 pb-[calc(2rem+env(safe-area-inset-bottom))] [overflow-wrap:anywhere]">
      <header className="space-y-2">
        <h1 className="text-2xl font-bold">Nintendo activity</h1>
        <p className="text-muted-foreground">
          Import play history from Nintendo 3DS, Wii U, Switch and Switch 2. No Nintendo account
          connection is needed.
        </p>
      </header>
      {!session && !done && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <FileUp className="size-5" />
              Import a file
            </CardTitle>
          </CardHeader>
          <CardContent>
            <fieldset disabled={busy} className="min-w-0 space-y-4">
              <label className="block font-medium">
                Nintendo profile
                <select
                  value={profile}
                  className={selectClass}
                  onChange={(e) => {
                    setProfile(e.target.value);
                    setError('');
                  }}
                >
                  <option value="">Use the profile in the file</option>
                  {Array.from(new Set([...profiles, ...(profile ? [profile] : [])])).map((p) => (
                    <option key={p}>{p}</option>
                  ))}
                </select>
              </label>
              <p className="text-sm text-muted-foreground">
                Use the same profile key for every export from one player. A new key creates a
                separate history on confirmation. Selecting a saved profile checks the file against
                it.
              </p>
              <label className="block min-w-0 font-medium">
                Activity JSON or games CSV
                <Input
                  type="file"
                  className="mt-1 h-12 max-w-full py-3"
                  accept=".csv,.json,text/csv,application/json"
                  onChange={(e) => {
                    setFileVersion((v) => v + 1);
                    setMain(e.target.files?.[0]);
                    setDaily(undefined);
                    setError('');
                  }}
                />
              </label>
              {csv && (
                <label key={fileVersion} className="block min-w-0 font-medium">
                  Daily CSV (optional)
                  <Input
                    type="file"
                    className="mt-1 h-12 max-w-full py-3"
                    accept=".csv,text/csv"
                    onChange={(e) => setDaily(e.target.files?.[0])}
                  />
                </label>
              )}
              <Button disabled={!main || busy} onClick={() => submit()}>
                {busy ? 'Reading…' : 'Preview import'}
              </Button>
              <div className="border-t pt-3 text-sm text-muted-foreground">
                <p>Templates · nintendo.activity.v1 · Replace the example data before importing.</p>
                <div className="flex flex-wrap gap-x-4">
                  {['activity.json', 'games.csv', 'daily.csv'].map((f) => (
                    <a
                      key={f}
                      href={'/templates/nintendo/' + f}
                      download={f}
                      className="inline-flex min-h-11 items-center gap-1 text-primary underline"
                    >
                      <Download className="size-4" />
                      {f}
                    </a>
                  ))}
                </div>
              </div>
            </fieldset>
          </CardContent>
        </Card>
      )}
      {session && (
        <Review
          initial={session.initial}
          checked={session.checked}
          choices={session.choices}
          busy={busy}
          change={(choices) => {
            setError('');
            setSession({ ...session, choices, checked: undefined });
          }}
          submit={submit}
        />
      )}
      {error && (
        <p role="alert" className="rounded-md border border-destructive p-3 text-destructive">
          {error}
        </p>
      )}
      {done && (
        <section role="status" className="space-y-3 rounded-lg border p-4">
          <h2 className="font-semibold">Import complete · {done.profile_key}</h2>
          <Counts result={done} />
          {!!done.metadata_pending?.length && (
            <p>
              Metadata refresh unavailable for IGDB IDs {done.metadata_pending.join(', ')}. Activity
              was saved.
            </p>
          )}
        </section>
      )}
      {(session || done) && (
        <Button disabled={busy} variant="outline" onClick={reset}>
          {done ? 'Import another file' : 'Cancel import'}
        </Button>
      )}
      {!session && (
        <section className="space-y-3">
          <h2 className="text-lg font-semibold">Saved activity{profile ? ' · ' + profile : ''}</h2>
          {history.isLoading && <p>Loading activity…</p>}
          {history.isError && <p role="alert">Cannot load activity. {history.error.message}</p>}
          {history.data?.length === 0 && (
            <p className="text-sm text-muted-foreground">No saved activities yet.</p>
          )}
          {history.data
            ?.filter((a) => !profile || a.profile_key === profile)
            .map((a) => (
              <details key={a.id} className="space-y-3 rounded-lg border bg-card p-4">
                <summary className="cursor-pointer font-medium">
                  {a.title} · {a.reported_platform} · {a.profile_key}
                </summary>
                <p className="text-sm">
                  {kinds[a.software_type]} ·{' '}
                  {a.platform_id ? 'Linked to collection' : 'Activity only'}{' '}
                  {a.igdb_id && '· IGDB #' + a.igdb_id}
                </p>
                {sharedTotal(a) && <Continuity />}
                <Observations activity={a} />
              </details>
            ))}
        </section>
      )}
    </div>
  );
}
export function NintendoRoute() {
  const { user } = useAuth();
  return user ? <NintendoImport key={user.id} userId={user.id} /> : null;
}
