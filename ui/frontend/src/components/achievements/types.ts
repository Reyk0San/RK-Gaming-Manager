export type AchievementStatus = 'all' | 'unlocked' | 'locked';
export type AchievementSort = 'name' | 'date' | 'status';

export interface Achievement {
  id: string;
  title: string;
  description: string;
  iconUrl?: string;
  unlocked: boolean;
  unlockedAt?: string | null;
}

export interface AchievementQuery {
  status: AchievementStatus;
  sort: AchievementSort;
  search: string;
  offset: number;
  limit: number;
}

export interface AchievementPage {
  platform?: string;
  unlocked?: number | null;
  total?: number | null;
  syncedAt?: string | null;
  items: Achievement[];
  filteredTotal: number;
  hasMore: boolean;
}
