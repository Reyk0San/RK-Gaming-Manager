import type { UserGame } from '@/types';
import { Badge } from '@/components/ui/badge';

export function RetroBadges({ game }: { game: UserGame }) {
  if (!game.retro_sources?.length) return null;
  return (
    <div className="flex flex-wrap gap-1">
      {game.retro_sources.includes('romm') && <Badge variant="secondary">RomM</Badge>}
      {game.retro_sources.includes('retroachievements') && (
        <Badge variant="outline" title="RetroAchievements activity">
          RA activity
        </Badge>
      )}
    </div>
  );
}
