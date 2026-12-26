import { useEffect, useId, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarCheck, LoaderCircle } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Switch } from '@/shared/components/ui/switch';
import { Textarea } from '@/shared/components/ui/textarea';
import { useToast } from '@/shared/hooks/useToast';
import { mailApi } from './api';
import { OOO_BODY_MAX, OOO_SUBJECT_MAX, emptyOutOfOffice, outOfOfficeProblem, problemField, todayAsDay, type OutOfOffice } from './outOfOffice';
import { cn } from '@/shared/utils/cn';
import { mailError } from './readApi';

const OOO_KEY = ['mail', 'out-of-office'] as const;

/**
 * Settings, Mail: the automatic reply. Anybody who writes to the person while
 * it is on gets one answer in the days it covers. One made from approved leave
 * says so, and can be reworded or turned off like any other.
 */
export function OutOfOfficeSection() {
  const id = useId();
  const qc = useQueryClient();
  const toast = useToast();
  const { data, isError } = useQuery({ queryKey: OOO_KEY, queryFn: mailApi.outOfOffice });
  const [form, setForm] = useState<OutOfOffice>(() => emptyOutOfOffice(todayAsDay()));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [asked, setAsked] = useState(false);

  // What the server holds fills the form once it is known, and again when it changes elsewhere.
  useEffect(() => {
    if (!data) return;
    setForm({ ...data, startsOn: data.startsOn || todayAsDay(), endsOn: data.endsOn || data.startsOn || todayAsDay() });
  }, [data]);

  const change = (patch: Partial<OutOfOffice>) => {
    setForm((f) => ({ ...f, ...patch }));
    setError('');
  };
  const problem = asked ? outOfOfficeProblem(form) : '';
  const bad = problemField(problem);
  const marked = (field: ReturnType<typeof problemField>) =>
    bad === field ? { 'aria-invalid': true, 'aria-describedby': `${id}-problem`, className: 'border-destructive focus-visible:ring-destructive' } : {};

  const save = async () => {
    setAsked(true);
    if (outOfOfficeProblem(form)) return;
    setBusy(true);
    setError('');
    try {
      const { source: _source, ...body } = form;
      const saved = await mailApi.setOutOfOffice({ ...body, subject: body.subject.trim(), body: body.body.trim() });
      qc.setQueryData(OOO_KEY, saved);
      toast.success(saved.on ? 'Automatic reply saved.' : 'Automatic reply is off.');
    } catch (err) {
      setError(mailError(err, 'Could not save the automatic reply.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-3" data-testid="mail-ooo">
      <div className="flex items-center justify-between gap-3">
        <Label htmlFor={`${id}-on`} className="text-sm font-medium">
          Automatic reply
        </Label>
        <Switch id={`${id}-on`} checked={form.on} onCheckedChange={(on) => change({ on })} />
      </div>
      <p className="text-sm text-muted-foreground">
        While it is on, people who write to you get one answer in the days below. Mailing lists and bulk mail get none.
        Turning it on or off, like the days and the words, takes effect when you save.
      </p>
      {form.source === 'leave' && form.on && (
        <p
          data-testid="ooo-from-leave"
          className="inline-flex items-center gap-2 rounded-full bg-muted px-3 py-1 text-xs font-medium text-muted-foreground"
        >
          <CalendarCheck className="h-3.5 w-3.5" aria-hidden="true" />
          Made from your approved leave
        </p>
      )}
      {isError && !data && <p className="text-sm text-muted-foreground">Could not load your automatic reply just now.</p>}
      <div className="grid max-w-xl gap-3 sm:grid-cols-2">
        <div className="space-y-1.5">
          <Label htmlFor={`${id}-from`}>From</Label>
          <Input id={`${id}-from`} type="date" value={form.startsOn} onChange={(e) => change({ startsOn: e.target.value })} {...marked('from')} />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor={`${id}-until`}>Until</Label>
          <Input
            id={`${id}-until`}
            type="date"
            min={form.startsOn || undefined}
            value={form.endsOn}
            onChange={(e) => change({ endsOn: e.target.value })}
            {...marked('until')}
          />
        </div>
      </div>
      <div className="max-w-xl space-y-1.5">
        <Label htmlFor={`${id}-subject`}>Subject</Label>
        <Input
          id={`${id}-subject`}
          value={form.subject}
          maxLength={OOO_SUBJECT_MAX}
          placeholder="Away until Friday"
          onChange={(e) => change({ subject: e.target.value })}
          {...marked('subject')}
        />
      </div>
      <div className="max-w-xl space-y-1.5">
        <Label htmlFor={`${id}-message`}>Message</Label>
        <Textarea
          id={`${id}-message`}
          value={form.body}
          rows={4}
          maxLength={OOO_BODY_MAX}
          placeholder="I am away and will reply when I am back."
          onChange={(e) => change({ body: e.target.value })}
          {...marked('message')}
        />
      </div>
      {(problem || error) && (
        <p role="alert" id={`${id}-problem`} className={cn('text-sm text-destructive')}>
          {problem || error}
        </p>
      )}
      <Button size="sm" onClick={() => void save()} disabled={busy}>
        {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
        Save
      </Button>
    </section>
  );
}
