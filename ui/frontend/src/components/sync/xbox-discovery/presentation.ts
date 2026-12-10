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

export const selectClass =
  'h-9 w-full min-w-0 rounded-md border bg-background px-2 text-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50';
