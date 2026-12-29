import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@/test/test-utils';
import userEvent from '@testing-library/user-event';
import { Route } from './$id.index';

// vi.hoisted ensures mockNavigate is captured by the vi.mock factory below
const { mockNavigate, restorePlaytime } = vi.hoisted(() => ({
  mockNavigate: vi.fn(),
  restorePlaytime: vi.fn(),
}));

// Override the global setup.ts mock for this test file only
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>();
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    useSearch: () => ({}),
  };
});

vi.mock('@/components/games/steam-achievements', () => ({ SteamAchievements: () => null }));

vi.mock('@/hooks', () => ({
  useUserGame: vi.fn(),
  useUpdatePlatformAssociation: () => ({
    mutate: restorePlaytime,
    mutateAsync: restorePlaytime,
    isPending: false,
  }),
  useDeleteUserGame: vi.fn(),
  useSettings: vi.fn(),
  useMoveToLibrary: vi.fn(),
  useAllPlatforms: vi.fn(),
  // Pool hooks consumed by the always-mounted AddToPoolDialog. Inline default
  // implementations (survive vi.clearAllMocks, which only clears call history).
  usePools: vi.fn(() => ({ data: [] })),
  useGamePoolMemberships: vi.fn(() => ({ data: [] })),
  useAddPoolGame: vi.fn(() => ({ mutate: vi.fn() })),
  useRemovePoolGame: vi.fn(() => ({ mutate: vi.fn() })),
  useCreatePool: vi.fn(() => ({ mutateAsync: vi.fn() })),
  useDateFormat: vi.fn(() => ({
    formatDate: (v: string | null | undefined) => (v ? new Date(v).toLocaleDateString() : '-'),
    formatDateTime: (v: string | null | undefined) => (v ? new Date(v).toLocaleString() : '-'),
    formatRelativeTime: (v: string | null | undefined, fallback = '-') =>
      v ? new Date(v).toLocaleString() : fallback,
  })),
}));

// Minimal mock game — only the fields the component null-checks against
const mockGame = {
  id: 'game-123',
  play_status: 'not_started' as const,
  personal_rating: null,
  is_loved: false,
  hours_played: 0,
  personal_notes: null,
  platforms: [],
  game: {
    id: 1,
    title: 'Test Game',
    cover_art_url: null,
    developer: null,
    publisher: null,
    genre: null,
    release_date: null,
    game_modes: null,
    themes: null,
    player_perspectives: null,
    igdb_slug: null,
    description: null,
    howlongtobeat_main: null,
    howlongtobeat_extra: null,
    howlongtobeat_completionist: null,
  },
};

describe('GameDetailPage — Back to Games navigation', () => {
  beforeEach(async () => {
    vi.clearAllMocks();
    sessionStorage.clear();

    // Mock Route.useParams so the component doesn't need a router context
    vi.spyOn(Route, 'useParams').mockReturnValue({ id: 'game-123' });

    const { useUserGame, useDeleteUserGame, useSettings, useMoveToLibrary, useAllPlatforms } =
      vi.mocked(await import('@/hooks'));
    useUserGame.mockReturnValue({
      data: mockGame,
      isLoading: false,
      error: null,
    } as unknown as ReturnType<typeof useUserGame>);
    useDeleteUserGame.mockReturnValue({
      mutateAsync: vi.fn().mockResolvedValue(undefined),
    } as unknown as ReturnType<typeof useDeleteUserGame>);
    useSettings.mockReturnValue({
      data: { dealRegion: 'us', dateFormat: 'auto' },
    } as unknown as ReturnType<typeof useSettings>);
    useMoveToLibrary.mockReturnValue({
      mutateAsync: vi.fn().mockResolvedValue(undefined),
      isPending: false,
      error: null,
    } as unknown as ReturnType<typeof useMoveToLibrary>);
    useAllPlatforms.mockReturnValue({
      data: [],
    } as unknown as ReturnType<typeof useAllPlatforms>);
  });

  it.each(['historical', 'imported', 'restored', 'new', 'edited'])(
    'filters %s notes at the DOM boundary without mutating API data',
    async (label) => {
      const { useUserGame } = vi.mocked(await import('@/hooks'));
      const raw =
        '<p id="fixture" onclick=""><strong>' +
        label +
        '</strong><img src="/fixture"><a href="data:,fixture">text</a></p>';
      const game = Object.freeze({ ...mockGame, personal_notes: raw });
      useUserGame.mockReturnValue({
        data: game,
        isLoading: false,
        error: null,
      } as unknown as ReturnType<typeof useUserGame>);
      const { GameDetailPage } = await import('./$id.index');
      render(<GameDetailPage />);
      const text = screen.getByText(label, { selector: 'strong' });
      expect(text.closest('p')).not.toHaveAttribute('id');
      expect(text.closest('p')).not.toHaveAttribute('onclick');
      expect(text.closest('p')?.querySelector('img,[href]')).toBeNull();
      expect(game.personal_notes).toBe(raw);
      expect(restorePlaytime).not.toHaveBeenCalled();
    },
  );

  it('restores a zero override on the selected platform and displays the reloaded automatic value', async () => {
    const user = userEvent.setup();
    const { useUserGame } = vi.mocked(await import('@/hooks'));
    const observed = { observed_hours: 36, observed_at: '2026-10-29T12:00:00Z' };
    const platform = {
      id: 'steam-platform',
      platform: 'pc-windows',
      storefront: 'steam',
      hours_played: 0,
      playtime: { ...observed, manual_hours: 0 },
    };
    const setGame = (
      row:
        | typeof platform
        | (Omit<typeof platform, 'playtime'> & {
            playtime: typeof observed & { manual_hours: null };
          }),
    ) =>
      useUserGame.mockReturnValue({
        data: { ...mockGame, platforms: [row] },
        isLoading: false,
        error: null,
      } as unknown as ReturnType<typeof useUserGame>);
    const { GameDetailPage } = await import('./$id.index');
    setGame(platform);
    const { rerender } = render(<GameDetailPage />);

    expect(screen.getByText('Manual', { exact: true })).toBeVisible();
    expect(screen.getByText('36 h')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Use Steam playtime' }));
    expect(restorePlaytime).toHaveBeenCalledWith(
      {
        userGameId: 'game-123',
        platformAssociationId: 'steam-platform',
        data: { clearHoursOverride: true },
      },
      expect.any(Object),
    );

    setGame({ ...platform, hours_played: 36, playtime: { ...observed, manual_hours: null } });
    rerender(<GameDetailPage />);
    expect(screen.queryByText('Manual playtime')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Use Steam playtime' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Edit playtime' }));
    const input = screen.getByRole('spinbutton', { name: 'Manual hours' });
    await user.clear(input);
    expect(screen.getByRole('button', { name: 'Save playtime' })).toBeDisabled();
    await user.type(input, '0');
    await user.click(screen.getByRole('button', { name: 'Save playtime' }));
    expect(restorePlaytime).toHaveBeenCalledWith(
      { userGameId: 'game-123', platformAssociationId: 'steam-platform', data: { hoursPlayed: 0 } },
      expect.any(Object),
    );
  });

  it('navigates to the stored referrer (with filters) when Back is clicked', async () => {
    const user = userEvent.setup();
    sessionStorage.setItem(
      'game_return',
      JSON.stringify({ to: '/games', label: 'Games', search: { q: 'foo', status: 'completed' } }),
    );

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /back to games/i }));

    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/games',
      search: { q: 'foo', status: 'completed' },
    });
  });

  it('reflects the referrer label and target (Library Health)', async () => {
    const user = userEvent.setup();
    sessionStorage.setItem(
      'game_return',
      JSON.stringify({ to: '/library-health', label: 'Library Health' }),
    );

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /back to library health/i }));

    expect(mockNavigate).toHaveBeenCalledWith({ to: '/library-health' });
  });

  it('navigates to bare /games when no referrer is stored', async () => {
    const user = userEvent.setup();
    // sessionStorage is empty (cleared in beforeEach)

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /back to games/i }));

    expect(mockNavigate).toHaveBeenCalledWith({ to: '/games' });
  });

  it('error state Back uses the stored referrer', async () => {
    const user = userEvent.setup();
    sessionStorage.setItem(
      'game_return',
      JSON.stringify({ to: '/games', label: 'Games', search: { status: 'in_progress' } }),
    );

    const { useUserGame } = vi.mocked(await import('@/hooks'));
    useUserGame.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('Not found'),
    } as ReturnType<typeof useUserGame>);

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /back to games/i }));

    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/games',
      search: { status: 'in_progress' },
    });
  });

  it('error state Back falls back to /games when no referrer stored', async () => {
    const user = userEvent.setup();

    const { useUserGame } = vi.mocked(await import('@/hooks'));
    useUserGame.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('Not found'),
    } as ReturnType<typeof useUserGame>);

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /back to games/i }));

    expect(mockNavigate).toHaveBeenCalledWith({ to: '/games' });
  });

  it('navigates to the stored referrer after deleting a game', async () => {
    const user = userEvent.setup();
    sessionStorage.setItem(
      'game_return',
      JSON.stringify({ to: '/games', label: 'Games', search: { q: 'rpg' } }),
    );

    const mockMutateAsync = vi.fn().mockResolvedValue(undefined);
    const { useDeleteUserGame } = vi.mocked(await import('@/hooks'));
    useDeleteUserGame.mockReturnValue({
      mutateAsync: mockMutateAsync,
    } as unknown as ReturnType<typeof useDeleteUserGame>);

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    // Open the delete confirmation dialog
    await user.click(screen.getByRole('button', { name: /remove/i }));
    await waitFor(() => {
      expect(screen.getByRole('alertdialog')).toBeInTheDocument();
    });

    // Confirm deletion (trigger is now inert behind the modal)
    await user.click(screen.getByRole('button', { name: 'Remove' }));

    await waitFor(() => {
      expect(mockMutateAsync).toHaveBeenCalledWith('game-123');
    });
    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/games',
      search: { q: 'rpg' },
    });
  });

  it('restores page number without double-encoding (regression: page="2" not page="\\"2\\"")', async () => {
    const user = userEvent.setup();
    sessionStorage.setItem(
      'game_return',
      JSON.stringify({ to: '/games', label: 'Games', search: { page: '2', status: 'completed' } }),
    );

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /back to games/i }));

    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/games',
      search: { page: '2', status: 'completed' },
    });
  });

  it('navigates to bare /games after deleting when no return URL stored', async () => {
    const user = userEvent.setup();

    const mockMutateAsync = vi.fn().mockResolvedValue(undefined);
    const { useDeleteUserGame } = vi.mocked(await import('@/hooks'));
    useDeleteUserGame.mockReturnValue({
      mutateAsync: mockMutateAsync,
    } as unknown as ReturnType<typeof useDeleteUserGame>);

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    await user.click(screen.getByRole('button', { name: /remove/i }));
    await waitFor(() => {
      expect(screen.getByRole('alertdialog')).toBeInTheDocument();
    });
    await user.click(screen.getByRole('button', { name: 'Remove' }));

    await waitFor(() => {
      expect(mockMutateAsync).toHaveBeenCalled();
    });
    expect(mockNavigate).toHaveBeenCalledWith({ to: '/games' });
  });
});

describe('GameDetailPage — IGDB rating display', () => {
  beforeEach(async () => {
    vi.clearAllMocks();
    sessionStorage.clear();

    vi.spyOn(Route, 'useParams').mockReturnValue({ id: 'game-123' });

    const { useDeleteUserGame, useSettings, useMoveToLibrary, useAllPlatforms } = vi.mocked(
      await import('@/hooks'),
    );
    useDeleteUserGame.mockReturnValue({
      mutateAsync: vi.fn().mockResolvedValue(undefined),
    } as unknown as ReturnType<typeof useDeleteUserGame>);
    useSettings.mockReturnValue({
      data: { dealRegion: 'us', dateFormat: 'auto' },
    } as unknown as ReturnType<typeof useSettings>);
    useMoveToLibrary.mockReturnValue({
      mutateAsync: vi.fn().mockResolvedValue(undefined),
      isPending: false,
      error: null,
    } as unknown as ReturnType<typeof useMoveToLibrary>);
    useAllPlatforms.mockReturnValue({
      data: [],
    } as unknown as ReturnType<typeof useAllPlatforms>);
  });

  it('shows IGDB rating in Quick Stats bar when rating_average is present', async () => {
    const { useUserGame } = vi.mocked(await import('@/hooks'));
    useUserGame.mockReturnValue({
      data: {
        ...mockGame,
        game: { ...mockGame.game, rating_average: 85.0 },
      },
      isLoading: false,
      error: null,
    } as unknown as ReturnType<typeof useUserGame>);

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    expect(screen.getByText('8.5')).toBeInTheDocument();
    expect(screen.getByText('IGDB')).toBeInTheDocument();
  });

  it('does not show IGDB rating in Quick Stats bar when rating_average is null', async () => {
    const { useUserGame } = vi.mocked(await import('@/hooks'));
    useUserGame.mockReturnValue({
      data: {
        ...mockGame,
        game: { ...mockGame.game, rating_average: null },
      },
      isLoading: false,
      error: null,
    } as unknown as ReturnType<typeof useUserGame>);

    const { GameDetailPage } = await import('./$id.index');
    render(<GameDetailPage />);

    expect(screen.queryByText('IGDB')).not.toBeInTheDocument();
  });
});
