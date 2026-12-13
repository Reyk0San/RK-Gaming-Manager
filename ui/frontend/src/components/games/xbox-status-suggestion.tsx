import { useState } from 'react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { useUpdateUserGame } from '@/hooks';
import { PlayStatus, type UserGame } from '@/types';

export function XboxStatusSuggestion({ game, reason }: { game: UserGame; reason: string }) {
  const key = `xbox-status-ignored:${game.id}`;
  const [ignored, setIgnored] = useState(() => sessionStorage.getItem(key) === 'true');
  const updateGame = useUpdateUserGame();
  if (ignored) return null;

  return (
    <aside aria-label="Progress suggestion" className="space-y-2 rounded-lg border p-3 text-sm">
      <p className="font-medium">Suggest In Progress</p>
      <p className="text-muted-foreground">{reason}</p>
      <div className="flex flex-wrap gap-2">
        <Button
          variant="outline"
          className="min-h-11"
          disabled={updateGame.isPending}
          onClick={() =>
            updateGame.mutate(
              {
                id: game.id,
                data: { playStatus: PlayStatus.IN_PROGRESS, ifUpdatedAt: game.updated_at },
              },
              {
                onError: () =>
                  toast.error('Could not apply the suggestion. Reload the current game status.'),
              },
            )
          }
        >
          Set In Progress
        </Button>
        <Button
          variant="ghost"
          className="min-h-11"
          disabled={updateGame.isPending}
          onClick={() => {
            sessionStorage.setItem(key, 'true');
            setIgnored(true);
          }}
        >
          Ignore suggestion
        </Button>
      </div>
    </aside>
  );
}
