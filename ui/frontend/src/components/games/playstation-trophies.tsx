import { api } from '@/api/client';
import { AchievementPanel } from '@/components/achievements/achievement-panel';
import type { AchievementPage, AchievementQuery } from '@/components/achievements/types';

interface PlayStationPage {
  available: boolean;
  platform: string;
  unlocked?: number;
  total?: number;
  synced_at?: string;
  official_percent?: number | null;
  counts?: AchievementPage['counts'];
  set?: string;
  sets?: AchievementPage['sets'];
  groups?: AchievementPage['groups'];
  filtered_total?: number;
  has_more?: boolean;
  items: {
    id: number;
    title: string;
    description: string;
    icon?: string;
    category?: string;
    group: string;
    hidden: boolean;
    unlocked: boolean;
    unlocked_at?: string | null;
    global_rate?: number;
  }[];
}

interface PlayStationTrophiesProps {
  gameId: string;
  platformId: string;
  platform?: string;
}

async function loadPlayStationPage(
  { gameId, platformId }: PlayStationTrophiesProps,
  { offset, limit, search, status, sort, category, group, set }: AchievementQuery,
  signal: AbortSignal,
): Promise<AchievementPage> {
  const page = await api.get<PlayStationPage>(
    `/user-games/${gameId}/platforms/${platformId}/playstation-progress`,
    {
      params: { offset, limit, q: search || undefined, status, sort, category, group, set },
      signal,
    },
  );
  if (!page.available) {
    return { platform: page.platform, items: [], filteredTotal: 0, hasMore: false };
  }
  return {
    platform: page.platform,
    unlocked: page.unlocked,
    total: page.total,
    syncedAt: page.synced_at,
    officialPercent: page.official_percent,
    counts: page.counts,
    set: page.set,
    sets: page.sets,
    groups: page.groups,
    filteredTotal: page.filtered_total ?? 0,
    hasMore: page.has_more ?? false,
    items: page.items.map((trophy) => ({
      id: `${page.set}/${trophy.id}`,
      title: trophy.hidden && !trophy.unlocked ? 'Hidden trophy' : trophy.title || 'Trophy',
      description: trophy.description,
      iconUrl: trophy.icon,
      unlocked: trophy.unlocked,
      unlockedAt: trophy.unlocked_at,
      category: trophy.category,
      group:
        trophy.group === 'default'
          ? undefined
          : page.groups?.find((g) => g.id === trophy.group)?.name,
      globalRate: trophy.global_rate,
    })),
  };
}

export function PlayStationTrophies(props: PlayStationTrophiesProps) {
  return (
    <AchievementPanel
      key={props.platformId}
      platform={props.platform}
      source="PlayStation Network"
      trophies
      queryKey={['playstation-trophies', props.gameId, props.platformId]}
      loadPage={(query, signal) => loadPlayStationPage(props, query, signal)}
    />
  );
}
