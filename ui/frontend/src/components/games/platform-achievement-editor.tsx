import { useId } from 'react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import { parseAchievementDraft } from './platform-reconcile';

export function PlatformAchievementCounter({
  label,
  source,
  manual,
  effective,
  observed,
  draft,
  disabled,
  onChange,
}: {
  label: string;
  source: string;
  manual?: number | null;
  effective?: number | null;
  observed?: number | null;
  draft?: string | null;
  disabled?: boolean;
  onChange: (value: string | null | undefined) => void;
}) {
  const inputId = useId();
  const preview =
    draft === null ? observed : draft === undefined ? effective : parseAchievementDraft(draft);
  const invalid = typeof draft === 'string' && parseAchievementDraft(draft) === undefined;
  const value = draft === undefined ? (manual ?? '') : (draft ?? '');
  const manualActive = value !== '';
  const activeSource = manualActive
    ? 'Manual'
    : preview == null
      ? 'Unavailable'
      : observed == null
        ? 'Collection'
        : preview === observed
          ? source
          : `${source} (last projected value)`;

  return (
    <div className="min-w-0 space-y-2 rounded-md border p-3">
      <Label htmlFor={inputId}>{label} override</Label>
      <Input
        id={inputId}
        type="number"
        min="0"
        max="2147483647"
        step="1"
        inputMode="numeric"
        placeholder="Automatic"
        value={value}
        aria-invalid={invalid}
        aria-describedby={invalid ? `${inputId}-error` : undefined}
        onChange={(event) => onChange(event.target.value)}
        disabled={disabled}
      />
      {invalid && (
        <p id={`${inputId}-error`} className="text-sm text-destructive">
          Enter a non-negative whole number.
        </p>
      )}
      <dl className="space-y-1 text-sm">
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>Effective</dt>
          <dd>{preview ?? 'Unavailable'}</dd>
        </div>
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>{source}</dt>
          <dd>{observed ?? 'Unavailable'}</dd>
        </div>
        <div className="flex flex-wrap justify-between gap-x-3">
          <dt>Active source</dt>
          <dd>{activeSource}</dd>
        </div>
      </dl>
      {(manualActive || draft === '') && (
        <Button
          type="button"
          variant="outline"
          className="h-auto min-h-11 max-w-full whitespace-normal"
          aria-label={`Restore automatic value for ${label.toLowerCase()}`}
          disabled={disabled}
          onClick={() => onChange(null)}
        >
          Restore automatic value
        </Button>
      )}
    </div>
  );
}
