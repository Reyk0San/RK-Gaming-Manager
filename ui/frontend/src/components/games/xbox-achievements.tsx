import { api } from '@/api/client';
import { AchievementPanel } from '@/components/achievements/achievement-panel';
import type { AchievementPage, AchievementQuery } from '@/components/achievements/types';
import { xboxAccountKey } from '@/hooks/use-xbox-account';
import { useAuth } from '@/providers/auth-provider';

interface XboxAchievementPage {
  platform: string;
  sync_from_source: boolean;
  available: boolean;
  historical: boolean;
  observed_at: string | null;
  unlocked: number | null;
  total: number | null;
  earned_gamerscore: number | null;
  total_gamerscore: number | null;
  manual_unlocked: number | null;
  manual_total: number | null;
  effective_unlocked: number | null;
  effective_total: number | null;
  has_rarity: boolean;
  filtered_total: number;
  has_more: boolean;
  items: {
    id: number;
    name: string;
    description?: string;
    unlocked: boolean;
    unlocked_at?: string;
    secret: boolean;
    image_url?: string;
    gamerscore?: number;
    rarity?: number;
    rarity_category?: string;
  }[];
}

interface XboxAchievementsProps {
  gameId: string;
  platformId: string;
  platform?: string;
}

async function loadXboxPage(
  { gameId, platformId }: XboxAchievementsProps,
  { offset, limit, search, status, sort }: AchievementQuery,
  signal: AbortSignal,
): Promise<AchievementPage> {
  const page = await api.get<XboxAchievementPage>(
    `/user-games/${encodeURIComponent(gameId)}/platforms/${encodeURIComponent(platformId)}/xbox-progress`,
    {
      params: { offset, limit, q: search || undefined, status, sort },
      signal,
      cache: 'no-store',
      redirect: 'error',
    },
  );
  return {
    platform: page.platform,
    unlocked: page.available ? page.unlocked : null,
    total: page.available ? page.total : null,
    syncedAt: page.observed_at,
    filteredTotal: page.filtered_total,
    hasMore: page.has_more,
    xbox: {
      historical: page.historical,
      syncEnabled: page.sync_from_source,
      hasRarity: page.has_rarity,
      earnedScore: page.earned_gamerscore,
      totalScore: page.total_gamerscore,
      manualUnlocked: page.manual_unlocked,
      manualTotal: page.manual_total,
      effectiveUnlocked: page.effective_unlocked,
      effectiveTotal: page.effective_total,
    },
    items: page.available
      ? page.items.map((row) => {
          const withheld = row.secret && !row.unlocked;
          return {
            id: String(row.id),
            title: withheld ? 'Secret achievement' : row.name || 'Achievement',
            description: withheld ? '' : (row.description ?? ''),
            iconUrl: withheld ? undefined : row.image_url,
            unlocked: row.unlocked,
            unlockedAt: row.unlocked ? row.unlocked_at : undefined,
            secret: row.secret,
            globalRate: withheld ? undefined : row.rarity,
            rarityCategory: withheld ? undefined : row.rarity_category,
            gamerscore: row.gamerscore,
          };
        })
      : [],
  };
}

export function XboxAchievements(props: XboxAchievementsProps) {
  const { user } = useAuth();
  if (!user) return null;
  return (
    <AchievementPanel
      key={`${user.id}/${props.platformId}`}
      xbox
      source="Xbox Network"
      platform={props.platform}
      queryKey={[...xboxAccountKey(user.id), 'achievements', props.gameId, props.platformId]}
      loadPage={(query, signal) => loadXboxPage(props, query, signal)}
    />
  );
}
