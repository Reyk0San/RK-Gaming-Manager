import { useEffect, useRef, useState } from 'react';
import { Link } from '@tanstack/react-router';
import { Copy, ExternalLink, Loader2, UserRound } from 'lucide-react';
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar';
import { Badge } from '@/components/ui/badge';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { xboxAvatarUrl, type XboxProfile } from '@/api/xbox';
import { useXboxAccount } from '@/hooks/use-xbox-account';
import { DisconnectDialog } from './connection';

function Profile({ profile }: { profile?: XboxProfile }) {
  const name = profile?.gamertag || 'Xbox profile';
  const score = profile?.gamerscore;
  return (
    <div className="flex items-center gap-3 rounded-lg border bg-muted/40 p-3">
      <Avatar className="h-11 w-11">
        <AvatarImage src={xboxAvatarUrl(profile?.avatar)} alt="" referrerPolicy="no-referrer" />
        <AvatarFallback aria-label="Default Xbox avatar">
          <UserRound className="h-5 w-5" aria-hidden="true" />
        </AvatarFallback>
      </Avatar>
      <div className="min-w-0">
        <p className="break-words font-medium">{name}</p>
        <p className="text-sm text-muted-foreground">
          {score == null ? 'Gamerscore unavailable' : `${score.toLocaleString()} G Gamerscore`}
        </p>
      </div>
    </div>
  );
}

function AuthorizationCode({
  code,
  uri,
  seconds,
  unavailable,
  cancelling,
  onCancel,
}: {
  code: string;
  uri: string;
  seconds: number;
  unavailable: boolean;
  cancelling: boolean;
  onCancel: () => void;
}) {
  const [copyMessage, setCopyMessage] = useState('');
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);

  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
      setCopyMessage('Code copied.');
    } catch {
      setCopyMessage('Could not copy. Select the code and copy it manually.');
    }
  }

  return (
    <section className="space-y-3 rounded-lg border bg-muted/40 p-3 sm:p-4">
      <h3 ref={heading} tabIndex={-1} className="font-semibold focus-visible:outline-ring">
        Authorize on Microsoft
      </h3>
      <p className="text-sm text-muted-foreground">
        Open the Microsoft verification page and enter this one-time code.
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <code className="select-all rounded border bg-background px-3 py-2 text-lg font-semibold tracking-widest">
          {code}
        </code>
        <Button type="button" variant="outline" disabled={cancelling} onClick={() => void copy()}>
          <Copy aria-hidden="true" /> Copy code
        </Button>
        <span role="status" className="w-full text-sm text-muted-foreground empty:hidden">
          {copyMessage}
        </span>
      </div>
      <div className="space-y-1">
        <Button asChild size="sm">
          <a href={uri} target="_blank" rel="noopener noreferrer">
            Open Microsoft <ExternalLink aria-hidden="true" />
          </a>
        </Button>
        <p className="break-all text-xs text-muted-foreground">{uri}</p>
      </div>
      <p className="text-sm text-muted-foreground">
        Waiting for authorization · Expires in {Math.floor(seconds / 60)}:
        {String(seconds % 60).padStart(2, '0')}
      </p>
      {unavailable && (
        <p role="status" className="text-sm">
          Status temporarily unavailable. Retrying…
        </p>
      )}
      <Button type="button" variant="outline" size="sm" disabled={cancelling} onClick={onCancel}>
        {cancelling ? 'Cancelling…' : 'Cancel authorization'}
      </Button>
    </section>
  );
}

export function XboxConnectionCard({ userId }: { userId: string }) {
  const account = useXboxAccount(userId);
  const { connection, session, action, notice, pollUnavailable, secondsRemaining } = account;
  const titleRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!session && notice) titleRef.current?.focus();
  }, [notice, session]);

  const data = connection.data;
  const connected = data?.connected && !data.reauth_required;
  const status =
    action === 'starting'
      ? 'Starting authorization…'
      : session
        ? 'Pending authorization'
        : action === 'refreshing' || connection.isPending
          ? 'Checking connection…'
          : !data
            ? 'Service unavailable'
            : !data.configured
              ? 'Integration not configured'
              : data.reauth_required
                ? 'Reauthentication required'
                : connected
                  ? 'Connected'
                  : 'Disconnected';

  return (
    <Card>
      <CardHeader>
        <div className="flex items-start gap-3">
          <BrandIcon
            iconUrl="/logos/platforms/xbox/xbox-icon-light.svg"
            displayName="Xbox"
            decorative
            size="lg"
          />
          <div className="min-w-0 flex-1 space-y-1">
            <CardTitle ref={titleRef} role="heading" aria-level={2} tabIndex={-1}>
              Xbox Network
            </CardTitle>
            <CardDescription>
              Connect your Microsoft account to sync Xbox playtime and achievements.
            </CardDescription>
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        <div role="status">
          <Badge variant={connected && !session && !action ? 'default' : 'secondary'}>
            {(connection.isPending || action === 'starting' || action === 'refreshing') && (
              <Loader2 className="mr-1 h-3 w-3 animate-spin" aria-hidden="true" />
            )}
            {status}
          </Badge>
        </div>
        {notice && (
          <p role={notice.error ? 'alert' : 'status'} className="text-sm">
            {notice.text}
          </p>
        )}
        {connection.isError && !session && (
          <div className="space-y-2">
            <p role="alert" className="text-sm text-muted-foreground">
              Xbox account information is temporarily unavailable.
            </p>
            <Button
              size="sm"
              variant="outline"
              disabled={connection.isFetching || !!action}
              onClick={() => void connection.refetch()}
            >
              Retry connection check
            </Button>
          </div>
        )}
        {data && !data.configured && (
          <p className="text-sm text-muted-foreground">
            An administrator must configure <code>RK_XBOX_CLIENT_ID</code> to enable Xbox Network.
          </p>
        )}
        {session && (
          <AuthorizationCode
            key={session.id}
            code={session.user_code}
            uri={session.verification_uri}
            seconds={secondsRemaining}
            unavailable={pollUnavailable}
            cancelling={action === 'cancelling'}
            onCancel={() => void account.cancel()}
          />
        )}
        {data && !session && action !== 'refreshing' && (
          <>
            {connected && !action && <Profile profile={data.profile} />}
            {data.configured && data.reauth_required && (
              <p className="text-sm text-muted-foreground">
                Authorize your Microsoft account again to resume syncing.
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              {connected && (
                <Button asChild size="sm">
                  <Link to="/sync/xbox">Discover Xbox titles</Link>
                </Button>
              )}
              {data.configured && !connected && (
                <Button
                  type="button"
                  disabled={!!action || connection.isFetching}
                  onClick={() => void account.connect()}
                >
                  {data.reauth_required ? 'Reauthenticate Xbox Network' : 'Connect Xbox Network'}
                </Button>
              )}
              {(data.connected || data.reauth_required) &&
                (!action || action === 'disconnecting') && (
                  <DisconnectDialog
                    serviceLabel="Xbox Network"
                    isDisconnecting={action === 'disconnecting'}
                    onDisconnect={() => void account.disconnect()}
                    description="Xbox synchronization will stop and its live progress will be removed from your collection. Your games and manual edits will stay. Xbox history is retained for this account."
                  />
                )}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
