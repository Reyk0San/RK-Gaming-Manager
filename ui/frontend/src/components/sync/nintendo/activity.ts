import type { Duration, Source, Activity } from '@/api/nintendo';
import { formatHoursPlayed } from '@/lib/game-utils';
async function readFile(file: File) {
  if (!file.size) throw new Error('Empty file. Download it again or try Safari on iPhone.');
  if (file.size > 16 * 1024 * 1024) throw new Error('File exceeds 16 MiB.');
  const text = await file.text();
  if (!text.trim()) throw new Error('The file is blank.');
  return text.replace(/^\uFEFF/, '');
}

export async function readSource(main: File, daily?: File): Promise<Source> {
  const raw = await readFile(main);
  if (/\.json$/i.test(main.name)) {
    try {
      return { document: JSON.parse(raw) };
    } catch {
      throw new Error('Invalid JSON. Check the file against the activity template.');
    }
  }
  if (!/\.csv$/i.test(main.name)) throw new Error('Choose a JSON or CSV file.');
  return { games_csv: raw, daily_csv: daily ? await readFile(daily) : undefined };
}

export function durationLabel(d: Duration) {
  if (d.minutes == null) {
    if (d.precision === 'unquantified') return d.raw || 'Unquantified';
    return d.presence === 'null' ? 'Unknown (null)' : 'Not reported';
  }
  const value = formatHoursPlayed(d.minutes / 60);
  switch (d.precision) {
    case 'lower_bound':
      return 'At least ' + value;
    case 'approximate':
      return 'About ' + value;
    case 'displayed':
      return value + ' (displayed)';
    default:
      return value;
  }
}

export function sharedTotal(a: Activity) {
  return !!(
    a.continuity_group_key ||
    [a.game_platform, a.original_platform, a.played_on].some((p) => p && p !== a.reported_platform)
  );
}
