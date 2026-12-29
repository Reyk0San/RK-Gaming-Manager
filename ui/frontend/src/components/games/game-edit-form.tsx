import { useState, useMemo } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Label } from '@/components/ui/label';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { StarRating } from '@/components/ui/star-rating';
import { NotesEditor } from '@/components/ui/notes-editor';
import { PlatformSelector, type PlatformSelection } from '@/components/ui/platform-selector';
import { TagSelector } from '@/components/ui/tag-selector';
import { Skeleton } from '@/components/ui/skeleton';
import {
  useUpdateUserGame,
  useAddPlatformToUserGame,
  useRemovePlatformFromUserGame,
  useUpdatePlatformAssociation,
  useReplaceUserGameTags,
  useAllPlatforms,
  useAllTags,
  useCreateTag,
  useDateFormat,
} from '@/hooks';
import {
  formatPlaytimeTotal,
  progressSourceLabel,
  resolveImageUrl,
  summarizePlaytime,
  toDateInputValue,
} from '@/lib/game-utils';
import {
  parseAchievementDraft,
  planPlatformChanges,
  type PlatformDetailState,
} from './platform-reconcile';
import { PlatformDetailFields } from './platform-detail-fields';
import { PlatformPlaytime } from './platform-playtime';
import { PlatformAchievementCounter } from './platform-achievement-editor';
import { PlayStatus, OwnershipStatus } from '@/types';
import type { Tag, UserGame } from '@/types';
import { ArrowLeft, Save, Loader2, Heart } from 'lucide-react';

// Status options
const PLAY_STATUS_OPTIONS: { value: PlayStatus; label: string }[] = [
  { value: PlayStatus.NOT_STARTED, label: 'Not Started' },
  { value: PlayStatus.IN_PROGRESS, label: 'In Progress' },
  { value: PlayStatus.COMPLETED, label: 'Completed' },
  { value: PlayStatus.MASTERED, label: 'Mastered' },
  { value: PlayStatus.DOMINATED, label: 'Dominated' },
  { value: PlayStatus.SHELVED, label: 'Shelved' },
  { value: PlayStatus.DROPPED, label: 'Dropped' },
  { value: PlayStatus.REPLAY, label: 'Replay' },
];

export interface GameEditFormProps {
  game: UserGame;
}

type AchievementDraft = Partial<Record<'unlocked' | 'total', string | null>>;

function parseOverride(value: string | null | undefined) {
  return typeof value === 'string' ? parseAchievementDraft(value) : value;
}

export function GameEditForm({ game }: GameEditFormProps) {
  return <GameEditFields key={game.id} game={game} />;
}

function GameEditFields({ game }: GameEditFormProps) {
  const navigate = useNavigate();
  const { formatDateTime } = useDateFormat();

  // Form state
  const [playStatus, setPlayStatus] = useState<PlayStatus>(game.play_status);
  const [personalRating, setPersonalRating] = useState<number | null>(game.personal_rating ?? null);
  const [isLoved, setIsLoved] = useState(game.is_loved);
  // Undefined leaves the saved value intact, null restores automatic tracking.
  const [hoursOverrides, setHoursOverrides] = useState<Record<string, number | null | undefined>>(
    {},
  );
  const changeHoursOverride = (key: string, value: number | null | undefined) => {
    setHoursOverrides((previous) => ({ ...previous, [key]: value }));
  };
  const [achievementDrafts, setAchievementDrafts] = useState<Record<string, AchievementDraft>>({});
  const changeAchievement = (
    key: string,
    field: keyof AchievementDraft,
    value: string | null | undefined,
  ) => {
    setAchievementDrafts((previous) => ({
      ...previous,
      [key]: { ...previous[key], [field]: value },
    }));
  };
  const [platformOwnership, setPlatformOwnership] = useState<
    Record<
      string,
      {
        ownershipStatus: OwnershipStatus;
        acquiredDate: string;
      }
    >
  >(
    Object.fromEntries(
      game.platforms.map((p) => [
        p.id,
        {
          ownershipStatus: p.ownership_status,
          acquiredDate: toDateInputValue(p.acquired_date),
        },
      ]),
    ),
  );
  // Undefined omits the original note from PUT. An empty draft is an explicit deletion.
  const [noteDraft, setNoteDraft] = useState<string>();
  const [selectedTagIds, setSelectedTagIds] = useState<string[]>(game.tags?.map((t) => t.id) ?? []);
  const [createdTags, setCreatedTags] = useState<Tag[]>([]);
  const [selectedPlatforms, setSelectedPlatforms] = useState<PlatformSelection[]>(
    game.platforms
      .filter((p) => p.platform)
      .map((p) => ({
        key: p.id,
        id: p.id,
        platform: p.platform!,
        storefront: p.storefront,
      })),
  );

  // Data fetching
  const { data: platforms = [], isLoading: platformsLoading } = useAllPlatforms();
  const { data: tags = [], isLoading: tagsLoading } = useAllTags();
  // Mutations
  const updateGame = useUpdateUserGame();
  const addPlatform = useAddPlatformToUserGame();
  const removePlatform = useRemovePlatformFromUserGame();
  const updatePlatformAssoc = useUpdatePlatformAssociation();
  const replaceTags = useReplaceUserGameTags();
  const createTag = useCreateTag();

  const isSaving =
    updateGame.isPending ||
    addPlatform.isPending ||
    removePlatform.isPending ||
    updatePlatformAssoc.isPending ||
    replaceTags.isPending;

  // Selections that have a platform chosen (blank rows from "Add platform" are
  // ignored until the user picks a platform).
  const activeSelections = useMemo(
    () => selectedPlatforms.filter((s) => s.platform),
    [selectedPlatforms],
  );

  // Per-row detail state resolved for one selection: edited value, else the
  // persisted row's value, else a sensible default for a brand-new row.
  const detailFor = (s: PlatformSelection) => {
    const persisted = game.platforms.find((p) => p.id === s.id);
    const ownership = platformOwnership[s.key];
    return {
      hoursOverride: hoursOverrides[s.key],
      unlockedOverride: parseOverride(achievementDrafts[s.key]?.unlocked),
      totalOverride: parseOverride(achievementDrafts[s.key]?.total),
      hoursPlayed:
        hoursOverrides[s.key] === null
          ? (persisted?.playtime?.observed_hours ?? null)
          : (hoursOverrides[s.key] ?? persisted?.hours_played ?? null),
      ownershipStatus:
        ownership?.ownershipStatus ?? persisted?.ownership_status ?? OwnershipStatus.OWNED,
      acquiredDate: ownership?.acquiredDate ?? toDateInputValue(persisted?.acquired_date),
    };
  };

  const totalPlaytime = summarizePlaytime(
    activeSelections.map((s) => ({ id: s.id ?? s.key, hours: detailFor(s).hoursPlayed })),
  );

  const invalidAchievements = activeSelections.some((s) => {
    const draft = achievementDrafts[s.key];
    if (!draft || (draft.unlocked === undefined && draft.total === undefined)) return false;
    const { unlockedOverride, totalOverride } = detailFor(s);
    if (
      (typeof draft.unlocked === 'string' && unlockedOverride === undefined) ||
      (typeof draft.total === 'string' && totalOverride === undefined)
    )
      return true;
    const persisted = game.platforms.find((p) => p.id === s.id);
    const unlocked =
      unlockedOverride === null
        ? persisted?.achievement_progress?.observed_unlocked
        : (unlockedOverride ?? persisted?.achievements_unlocked);
    const total =
      totalOverride === null
        ? persisted?.achievement_progress?.observed_total
        : (totalOverride ?? persisted?.achievements_total);
    return unlocked != null && total != null && unlocked > total;
  });

  const allTags = useMemo(() => {
    const byId = new Map<string, Tag>();
    for (const t of tags) byId.set(t.id, t);
    for (const t of createdTags) byId.set(t.id, t);
    return [...byId.values()];
  }, [tags, createdTags]);
  const tagNameById = useMemo(() => new Map(allTags.map((t) => [t.id, t.name])), [allTags]);

  const handleSave = async () => {
    if (invalidAchievements) return;
    try {
      // 1. Update basic game properties (no longer updating hours_played or ownership - it's per platform now)
      await updateGame.mutateAsync({
        id: game.id,
        data: {
          playStatus: playStatus === game.play_status ? undefined : playStatus,
          personalRating,
          isLoved,
          ...(noteDraft !== undefined && { personalNotes: noteDraft }),
        },
      });

      // 2. Reconcile platform associations by row identity. Details are keyed by
      //    the row `key` (present on both persisted and newly-added rows).
      const details: Record<string, PlatformDetailState> = {};
      for (const s of activeSelections) {
        details[s.key] = detailFor(s);
      }

      const { adds, removes, updates } = planPlatformChanges(
        game.platforms,
        activeSelections,
        details,
      );

      for (const add of adds) {
        await addPlatform.mutateAsync({
          userGameId: game.id,
          data: {
            platform: add.platform,
            storefront: add.storefront,
            hoursPlayed: add.hoursPlayed,
            achievementsUnlocked: add.achievementsUnlocked,
            achievementsTotal: add.achievementsTotal,
            ownershipStatus: add.ownershipStatus,
            acquiredDate: add.acquiredDate,
          },
        });
      }

      for (const remove of removes) {
        await removePlatform.mutateAsync({
          userGameId: game.id,
          platformAssociationId: remove.id,
        });
      }

      for (const update of updates) {
        await updatePlatformAssoc.mutateAsync({
          userGameId: game.id,
          platformAssociationId: update.id,
          data: {
            platform: update.platform,
            storefront: update.storefront,
            hoursPlayed: update.hoursPlayed,
            clearHoursOverride: update.clearHoursOverride,
            achievementsUnlocked: update.achievementsUnlocked,
            achievementsTotal: update.achievementsTotal,
            clearAchievementsUnlockedOverride: update.clearAchievementsUnlockedOverride,
            clearAchievementsTotalOverride: update.clearAchievementsTotalOverride,
            ownershipStatus: update.ownershipStatus,
            acquiredDate: update.acquiredDate,
          },
        });
      }

      // 3. Replace the full tag set (resolved by name on the backend).
      const tagNames = selectedTagIds
        .map((id) => tagNameById.get(id))
        .filter((name): name is string => name !== undefined);
      await replaceTags.mutateAsync({ userGameId: game.id, tags: tagNames });

      toast.success('Game updated successfully');
      navigate({ to: `/games/${game.id}` });
    } catch (error) {
      console.error('Failed to update game:', error);
      toast.error('Failed to update game');
    }
  };

  const handleCreateTag = async (name: string) => {
    try {
      const created = await createTag.mutateAsync({ name });
      setCreatedTags((prev) => [...prev, created]);
      setSelectedTagIds((prev) => [...prev, created.id]);
      toast.success(`Tag "${name}" created`);
    } catch (error) {
      console.error('Failed to create tag:', error);
      toast.error('Failed to create tag');
    }
  };

  const handleCancel = () => {
    navigate({ to: `/games/${game.id}` });
  };

  const coverArtUrl = resolveImageUrl(game.game.cover_art_url);

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex items-center justify-between">
        <Button variant="outline" onClick={handleCancel}>
          <ArrowLeft className="mr-2 h-4 w-4" />
          Cancel
        </Button>
        <Button onClick={handleSave} disabled={isSaving || invalidAchievements}>
          {isSaving ? (
            <Loader2 className="mr-2 h-4 w-4 animate-spin" />
          ) : (
            <Save className="mr-2 h-4 w-4" />
          )}
          Save Changes
        </Button>
      </div>

      {/* Game Info Header */}
      <Card>
        <CardContent className="p-6">
          <div className="flex items-start gap-4">
            {/* Cover Art Thumbnail */}
            <div className="w-20 h-28 flex-shrink-0 overflow-hidden rounded-md bg-muted relative">
              {coverArtUrl ? (
                <img
                  src={coverArtUrl}
                  alt={game.game.title}
                  style={{ width: '100%', height: '100%', objectFit: 'cover' }}
                  loading="lazy"
                />
              ) : (
                <div className="h-full w-full flex items-center justify-center text-2xl">🎮</div>
              )}
            </div>
            <div>
              <h1 className="text-2xl font-bold">{game.game.title}</h1>
              {game.game.developer && (
                <p className="text-muted-foreground">{game.game.developer}</p>
              )}
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Status & Rating */}
      <Card>
        <CardHeader>
          <CardTitle>Status & Rating</CardTitle>
        </CardHeader>
        <CardContent className="space-y-6">
          <div className="grid grid-cols-1 md:grid-cols-3 gap-6">
            {/* Play Status */}
            <div className="space-y-2">
              <Label htmlFor="play-status">Play Status</Label>
              <Select value={playStatus} onValueChange={(v) => setPlayStatus(v as PlayStatus)}>
                <SelectTrigger id="play-status">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {PLAY_STATUS_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            {/* Personal Rating */}
            <div className="space-y-2">
              <Label>Personal Rating</Label>
              <StarRating value={personalRating} onChange={setPersonalRating} clearable size="lg" />
            </div>

            {/* Is Loved */}
            <div className="space-y-2">
              <Label>Favorite</Label>
              <div className="flex items-center gap-2 pt-2">
                <Checkbox
                  id="is-loved"
                  checked={isLoved}
                  onCheckedChange={(checked) => setIsLoved(checked === true)}
                />
                <label
                  htmlFor="is-loved"
                  className="text-sm font-medium leading-none peer-disabled:cursor-not-allowed peer-disabled:opacity-70 flex items-center gap-1"
                >
                  <Heart className={`h-4 w-4 ${isLoved ? 'text-red-500 fill-red-500' : ''}`} />
                  Mark as loved
                </label>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Progress */}
      <Card>
        <CardHeader>
          <CardTitle>Progress</CardTitle>
        </CardHeader>
        <CardContent>
          {/* Hours Played - now per-platform */}
          <div className="space-y-2">
            <Label>Total Hours Played</Label>
            <p className="text-sm text-muted-foreground">
              Playtime and ownership are tracked per platform below.
            </p>
            <p className="text-lg font-medium">{formatPlaytimeTotal(totalPlaytime)}</p>
          </div>
        </CardContent>
      </Card>

      {/* Platforms & Ownership */}
      <Card>
        <CardHeader>
          <CardTitle>Platforms & Ownership</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4">
          {platformsLoading ? (
            <Skeleton className="h-10 w-full" />
          ) : (
            <>
              <PlatformSelector
                selectedPlatforms={selectedPlatforms}
                availablePlatforms={platforms}
                onChange={setSelectedPlatforms}
              />

              {/* Per-platform details — one card per selected row (incl. unsaved adds) */}
              {activeSelections.length > 0 && (
                <div className="space-y-4 pt-4 border-t">
                  {activeSelections.map((s) => {
                    const persisted = game.platforms.find((p) => p.id === s.id);
                    const platform = platforms.find((pp) => pp.name === s.platform);
                    const storefront = platform?.storefronts?.find(
                      (sf) => sf.name === s.storefront,
                    );
                    const label = platform
                      ? storefront
                        ? `${platform.display_name} / ${storefront.display_name}`
                        : platform.display_name
                      : s.platform;
                    const detail = detailFor(s);
                    const achievementProgress = persisted?.achievement_progress;
                    const source =
                      progressSourceLabel({
                        storefront: s.storefront,
                        storefront_details: storefront,
                      }) ?? 'Automatic observation';

                    return (
                      <PlatformDetailFields
                        key={s.key}
                        label={label}
                        value={{
                          ...detail,
                          hoursPlayed:
                            detail.hoursOverride === null
                              ? undefined
                              : (detail.hoursOverride ??
                                persisted?.playtime?.manual_hours ??
                                undefined),
                        }}
                        disabled={isSaving}
                        onHoursChange={(hours) => changeHoursOverride(s.key, hours)}
                        onChange={(next) => {
                          setPlatformOwnership((prev) => ({
                            ...prev,
                            [s.key]: {
                              ownershipStatus: next.ownershipStatus,
                              acquiredDate: next.acquiredDate,
                            },
                          }));
                        }}
                      >
                        {persisted && (
                          <PlatformPlaytime
                            platform={{
                              ...persisted,
                              hours_played: detail.hoursPlayed,
                              playtime: {
                                ...persisted.playtime,
                                manual_hours:
                                  detail.hoursOverride === undefined
                                    ? (persisted.playtime?.manual_hours ?? null)
                                    : detail.hoursOverride,
                                observed_hours: persisted.playtime?.observed_hours ?? null,
                                observed_at: persisted.playtime?.observed_at ?? null,
                              },
                            }}
                            onRestore={() => changeHoursOverride(s.key, null)}
                            formatDateTime={formatDateTime}
                            disabled={isSaving}
                          />
                        )}
                        <fieldset className="mt-4 min-w-0 space-y-3">
                          <legend className="text-sm font-medium">Achievement counters</legend>
                          <div className="grid gap-3 md:grid-cols-2">
                            <PlatformAchievementCounter
                              label="Unlocked achievements"
                              source={source}
                              manual={achievementProgress?.manual_unlocked}
                              effective={persisted?.achievements_unlocked}
                              observed={achievementProgress?.observed_unlocked}
                              draft={achievementDrafts[s.key]?.unlocked}
                              disabled={isSaving}
                              onChange={(value) => changeAchievement(s.key, 'unlocked', value)}
                            />
                            <PlatformAchievementCounter
                              label="Total achievements"
                              source={source}
                              manual={achievementProgress?.manual_total}
                              effective={persisted?.achievements_total}
                              observed={achievementProgress?.observed_total}
                              draft={achievementDrafts[s.key]?.total}
                              disabled={isSaving}
                              onChange={(value) => changeAchievement(s.key, 'total', value)}
                            />
                          </div>
                        </fieldset>
                      </PlatformDetailFields>
                    );
                  })}
                </div>
              )}
            </>
          )}
        </CardContent>
      </Card>

      {/* Tags */}
      <Card>
        <CardHeader>
          <CardTitle>Tags</CardTitle>
        </CardHeader>
        <CardContent>
          {tagsLoading ? (
            <Skeleton className="h-10 w-full" />
          ) : (
            <TagSelector
              selectedTagIds={selectedTagIds}
              availableTags={allTags}
              onChange={setSelectedTagIds}
              onCreateTag={handleCreateTag}
              allowCreate
              placeholder="Select tags..."
            />
          )}
        </CardContent>
      </Card>

      {/* Personal Notes */}
      <Card>
        <CardHeader>
          <CardTitle>Personal Notes</CardTitle>
        </CardHeader>
        <CardContent>
          <NotesEditor
            value={noteDraft ?? game.personal_notes ?? ''}
            onChange={(html, changed) => setNoteDraft(changed ? html : undefined)}
            placeholder="Add your personal notes about this game..."
          />
        </CardContent>
      </Card>

      {/* Bottom Actions */}
      {invalidAchievements && (
        <p role="alert" className="text-sm text-destructive">
          Enter non-negative whole achievement counts and keep unlocked achievements within the
          effective total.
        </p>
      )}
      <div className="flex items-center justify-end gap-4">
        <Button variant="outline" onClick={handleCancel}>
          Cancel
        </Button>
        <Button onClick={handleSave} disabled={isSaving || invalidAchievements}>
          {isSaving ? (
            <Loader2 className="mr-2 h-4 w-4 animate-spin" />
          ) : (
            <Save className="mr-2 h-4 w-4" />
          )}
          Save Changes
        </Button>
      </div>
    </div>
  );
}
