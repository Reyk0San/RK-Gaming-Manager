import { beforeEach, describe, expect, it, vi } from 'vitest';
import userEvent from '@testing-library/user-event';
import { render, screen } from '@/test/test-utils';
import { PlayStatus, type UserGame, type UserGameId, type UserGamePlatform } from '@/types';
import { XboxStatusSuggestion } from './xbox-status-suggestion';
import { xboxProgressReason } from '@/lib/play-status';

const mutate = vi.hoisted(() => vi.fn());
vi.mock('@/hooks', () => ({ useUpdateUserGame: () => ({ mutate, isPending: false }) }));

const grounded = {
  id: 'grounded' as UserGameId,
  play_status: PlayStatus.NOT_STARTED,
  updated_at: '2026-12-13T10:00:00Z',
  platforms: [
    {
      storefront: 'microsoft-store',
      external_game_id: 'grounded-series',
      hours_played: 61,
      playtime: { manual_hours: null, observed_hours: 61, observed_at: '2026-12-13T09:00:00Z' },
    } as UserGamePlatform,
  ],
};

describe('Xbox progress suggestions', () => {
  beforeEach(() => {
    sessionStorage.clear();
    mutate.mockClear();
  });

  it('requires an observed positive measurement and preserves existing statuses', () => {
    const [platform] = grounded.platforms;
    expect(xboxProgressReason(grounded)).toMatch(/recorded playtime/);
    expect(xboxProgressReason({ ...grounded, play_status: PlayStatus.SHELVED })).toBeNull();

    for (const observed of [null, 0]) {
      const fixture = {
        ...platform,
        playtime: {
          manual_hours: 61,
          observed_hours: observed,
          observed_at: null,
        },
      };
      expect(xboxProgressReason({ ...grounded, platforms: [fixture] })).toBeNull();
    }
    const complete = {
      ...platform,
      playtime: undefined,
      achievement_progress: {
        manual_unlocked: 0,
        manual_total: null,
        observed_unlocked: 45,
        observed_total: 45,
        observed_at: '2026-12-13T09:00:00Z',
        manual_updated_at: null,
      },
    };
    expect(xboxProgressReason({ ...grounded, platforms: [complete] })).toMatch(
      /unlocked achievements/,
    );
  });

  it('applies In Progress only on acceptance and sends the version that was shown', async () => {
    const user = userEvent.setup();
    render(
      <XboxStatusSuggestion game={grounded as UserGame} reason="Xbox Network recorded playtime." />,
    );
    expect(mutate).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Set In Progress' }));
    expect(mutate).toHaveBeenCalledWith(
      {
        id: grounded.id,
        data: { playStatus: PlayStatus.IN_PROGRESS, ifUpdatedAt: grounded.updated_at },
      },
      expect.objectContaining({ onError: expect.any(Function) }),
    );
  });

  it('remembers ignore for this game in the current tab without a write', async () => {
    const user = userEvent.setup();
    const props = { game: grounded as UserGame, reason: 'Xbox Network recorded playtime.' };
    const view = render(<XboxStatusSuggestion {...props} />);
    await user.click(screen.getByRole('button', { name: 'Ignore suggestion' }));
    expect(screen.queryByRole('complementary', { name: 'Progress suggestion' })).toBeNull();
    view.unmount();
    render(<XboxStatusSuggestion {...props} />);
    expect(screen.queryByRole('button', { name: 'Set In Progress' })).toBeNull();
    expect(mutate).not.toHaveBeenCalled();
  });
});
