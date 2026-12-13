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

export interface XboxCandidate {
  id: number;
  name: string;
  cover_art_url?: string;
  release_year?: string;
  platform_names?: string[];
  platform_ids?: number[];
  game_type?: string;
  title_evidence?: string;
  platform_coverage?: number;
  release_year_matches?: boolean;
  verified_product?: boolean;
}

export interface XboxTitle {
  title_id: string;
  name: string;
  cover_art_url: string | null;
  matched_name: string | null;
  matched_igdb_id: number | null;
  match_level: string;
  match_diagnostic: string | null;
  match_candidates: XboxCandidate[] | null;
  category: string;
  platform_conflict: boolean;
  raw_devices: string[] | null;
  reported_platforms: string[] | null;
  existing_platforms: string[];
  import_platforms: string[];
  import_diagnostic?: string;
  metadata_needs_enrichment?: boolean;
  collection_platform: string | null;
  collection_linked: boolean;
  in_collection: boolean;
  sync_from_source: boolean | null;
  from_activity: boolean;
  from_achievements: boolean;
  observed_seconds: number | null;
  unlocked: number | null;
  total: number | null;
  earned_gamerscore: number | null;
  possible_gamerscore: number | null;
  percent: number | null;
  store_diagnostic: string;
  verified_store_url: string | null;
}

export interface XboxDiscovery {
  connection: XboxConnection;
  epoch?: string;
  coverage: 'complete' | 'partial' | 'running' | 'unknown';
  counts: Record<'total' | 'confirmed' | 'probable' | 'ambiguous' | 'unmatched' | 'linked', number>;
  filtered: number;
  titles: XboxTitle[];
}

export interface XboxImport {
  epoch: string;
  igdb_id: number;
  platform: string;
  ownership_status: string;
  sync_from_source: boolean;
}

const titlePath = (title: string) => `${base}/titles/${encodeURIComponent(title)}`;
export const xboxDiscoveryApi = {
  titles: (query: Record<string, string | number>, signal: AbortSignal) =>
    api.get<XboxDiscovery>(`${base}/discovery`, { ...options(signal), params: query }),
  confirm: (title: string, epoch: string, id: number, manual: boolean) =>
    api.put<void>(
      `${titlePath(title)}/match`,
      { epoch, igdb_id: id, manual },
      { cache: 'no-store', redirect: 'error' },
    ),
  refreshMetadata: (title: string, epoch: string) =>
    api.post<{ status: 'accepted' }>(
      `${titlePath(title)}/metadata`,
      { epoch },
      {
        cache: 'no-store',
        redirect: 'error',
      },
    ),
  importTitle: (title: string, input: XboxImport) =>
    api.post<{ outcome: 'imported' | 'linked' | 'ignored'; platform_id: string }>(
      `${titlePath(title)}/import`,
      input,
      { cache: 'no-store', redirect: 'error' },
    ),
};
