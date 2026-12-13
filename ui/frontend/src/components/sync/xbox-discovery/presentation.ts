import type { XboxTitle } from '@/api/xbox';

export const platformNames: Record<string, string> = {
  'xbox-one': 'Xbox One',
  'xbox-series': 'Xbox Series X|S',
  'pc-windows': 'Windows PC',
};

export const categoryNames: Record<string, string> = {
  game: 'Game',
  demo: 'Demo',
  game_preview: 'Game Preview',
  application: 'Application',
  unknown: 'Unknown category',
};

export const matchNames: Record<string, string> = {
  manual: 'Confirmed manually',
  certain: 'Confirmed',
  probable: 'Probable',
  ambiguous: 'Ambiguous',
  none: 'Unmatched',
};

export function canImport(title: XboxTitle) {
  return Boolean(
    title.matched_igdb_id &&
    ['manual', 'certain'].includes(title.match_level) &&
    !title.match_diagnostic &&
    !title.platform_conflict &&
    title.import_platforms.length &&
    (!title.collection_linked ||
      (title.collection_platform && title.import_platforms.includes(title.collection_platform))),
  );
}

const importMessages: Record<string, string> = {
  provider_platform_conflict:
    'Xbox reported conflicting platforms. Linking is unavailable for this title.',
  match_not_confirmed: 'Confirm the IGDB match before linking or importing.',
  multiple_collection_links:
    'This title is linked to multiple collection platforms. Review its links in your collection.',
  invalid_platform_metadata:
    'The IGDB platform data is invalid. Refresh the game metadata and try again.',
  missing_platform_metadata:
    'The IGDB platform data is missing. Refresh the game metadata and try again.',
  platform_linked_to_another_title:
    'The compatible collection platform is already linked to another Xbox title.',
  incompatible_platform:
    'No reported Xbox platform matches the IGDB game and its current collection link.',
};

export function importRestriction(title: XboxTitle) {
  if (canImport(title) || !title.import_diagnostic) return undefined;
  return (
    importMessages[title.import_diagnostic] ?? 'No collection platform is available for this title.'
  );
}

export const selectClass =
  'h-9 w-full min-w-0 rounded-md border bg-background px-2 text-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50';
