import { createFileRoute, lazyRouteComponent } from '@tanstack/react-router';
export const Route = createFileRoute('/_authenticated/sync/nintendo')({
  head: () => ({ meta: [{ title: 'Nintendo activity | Nexorious' }] }),
  component: lazyRouteComponent(() => import('@/components/sync/nintendo'), 'NintendoRoute'),
});
