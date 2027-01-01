import { useQuery } from '@tanstack/react-query';
import { api } from './client';

export const providers = { romm: 'RomM', retroachievements: 'RetroAchievements' };
export type Provider = keyof typeof providers;
export interface Connection {
  provider: Provider;
  connected: boolean;
  server: string | null;
  display_name: string | null;
  physical_collection_id: number | null;
  last_success_at: string | null;
  sessions_available: boolean | null;
  hardcore_points: number | null;
  softcore_points: number | null;
  job_id: string | null;
  status: string | null;
  problem: string | null;
  completed_at: string | null;
}
export interface Title {
  provider: Provider;
  external_id: number;
  title: string;
  platform: string;
  available: boolean;
  variant_data: {
    parent_game_id?: number;
    image_icon?: string;
    completion_state?: 'absent' | 'null' | 'ambiguous_zero' | 'reported';
    file?: string;
    regions?: string[];
    languages?: string[];
    revision?: string;
    version?: string;
  };
  match_state: string | null;
  match_method: string | null;
  source_igdb?: number | null;
  copy_id: string | null;
  target: string | null;
  game_id: number | null;
  storefront: string | null;
  selected_ms: number | null;
  session_ms?: number | null;
  cumulative_seconds?: number | null;
  first_session?: string | null;
  last_session?: string | null;
  captured_at?: string | null;
  session_estimated?: boolean | null;
  duration_state?: 'absent' | 'null' | 'zero' | 'reported' | null;
  ra_id?: number | null;
  ra_hash?: string | null;
  time_source:
    'retro_combined' | 'romm_measured' | 'romm_estimated' | 'ra_cumulative' | 'unknown' | null;
  total: number | null;
  earned: number | null;
  hardcore: number | null;
  softcore_only: number | null;
  award: string | null;
  award_at: string | null;
  last_unlock: string | null;
  fetched_at: string | null;
  last_played: string | null;
  completion: number | null;
}
export interface Copy {
  id: string;
  title: string;
  game_id: number;
  platform: string;
  storefront: string | null;
}
export interface Unlock {
  achievement_id: number;
  badge?: string | null;
  title: string;
  description: string;
  points: number;
  earned_at: string | null;
  hardcore_at: string | null;
}

export function useRetro<T>(
  user: string,
  view: 'status' | 'titles' | 'copies' | 'achievements',
  params: Record<string, string | number> = {},
) {
  return useQuery({
    queryKey: ['retro', user, view, params],
    queryFn: ({ signal }) =>
      api.get<T[]>('/sync/romm/overview', {
        signal,
        cache: 'no-store',
        params: { view, ...params },
      }),
    enabled: !!user,
    retry: 1,
  });
}
