import { useId } from 'react';
import { CalendarCheck } from 'lucide-react';
import { Badge } from '@teamup/ui/badge';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { Switch } from '@teamup/ui/switch';
import { Textarea } from '@teamup/ui/textarea';
import { OOO_BODY_MAX, OOO_SUBJECT_MAX, problemField, type OutOfOffice } from './outOfOffice';

export const OOO_KEY = ['mail', 'out-of-office'] as const;

/**
 * Settings, Mail: the automatic reply's fields. Anybody who writes to the
 * person while it is on gets one answer in the days it covers. One made from
 * approved leave says so, and can be reworded or turned off like any other.
 * It saves with the page's one Save, so it holds no state of its own.
 */
export function OutOfOfficeFields({
  form,
  onChange,
  problem,
  error,
  loadFailed,
}: {
  form: OutOfOffice;
  onChange: (patch: Partial<OutOfOffice>) => void;
  /** Why it cannot be saved, once Save was pressed. */
  problem: string;
  /** What the server said when saving failed. */
  error: string;
  loadFailed: boolean;
}) {
  const id = useId();
  const bad = problemField(problem);
  const marked = (field: ReturnType<typeof problemField>) =>
    bad === field ? { 'aria-invalid': true, 'aria-describedby': `${id}-problem`, className: 'border-destructive focus-visible:ring-destructive' } : {};

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-3">
        <Switch id={`${id}-on`} aria-label="Automatic reply" checked={form.on} onCheckedChange={(on) => onChange({ on })} />
        <Label htmlFor={`${id}-on`} className="text-body font-medium">
          Reply automatically while I am away
        </Label>
      </div>
      {form.source === 'leave' && form.on && (
        <Badge variant="secondary" data-testid="ooo-from-leave" className="gap-2 px-3 py-1">
          <CalendarCheck aria-hidden="true" />
          Made from your approved leave
        </Badge>
      )}
      {loadFailed && <p className="text-small text-muted-foreground">Could not load your automatic reply just now.</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="min-w-0 space-y-1.5">
          <Label htmlFor={`${id}-from`}>From</Label>
          <Input id={`${id}-from`} type="date" value={form.startsOn} onChange={(e) => onChange({ startsOn: e.target.value })} {...marked('from')} />
        </div>
        <div className="min-w-0 space-y-1.5">
          <Label htmlFor={`${id}-until`}>Until</Label>
          <Input
            id={`${id}-until`}
            type="date"
            min={form.startsOn || undefined}
            value={form.endsOn}
            onChange={(e) => onChange({ endsOn: e.target.value })}
            {...marked('until')}
          />
        </div>
      </div>
      <div className="space-y-1.5">
        <Label htmlFor={`${id}-subject`}>Subject</Label>
        <Input
          id={`${id}-subject`}
          name="subject"
          value={form.subject}
          maxLength={OOO_SUBJECT_MAX}
          placeholder="Away until Friday"
          onChange={(e) => onChange({ subject: e.target.value })}
          {...marked('subject')}
        />
      </div>
      <div className="space-y-1.5">
        <Label htmlFor={`${id}-message`}>Message</Label>
        <Textarea
          id={`${id}-message`}
          value={form.body}
          rows={4}
          maxLength={OOO_BODY_MAX}
          placeholder="I am away and will reply when I am back."
          onChange={(e) => onChange({ body: e.target.value })}
          {...marked('message')}
        />
      </div>
      <p className="text-caption text-muted-foreground">Mailing lists and bulk mail get no automatic reply.</p>
      {(problem || error) && (
        <p role="alert" id={`${id}-problem`} className="text-small text-destructive">
          {problem || error}
        </p>
      )}
    </div>
  );
}
