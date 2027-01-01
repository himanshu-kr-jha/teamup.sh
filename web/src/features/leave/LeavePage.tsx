import { useMemo, useState } from 'react';
import { RichText } from '@/shared/richText/RichText';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronRight, RotateCcwClock, Inbox, Pencil, Plus, Trash, Undo2 } from 'lucide-react';
import { Badge } from '@/shared/components/ui/badge';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { FormDialog } from '@/shared/components/FormDialog';
import { SearchSelect, usePersonOptions } from '@/shared/components/SearchSelect';
import {
  holidaysApi,
  leaveApi,
  localToday,
  type Holiday,
  type LeaveBalance,
  type LeavePerson,
  type LeaveRecord,
  type LeaveType,
} from '@/shared/api/client';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import { useToast } from '@/shared/hooks/useToast';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { DANGER_TEXT } from '@/features/tasks/dueDate';
import { EmptyState, ErrorState, LoadingState } from '@/features/tasks/dashboard/parts';
import {
  addDays,
  balanceParts,
  dayLabel,
  daysText,
  describeChange,
  describeLeave,
  draftFrom,
  holidayRange,
  joiningText,
  leaveDraftBody,
  leaveDraftProblem,
  ownRemoval,
  provenance,
  quoteText,
  recordedAfterTheFact,
  splitLeave,
  STATUS_TEXT,
  type LeaveDraft,
} from './leave';

const EVERYBODY = 'all';

/** The people leave is listed for start with yourself. */
const youFirst = (p: { name: string }, i: number) => (i === 0 ? `${p.name} (you)` : p.name);

/**
 * Your leave, and the leave of whoever you manage, with the organization's
 * holidays. Attendance reads both, so nobody shows as absent while away. It
 * opens from your profile menu; administrators keep holidays, leave types and
 * everybody's leave under Organization.
 */
export function LeavePage() {
  const today = localToday();
  const { user } = useAuth();
  const keepsHolidays = can(user, PERMS.orgSettings);
  const { data: people = [] } = useLeavePeople();
  const managesOthers = people.length > 1;

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-3xl space-y-6 p-3 md:p-6">
        <div className="min-w-0">
          <h1 className="text-xl font-bold">Leave</h1>
          <p className="text-sm text-muted-foreground">
            {managesOthers ? 'Your leave and the leave of the people you manage.' : 'Your leave.'} Nobody shows as
            absent from a stand-up while on leave or on a holiday, and it shows on the calendar.
          </p>
        </div>
        <RequestsLink />
        <LeaveBalances />
        <LeaveBoard />
        <Holidays today={today} keeps={false} keptUnderOrganization={keepsHolidays} />
      </div>
    </div>
  );
}

function useLeavePeople() {
  return useQuery({
    queryKey: ['leave-people'],
    queryFn: () => leaveApi.people().then((res) => res.data),
    staleTime: 60_000,
  });
}

/** The organization's leave types and working days. */
export function useLeaveTypes() {
  return useQuery({
    queryKey: ['leave-types'],
    queryFn: () => leaveApi.types(),
    staleTime: 60_000,
  });
}

/** How many requests wait for you, for whoever decides somebody's leave. */
export function useLeaveRequestCount() {
  return useQuery({
    queryKey: ['leave', 'request-count'],
    queryFn: () => leaveApi.requestCount(),
    staleTime: 30_000,
    refetchInterval: 60_000,
  });
}

/** The way to the requests waiting for you, for an approver. */
function RequestsLink() {
  const { data } = useLeaveRequestCount();
  if (!data?.approver) return null;
  return (
    <Link
      to="/leave/requests"
      className="flex items-center gap-3 rounded-lg border border-border bg-card px-3 py-2.5 text-sm transition-colors hover:bg-accent"
    >
      <Inbox className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span className="min-w-0 flex-1 font-medium">Leave requests</span>
      <span className="shrink-0 text-muted-foreground">
        {data.pending === 0 ? 'Nothing waiting' : `${data.pending} waiting`}
      </span>
      <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </Link>
  );
}

/**
 * Your balance in each type of leave this year: what is left, and what it is
 * made of. Nothing shows until the organization has leave types.
 */
export function LeaveBalances({ compact = false }: { compact?: boolean }) {
  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['leave', 'balance', 'me'],
    queryFn: () => leaveApi.balance(),
  });
  if (isPending) return compact ? null : <LoadingState label="Loading your balance" />;
  if (!data) return compact ? null : <ErrorState error={error} fallback="Could not load your balance." onRetry={() => refetch()} />;
  if (data.balances.length === 0) return null;
  return (
    <section aria-label="Your balance" className="space-y-2">
      {!compact && <h2 className="text-sm font-semibold">Your balance in {data.year}</h2>}
      <YourJoining />
      <ul className={cn('grid gap-2', !compact && 'sm:grid-cols-2')}>
        {data.balances.map((b) => (
          <BalanceCard key={b.typeId} balance={b} />
        ))}
      </ul>
      {!compact && (
        <p className="text-xs text-muted-foreground">
          Days are earned a twelfth a month, on the 1st, from the month you joined. Only working days count, and never a
          holiday.
        </p>
      )}
    </section>
  );
}

/** Your joining date, read only: whoever keeps allowances sets it. */
function YourJoining() {
  const { data } = useQuery({ queryKey: ['leave', 'joining', 'me'], queryFn: () => leaveApi.joining() });
  if (!data) return null;
  return (
    <p className="text-xs text-muted-foreground" data-testid="your-joining-date">
      {joiningText(data)}
    </p>
  );
}

function BalanceCard({ balance: b }: { balance: LeaveBalance }) {
  const over = b.left !== null && b.left < 0;
  return (
    <li className="min-w-0 rounded-lg border border-border bg-card px-3 py-2.5" aria-label={`${b.typeName} balance`}>
      <div className="flex items-baseline justify-between gap-2">
        <span className="min-w-0 truncate text-sm font-medium">{b.typeName}</span>
        <span className={cn('shrink-0 text-sm font-semibold tabular-nums', over && DANGER_TEXT)}>
          {b.left === null ? 'No limit' : `${daysText(b.left)} left`}
        </span>
      </div>
      <p className="mt-0.5 text-xs text-muted-foreground">
        {b.left === null
          ? `${daysText(b.used)} used${b.pending ? `, ${daysText(b.pending)} asked` : ''}`
          : balanceParts(b)}
      </p>
    </li>
  );
}

/**
 * The leave somebody may read, coming up and in the past year, with a way to ask
 * for, add and correct it. Whose it covers is the server's rule: your own, the
 * people you manage, and for an administrator or approver everybody.
 */
export function LeaveBoard() {
  const today = localToday();
  const [person, setPerson] = useState(EVERYBODY);
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<LeaveRecord | null>(null);
  const [removing, setRemoving] = useState<LeaveRecord | null>(null);
  const [historyOf, setHistoryOf] = useState<LeaveRecord | null>(null);

  const range = { from: addDays(today, -365), to: addDays(today, 730) };
  const { data: people = [] } = useLeavePeople();
  const managesOthers = people.length > 1;
  const me = people[0]?.id;
  // The first is always you.
  const filterOptions = usePersonOptions(people, { extra: [{ value: EVERYBODY, label: 'Everybody' }], label: youFirst });
  const { data, error, isPending, refetch } = useQuery({
    queryKey: ['leave', range.from, range.to],
    queryFn: () => leaveApi.list(range).then((res) => res.data),
  });
  const shown = useMemo(
    () => (data ?? []).filter((l) => person === EVERYBODY || l.userId === person),
    [data, person]
  );
  const { upcoming, past } = splitLeave(shown, today);
  const sectionProps = { today, me, named: managesOthers, onEdit: setEditing, onRemove: setRemoving, onHistory: setHistoryOf };

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        {managesOthers ? (
          <SearchSelect
            value={person}
            onChange={setPerson}
            options={filterOptions}
            aria-label="Show leave for"
            searchPlaceholder="Search people"
            className="h-9 w-full sm:w-64"
          />
        ) : (
          <span />
        )}
        <Button className="shrink-0" onClick={() => setAdding(true)}>
          <Plus className="mr-1.5 h-4 w-4" aria-hidden="true" />
          {managesOthers ? 'Add leave' : 'Ask for leave'}
        </Button>
      </div>

      {isPending ? (
        <LoadingState label="Loading leave" />
      ) : !data ? (
        <ErrorState error={error} fallback="Could not load leave." onRetry={() => refetch()} />
      ) : (
        <>
          <LeaveSection title="Now and coming up" empty="No leave coming up." records={upcoming} {...sectionProps} />
          <LeaveSection title="Past year" empty="No leave in the past year." records={past} {...sectionProps} />
        </>
      )}

      {adding && <LeaveDialog people={people} today={today} onClose={() => setAdding(false)} />}
      {editing && <LeaveDialog people={people} today={today} record={editing} onClose={() => setEditing(null)} />}
      {removing && <RemoveDialog record={removing} today={today} own={removing.userId === me} onClose={() => setRemoving(null)} />}
      {historyOf && <HistoryDialog record={historyOf} today={today} onClose={() => setHistoryOf(null)} />}
    </div>
  );
}

const STATUS_STYLE: Record<LeaveRecord['status'], string> = {
  pending: 'border-dashed border-sky-400 bg-transparent text-sky-800 dark:border-sky-600 dark:text-sky-200',
  approved: 'bg-green-100 text-green-800 dark:bg-green-950 dark:text-green-200',
  rejected: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-200',
  withdrawn: 'bg-muted text-muted-foreground',
};

/** Where a request stands, as a small badge. */
export function LeaveStatusBadge({ status }: { status: LeaveRecord['status'] }) {
  return (
    <Badge variant="secondary" className={cn('shrink-0 whitespace-nowrap align-middle font-medium', STATUS_STYLE[status])}>
      {STATUS_TEXT[status]}
    </Badge>
  );
}

/** Who decided a request, when, and what they said. */
export function decisionText(l: Pick<LeaveRecord, 'status' | 'decidedBy' | 'decidedAt' | 'decisionNote'>): string | null {
  if (l.status !== 'approved' && l.status !== 'rejected') return null;
  if (!l.decidedBy || !l.decidedAt) return null;
  const at = new Date(l.decidedAt).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  const verb = l.status === 'approved' ? 'Approved' : 'Turned down';
  return `${verb} by ${l.decidedBy.name} on ${at}${l.decisionNote ? `: ${l.decisionNote}` : ''}`;
}

function LeaveSection({
  title,
  empty,
  records,
  today,
  me,
  named,
  onEdit,
  onRemove,
  onHistory,
}: {
  title: string;
  empty: string;
  records: LeaveRecord[];
  today: string;
  me?: string;
  named: boolean;
  onEdit: (l: LeaveRecord) => void;
  onRemove: (l: LeaveRecord) => void;
  onHistory: (l: LeaveRecord) => void;
}) {
  return (
    <section aria-label={title} className="space-y-2">
      <h2 className="text-sm font-semibold">{title}</h2>
      {records.length === 0 ? (
        <EmptyState title={empty} />
      ) : (
        <ul className="divide-y divide-border rounded-lg border border-border bg-card">
          {records.map((l) => {
            const what = describeLeave(l, today);
            const own = l.userId === me;
            // Your own leave goes back by being withdrawn or cancelled, and only
            // until it starts; somebody else's is removed by whoever may.
            const removal = own ? ownRemoval(l, today) : 'remove';
            const decision = decisionText(l);
            const details = [l.typeName, l.days !== undefined ? daysText(l.days) : ''].filter(Boolean).join(', ');
            return (
              <li key={l.id} className="flex items-start gap-2 px-3 py-2.5">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <p className="break-anywhere text-sm font-medium">
                    {named && <span>{l.userName}: </span>}
                    {what}
                  </p>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {l.status !== 'approved' && <LeaveStatusBadge status={l.status} />}
                    {l.status !== 'rejected' && l.startsOn <= today && (l.endsOn === null || l.endsOn >= today) && (
                      <Badge variant="secondary" className="bg-sky-100 text-sky-800 dark:bg-sky-950 dark:text-sky-200">
                        Now
                      </Badge>
                    )}
                    {details && <span className="text-xs text-muted-foreground">{details}</span>}
                  </div>
                  {l.note && <RichText text={l.note} flavor="markdown" className="text-sm text-muted-foreground" />}
                  {decision && (
                    <p
                      className={cn(
                        'break-anywhere text-xs',
                        l.status === 'rejected' ? 'font-medium text-red-700 dark:text-red-400' : 'text-muted-foreground'
                      )}
                    >
                      {decision}
                    </p>
                  )}
                  <p className="text-xs text-muted-foreground">
                    {provenance(l)}
                    {recordedAfterTheFact(l) && (
                      <span className="font-medium text-amber-700 dark:text-amber-400">, after it had started</span>
                    )}
                  </p>
                </div>
                <div className="flex shrink-0 items-center">
                  <Button variant="ghost" size="icon" className="h-8 w-8" aria-label={`History of ${what}`} title="History" onClick={() => onHistory(l)}>
                    <RotateCcwClock className="h-4 w-4" />
                  </Button>
                  {l.status !== 'rejected' && (
                    <Button variant="ghost" size="icon" className="h-8 w-8" aria-label={`Change ${what}`} title="Change" onClick={() => onEdit(l)}>
                      <Pencil className="h-4 w-4" />
                    </Button>
                  )}
                  {removal && <RemoveButton kind={removal} what={what} onClick={() => onRemove(l)} />}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

const REMOVAL: Record<'withdraw' | 'cancel' | 'clear' | 'remove', string> = {
  withdraw: 'Withdraw',
  cancel: 'Cancel',
  clear: 'Remove',
  remove: 'Remove',
};

function RemoveButton({ kind, what, onClick }: { kind: keyof typeof REMOVAL; what: string; onClick: () => void }) {
  const Icon = kind === 'withdraw' || kind === 'cancel' ? Undo2 : Trash;
  return (
    <Button variant="ghost" size="icon" className="h-8 w-8" aria-label={`${REMOVAL[kind]} ${what}`} title={REMOVAL[kind]} onClick={onClick}>
      <Icon className="h-4 w-4" />
    </Button>
  );
}

function useRefreshLeave() {
  const queryClient = useQueryClient();
  return () => {
    void queryClient.invalidateQueries({ queryKey: ['leave'] });
    void queryClient.invalidateQueries({ queryKey: ['attendance'] });
    void queryClient.invalidateQueries({ queryKey: ['availability'] });
    void queryClient.invalidateQueries({ queryKey: ['calendar'] });
  };
}

/** The choice that leaves old leave without a type. */
const NO_TYPE = 'none';

/** The types somebody can pick now, and the one a record already has even if archived since. */
function pickableTypes(types: LeaveType[], keep?: string | null): LeaveType[] {
  return types.filter((t) => !t.archived || t.id === keep);
}

function LeaveDialog({
  people,
  today,
  record,
  onClose,
}: {
  people: LeavePerson[];
  today: string;
  record?: LeaveRecord;
  onClose: () => void;
}) {
  const toast = useToast();
  const refresh = useRefreshLeave();
  const { data: typeData } = useLeaveTypes();
  const types = pickableTypes(typeData?.types ?? [], record?.typeId);
  // Nobody chosen is yourself, the first. Not fixed when the dialog opens: opened
  // before the people had loaded, it stayed with nobody, as leave added for
  // somebody else, and with no quote.
  const [chosen, setWho] = useState(record?.userId ?? '');
  const who = chosen || people[0]?.id || '';
  // Leave from before types starts with none chosen, which keeps it uncounted.
  const [typeId, setTypeId] = useState(record ? (record.typeId ?? NO_TYPE) : '');
  const typeChosen = typeId && typeId !== NO_TYPE ? typeId : null;
  const [draft, setDraft] = useState<LeaveDraft>(
    record ? draftFrom(record) : { half: false, startsOn: today, endsOn: today, part: 'morning', note: '' }
  );
  const set = (changes: Partial<LeaveDraft>) => setDraft((d) => ({ ...d, ...changes }));
  const subject = record?.userId ?? who;
  const forSomebodyElse = subject !== people[0]?.id;
  const needsType = types.length > 0;
  // Old leave can be given a type, or left without one; new leave needs one.
  const untyped = !!record && record.typeId === null;
  const problem = leaveDraftProblem(draft) ?? (needsType && !typeId ? 'Pick a type of leave.' : null);
  const whoOptions = usePersonOptions(people, { label: youFirst });
  const body = leaveDraftBody(draft);

  const { data: quote } = useQuery({
    queryKey: ['leave', 'quote', subject, typeChosen, body.startsOn, body.endsOn, body.part, record?.id],
    queryFn: () => leaveApi.quote({ ...body, userId: subject, typeId: typeChosen, leaveId: record?.id }),
    enabled: !leaveDraftProblem(draft) && !!subject,
    staleTime: 10_000,
  });

  const title = record ? 'Change leave' : forSomebodyElse ? 'Add leave' : 'Ask for leave';
  const description = record
    ? forSomebodyElse
      ? `${record.userName}'s leave. They are told about the change.`
      : record.status === 'approved'
        ? 'Changing approved leave asks for it again.'
        : 'Whoever approves your leave sees the change.'
    : forSomebodyElse
      ? 'Leave you add for somebody is approved at once, and they are told.'
      : 'Your manager approves it. Until then it shows as Leave asked. Days already gone can be asked for too.';

  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={title}
      description={description}
      submitLabel={record ? 'Save' : forSomebodyElse ? 'Add leave' : 'Ask for leave'}
      disabledReason={problem ?? undefined}
      onSubmit={async () => {
        const data = { ...body, typeId: typeChosen };
        const res = record ? await leaveApi.change(record.id, data) : await leaveApi.add({ ...data, userId: who });
        refresh();
        if (res.data.status === 'pending') toast.success(record ? 'Change asked for.' : 'Leave asked for. Your manager is told.');
        else toast.success(record ? 'Leave changed.' : 'Leave added.');
      }}
    >
      {!record && people.length > 1 && (
        <div className="space-y-2">
          <Label htmlFor="leavePerson">Whose leave</Label>
          <SearchSelect id="leavePerson" value={who} onChange={setWho} options={whoOptions} searchPlaceholder="Search people" />
        </div>
      )}

      {needsType && (
        <div className="space-y-2">
          <Label htmlFor="leaveType">Type of leave</Label>
          <Select value={typeId} onValueChange={setTypeId}>
            <SelectTrigger id="leaveType">
              <SelectValue placeholder="Pick a type" />
            </SelectTrigger>
            <SelectContent>
              {untyped && <SelectItem value={NO_TYPE}>No type (not counted)</SelectItem>}
              {types.map((t) => (
                <SelectItem key={t.id} value={t.id}>
                  {t.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {typeId === NO_TYPE && (
            <p className="text-xs text-muted-foreground">
              This leave is from before leave types, so it counts against nothing. Give it a type to count it from now on.
            </p>
          )}
        </div>
      )}

      <div className="grid grid-cols-2 gap-1 rounded-md bg-muted p-1" role="group" aria-label="How long">
        {[
          { half: false, label: 'Whole days' },
          { half: true, label: 'Half a day' },
        ].map((option) => (
          <button
            key={option.label}
            type="button"
            aria-pressed={draft.half === option.half}
            onClick={() => set({ half: option.half })}
            className={cn(
              'rounded px-2 py-1.5 text-sm font-medium transition-colors',
              draft.half === option.half ? 'bg-background shadow-sm' : 'text-muted-foreground hover:text-foreground'
            )}
          >
            {option.label}
          </button>
        ))}
      </div>

      {draft.half ? (
        <div className="grid grid-cols-2 gap-2">
          <div className="min-w-0 space-y-2">
            <Label htmlFor="leaveDay">Day</Label>
            <Input id="leaveDay" type="date" value={draft.startsOn} onChange={(e) => set({ startsOn: e.target.value })} />
          </div>
          <div className="min-w-0 space-y-2">
            <Label htmlFor="leaveHalf">Which half</Label>
            <Select value={draft.part} onValueChange={(v) => set({ part: v as LeaveDraft['part'] })}>
              <SelectTrigger id="leaveHalf">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="morning">Morning</SelectItem>
                <SelectItem value="afternoon">Afternoon</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>
      ) : (
        <div className="grid grid-cols-2 gap-2">
          <div className="min-w-0 space-y-2">
            <Label htmlFor="leaveFirst">First day</Label>
            <Input
              id="leaveFirst"
              type="date"
              value={draft.startsOn}
              onChange={(e) => {
                const startsOn = e.target.value;
                // Moving the start past the end takes the end along.
                set({ startsOn, endsOn: draft.endsOn && draft.endsOn < startsOn ? startsOn : draft.endsOn });
              }}
            />
          </div>
          <div className="min-w-0 space-y-2">
            <Label htmlFor="leaveLast">Last day</Label>
            <Input id="leaveLast" type="date" value={draft.endsOn} min={draft.startsOn} onChange={(e) => set({ endsOn: e.target.value })} />
          </div>
          <p className="col-span-2 text-xs text-muted-foreground">Leave the last day empty if there is no return date yet.</p>
        </div>
      )}

      {quote && (!needsType || typeId) && (
        <p
          data-testid="leave-quote"
          className={cn(
            'rounded-md px-3 py-2 text-sm',
            quote.overBy > 0
              ? 'bg-amber-50 text-amber-900 dark:bg-amber-950/50 dark:text-amber-200'
              : 'bg-muted text-foreground'
          )}
        >
          {quoteText(quote)}
          {quote.overBy > 0 && !forSomebodyElse && ' You can still ask; whoever approves it decides.'}
        </p>
      )}

      <div className="space-y-2">
        <Label htmlFor="leaveNote">
          Note <span className="font-normal text-muted-foreground">(optional)</span>
        </Label>
        <Input
          id="leaveNote"
          value={draft.note}
          maxLength={200}
          onChange={(e) => set({ note: e.target.value })}
          placeholder="Family wedding"
        />
        <p className="text-xs text-muted-foreground">Only the person, their managers and administrators see it.</p>
      </div>

      {problem && draft.startsOn && (
        <p role="alert" className={cn('text-sm', DANGER_TEXT)}>
          {problem}
        </p>
      )}
    </FormDialog>
  );
}

function RemoveDialog({ record, today, own, onClose }: { record: LeaveRecord; today: string; own: boolean; onClose: () => void }) {
  const toast = useToast();
  const refresh = useRefreshLeave();
  const kind = own ? ownRemoval(record, today) : 'remove';
  const what = describeLeave(record, today);
  const copy = {
    withdraw: { title: 'Withdraw this request?', description: `${what}. Nobody needs to decide it any more.`, done: 'Request withdrawn.' },
    cancel: { title: 'Cancel this leave?', description: `${what}. It was approved; cancelling it gives the days back.`, done: 'Leave cancelled.' },
    clear: { title: 'Remove this request?', description: `${what}. It was turned down. Its history is kept.`, done: 'Request removed.' },
    remove: {
      title: 'Remove this leave?',
      description: `${record.userName}, ${what}. Those days count as if there had been no leave. Its history is kept.`,
      done: 'Leave removed.',
    },
  }[kind ?? 'remove'];
  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={copy.title}
      description={copy.description}
      submitLabel={kind === 'withdraw' ? 'Withdraw' : kind === 'cancel' ? 'Cancel leave' : 'Remove'}
      destructive
      onSubmit={async () => {
        await leaveApi.remove(record.id);
        refresh();
        toast.success(copy.done);
      }}
    />
  );
}

function HistoryDialog({ record, today, onClose }: { record: LeaveRecord; today: string; onClose: () => void }) {
  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['leave-history', record.id],
    queryFn: () => leaveApi.history(record.id).then((res) => res.data),
  });
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>History</DialogTitle>
          <DialogDescription>
            {record.userName}, {describeLeave(record, today)}
          </DialogDescription>
        </DialogHeader>
        {isPending ? (
          <LoadingState label="Loading the history" />
        ) : !data ? (
          <ErrorState error={error} fallback="Could not load the history." onRetry={() => refetch()} />
        ) : (
          <ol className="space-y-2">
            {data.map((c, i) => (
              <li key={i} className="text-sm">
                <p className="break-anywhere">{describeChange(c, today)}</p>
                <p className="text-xs tabular-nums text-muted-foreground">
                  {new Date(c.at).toLocaleString('en-US', { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' })}
                  {c.typeName && ` · ${c.typeName}`}
                  {c.note && ` · ${c.note}`}
                </p>
              </li>
            ))}
          </ol>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function Holidays({
  today,
  keeps,
  keptUnderOrganization = false,
}: {
  today: string;
  /** Whether this list is where they are added and removed. */
  keeps: boolean;
  /** Read here, but this person keeps them under Organization. */
  keptUnderOrganization?: boolean;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const range = holidayRange(today);
  const [date, setDate] = useState('');
  const [name, setName] = useState('');
  const [saving, setSaving] = useState(false);
  const [removing, setRemoving] = useState<Holiday | null>(null);
  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['holidays', range.from, range.to],
    queryFn: () => holidaysApi.list(range).then((res) => res.data),
  });
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['holidays'] });
    void queryClient.invalidateQueries({ queryKey: ['attendance'] });
    void queryClient.invalidateQueries({ queryKey: ['calendar'] });
    // A holiday never counts as leave, so balances move too.
    void queryClient.invalidateQueries({ queryKey: ['leave'] });
  };

  return (
    <section aria-label="Holidays" className="space-y-2">
      <h2 className="text-sm font-semibold">Holidays</h2>
      <p className="text-sm text-muted-foreground">
        Days the whole organization is off.{' '}
        {keeps ? (
          'They show on everybody\'s calendar, nobody is expected at a stand-up on them, and leave never counts them.'
        ) : keptUnderOrganization ? (
          <>
            You keep this list under{' '}
            <Link to="/organization?tab=leave" className="underline underline-offset-2 hover:text-foreground">
              Organization, Leave &amp; holidays
            </Link>
            .
          </>
        ) : (
          'An administrator keeps this list.'
        )}
      </p>
      {keeps && (
        <form
          className="flex flex-col gap-2 sm:flex-row sm:items-end"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!date || !name.trim() || saving) return;
            setSaving(true);
            try {
              await holidaysApi.add({ date, name: name.trim() });
              setDate('');
              setName('');
              refresh();
              toast.success('Holiday added.');
            } catch (err) {
              toast.error(apiErrorMessage(err, 'Could not add the holiday.'));
            } finally {
              setSaving(false);
            }
          }}
        >
          <div className="min-w-0 space-y-1 sm:w-44">
            <Label htmlFor="holidayDate" className="text-xs">
              Date
            </Label>
            <Input id="holidayDate" type="date" className="h-9" value={date} onChange={(e) => setDate(e.target.value)} />
          </div>
          <div className="min-w-0 flex-1 space-y-1">
            <Label htmlFor="holidayName" className="text-xs">
              Name
            </Label>
            <Input id="holidayName" className="h-9" value={name} maxLength={120} placeholder="Diwali" onChange={(e) => setName(e.target.value)} />
          </div>
          <Button type="submit" variant="outline" className="h-9" disabled={!date || !name.trim() || saving}>
            Add holiday
          </Button>
        </form>
      )}
      {isPending ? (
        <LoadingState label="Loading holidays" />
      ) : !data ? (
        <ErrorState error={error} fallback="Could not load holidays." onRetry={() => refetch()} />
      ) : data.length === 0 ? (
        <EmptyState title="No holidays this year or next." />
      ) : (
        <ul className="divide-y divide-border rounded-lg border border-border bg-card">
          {data.map((h) => (
            <li key={h.id} className={cn('flex items-center gap-2 px-3 py-2 text-sm', h.date < today && 'text-muted-foreground')}>
              <span className="w-36 shrink-0 tabular-nums">{dayLabel(h.date, today)}</span>
              <span className="min-w-0 flex-1 break-anywhere">{h.name}</span>
              {keeps && (
                <Button variant="ghost" size="icon" className="h-8 w-8 shrink-0" aria-label={`Remove ${h.name}`} title="Remove" onClick={() => setRemoving(h)}>
                  <Trash className="h-4 w-4" />
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {removing && (
        <FormDialog
          open
          onOpenChange={(open) => !open && setRemoving(null)}
          title={`Remove ${removing.name}?`}
          description={`${dayLabel(removing.date, today)} becomes an ordinary day, so anybody who missed a stand-up then counts as absent.`}
          submitLabel="Remove"
          destructive
          onSubmit={async () => {
            await holidaysApi.remove(removing.id);
            refresh();
            toast.success('Holiday removed.');
          }}
        />
      )}
    </section>
  );
}
