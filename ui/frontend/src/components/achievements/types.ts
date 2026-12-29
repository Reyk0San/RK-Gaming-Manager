export type AchievementStatus = 'all' | 'unlocked' | 'locked' | 'secret';
export type AchievementSort =
  'name' | 'date' | 'status' | 'category' | 'provider' | 'gamerscore' | 'rarity';

export interface AchievementChoice {
  id: string;
  name: string;
}

export interface AchievementCategoryCount {
  category: string;
  unlocked: number;
  total: number;
}

export interface Achievement {
  id: string;
  title: string;
  description: string;
  iconUrl?: string;
  unlocked: boolean;
  unlockedAt?: string | null;
  category?: string;
  group?: string;
  globalRate?: number | null;
  secret?: boolean;
  gamerscore?: number | null;
  rarityCategory?: string;
}

export interface AchievementQuery {
  status: AchievementStatus;
  sort: AchievementSort;
  search: string;
  offset: number;
  limit: number;
  category?: string;
  group?: string;
  set?: string;
}

export interface AchievementPage {
  platform?: string;
  unlocked?: number | null;
  total?: number | null;
  syncedAt?: string | null;
  items: Achievement[];
  filteredTotal: number;
  hasMore: boolean;
  counts?: AchievementCategoryCount[];
  officialPercent?: number | null;
  xbox?: {
    historical: boolean;
    syncEnabled: boolean;
    hasRarity: boolean;
    earnedScore: number | null;
    totalScore: number | null;
    manualUnlocked: number | null;
    manualTotal: number | null;
    effectiveUnlocked: number | null;
    effectiveTotal: number | null;
  };
  set?: string;
  sets?: AchievementChoice[];
  groups?: AchievementChoice[];
}
