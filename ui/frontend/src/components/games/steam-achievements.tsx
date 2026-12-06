import { api, ApiErrorException } from '@/api/client';
import { AchievementPanel } from '@/components/achievements/achievement-panel';
import type { AchievementPage, AchievementQuery } from '@/components/achievements/types';

interface SteamProgress {
  available: boolean;
  platform?: string;
  achievements_observed_at?: string | null;
  achievements_unlocked?: number | null;
  achievements_total?: number | null;
  filtered_total?: number;
  has_more?: boolean;
  achievements: {
    id: string;
    title: string;
    description: string;
    icon: string;
    icon_gray: string;
    unlocked: boolean;
    unlocked_at: string | null;
  }[];
}

async function loadSteamPage(
  gameId: string,
  { offset, limit, search, status, sort }: AchievementQuery,
  signal: AbortSignal,
): Promise<AchievementPage> {
  const result = await api
    .get<SteamProgress>(`/user-games/${gameId}/steam-progress`, {
      params: { offset, limit, q: search || undefined, status, sort },
      signal,
    })
    .catch((error: unknown) => {
      if (error instanceof ApiErrorException && error.status === 404) {
        // Steam can be selected manually even when the game has no linked snapshot.
        return null;
      }
      throw error;
    });
  if (!result?.available || !result.achievements_observed_at) {
    return { platform: result?.platform, items: [], filteredTotal: 0, hasMore: false };
  }
  return {
    platform: result.platform,
    unlocked: result.achievements_unlocked,
    total: result.achievements_total,
    syncedAt: result.achievements_observed_at,
    filteredTotal: result.filtered_total ?? result.achievements_total ?? 0,
    hasMore: result.has_more ?? false,
    items: result.achievements.map((achievement) => ({
      id: achievement.id,
      title: achievement.title,
      description: achievement.description,
      iconUrl: achievement.unlocked
        ? achievement.icon || achievement.icon_gray
        : achievement.icon_gray || achievement.icon,
      unlocked: achievement.unlocked,
      unlockedAt: achievement.unlocked_at,
    })),
  };
}

export function SteamAchievements({ gameId }: { gameId: string }) {
  return (
    <AchievementPanel
      key={gameId}
      source="Steam"
      queryKey={['steam-progress', gameId]}
      loadPage={(query, signal) => loadSteamPage(gameId, query, signal)}
    />
  );
}
