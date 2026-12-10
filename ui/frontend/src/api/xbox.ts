import { api } from './client';

export interface XboxProfile {
  gamertag?: string;
  avatar?: string;
  gamerscore?: number | null;
}

export interface XboxConnection {
  configured: boolean;
  connected: boolean;
  reauth_required: boolean;
  profile?: XboxProfile;
}

export interface XboxChallenge {
  id: string;
  verification_uri: string;
  user_code: string;
  expires_at: string;
}

export type XboxAuthorizationState =
  'starting' | 'pending' | 'connected' | 'denied' | 'cancelled' | 'expired' | 'failed';

const base = '/sync/xbox';
const options = (signal: AbortSignal) =>
  ({ signal, cache: 'no-store', mode: 'same-origin', redirect: 'error' }) as const;
const authorizationPath = (id: string) => `${base}/authorization/${encodeURIComponent(id)}`;

export const xboxApi = {
  connection: (signal: AbortSignal) =>
    api.get<XboxConnection>(`${base}/connection`, options(signal)),
  start: (signal: AbortSignal) =>
    api.post<XboxChallenge>(`${base}/authorization`, undefined, options(signal)),
  status: (id: string, signal: AbortSignal) =>
    api.get<{ state: XboxAuthorizationState }>(authorizationPath(id), options(signal)),
  cancel: (id: string, signal: AbortSignal) => api.delete(authorizationPath(id), options(signal)),
  disconnect: (signal: AbortSignal) => api.delete(`${base}/connection`, options(signal)),
};

// Match the backend's exact Device Flow destinations. Normalizing before
// checking would accept spellings and URL components that the server refuses.
export function isXboxVerificationUri(value: string) {
  return [
    'https://www.microsoft.com/link',
    'https://microsoft.com/link',
    'https://www.microsoft.com/devicelogin',
    'https://microsoft.com/devicelogin',
  ].includes(value);
}

export function xboxAvatarUrl(value?: string): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    const xboxHost =
      url.hostname.endsWith('.xboxlive.com') || url.hostname.endsWith('.xboxservices.com');
    if (
      url.protocol === 'https:' &&
      xboxHost &&
      !url.username &&
      !url.password &&
      !url.port &&
      !url.search &&
      !url.hash
    ) {
      return url.href;
    }
  } catch {
    // Invalid provider metadata uses the local avatar fallback.
  }
  return undefined;
}
