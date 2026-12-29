import type { Editor } from '@tiptap/react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor, within } from '@/test/test-utils';
import userEvent from '@testing-library/user-event';
import { GameEditForm } from './game-edit-form';
import { PlayStatus, OwnershipStatus } from '@/types';
import type { UserGame, GameId, UserGameId } from '@/types';

// Mock @tanstack/react-router navigation
const mockNavigate = vi.fn();

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>();
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    useParams: () => ({}),
    useSearch: () => ({}),
    useRouterState: vi.fn((opts?: { select?: (s: unknown) => unknown }) => {
      const state = { location: { pathname: '/', search: '', hash: '' } };
      return opts?.select ? opts.select(state) : state;
    }),
  };
});

// Mock sonner toast
vi.mock('sonner', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

// Stable, resettable spies + controllable platform data
const hooks = vi.hoisted(() => ({
  updateGame: vi.fn(),
  addPlatform: vi.fn(),
  removePlatform: vi.fn(),
  updatePlatform: vi.fn(),
  replaceTags: vi.fn(),
  createTag: vi.fn(),
}));

const state = vi.hoisted(() => ({
  platforms: [] as unknown[],
  tags: [] as { id: string; name: string; color: string }[],
}));

vi.mock('@/hooks', () => ({
  useUpdateUserGame: () => ({ mutateAsync: hooks.updateGame }),
  useAddPlatformToUserGame: () => ({ mutateAsync: hooks.addPlatform }),
  useRemovePlatformFromUserGame: () => ({ mutateAsync: hooks.removePlatform }),
  useUpdatePlatformAssociation: () => ({ mutateAsync: hooks.updatePlatform }),
  useReplaceUserGameTags: () => ({ mutateAsync: hooks.replaceTags, isPending: false }),
  useAllPlatforms: () => ({ data: state.platforms, isLoading: false }),
  useAllTags: () => ({ data: state.tags, isLoading: false }),
  useCreateTag: () => ({ mutateAsync: hooks.createTag }),
  useDateFormat: () => ({ formatDateTime: (value: string) => value }),
}));

const mockGame: UserGame = {
  id: 'f47ac10b-58cc-4372-a567-0e02b2c3d479' as UserGameId,
  game: {
    id: 123 as GameId,
    title: 'Test Game',
    description: 'A test game description',
    genre: 'RPG',
    developer: 'Test Developer',
    publisher: 'Test Publisher',
    release_date: '2024-01-01',
    cover_art_url: '/covers/test.jpg',
    rating_average: 4.5,
    rating_count: 100,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
  },
  personal_rating: 4,
  is_loved: false,
  is_wishlisted: false,
  play_status: PlayStatus.IN_PROGRESS,
  hours_played: 10,
  personal_notes: '<p>Some notes</p>',
  platforms: [
    {
      id: 'ugp-1',
      platform: 'pc',
      storefront: 'steam',
      platform_details: {
        name: 'pc',
        display_name: 'PC',
        is_active: true,
        source: 'system',
        created_at: '2024-01-01T00:00:00Z',
        updated_at: '2024-01-01T00:00:00Z',
      },
      storefront_details: {
        name: 'steam',
        display_name: 'Steam',
        is_active: true,
        source: 'system',
        created_at: '2024-01-01T00:00:00Z',
        updated_at: '2024-01-01T00:00:00Z',
      },
      is_available: true,
      hours_played: 10,
      ownership_status: OwnershipStatus.OWNED,
      // RFC3339 — the actual format the API returns for a DATE column. The edit
      // form must normalize this to YYYY-MM-DD for the date input (#849).
      acquired_date: '2024-01-15T00:00:00Z',
      created_at: '2024-01-01T00:00:00Z',
    },
  ],
  tags: [
    {
      id: 'tag-1',
      user_id: 'test-user-id',
      name: 'RPG',
      color: '#FF5733',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    },
  ],
  created_at: '2024-01-01T00:00:00Z',
  updated_at: '2024-01-01T00:00:00Z',
};

const mockPlatformsData = [
  {
    name: 'pc',
    display_name: 'PC',
    is_active: true,
    source: 'official',
    default_storefront: 'steam',
    storefronts: [
      {
        name: 'steam',
        display_name: 'Steam',
        is_active: true,
        source: 'official',
        created_at: '2024-01-01T00:00:00Z',
        updated_at: '2024-01-01T00:00:00Z',
      },
    ],
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
  },
];

describe('GameEditForm', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockNavigate.mockReset();
    Object.values(hooks).forEach((fn) => fn.mockResolvedValue({}));
    state.platforms = [];
    state.tags = [];
  });

  const historical = {
    ...mockGame,
    personal_notes: '<p id="old"><strong>Legacy</strong><img src="/fixture"></p>',
  };
  async function editorFor(container: HTMLElement) {
    await waitFor(() => expect(container.querySelector('.ProseMirror')).toBeInTheDocument());
    return container.querySelector<HTMLElement & { editor: Editor }>('.ProseMirror')!.editor;
  }

  it('omits historical notes when only another field changes', async () => {
    const user = userEvent.setup();
    const { container } = render(<GameEditForm game={historical} />);
    await screen.findByText('Legacy');
    expect(container.querySelector('.ProseMirror img, #old')).toBeNull();
    expect(hooks.updateGame).not.toHaveBeenCalled();
    await user.click(screen.getByRole('checkbox', { name: /mark as loved/i }));
    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);
    expect(hooks.updateGame.mock.calls[0][0].data).toMatchObject({ isLoved: true });
    expect(hooks.updateGame.mock.calls[0][0].data).not.toHaveProperty('personalNotes');
    expect(historical.personal_notes).toContain('<img');
  });

  it.each(['create', 'edit', 'delete', 'undo', 'redo'])(
    'only sends intended changes on %s',
    async (mode) => {
      const user = userEvent.setup();
      const { container } = render(
        <GameEditForm
          game={mode === 'create' ? { ...mockGame, personal_notes: undefined } : historical}
        />,
      );
      const editor = await editorFor(container);
      act(() => {
        if (mode === 'delete') editor.commands.clearContent();
        else editor.commands.insertContent('<em>Edited</em>');
      });
      if (mode === 'undo' || mode === 'redo') {
        act(() => {
          editor.commands.undo();
        });
        expect(editor.getText()).toBe('Legacy');
      }
      if (mode === 'redo') {
        act(() => {
          editor.commands.redo();
        });
        expect(editor.getText()).toContain('Edited');
      }
      await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);
      const data = hooks.updateGame.mock.calls[0][0].data;
      if (mode === 'undo') expect(data).not.toHaveProperty('personalNotes');
      else if (mode === 'delete') expect(data.personalNotes).toBe('');
      else {
        expect(data.personalNotes).toContain('<em>Edited</em>');
        expect(data.personalNotes).not.toContain('<img');
        if (mode === 'edit') expect(data.personalNotes).toContain('Legacy');
      }
    },
  );

  it('discards cancelled drafts and isolates selection changes', async () => {
    const user = userEvent.setup();
    const { container, unmount } = render(<GameEditForm game={historical} />);
    const editor = await editorFor(container);
    act(() => {
      editor.commands.insertContent('Draft');
    });
    await user.click(screen.getAllByRole('button', { name: /cancel/i })[0]);
    unmount();
    expect(hooks.updateGame).not.toHaveBeenCalled();
    const reopened = render(<GameEditForm game={historical} />);
    await screen.findByText('Legacy');
    expect(reopened.container.querySelector('.ProseMirror')).not.toHaveTextContent('Draft');
    const next = await editorFor(reopened.container);
    act(() => {
      next.commands.insertContent('Draft');
    });
    reopened.rerender(
      <GameEditForm
        game={{ ...mockGame, id: 'second' as UserGameId, personal_notes: '<p>Second</p>' }}
      />,
    );
    await screen.findByText('Second');
    expect(reopened.container.querySelector('.ProseMirror')).not.toHaveTextContent('Draft');
    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);
    expect(hooks.updateGame.mock.calls[0][0].data).not.toHaveProperty('personalNotes');
  });

  it('renders the form with game title', async () => {
    render(<GameEditForm game={mockGame} />);

    expect(screen.getByText('Test Game')).toBeInTheDocument();
    expect(screen.getByText('Test Developer')).toBeInTheDocument();
  });

  it('renders status dropdowns with current values', async () => {
    render(<GameEditForm game={mockGame} />);

    // Check play status is shown
    expect(screen.getByText('In Progress')).toBeInTheDocument();

    // Check ownership status is shown per platform (in Platforms section)
    expect(screen.getByText('Owned')).toBeInTheDocument();
  });

  it('renders hours played summary', () => {
    render(<GameEditForm game={mockGame} />);

    // Hours played is now shown as aggregate total, not as an editable input
    // The per-platform playtime inputs are in the Platforms section
    expect(
      within(screen.getByText('Total Hours Played').parentElement!).getByText('10 h'),
    ).toBeInTheDocument();
  });

  it('renders acquired date input per platform with current value', () => {
    const { container } = render(<GameEditForm game={mockGame} />);

    // Acquired date is now per platform, find the date input in the platform section
    // The label isn't connected with htmlFor, so find via input type
    const dateInput = container.querySelector('input[type="date"]');
    expect(dateInput).toHaveValue('2024-01-15');
  });

  it('renders cancel button that navigates back', async () => {
    const user = userEvent.setup();
    render(<GameEditForm game={mockGame} />);

    const cancelButtons = screen.getAllByRole('button', { name: /cancel/i });
    await user.click(cancelButtons[0]);

    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/games/f47ac10b-58cc-4372-a567-0e02b2c3d479',
    });
  });

  it('toggles is loved checkbox', async () => {
    const user = userEvent.setup();
    render(<GameEditForm game={mockGame} />);

    const checkbox = screen.getByRole('checkbox', { name: /mark as loved/i });
    expect(checkbox).not.toBeChecked();

    await user.click(checkbox);
    expect(checkbox).toBeChecked();
  });

  it('deletes only the clicked duplicate row id on save (#846)', async () => {
    const user = userEvent.setup();
    state.platforms = mockPlatformsData; // PC available with a Steam storefront

    // A game with TWO PC rows: ugp-1 (Steam) and ugp-2 (no storefront).
    const twoRowGame: UserGame = {
      ...mockGame,
      platforms: [
        mockGame.platforms[0], // ugp-1, pc, steam
        {
          id: 'ugp-2',
          platform: 'pc',
          storefront: undefined,
          platform_details: mockGame.platforms[0].platform_details,
          is_available: true,
          hours_played: 0,
          ownership_status: OwnershipStatus.OWNED,
          created_at: '2024-01-01T00:00:00Z',
        },
      ],
    };

    render(<GameEditForm game={twoRowGame} />);

    // Two remove buttons exist, disambiguated by storefront in their accessible name.
    expect(screen.getByRole('button', { name: 'Remove PC / Steam' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Remove PC' })); // the no-storefront row (ugp-2)
    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);

    await waitFor(() =>
      expect(hooks.removePlatform).toHaveBeenCalledWith({
        userGameId: twoRowGame.id,
        platformAssociationId: 'ugp-2',
      }),
    );
    // The Steam row must NOT be deleted.
    expect(hooks.removePlatform).not.toHaveBeenCalledWith({
      userGameId: twoRowGame.id,
      platformAssociationId: 'ugp-1',
    });
    expect(hooks.addPlatform).not.toHaveBeenCalled();
  });

  it('adds a second copy of a platform with default ownership/hours on save (#848)', async () => {
    const user = userEvent.setup();
    state.platforms = mockPlatformsData; // PC available (Steam storefront)

    // mockGame already holds PC + Steam (ugp-1); add a second PC copy.
    render(<GameEditForm game={mockGame} />);

    await user.click(screen.getByRole('button', { name: /add platform/i }));
    await user.click(screen.getByRole('combobox', { name: /select platform/i }));
    await user.click(screen.getByRole('option', { name: /^PC$/ }));
    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);

    // The only free slot for a second PC copy is "No storefront".
    await waitFor(() =>
      expect(hooks.addPlatform).toHaveBeenCalledWith({
        userGameId: mockGame.id,
        data: {
          platform: 'pc',
          storefront: undefined,
          hoursPlayed: undefined,
          ownershipStatus: OwnershipStatus.OWNED,
          acquiredDate: undefined,
        },
      }),
    );
    // The existing Steam row is untouched.
    expect(hooks.removePlatform).not.toHaveBeenCalled();
  });

  it('previews restoring Steam playtime and saves only the clear action for hours', async () => {
    const user = userEvent.setup();
    const game = {
      ...mockGame,
      platforms: [
        {
          ...mockGame.platforms[0],
          hours_played: 40,
          playtime: { manual_hours: 40, observed_hours: 36, observed_at: '2026-10-29T12:00:00Z' },
        },
      ],
    };
    render(<GameEditForm game={game} />);

    expect(screen.getByText('Manual', { exact: true })).toBeVisible();
    expect(
      within(screen.getByText('Steam playtime').parentElement!).getByText('36 h'),
    ).toBeVisible();
    expect(screen.getByText('Last playtime observation')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Use Steam playtime' }));
    expect(
      within(screen.getByText('Effective playtime').parentElement!).getByText('36 h'),
    ).toBeVisible();
    expect(screen.getByRole('spinbutton', { name: /hours played on/i })).toHaveValue(null);
    expect(hooks.updatePlatform).not.toHaveBeenCalled();
    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);
    await waitFor(() =>
      expect(hooks.updatePlatform).toHaveBeenCalledWith(
        expect.objectContaining({
          platformAssociationId: 'ugp-1',
          data: expect.objectContaining({ clearHoursOverride: true, hoursPlayed: undefined }),
        }),
      ),
    );
  });

  it.each(['steam', 'playstation-store', 'microsoft-store'])(
    'saves an explicit zero for %s',
    async (storefront) => {
      const user = userEvent.setup();
      const game = {
        ...mockGame,
        platforms: [
          {
            ...mockGame.platforms[0],
            storefront,
            hours_played: 36,
            playtime: { manual_hours: null, observed_hours: 36, observed_at: null },
          },
        ],
      };
      render(<GameEditForm game={game} />);

      expect(screen.queryByText('Manual playtime')).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Use Steam playtime' })).toBeNull();
      const input = screen.getByRole('spinbutton', { name: /hours played on/i });
      await user.clear(input);
      await user.type(input, '0');
      expect(
        within(screen.getByText('Manual playtime').parentElement!).getByText('0 h'),
      ).toBeVisible();
      await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);
      await waitFor(() =>
        expect(hooks.updatePlatform).toHaveBeenCalledWith(
          expect.objectContaining({
            platformAssociationId: 'ugp-1',
            data: expect.objectContaining({ hoursPlayed: 0 }),
          }),
        ),
      );
    },
  );

  it('stages independent Xbox achievement edits and rejects an inconsistent effective total', async () => {
    const user = userEvent.setup();
    const game: UserGame = {
      ...mockGame,
      platforms: [
        {
          ...mockGame.platforms[0],
          storefront: 'microsoft-store',
          external_game_id: 'back-4-blood',
          hours_played: 18.62,
          achievements_unlocked: 15,
          achievements_total: 93,
          achievement_progress: {
            manual_unlocked: null,
            manual_total: 93,
            observed_unlocked: 15,
            observed_total: 100,
            observed_at: '2026-10-29T12:00:00Z',
            manual_updated_at: null,
          },
        },
      ],
    };
    render(<GameEditForm game={game} />);
    const unlocked = screen.getByRole('spinbutton', { name: 'Unlocked achievements override' });
    const save = screen.getAllByRole('button', { name: /save changes/i })[0];
    expect(screen.getAllByText('18 h 37 min')).not.toHaveLength(0);
    await user.type(unlocked, '1.5');
    expect(unlocked).toHaveAttribute('aria-invalid', 'true');
    expect(save).toBeDisabled();
    await user.clear(unlocked);
    await user.type(unlocked, '94');
    expect(save).toBeDisabled();
    await user.clear(unlocked);
    await user.type(unlocked, '0');
    await user.click(
      screen.getByRole('button', { name: 'Restore automatic value for total achievements' }),
    );
    expect(save).toBeEnabled();
    await user.click(save);
    await waitFor(() =>
      expect(hooks.updatePlatform).toHaveBeenCalledWith(
        expect.objectContaining({
          platformAssociationId: 'ugp-1',
          data: expect.objectContaining({
            achievementsUnlocked: 0,
            achievementsTotal: undefined,
            clearAchievementsUnlockedOverride: undefined,
            clearAchievementsTotalOverride: true,
          }),
        }),
      ),
    );
  });

  it('saves the selected tags as names via replace-set on save (#1054)', async () => {
    const user = userEvent.setup();
    state.tags = [{ id: 'tag-1', name: 'RPG', color: '#FF5733' }];
    render(<GameEditForm game={mockGame} />);

    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);

    await waitFor(() => {
      expect(hooks.replaceTags).toHaveBeenCalledWith({
        userGameId: mockGame.id,
        tags: ['RPG'],
      });
    });
  });

  it('preserves inline-created tag name on save without server refetch (#1054)', async () => {
    // Regression: before the fix, a tag created inline (via handleCreateTag) was
    // added to selectedTagIds but NOT to tagNameById (which was derived only from
    // the server `tags` list). On save, tagNameById.get(created.id) returned
    // undefined and the name was filtered out, so replaceTags received [] instead
    // of ['Indie'].
    const user = userEvent.setup();

    // No pre-existing tags in the server list — simulates a fresh state where
    // 'Indie' doesn't exist yet and won't appear in allTags without the fix.
    state.tags = [];

    const createdTag: {
      id: string;
      name: string;
      color: string;
      user_id: string;
      created_at: string;
      updated_at: string;
    } = {
      id: 'tag-new',
      name: 'Indie',
      color: '#888888',
      user_id: 'u1',
      created_at: '',
      updated_at: '',
    };
    hooks.createTag.mockResolvedValue(createdTag);

    // Game with no initial tags so the only tag in the save payload comes from
    // the inline creation.
    const noTagGame: typeof mockGame = { ...mockGame, tags: [] };
    render(<GameEditForm game={noTagGame} />);

    // Open the tag selector popover.
    await user.click(screen.getByRole('combobox', { name: /select tags/i }));

    // Type the new tag name so the "Create" option appears.
    const searchInput = screen.getByPlaceholderText('Search tags...');
    await user.type(searchInput, 'Indie');

    // Click the "Create «Indie»" command item (role=option in cmdk).
    const createOption = await screen.findByRole('option', { name: /Create "Indie"/i });
    await user.click(createOption);

    // Wait for createTag to have been called (handleCreateTag is async).
    await waitFor(() => expect(hooks.createTag).toHaveBeenCalledWith({ name: 'Indie' }));

    // Now save the form.
    await user.click(screen.getAllByRole('button', { name: /save changes/i })[0]);

    // The fix ensures the created tag's name is resolved via allTags (which
    // includes createdTags), so replaceTags receives ['Indie'] not [].
    await waitFor(() => {
      expect(hooks.replaceTags).toHaveBeenCalledWith({
        userGameId: noTagGame.id,
        tags: ['Indie'],
      });
    });
  });
});
