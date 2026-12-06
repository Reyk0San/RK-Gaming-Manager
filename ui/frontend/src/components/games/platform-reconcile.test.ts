import { describe, it, expect } from 'vitest';
import { planPlatformChanges, type PlatformDetailState } from './platform-reconcile';
import { OwnershipStatus } from '@/types';
import type { UserGamePlatform } from '@/types';

const orig = (
  id: string,
  platform: string,
  storefront: string | undefined,
  extra: Partial<UserGamePlatform> = {},
): UserGamePlatform => ({
  id,
  platform,
  storefront,
  is_available: true,
  hours_played: 0,
  ownership_status: OwnershipStatus.OWNED,
  created_at: '2024-01-01T00:00:00Z',
  ...extra,
});

const detail = (
  hoursOverride: number | null | undefined = undefined,
  ownershipStatus = OwnershipStatus.OWNED,
  acquiredDate = '',
): PlatformDetailState => ({ hoursOverride, ownershipStatus, acquiredDate });

describe('planPlatformChanges', () => {
  it('emits an update carrying the new storefront when it changes (#847)', () => {
    const original = [
      orig('ugp-1', 'pc', 'steam', { hours_played: 10, acquired_date: '2024-01-15' }),
    ];
    const selections = [
      { key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: 'epic-games-store' },
    ];
    const details = { 'ugp-1': detail(undefined, OwnershipStatus.OWNED, '2024-01-15') };

    const cs = planPlatformChanges(original, selections, details);

    expect(cs.adds).toEqual([]);
    expect(cs.removes).toEqual([]);
    expect(cs.updates).toEqual([
      {
        id: 'ugp-1',
        platform: 'pc',
        storefront: 'epic-games-store',
        hoursPlayed: undefined,
        ownershipStatus: undefined,
        acquiredDate: undefined,
      },
    ]);
  });

  it('removes the correct row id and leaves the sibling when a duplicate is deleted (#846)', () => {
    const original = [orig('ugp-1', 'pc', 'steam'), orig('ugp-2', 'pc', undefined)];
    const selections = [{ key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: 'steam' }];
    const details = { 'ugp-1': detail(), 'ugp-2': detail() };

    const cs = planPlatformChanges(original, selections, details);

    expect(cs.removes).toEqual([{ id: 'ugp-2' }]);
    expect(cs.adds).toEqual([]);
    expect(cs.updates).toEqual([]);
  });

  it('treats a selection without an id as an add carrying its detail state (keyed by key)', () => {
    const selections = [{ key: 'new-1', platform: 'ps5', storefront: 'playstation-store' }];
    const details = { 'new-1': detail(8, OwnershipStatus.BORROWED, '2024-03-01') };

    const cs = planPlatformChanges([], selections, details);

    expect(cs.adds).toEqual([
      {
        platform: 'ps5',
        storefront: 'playstation-store',
        hoursPlayed: 8,
        ownershipStatus: OwnershipStatus.BORROWED,
        acquiredDate: '2024-03-01',
      },
    ]);
    expect(cs.removes).toEqual([]);
    expect(cs.updates).toEqual([]);
  });

  it('defaults an add’s detail fields when no detail state is present', () => {
    const selections = [{ key: 'new-1', platform: 'ps5', storefront: 'playstation-store' }];

    const cs = planPlatformChanges([], selections, {});

    expect(cs.adds).toEqual([
      {
        platform: 'ps5',
        storefront: 'playstation-store',
        hoursPlayed: undefined,
        ownershipStatus: OwnershipStatus.OWNED,
        acquiredDate: undefined,
      },
    ]);
  });

  it('emits nothing when there are no changes', () => {
    const original = [
      orig('ugp-1', 'pc', 'steam', { hours_played: 10, acquired_date: '2024-01-15' }),
    ];
    const selections = [{ key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: 'steam' }];
    const details = { 'ugp-1': detail(undefined, OwnershipStatus.OWNED, '2024-01-15') };

    const cs = planPlatformChanges(original, selections, details);

    expect(cs).toEqual({ adds: [], removes: [], updates: [] });
  });

  it('emits an update when an existing storefront is cleared to none (#847)', () => {
    const original = [orig('ugp-1', 'pc', 'steam', { hours_played: 4 })];
    const selections = [{ key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: undefined }];
    const details = { 'ugp-1': detail() };

    const cs = planPlatformChanges(original, selections, details);

    expect(cs.updates).toEqual([
      {
        id: 'ugp-1',
        platform: 'pc',
        storefront: undefined,
        hoursPlayed: undefined,
        ownershipStatus: undefined,
        acquiredDate: undefined,
      },
    ]);
  });

  it('emits an update carrying an empty acquiredDate when a set date is cleared (#849)', () => {
    const original = [
      orig('ugp-1', 'pc', 'steam', { hours_played: 10, acquired_date: '2024-01-15' }),
    ];
    const selections = [{ key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: 'steam' }];
    const details = { 'ugp-1': detail(undefined, OwnershipStatus.OWNED, '') };

    const cs = planPlatformChanges(original, selections, details);

    expect(cs.updates).toEqual([
      {
        id: 'ugp-1',
        platform: 'pc',
        storefront: 'steam',
        hoursPlayed: undefined,
        ownershipStatus: undefined,
        acquiredDate: '',
      },
    ]);
  });

  it.each([
    { hoursOverride: null, clearHoursOverride: true, hoursPlayed: undefined },
    { hoursOverride: undefined, clearHoursOverride: undefined, hoursPlayed: undefined },
    { hoursOverride: 0, clearHoursOverride: undefined, hoursPlayed: 0 },
    { hoursOverride: 12, clearHoursOverride: undefined, hoursPlayed: 12 },
  ])(
    'plans an update for hoursOverride=$hoursOverride',
    ({ hoursOverride, clearHoursOverride, hoursPlayed }) => {
      const original = [orig('ugp-1', 'pc', 'steam', { hours_played: 5 })];
      const selections = [{ key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: 'steam' }];
      const details = { 'ugp-1': detail(hoursOverride, OwnershipStatus.BORROWED) };

      const { updates } = planPlatformChanges(original, selections, details);

      expect(updates).toHaveLength(1);
      expect(updates[0].clearHoursOverride).toBe(clearHoursOverride);
      expect(updates[0].hoursPlayed).toBe(hoursPlayed);
    },
  );

  it('emits an update when ownership or hours change', () => {
    const original = [orig('ugp-1', 'pc', 'steam', { hours_played: 5 })];
    const selections = [{ key: 'ugp-1', id: 'ugp-1', platform: 'pc', storefront: 'steam' }];
    const details = { 'ugp-1': detail(12, OwnershipStatus.BORROWED, '') };

    const cs = planPlatformChanges(original, selections, details);

    expect(cs.updates).toEqual([
      {
        id: 'ugp-1',
        platform: 'pc',
        storefront: 'steam',
        hoursPlayed: 12,
        ownershipStatus: OwnershipStatus.BORROWED,
        acquiredDate: undefined,
      },
    ]);
  });
});
