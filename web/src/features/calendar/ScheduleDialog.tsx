import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { addHours, addMinutes, startOfDay } from 'date-fns';
import { TriangleExclamationPoint, LoaderCircle, Mail, X } from 'lucide-react';
import { FormDialog, KeepOpen } from '@/shared/components/FormDialog';
import { PeoplePicker } from '@/shared/components/PeoplePicker';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Switch } from '@/shared/components/ui/switch';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { calendarApi, callsApi, meetingsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { GUEST_LIST_HIDDEN_HINT, GUEST_LIST_ON_SENDS, GUEST_LIST_SHOWN_HINT, splitEmails } from '@/features/calls/GuestAccess';
import { TakeNotesSwitch, useNotesDefault } from '@/features/calls/notetaker';
import { useToast } from '@/shared/hooks/useToast';
import { cn, formatDate } from '@/shared/utils/cn';
import { useAuth } from '@/features/auth/AuthProvider';
import { RepeatControl, type RepeatDraft } from './RepeatControl';
import { ScopeDialog } from './ScopeDialog';
import {
  availableKind,
  browserZone,
  choiceOf,
  isoDay,
  localDate,
  repeatOf,
  repeatProblem,
  type Repeat,
  type SeriesScope,
} from './recurrence';
import {
  availabilityAt,
  conflictsAt,
  durationChoices,
  durationLabel,
  initialDuration,
  fromInputValue,
  meetingProblem,
  timelineSpans,
  timelineWindow,
  toInputValue,
  type Availability,
  type AvailabilityPerson,
  type CalendarItem,
} from './layout';

const STATE_LABEL: Record<Availability, string> = {
  free: 'Free',
  open: 'Open for meetings',
  focus: 'Focus time',
  busy: 'In a meeting',
};

const STATE_STYLE: Record<Availability, string> = {
  free: 'text-muted-foreground',
  open: 'text-emerald-700 dark:text-emerald-400',
  focus: 'text-amber-700 dark:text-amber-400',
  busy: 'text-destructive',
};

const SPAN_STYLE = {
  busy: 'bg-primary/60',
  focus: 'bg-amber-500/80',
  open: 'bg-emerald-500/40',
};

/** Scheduling a meeting: when, who, and whether they can make it. Conflicts warn and never refuse. */
export function ScheduleDialog({
  open,
  item,
  slot,
  people,
  startWith,
  onOpenChange,
}: {
  open: boolean;
  /** Editing this one; otherwise a new one. */
  item: CalendarItem | null;
  slot: { start: Date; end: Date } | null;
  people: { id: string; name: string }[];
  startWith: string[];
  onOpenChange: (open: boolean) => void;
}) {
  const { user } = useAuth();
  const queryClient = useQueryClient();
  const toast = useToast();
  const [title, setTitle] = useState('');
  const [start, setStart] = useState('');
  const [duration, setDuration] = useState(30);
  const [invited, setInvited] = useState<string[]>([]);
  // People from outside, by email: emailed an invitation with the guest links.
  const [guests, setGuests] = useState<string[]>([]);
  const [guestDraft, setGuestDraft] = useState('');
  // Hide guest list: each guest's invitation then names only the organizer and them.
  const [hideGuestList, setHideGuestList] = useState(false);
  // Notes in the meeting: the organization's default until changed here.
  const notesDefault = useNotesDefault(open && !item);
  const [takeNotes, setTakeNotes] = useState<boolean | null>(null);
  // How it repeats: a new meeting may repeat, and an occurrence of a recurring
  // one shows its rule, to change for this and the following meetings or all.
  const [repeat, setRepeat] = useState<RepeatDraft>({ kind: 'none', weekdays: [], end: 'never', until: '', count: 10 });
  const series = !!item?.seriesId;
  const showRepeat = !item || series;
  const zone = item?.timeZone ?? browserZone();
  // Which meetings of a series a save is for, asked once Save is pressed.
  const [asking, setAsking] = useState<{ allowOne: boolean; resolve: (scope: SeriesScope | null) => void } | null>(null);
  const editingId = open && item?.callId ? item.callId : undefined;
  const { data: guestLink } = useQuery({
    queryKey: ['guest-link', editingId],
    queryFn: async () => (await callsApi.guestLink(editingId!)).data,
    enabled: !!editingId,
  });
  const alreadyInvited = useMemo(() => guestLink?.invites.map((i) => i.email) ?? [], [guestLink]);

  useEffect(() => {
    if (!open || !slot) return;
    setTitle(item?.title ?? '');
    setStart(toInputValue(slot.start));
    setDuration(initialDuration(slot.start, slot.end, !!item));
    setInvited((item?.inviteeIds ?? startWith).filter((id) => id !== (item?.organizerId ?? user?.id)));
    setGuestDraft('');
    setGuests([]);
    setHideGuestList(false);
    setTakeNotes(null);
    const was = choiceOf(item?.repeat);
    setRepeat({
      kind: was.kind,
      weekdays: was.weekdays.length > 0 ? was.weekdays : [isoDay(slot.start)],
      end: was.end,
      until: item?.repeat?.until ?? '',
      count: item?.repeat?.count ?? 10,
    });
    // startWith is a new array on every render; it matters only on opening.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, item, slot]);

  useEffect(() => {
    if (open && editingId) setGuests(alreadyInvited);
  }, [open, editingId, alreadyInvited]);
  // Seeded once from the meeting when the dialog opens, so a refetch of its
  // guest link while it is open does not undo what was chosen here.
  const seededHide = useRef<string | null>(null);
  useEffect(() => {
    if (!open) {
      seededHide.current = null;
      return;
    }
    if (editingId && guestLink && seededHide.current !== editingId) {
      seededHide.current = editingId;
      setHideGuestList(guestLink.hideGuestList);
    }
  }, [open, editingId, guestLink]);

  const addGuests = () => {
    const list = splitEmails(guestDraft).map((e) => e.toLowerCase());
    if (list.length === 0) return;
    setGuests((current) => [...new Set([...current, ...list])]);
    setGuestDraft('');
  };
  const draftLooksWrong = splitEmails(guestDraft).some((e) => !/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(e));

  const startDate = fromInputValue(start);
  const endDate = startDate ? addMinutes(startDate, duration) : null;
  const repeatKind = availableKind(repeat.kind, startDate);
  const ends = { kind: repeat.end, until: repeat.until, count: repeat.count };
  const problem =
    meetingProblem(title, startDate, endDate, invited.length) ?? (showRepeat ? repeatProblem(repeatKind, repeat.weekdays, ends, startDate) : null);
  const timesOk = !!startDate && !!endDate && endDate > startDate;
  const rule: Repeat | null = showRepeat ? repeatOf(repeatKind, repeat.weekdays, ends) : null;
  // A new rule is for more than one meeting, so it cannot be saved for this one alone.
  const ruleChanged = series && JSON.stringify(rule) !== JSON.stringify(normalRule(item?.repeat));

  // Picking a new weekly meeting's date picks its day, while only one day is
  // picked. Moving one meeting of a series to another day changes that one
  // alone, unless the change is for more, when the server moves the days too.
  const startDay = startDate ? isoDay(startDate) : 0;
  const lastStartDay = useRef(0);
  useEffect(() => {
    if (!open || item) {
      lastStartDay.current = 0;
      return;
    }
    if (!startDay) return;
    const before = lastStartDay.current;
    lastStartDay.current = startDay;
    if (!before || before === startDay) return;
    setRepeat((r) => (r.weekdays.length === 1 && r.weekdays[0] === before ? { ...r, weekdays: [startDay] } : r));
  }, [open, item, startDay]);

  const everyone = useMemo(() => (user ? [user.id, ...invited] : invited), [user, invited]);
  const dayKey = startDate ? startOfDay(startDate).toISOString() : '';
  const { data, isFetching, error } = useQuery({
    queryKey: ['availability', everyone.join(','), dayKey, endDate?.toISOString()],
    enabled: open && timesOk && everyone.length > 0,
    queryFn: () =>
      calendarApi
        .availability({
          userIds: everyone.join(','),
          from: startOfDay(startDate!).toISOString(),
          // The bars show the working day, so ask for all of it.
          to: addHours(startOfDay(endDate!), 24).toISOString(),
        })
        .then((res) => res.data),
    staleTime: 10_000,
  });
  const byPerson = useMemo(() => new Map((data ?? []).map((p) => [p.userId, p])), [data]);

  // A meeting being edited is on everybody's calendar already, at its old time.
  const ignore = item ? { startsAt: item.startsAt, endsAt: item.endsAt } : undefined;
  const conflicts = timesOk && data ? conflictsAt(data, startDate!, endDate!, ignore) : [];
  const nameOf = (id: string) => (id === user?.id ? 'You' : people.find((p) => p.id === id)?.name ?? 'Somebody');
  const hours = timesOk ? timelineWindow(startDate!, endDate!) : null;

  const choices = useMemo(() => people.filter((p) => p.id !== user?.id), [people, user?.id]);

  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={item ? 'Edit meeting' : 'Schedule a meeting'}
      description={
        item
          ? 'Anybody whose time changes, or who is added or taken off, will be told.'
          : "It goes straight onto everybody's calendar, and they are reminded 5 minutes before."
      }
      submitLabel={item ? 'Save' : conflicts.length > 0 ? 'Schedule anyway' : 'Schedule'}
      disabledReason={problem ?? (draftLooksWrong ? 'One of the guest email addresses is not right.' : undefined)}
      onSubmit={async () => {
        const body = {
          title: title.trim(),
          startsAt: startDate!.toISOString(),
          endsAt: endDate!.toISOString(),
          inviteeIds: invited,
        };
        let scope: SeriesScope | undefined;
        if (item?.callId && series) {
          const chosen = await new Promise<SeriesScope | null>((resolve) => setAsking({ allowOne: !ruleChanged, resolve }));
          if (!chosen) throw new KeepOpen();
          scope = chosen;
        }
        // An edit saves Hide guest list with the rest, before any guest is told
        // of the change, so a list hidden in the same Save never goes out.
        const hideChanged = !!item?.callId && !!guestLink && hideGuestList !== guestLink.hideGuestList;
        const { data: result } = item?.callId
          ? await meetingsApi.update(item.callId, {
              ...body,
              ...(scope ? { scope } : {}),
              ...(hideChanged ? { hideGuestList } : {}),
              // The rule goes only when it changed: an unchanged one is left to
              // the server, which knows how many meetings a series has left.
              ...(scope && scope !== 'one' && ruleChanged && rule ? { repeat: rule } : {}),
            })
          : await meetingsApi.create({
              ...body,
              takeNotes: notesDefault?.available ? (takeNotes ?? notesDefault.everyCall) : undefined,
              ...(rule ? { repeat: rule, timeZone: zone } : {}),
            });
        // Anything still typed in the guests box counts, as if added.
        const wanted = [...new Set([...guests, ...splitEmails(guestDraft).map((e) => e.toLowerCase())])];
        // The meeting as it is now: changing all or the following meetings of a
        // series makes the ones to come again, so the one edited may be gone.
        const meetingId = result.meeting.id;
        const added = wanted.filter((e) => !alreadyInvited.includes(e));
        const dropped = alreadyInvited.filter((e) => !wanted.includes(e));
        let guestNote = '';
        let after = guestLink;
        // A new meeting has nobody emailed yet: its choice is saved before the
        // first invitation, which follows it.
        if (!item?.callId && hideGuestList) {
          try {
            after = (await callsApi.setGuestListHidden(meetingId, true)).data;
          } catch (err) {
            toast.error(apiErrorMessage(err, 'The meeting is saved, but its guest list could not be hidden, so nobody was invited.'));
            await queryClient.invalidateQueries({ queryKey: ['calendar'] });
            return;
          }
        }
        try {
          for (const e of dropped) after = (await callsApi.removeGuestInvite(meetingId, e)).data;
          if (added.length > 0) after = (await callsApi.inviteGuests(meetingId, added)).data;
          if (added.length > 0) {
            guestNote = after?.mailConfigured
              ? ` ${added.length === 1 ? 'The guest has' : `${added.length} guests have`} been emailed an invitation.`
              : ' Email is not set up, so copy the invitation from the meeting and send it to the guests.';
          }
          await queryClient.invalidateQueries({ queryKey: ['guest-link', meetingId] });
        } catch (err) {
          toast.error(apiErrorMessage(err, 'The meeting is saved, but the guests could not be invited.'));
        }
        await queryClient.invalidateQueries({ queryKey: ['calendar'] });
        await queryClient.invalidateQueries({ queryKey: ['calls'] });
        const clashes = (result.conflicts ?? []).map((c) => nameOf(c.userId));
        const unique = [...new Set(clashes)];
        // A recurring meeting starts on the first day its rule falls on, which
        // may be later than the date picked.
        const first = new Date(result.meeting.startsAt);
        const moved = !item && result.meeting.repeats && localDate(first) !== localDate(startDate!) ? ` The first one is on ${formatDate(first)}.` : '';
        const repeats = !item && result.meeting.repeats ? `${result.meeting.repeats}.${moved} ` : '';
        toast.success(
          unique.length > 0
            ? `${repeats}Heads up: ${unique.join(', ')} ${unique.length === 1 && unique[0] !== 'You' ? 'has' : 'have'} something else then.${guestNote}`
            : `${repeats}Everybody invited has been told.${guestNote}`,
          item ? 'Meeting saved' : 'Meeting scheduled'
        );
      }}
    >
      <ScopeDialog
        open={!!asking}
        title="Edit recurring meeting"
        description="Which meetings should this change?"
        confirmLabel="Save"
        allowOne={asking?.allowOne ?? true}
        onChoose={(scope) => {
          asking?.resolve(scope);
          setAsking(null);
        }}
        onCancel={() => {
          asking?.resolve(null);
          setAsking(null);
        }}
      />
      <div className="space-y-2">
        <Label htmlFor="meetingTitle">Name</Label>
        <Input id="meetingTitle" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Sprint planning" autoFocus />
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <div className="min-w-0 space-y-2">
          <Label htmlFor="meetingStart">Starts</Label>
          <Input id="meetingStart" type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} />
        </div>
        <div className="min-w-0 space-y-2">
          <Label htmlFor="meetingDuration">Duration</Label>
          <Select value={String(duration)} onValueChange={(value) => setDuration(Number(value))}>
            <SelectTrigger id="meetingDuration">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {durationChoices(item && slot ? initialDuration(slot.start, slot.end, true) : duration).map((minutes) => (
                <SelectItem key={minutes} value={String(minutes)}>
                  {durationLabel(minutes)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
      {showRepeat && <RepeatControl start={startDate} draft={{ ...repeat, kind: repeatKind }} zone={zone} onChange={setRepeat} />}

      {problem && title.trim() !== '' && (
        <p className="text-sm text-destructive" role="alert">
          {problem}
        </p>
      )}

      <div className="space-y-2">
        <Label htmlFor="meetingPeople">People</Label>
        <PeoplePicker
          inputId="meetingPeople"
          people={choices}
          selected={invited}
          onChange={setInvited}
          empty="Nobody else is in this organization yet."
          listClassName="max-h-40"
          listOnlyWhileSearching
        />
      </div>

      <div className="space-y-2">
        <Label htmlFor="meetingGuests">Guests from outside</Label>
        <div className="flex gap-2">
          <div className="relative min-w-0 flex-1">
            <Mail className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input
              id="meetingGuests"
              className="pl-9"
              inputMode="email"
              autoComplete="off"
              placeholder="Their email address"
              value={guestDraft}
              onChange={(e) => setGuestDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ',') {
                  e.preventDefault();
                  addGuests();
                }
              }}
              onBlur={() => !draftLooksWrong && addGuests()}
              aria-invalid={draftLooksWrong || undefined}
            />
          </div>
        </div>
        {draftLooksWrong && <p className="text-xs text-destructive">That does not look like an email address.</p>}
        {guests.length > 0 ? (
          <ul className="flex flex-wrap gap-1.5" aria-label="Guests invited by email">
            {guests.map((e) => (
              <li key={e} className="flex min-w-0 max-w-full items-center gap-1 rounded-full bg-muted py-0.5 pl-2.5 pr-1 text-xs">
                <span className="truncate">{e}</span>
                <button
                  type="button"
                  className="shrink-0 rounded-full p-0.5 text-muted-foreground hover:bg-background hover:text-foreground"
                  aria-label={`Take ${e} off`}
                  onClick={() => setGuests((current) => current.filter((x) => x !== e))}
                >
                  <X className="h-3 w-3" />
                </button>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-xs text-muted-foreground">
            They are emailed a link to join from their browser, no account needed. You can also share the invitation from the meeting at any time.
          </p>
        )}
      </div>

      {/* Its own row in the dialog's rhythm, there from the start, so it does
          not jump in when the first guest is added. */}
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <Label htmlFor="meetingHideGuestList">Hide guest list</Label>
          <p id="meetingHideGuestListHint" className="text-xs text-muted-foreground">
            {hideGuestList ? GUEST_LIST_HIDDEN_HINT : GUEST_LIST_SHOWN_HINT}
            {!hideGuestList && alreadyInvited.length > 0 && ` ${GUEST_LIST_ON_SENDS}`}
            {series && ' It is the same for every meeting in the series, whichever of them you change.'}
          </p>
        </div>
        <Switch
          id="meetingHideGuestList"
          aria-label="Hide guest list"
          aria-describedby="meetingHideGuestListHint"
          checked={hideGuestList}
          onCheckedChange={setHideGuestList}
          className="mt-0.5"
        />
      </div>

      <div className="space-y-1" aria-label="Who can make it">
        <div className="flex items-center gap-2 text-sm font-medium">
          Can they make it?
          {isFetching && <LoaderCircle className="h-3.5 w-3.5 animate-spin text-muted-foreground" aria-label="Checking" />}
        </div>
        {error ? (
          <p className="text-sm text-muted-foreground">Could not check right now. You can still schedule it.</p>
        ) : !timesOk ? (
          <p className="text-sm text-muted-foreground">Pick a start time to see.</p>
        ) : (
          <ul className="space-y-1.5">
            {everyone.map((id) => (
              <PersonRow
                key={id}
                name={nameOf(id)}
                person={byPerson.get(id)}
                start={startDate!}
                end={endDate!}
                hours={hours!}
                ignore={ignore}
                onRemove={id === user?.id ? undefined : () => setInvited((current) => current.filter((x) => x !== id))}
              />
            ))}
          </ul>
        )}
      </div>

      {!item && notesDefault?.available && (
        <TakeNotesSwitch id="meetingNotes" checked={takeNotes ?? notesDefault.everyCall} onCheckedChange={setTakeNotes} />
      )}

      {conflicts.length > 0 && (
        <div role="status" className="flex items-start gap-2 rounded-md border border-amber-500/50 bg-amber-50 p-2 text-sm text-amber-950 dark:bg-amber-950/40 dark:text-amber-100">
          <TriangleExclamationPoint className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
          <p className="min-w-0">
            {conflicts
              .map((c) => `${nameOf(c.userId)}: ${c.state === 'focus' ? 'focus time' : 'another meeting'}`)
              .join('; ')}
            . You can still go ahead.
          </p>
        </div>
      )}
    </FormDialog>
  );
}

/** A stored rule as the dialog would make it, to tell whether it was changed. */
function normalRule(r: Repeat | undefined): Repeat | null {
  if (!r) return null;
  const c = choiceOf(r);
  return repeatOf(c.kind, c.weekdays, { kind: c.end, until: r.until ?? '', count: r.count ?? 0 });
}

function PersonRow({
  name,
  person,
  start,
  end,
  hours,
  ignore,
  onRemove,
}: {
  name: string;
  person?: AvailabilityPerson;
  start: Date;
  end: Date;
  hours: { from: Date; to: Date };
  ignore?: { startsAt: string; endsAt: string };
  onRemove?: () => void;
}) {
  const state = person ? availabilityAt(person.items, start, end, ignore) : null;
  const spans = person ? timelineSpans(person.items, hours.from, hours.to) : [];
  const [chosen] = timelineSpans(
    [{ kind: 'busy', startsAt: start.toISOString(), endsAt: end.toISOString() }],
    hours.from,
    hours.to
  );

  return (
    <li className="min-w-0 text-sm">
      <div className="flex items-center justify-between gap-2">
        <span className="min-w-0 truncate">{name}</span>
        <span className="flex shrink-0 items-center gap-1">
          <span className={cn('text-xs', state && STATE_STYLE[state])}>{state ? STATE_LABEL[state] : ''}</span>
          {onRemove && (
            <button
              type="button"
              aria-label={`Remove ${name}`}
              title={`Remove ${name}`}
              className="rounded p-0.5 text-muted-foreground hover:bg-accent"
              onClick={onRemove}
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </span>
      </div>
      {/* The day at a glance, with the time you picked outlined. */}
      <div className="relative mt-0.5 h-2 overflow-hidden rounded-sm bg-muted" aria-hidden="true">
        {spans.map((span, index) => (
          <span
            key={index}
            className={cn('absolute inset-y-0', SPAN_STYLE[span.kind])}
            style={{ left: `${span.left}%`, width: `${span.width}%` }}
          />
        ))}
        {chosen && (
          <span
            className="absolute inset-y-0 rounded-sm ring-1 ring-inset ring-foreground"
            style={{ left: `${chosen.left}%`, width: `${chosen.width}%` }}
          />
        )}
      </div>
    </li>
  );
}
