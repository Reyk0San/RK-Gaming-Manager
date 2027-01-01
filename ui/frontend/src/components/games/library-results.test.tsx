import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@/test/test-utils';
import { LibraryResults } from './library-results';
import { useHealthStatus } from '@/hooks/use-health-status';
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
it('keeps failures and paused queries distinct from an empty collection', () => {
  const query = {
    isError: true,
    isPaused: false,
    isFetching: false,
    data: undefined,
    refetch: vi.fn(),
  };
  const view = render(<LibraryResults query={query}>No games found</LibraryResults>);
  expect(screen.queryByText('No games found')).toBeNull();
  fireEvent.click(screen.getByText('Retry'));
  expect(query.refetch).toHaveBeenCalledOnce();
  view.rerender(
    <LibraryResults query={{ ...query, isError: false, isPaused: true }}>
      No games found
    </LibraryResults>,
  );
  screen.getByRole('alert');
  view.rerender(
    <LibraryResults query={{ ...query, isError: false, isFetching: true }}>
      No games found
    </LibraryResults>,
  );
  screen.getByRole('status');
  view.rerender(<LibraryResults query={{ ...query, data: {} }}>Previous results</LibraryResults>);
  screen.getByText('Previous results');
  screen.getByRole('alert');
  view.rerender(
    <LibraryResults query={{ ...query, isError: false, data: { items: [] } }}>
      No games found
    </LibraryResults>,
  );
  screen.getByText('No games found');
  expect(screen.queryByRole('alert')).toBeNull();
});
it('recovers when the server returns without a browser online event', async () => {
  vi.stubGlobal(
    'fetch',
    vi
      .fn()
      .mockResolvedValueOnce(new Response('', { status: 503 }))
      .mockResolvedValue(new Response('{"status":"ok"}')),
  );
  function Probe() {
    const q = useHealthStatus(true);
    return (
      <button onClick={() => void q.refetch()}>
        {q.isError ? 'Disconnected' : q.data?.status}
      </button>
    );
  }
  render(<Probe />);
  fireEvent.click(await screen.findByText('Disconnected'));
  await screen.findByText('ok');
});
