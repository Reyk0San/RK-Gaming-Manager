import { sharedTotal } from './activity';
import { useState } from 'react';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { consoles, kinds, type Result, type Choice, type Choices, type Item } from '@/api/nintendo';
import { Match, selectClass } from './match';
import { Continuity, Observations } from './observations';

function Filter({
  label,
  options,
  value,
  set,
}: {
  label: string;
  options: Record<string, string>;
  value: string;
  set: (v: string) => void;
}) {
  return (
    <label className="min-w-0 text-sm">
      {label}
      <select className={selectClass} value={value} onChange={(e) => set(e.target.value)}>
        <option value="">All</option>
        {Object.entries(options).map(([v, name]) => (
          <option key={v} value={v}>
            {name}
          </option>
        ))}
      </select>
    </label>
  );
}

export function Counts({ result }: { result: Result }) {
  return (
    <div className="flex flex-wrap gap-2" role="status">
      {Object.entries(result.counts).map(([key, count]) => (
        <Badge key={key} variant="secondary">
          {count} {key}{' '}
          {key === 'excluded'
            ? count === 1
              ? 'activity'
              : 'activities'
            : count === 1
              ? 'observation'
              : 'observations'}
        </Badge>
      ))}
    </div>
  );
}

interface Props {
  initial: Result;
  checked?: Result;
  choices: Choices;
  busy: boolean;
  change: (choices: Choices) => void;
  submit: (confirm: boolean) => void;
}

export function Review({ initial, checked, choices, busy, change, submit }: Props) {
  const [platform, setPlatform] = useState('');
  const [kind, setKind] = useState('');
  const [match, setMatch] = useState('');
  const rows = initial.activities.map((item, i) => {
    const choice: Choice = Object.hasOwn(choices, item.activity_key)
      ? choices[item.activity_key]
      : {};
    const included = choice.include ?? item.included;
    const linked = item.platform_id || choice.storefront;
    const status = linked ? 'linked' : item.igdb_id || choice.igdb_id ? 'matched' : 'unmatched';
    return { item, choice, included, status, current: checked?.activities[i] ?? item };
  });
  const visible = rows.filter(
    ({ item, status }) =>
      (!platform || item.platform === platform) &&
      (!kind || item.software_type === kind) &&
      (!match || status === match),
  );
  const selected = rows.filter((row) => row.included);
  const copies = selected.filter((row) => row.choice.storefront);
  const warnings = new Set<string>();
  function warn(item: Item) {
    if (!sharedTotal(item) && item.projection_blocked !== 'continuity') return false;
    const key = item.continuity_group_key || item.activity_key;
    if (warnings.has(key)) return false;
    warnings.add(key);
    return true;
  }
  return (
    <fieldset disabled={busy} className="min-w-0 space-y-4">
      <h2 className="text-xl font-semibold">Review · {initial.profile_key}</h2>
      <p className="text-sm text-muted-foreground">
        Games are included by default. Importing activity does not imply ownership. Filters only
        change what you see. Check the edition before confirming. Saved IGDB matches cannot be
        replaced here.
      </p>
      <div className="grid gap-3 sm:grid-cols-3">
        <Filter label="Console" value={platform} set={setPlatform} options={consoles} />
        <Filter label="Classification" value={kind} set={setKind} options={kinds} />
        <Filter
          label="Match status"
          value={match}
          set={setMatch}
          options={{ unmatched: 'Unmatched', matched: 'Matched', linked: 'Collection link' }}
        />
      </div>
      {!visible.length && <p>No activities match these filters.</p>}
      {visible.map(({ item, current, choice, included }) => {
        const update = (next: Choice) => change({ ...choices, [item.activity_key]: next });
        return (
          <Card key={item.activity_key} className="min-w-0 [overflow-wrap:anywhere]">
            <CardContent className="space-y-3 pt-5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <label className="flex min-h-11 min-w-0 flex-1 basis-52 items-center gap-3 font-semibold">
                  <input
                    type="checkbox"
                    className="size-5 shrink-0"
                    checked={included}
                    onChange={(e) => update({ include: e.target.checked })}
                  />
                  {item.title}
                </label>
                <Badge variant={included ? 'default' : 'secondary'}>
                  {included ? 'Included' : 'Excluded'}
                </Badge>
              </div>
              <p className="text-sm text-muted-foreground">
                {consoles[item.platform]} · {kinds[item.software_type]} · {item.activity_key}
              </p>
              {included && (
                <>
                  {warn(current) && <Continuity />}
                  {current.revisions ? (
                    <Observations activity={current} />
                  ) : (
                    <p>Verify choices to preview these observations.</p>
                  )}
                  {item.software_type === 'game' ? (
                    <Match item={item} saved={item.igdb_id} choice={choice} change={update} />
                  ) : (
                    <p className="text-sm">Activity only · No library copy</p>
                  )}
                </>
              )}
            </CardContent>
          </Card>
        );
      })}
      <div className="space-y-3 rounded-lg border bg-muted/40 p-4">
        <p className="font-medium">
          {selected.length} of {rows.length} selected · {copies.length}{' '}
          {copies.length === 1 ? 'copy' : 'copies'} to add or link
        </p>
        {copies.map(({ item, choice }) => (
          <p className="text-sm" key={item.activity_key}>
            {item.title} · IGDB #{choice.igdb_id} · {choice.storefront}
          </p>
        ))}
        {checked ? (
          <Counts result={checked} />
        ) : (
          <p role="status">Choices changed. Verify again before importing.</p>
        )}
        <Button disabled={!selected.length || busy} onClick={() => submit(!!checked)}>
          {busy ? 'Working…' : checked ? 'Confirm import' : 'Verify choices'}
        </Button>
      </div>
    </fieldset>
  );
}
