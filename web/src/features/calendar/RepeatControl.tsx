import { Repeat as RepeatIcon } from 'lucide-react';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { cn, formatTime } from '@/shared/utils/cn';
import { DAY_NAMES, availableKind, describeRepeat, picksDays, repeatChoices, repeatOf, type EndKind, type RepeatKind } from './recurrence';

/** What the control holds while the dialog is open. */
export interface RepeatDraft {
  kind: RepeatKind;
  /** ISO weekdays, for weekly and every two weeks. */
  weekdays: number[];
  end: EndKind;
  until: string;
  count: number;
}

const END_LABEL: Record<EndKind, string> = { never: 'Never', until: 'On a date', count: 'After a number of meetings' };

/** Whether a meeting repeats, how, and until when. */
export function RepeatControl({
  start,
  draft,
  zone,
  onChange,
}: {
  /** The first meeting's start, which the choices are worded from. */
  start: Date | null;
  draft: RepeatDraft;
  /** The time zone it keeps its time in. */
  zone: string;
  onChange: (draft: RepeatDraft) => void;
}) {
  const choices = start ? repeatChoices(start, draft.weekdays) : [{ kind: 'none' as RepeatKind, label: 'Does not repeat' }];
  const kind = availableKind(draft.kind, start);
  const set = (patch: Partial<RepeatDraft>) => onChange({ ...draft, ...patch });
  const rule = repeatOf(kind, draft.weekdays, { kind: draft.end, until: draft.until, count: draft.count });

  return (
    <div className="space-y-3" data-testid="repeat-control">
      <div className="space-y-2">
        <Label htmlFor="meetingRepeats">Repeats</Label>
        <Select value={kind} onValueChange={(value) => value && set({ kind: value as RepeatKind })}>
          <SelectTrigger id="meetingRepeats">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {choices.map((c) => (
              <SelectItem key={c.kind} value={c.kind}>
                {c.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {picksDays(kind) && (
        <fieldset className="space-y-2">
          <legend className="text-sm font-medium">On</legend>
          <div className="flex flex-wrap gap-1">
            {DAY_NAMES.map((name, i) => {
              const day = i + 1;
              const on = draft.weekdays.includes(day);
              return (
                <button
                  key={name}
                  type="button"
                  aria-pressed={on}
                  aria-label={name}
                  title={name}
                  onClick={() =>
                    set({ weekdays: on ? draft.weekdays.filter((d) => d !== day) : [...draft.weekdays, day].sort((a, b) => a - b) })
                  }
                  className={cn(
                    'h-9 w-9 rounded-full border text-sm font-medium transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                    on ? 'border-primary bg-primary text-primary-foreground' : 'border-input bg-background hover:bg-accent'
                  )}
                >
                  {name[0]}
                </button>
              );
            })}
          </div>
        </fieldset>
      )}

      {kind !== 'none' && (
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="min-w-0 space-y-2">
            <Label htmlFor="meetingEnds">Ends</Label>
            <Select value={draft.end} onValueChange={(value) => value && set({ end: value as EndKind })}>
              <SelectTrigger id="meetingEnds">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {(Object.keys(END_LABEL) as EndKind[]).map((e) => (
                  <SelectItem key={e} value={e}>
                    {END_LABEL[e]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {draft.end === 'until' && (
            <div className="min-w-0 space-y-2">
              <Label htmlFor="meetingUntil">Last date</Label>
              <Input id="meetingUntil" type="date" value={draft.until} onChange={(e) => set({ until: e.target.value })} />
            </div>
          )}
          {draft.end === 'count' && (
            <div className="min-w-0 space-y-2">
              <Label htmlFor="meetingCount">Number of meetings</Label>
              <Input
                id="meetingCount"
                type="number"
                inputMode="numeric"
                min={1}
                max={999}
                value={Number.isFinite(draft.count) && draft.count > 0 ? String(draft.count) : ''}
                onChange={(e) => set({ count: Number(e.target.value) })}
              />
            </div>
          )}
        </div>
      )}

      {rule && start && (
        <p className="flex items-start gap-2 text-xs text-muted-foreground" data-testid="repeat-summary">
          <RepeatIcon className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          <span className="min-w-0 break-anywhere">
            {describeRepeat(rule, start)}. Always at {formatTime(start)} {zone.replace(/_/g, ' ')} time, also when the clocks change.
          </span>
        </p>
      )}
    </div>
  );
}
