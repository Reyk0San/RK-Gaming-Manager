import { useState } from 'react';
import { Check, Lock, Trophy } from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import type { Achievement } from './types';

const categoryColors: Record<string, string> = {
  bronze: 'text-orange-800 dark:text-orange-300',
  silver: 'text-slate-600 dark:text-slate-300',
  gold: 'text-yellow-700 dark:text-yellow-300',
  platinum: 'text-indigo-700 dark:text-indigo-300',
};

function AchievementIcon({
  url,
  unlocked,
  category,
}: {
  url?: string;
  unlocked: boolean;
  category?: string;
}) {
  const [failed, setFailed] = useState(false);

  return (
    <div className="relative grid size-11 shrink-0 place-items-center overflow-hidden rounded-md border bg-muted sm:size-12">
      {url && !failed ? (
        <img
          src={url}
          alt=""
          className={cn('size-full object-cover', !unlocked && 'grayscale')}
          width={48}
          height={48}
          loading="lazy"
          referrerPolicy="no-referrer"
          onError={() => setFailed(true)}
        />
      ) : (
        <Trophy
          aria-hidden="true"
          className={cn('size-5 text-muted-foreground', category && categoryColors[category])}
        />
      )}
    </div>
  );
}

interface AchievementEntryProps {
  achievement: Achievement;
  layout: 'grid' | 'list';
  formatDate: (date: string) => string;
}

export function AchievementEntry({ achievement, layout, formatDate }: AchievementEntryProps) {
  const {
    title,
    description,
    iconUrl,
    unlocked,
    unlockedAt,
    category,
    group,
    globalRate,
    secret,
    gamerscore,
    rarityCategory,
  } = achievement;
  return (
    <li
      className={cn(
        'flex min-w-0 items-start gap-3 p-3',
        layout === 'grid' && 'rounded-lg border',
        unlocked && layout === 'grid' && 'border-primary/30 bg-primary/5',
        !unlocked && layout === 'grid' && 'bg-muted/25',
      )}
    >
      <AchievementIcon key={iconUrl} url={iconUrl} unlocked={unlocked} category={category} />
      <div
        className={cn(
          'min-w-0 flex-1 space-y-1',
          layout === 'list' && 'sm:flex sm:items-start sm:justify-between sm:gap-4 sm:space-y-0',
        )}
      >
        <div className="min-w-0">
          <h3 className="text-sm font-semibold [overflow-wrap:anywhere]">
            {title || achievement.id}
          </h3>
          {(category ||
            group ||
            globalRate != null ||
            secret ||
            gamerscore != null ||
            rarityCategory) && (
            <p className="mt-1 flex flex-wrap gap-x-2 text-xs text-muted-foreground">
              {category && (
                <span className={cn('capitalize font-medium', categoryColors[category])}>
                  <Trophy aria-hidden="true" className="mr-1 inline size-3" />
                  {category}
                </span>
              )}
              {group && <span>{group}</span>}
              {gamerscore != null && <span>{gamerscore.toLocaleString()} G</span>}
              {secret && <span>Secret</span>}
              {rarityCategory && <span className="capitalize">{rarityCategory}</span>}
              {globalRate != null && <span>{globalRate}% worldwide</span>}
            </p>
          )}
          {description && (
            <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
              {description}
            </p>
          )}
        </div>
        <div
          className={cn(
            'flex flex-wrap items-center gap-x-2 gap-y-1',
            layout === 'list' && 'sm:shrink-0 sm:justify-end',
          )}
        >
          <Badge
            variant="outline"
            className={cn(
              'gap-1 px-2 font-medium',
              unlocked
                ? 'border-primary/25 bg-primary/10 text-foreground'
                : 'border-transparent bg-muted text-muted-foreground',
            )}
          >
            {unlocked ? (
              <Check aria-hidden="true" className="size-3" />
            ) : (
              <Lock aria-hidden="true" className="size-3" />
            )}
            {unlocked ? 'Unlocked' : 'Locked'}
          </Badge>
          {unlocked && unlockedAt && (
            <time className="text-xs text-muted-foreground" dateTime={unlockedAt}>
              {formatDate(unlockedAt)}
            </time>
          )}
        </div>
      </div>
    </li>
  );
}
