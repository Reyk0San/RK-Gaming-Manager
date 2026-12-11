import { createFileRoute, lazyRouteComponent } from '@tanstack/react-router';

const filters = ['search', 'platform', 'category', 'match', 'linked', 'conflict', 'sort'] as const;
export type XboxFilters = Partial<Record<(typeof filters)[number], string>> & { page?: string };

export const Route = createFileRoute('/_authenticated/sync/xbox')({
  validateSearch: (search): XboxFilters => {
    const result: XboxFilters = {};
    for (const key of filters) {
      const value = search[key];
      if (typeof value === 'string') result[key] = value.slice(0, 100);
    }
    const page = Number(search.page);
    if (Number.isSafeInteger(page) && page > 1 && page <= 1_000_000) result.page = String(page);
    return result;
  },
  head: () => ({ meta: [{ title: 'Xbox Discovery | Nexorious' }] }),
  component: lazyRouteComponent(
    () => import('@/components/sync/xbox-discovery'),
    'XboxDiscoveryRoute',
  ),
});
