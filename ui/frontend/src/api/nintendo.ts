import { api } from './client';

export const consoles = {
  'nintendo-3ds': 'Nintendo 3DS',
  'nintendo-wii-u': 'Wii U',
  'nintendo-switch': 'Nintendo Switch',
  'nintendo-switch-2': 'Nintendo Switch 2',
};
export type Console = keyof typeof consoles;
export const kinds = { game: 'Game', demo: 'Demo', system_app: 'System app' };
export interface Duration {
  presence: 'missing' | 'null' | 'value';
  precision: 'unknown' | 'unquantified' | 'lower_bound' | 'exact' | 'displayed' | 'approximate';
  minutes: number | null;
  raw?: string;
}
export interface Revision {
  state: 'active' | 'stale' | 'superseded' | 'conflict';
  outcome?: 'unchanged' | 'new' | 'updated' | 'stale' | 'conflict';
  from_csv: boolean;
  from_json: boolean;
  observation: {
    duration: Duration;
    activity_date?: string;
    played_on?: string;
    first_played_on?: string;
    last_played_on?: string;
    played_days?: number;
    source_updated_on?: string;
    source_updated_time?: string;
  };
}
export interface Activity {
  id?: string;
  profile_key: string;
  activity_key: string;
  title: string;
  software_type: keyof typeof kinds;
  reported_platform: string;
  original_platform?: string;
  game_platform?: string;
  played_on?: string;
  continuity_group_key?: string;
  igdb_id?: number;
  platform_id?: string;
  manual_hours: number | null;
  effective_hours: number | null;
  revisions: Revision[] | null;
}
export interface Item extends Activity {
  platform: Console;
  included: boolean;
  projection_blocked?: 'continuity' | 'no_exact_total';
}
export type Store = 'physical' | 'nintendo-eshop';
export interface Choice {
  include?: boolean;
  igdb_id?: number;
  storefront?: Store;
}
export type Choices = Record<string, Choice>;
export type Source = { document: unknown } | { games_csv: string; daily_csv?: string };
export interface Result {
  profile_key: string;
  activities: Item[];
  counts: Record<string, number>;
  metadata_pending?: number[];
}
export interface Candidate {
  IgdbID: number;
  Title: string;
  ReleaseDate?: string | null;
  IgdbSlug?: string;
  PlatformNames?: string[] | null;
  CoverArtURL?: string | null;
}

const base = '/sync/nintendo';
export const nintendo = {
  history: (signal: AbortSignal, platform_id?: string) =>
    api.get<Activity[]>(base + '/activities', {
      params: { platform_id },
      signal,
      cache: 'no-store',
    }),
  search: (platform: Console, title: string, signal: AbortSignal) =>
    api.get<Candidate[]>(base + '/candidates', { params: { platform, title }, signal }),
  submit: (step: 'preview' | 'confirm', source: Source, choices: Choices) =>
    api.post<Result>(base + '/' + step, { ...source, choices }),
};
