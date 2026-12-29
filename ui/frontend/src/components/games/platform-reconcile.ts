import type { UserGamePlatform } from '@/types';
import { OwnershipStatus } from '@/types';
import { toDateInputValue } from '@/lib/game-utils';
import type { PlatformSelection } from '@/components/ui/platform-selector';

export function parseAchievementDraft(value: string) {
  const count = Number(value);
  return /^\d+$/.test(value) && Number.isInteger(count) && count <= 2_147_483_647
    ? count
    : undefined;
}

/** Per-row ownership/playtime state as edited in the form, keyed by row id. */
export interface PlatformDetailState {
  hoursOverride?: number | null;
  unlockedOverride?: number | null;
  totalOverride?: number | null;
  ownershipStatus: OwnershipStatus;
  acquiredDate: string; // '' when none
}

interface PlatformChangeSet {
  adds: {
    platform: string;
    storefront?: string;
    hoursPlayed?: number;
    achievementsUnlocked?: number;
    achievementsTotal?: number;
    ownershipStatus: OwnershipStatus;
    acquiredDate?: string;
  }[];
  removes: { id: string }[];
  updates: {
    id: string;
    clearHoursOverride?: boolean;
    clearAchievementsUnlockedOverride?: boolean;
    clearAchievementsTotalOverride?: boolean;
    platform: string;
    storefront?: string;
    hoursPlayed?: number;
    achievementsUnlocked?: number;
    achievementsTotal?: number;
    ownershipStatus?: OwnershipStatus;
    acquiredDate?: string;
  }[];
}

/**
 * Diffs the persisted platform rows against the edited selections by row id.
 * - selections without an `id` are adds, carrying their edited detail state
 * - original rows whose id is no longer selected are removes
 * - selected rows whose storefront (from the selection) or ownership/date/hours
 *   (from `details`) changed are updates
 *
 * `details` is keyed by the row's client `key` (present on every selection,
 * persisted or not), so both adds and updates resolve their detail state the
 * same way.
 */
export function planPlatformChanges(
  original: UserGamePlatform[],
  selections: PlatformSelection[],
  details: Record<string, PlatformDetailState>,
): PlatformChangeSet {
  const currentIds = new Set(selections.map((s) => s.id).filter((id): id is string => !!id));

  const adds = selections
    .filter((s) => !s.id)
    .map((s) => {
      const d = details[s.key] ?? {
        ownershipStatus: OwnershipStatus.OWNED,
        acquiredDate: '',
      };
      return {
        platform: s.platform,
        storefront: s.storefront,
        hoursPlayed: d.hoursOverride ?? undefined,
        ...(d.unlockedOverride != null && { achievementsUnlocked: d.unlockedOverride }),
        ...(d.totalOverride != null && { achievementsTotal: d.totalOverride }),
        ownershipStatus: d.ownershipStatus,
        acquiredDate: d.acquiredDate || undefined,
      };
    });

  // Rows without a platform are absent from the selector and cannot be removed there.
  const removes = original
    .filter((o) => o.platform && !currentIds.has(o.id))
    .map((o) => ({ id: o.id }));

  const updates: PlatformChangeSet['updates'] = [];
  // Caller guarantees at most one selection per persisted id (one row -> one selection).
  for (const s of selections) {
    if (!s.id) continue;
    const o = original.find((p) => p.id === s.id);
    if (!o) continue;

    const acquiredDate = toDateInputValue(o.acquired_date);
    const d = details[s.key] ?? { ownershipStatus: o.ownership_status, acquiredDate };
    const ownershipChanged = o.ownership_status !== d.ownershipStatus;
    const dateChanged = acquiredDate !== d.acquiredDate;

    const changed =
      (o.storefront ?? '') !== (s.storefront ?? '') ||
      d.hoursOverride !== undefined ||
      d.unlockedOverride !== undefined ||
      d.totalOverride !== undefined ||
      ownershipChanged ||
      dateChanged;

    if (changed) {
      updates.push({
        id: s.id,
        platform: o.platform ?? '',
        storefront: s.storefront,
        hoursPlayed: d.hoursOverride ?? undefined,
        clearHoursOverride: d.hoursOverride === null ? true : undefined,
        ...(d.unlockedOverride === null && { clearAchievementsUnlockedOverride: true }),
        ...(d.totalOverride === null && { clearAchievementsTotalOverride: true }),
        ...(d.unlockedOverride != null && { achievementsUnlocked: d.unlockedOverride }),
        ...(d.totalOverride != null && { achievementsTotal: d.totalOverride }),
        ownershipStatus: ownershipChanged ? d.ownershipStatus : undefined,
        // Carry the value as-is: '' is the explicit "clear to NULL" signal the
        // backend needs; collapsing it to undefined would drop the field and
        // leave a previously-set date in place (#849).
        acquiredDate: dateChanged ? d.acquiredDate : undefined,
      });
    }
  }

  return { adds, removes, updates };
}
