import type { ReactNode } from 'react';
import { Button } from '@/components/ui/button';

export function LibraryResults({
  query,
  children,
}: {
  query: {
    isError: boolean;
    isPaused: boolean;
    isFetching: boolean;
    data: unknown;
    refetch: () => unknown;
  };
  children: ReactNode;
}) {
  const failed = query.isError || query.isPaused;
  return (
    <>
      {failed && (
        <div role="alert" className="flex flex-wrap items-center gap-3">
          <span>
            {query.data ? 'Refresh failed. Showing previous results.' : 'Could not load games.'}{' '}
            Check your connection.
          </span>
          <Button
            variant="outline"
            disabled={query.isFetching}
            onClick={() => void query.refetch()}
          >
            Retry
          </Button>
        </div>
      )}
      {query.isFetching && <p role="status">Loading games…</p>}
      {query.data ? children : null}
    </>
  );
}
