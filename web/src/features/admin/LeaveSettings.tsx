import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, ArchiveRestore, Download, Pencil, Plus } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { Switch } from '@/shared/components/ui/switch';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { FormDialog } from '@/shared/components/FormDialog';
import { SearchSelect, usePersonOptions } from '@/shared/components/SearchSelect';
import { leaveApi, localToday, type LeaveBalance, type LeaveType } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { DANGER_TEXT } from '@/features/tasks/dueDate';
import { EmptyState, ErrorState, LoadingState } from '@/features/tasks/dashboard/parts';
import { allowanceText, balanceParts, balancesCsv, daysText, joiningProblem, joiningText, longDay, WEEKDAYS } from '@/features/leave/leave';
import { useLeaveTypes } from '@/features/leave/LeavePage';

function useRefresh() {
  const queryClient = useQueryClient();
  return () => {
    void queryClient.invalidateQueries({ queryKey: ['leave-types'] });
    void queryClient.invalidateQueries({ queryKey: ['leave'] });
  };
}

/** A number of days typed in a box, or null when it is not one. */
function parseDays(raw: string): number | null {
  const n = Number(raw.trim());
  return raw.trim() !== '' && Number.isFinite(n) ? n : null;
}

// ── leave types ───────────────────────────────────────────────────────────

/**
 * The kinds of leave people pick from, for an administrator: how many days a
 * year each gives, earned a twelfth a month, and how many carry over.
 */
export function LeaveTypes() {
  const { data, isPending, error, refetch } = useLeaveTypes();
  const [editing, setEditing] = useState<LeaveType | 'new' | null>(null);
  const toast = useToast();
  const refresh = useRefresh();
  const types = data?.types ?? [];

  return (
    <section aria-label="Leave types" className="space-y-2">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold">Leave types</h2>
          <p className="text-sm text-muted-foreground">
            What people pick when they ask for leave. Days are earned a twelfth each month, on the 1st, over January to
            December, from the month somebody joined. A new type earns from January of the year it is made.
          </p>
        </div>
        <Button variant="outline" className="h-9 shrink-0" onClick={() => setEditing('new')}>
          <Plus className="mr-1.5 h-4 w-4" aria-hidden="true" />
          Add type
        </Button>
      </div>
      {isPending ? (
        <LoadingState label="Loading leave types" />
      ) : !data ? (
        <ErrorState error={error} fallback="Could not load leave types." onRetry={() => refetch()} />
      ) : types.length === 0 ? (
        <EmptyState
          title="No leave types yet."
          hint="Leave is still asked for and approved, but nothing is counted until you add one, such as Casual, 12 days a year."
        />
      ) : (
        <ul className="divide-y divide-border rounded-lg border border-border bg-card">
          {types.map((t) => (
            <li key={t.id} className={cn('flex items-center gap-2 px-3 py-2', t.archived && 'text-muted-foreground')}>
              <div className="min-w-0 flex-1">
                <p className="break-anywhere text-sm font-medium">
                  {t.name}
                  {t.archived && <span className="ml-2 text-xs font-normal">Archived</span>}
                </p>
                <p className="text-xs text-muted-foreground">{allowanceText(t)}</p>
              </div>
              <Button variant="ghost" size="icon" className="h-8 w-8 shrink-0" aria-label={`Change ${t.name}`} title="Change" onClick={() => setEditing(t)}>
                <Pencil className="h-4 w-4" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                className="h-8 w-8 shrink-0"
                aria-label={`${t.archived ? 'Bring back' : 'Archive'} ${t.name}`}
                title={t.archived ? 'Bring back' : 'Archive'}
                onClick={async () => {
                  try {
                    await leaveApi.changeType(t.id, { ...t, archived: !t.archived });
                    refresh();
                    toast.success(t.archived ? `${t.name} can be picked again.` : `${t.name} archived. Leave already taken stays.`);
                  } catch (err) {
                    toast.error(apiErrorMessage(err, 'Could not change the type.'));
                  }
                }}
              >
                {t.archived ? <ArchiveRestore className="h-4 w-4" /> : <Archive className="h-4 w-4" />}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {editing && <TypeDialog type={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
    </section>
  );
}

function TypeDialog({ type, onClose }: { type?: LeaveType; onClose: () => void }) {
  const toast = useToast();
  const refresh = useRefresh();
  const [name, setName] = useState(type?.name ?? '');
  const [limited, setLimited] = useState(type ? type.daysPerYear !== null : true);
  const [days, setDays] = useState(type?.daysPerYear != null ? String(type.daysPerYear) : '12');
  const [carry, setCarry] = useState(type ? String(type.carryOverMax) : '0');
  const perYear = parseDays(days);
  const carryOver = parseDays(carry);
  const problem = !name.trim()
    ? 'Name the type.'
    : limited && (perYear === null || perYear < 0 || perYear > 366)
      ? 'Days a year is a number from 0 to 366.'
      : limited && (carryOver === null || carryOver < 0 || carryOver > 366)
        ? 'Carry over is a number from 0 to 366.'
        : null;

  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={type ? `Change ${type.name}` : 'Add a leave type'}
      description={
        type
          ? 'A new number of days applies to the whole year, for everybody without their own.'
          : 'People pick it when they ask for leave.'
      }
      submitLabel={type ? 'Save' : 'Add type'}
      disabledReason={problem ?? undefined}
      onSubmit={async () => {
        const body = { name: name.trim(), daysPerYear: limited ? perYear : null, carryOverMax: limited ? carryOver ?? 0 : 0 };
        if (type) await leaveApi.changeType(type.id, { ...body, archived: type.archived });
        else await leaveApi.addType(body);
        refresh();
        toast.success(type ? 'Leave type saved.' : 'Leave type added.');
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="leaveTypeName">Name</Label>
        <Input id="leaveTypeName" value={name} maxLength={60} placeholder="Casual" onChange={(e) => setName(e.target.value)} />
      </div>
      <div className="flex items-center justify-between gap-3 rounded-md border border-border px-3 py-2">
        <Label htmlFor="leaveTypeLimited" className="min-w-0 cursor-pointer">
          <span className="block">Limited</span>
          <span className="block text-xs font-normal text-muted-foreground">Off for leave with no limit, such as Unpaid.</span>
        </Label>
        <Switch id="leaveTypeLimited" checked={limited} onCheckedChange={setLimited} />
      </div>
      {limited && (
        <div className="grid grid-cols-2 gap-2">
          <div className="min-w-0 space-y-2">
            <Label htmlFor="leaveTypeDays">Days a year</Label>
            <Input id="leaveTypeDays" inputMode="decimal" value={days} onChange={(e) => setDays(e.target.value)} />
          </div>
          <div className="min-w-0 space-y-2">
            <Label htmlFor="leaveTypeCarry">Carry over up to</Label>
            <Input id="leaveTypeCarry" inputMode="decimal" value={carry} onChange={(e) => setCarry(e.target.value)} />
          </div>
          <p className="col-span-2 text-xs text-muted-foreground">
            Unused days beyond the carry-over lapse on 31 December. 0 lets them all lapse.
          </p>
        </div>
      )}
      {problem && name.trim() && (
        <p role="alert" className={cn('text-sm', DANGER_TEXT)}>
          {problem}
        </p>
      )}
    </FormDialog>
  );
}

// ── working days ──────────────────────────────────────────────────────────

/** The days of the week leave counts on. */
export function WorkingDays() {
  const { data } = useLeaveTypes();
  const toast = useToast();
  const refresh = useRefresh();
  const [days, setDays] = useState<number[] | null>(null);
  const saved = data?.workingDays;
  useEffect(() => {
    if (saved) setDays(saved);
  }, [saved]);
  const [saving, setSaving] = useState(false);
  if (!days || !saved) return null;
  const changed = days.join() !== saved.join();

  return (
    <section aria-label="Working days" className="space-y-2">
      <div>
        <h2 className="text-sm font-semibold">Working days</h2>
        <p className="text-sm text-muted-foreground">Leave counts these days only, and never a holiday. A half day counts as half.</p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <div className="grid grid-cols-7 gap-1 rounded-md bg-muted p-1" role="group" aria-label="Working days">
          {WEEKDAYS.map((d) => {
            const on = days.includes(d.iso);
            return (
              <button
                key={d.iso}
                type="button"
                aria-pressed={on}
                aria-label={d.long}
                onClick={() => setDays(on ? days.filter((x) => x !== d.iso) : [...days, d.iso].sort())}
                className={cn(
                  'min-w-10 rounded px-1.5 py-1.5 text-sm font-medium transition-colors',
                  on ? 'bg-background shadow-sm' : 'text-muted-foreground hover:text-foreground'
                )}
              >
                {d.short}
              </button>
            );
          })}
        </div>
        <Button
          variant="outline"
          className="h-9"
          disabled={!changed || days.length === 0 || saving}
          onClick={async () => {
            setSaving(true);
            try {
              await leaveApi.setWorkingDays(days);
              refresh();
              toast.success('Working days saved.');
            } catch (err) {
              toast.error(apiErrorMessage(err, 'Could not save the working days.'));
            } finally {
              setSaving(false);
            }
          }}
        >
          Save
        </Button>
      </div>
    </section>
  );
}

// ── one person's allowance ────────────────────────────────────────────────

/**
 * One person's balances, with their own yearly days for a type and days added
 * or taken away, such as an opening balance or a day off for a weekend worked.
 * Every change is kept with who made it.
 */
export function PersonAllowance() {
  const { data: everybody } = useQuery({ queryKey: ['leave-people'], queryFn: () => leaveApi.people().then((r) => r.data) });
  const people = everybody ?? [];
  const [who, setWho] = useState('');
  const options = usePersonOptions(people);
  const { data: typeData } = useLeaveTypes();
  const limitedTypes = (typeData?.types ?? []).filter((t) => !t.archived && t.daysPerYear !== null);
  const [dialog, setDialog] = useState<'rate' | 'adjust' | 'joined' | null>(null);
  const person = people.find((p) => p.id === who);
  const joining = useQuery({
    queryKey: ['leave', 'joining', who],
    queryFn: () => leaveApi.joining(who),
    enabled: !!who,
  });

  const balance = useQuery({
    queryKey: ['leave', 'balance', who],
    queryFn: () => leaveApi.balance(who),
    enabled: !!who,
  });
  const history = useQuery({
    queryKey: ['leave', 'allowances', who],
    queryFn: () => leaveApi.allowances(who).then((r) => r.data),
    enabled: !!who,
  });

  if (limitedTypes.length === 0) return null;
  return (
    <section aria-label="Allowances" className="space-y-2">
      <div>
        <h2 className="text-sm font-semibold">One person&rsquo;s allowance</h2>
        <p className="text-sm text-muted-foreground">
          Give somebody their own days a year, or add or take away days with a reason, such as an opening balance or a
          weekend worked.
        </p>
      </div>
      <SearchSelect
        value={who}
        onChange={setWho}
        options={options}
        placeholder="Pick a person"
        aria-label="Whose allowance"
        searchPlaceholder="Search people"
        className="h-9 w-full sm:w-72"
      />
      {who && (
        <div className="space-y-3 rounded-lg border border-border bg-card p-3">
          {joining.data && (
            <p className="text-sm" data-testid="joining-date">
              {joiningText(joining.data)}
            </p>
          )}
          {balance.isPending ? (
            <LoadingState label="Loading the balance" />
          ) : !balance.data ? (
            <ErrorState error={balance.error} fallback="Could not load the balance." onRetry={() => balance.refetch()} />
          ) : (
            <ul className="space-y-2">
              {balance.data.balances.map((b) => (
                <li key={b.typeId} className="min-w-0 text-sm">
                  <div className="flex items-baseline justify-between gap-3">
                    <span className="min-w-0 truncate font-medium">
                      {b.typeName}
                      {b.own && b.daysPerYear !== null && (
                        <span className="ml-1.5 text-xs font-normal text-muted-foreground">own {daysText(b.daysPerYear)} a year</span>
                      )}
                    </span>
                    <span className={cn('shrink-0 font-medium tabular-nums', b.left !== null && b.left < 0 && DANGER_TEXT)}>
                      {b.left === null ? 'No limit' : `${daysText(b.left)} left`}
                    </span>
                  </div>
                  <p className="text-xs text-muted-foreground">
                    {b.left === null ? `${daysText(b.used)} used` : balanceParts(b)}
                  </p>
                </li>
              ))}
            </ul>
          )}
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" className="h-8" onClick={() => setDialog('adjust')}>
              Add or take away days
            </Button>
            <Button variant="outline" size="sm" className="h-8" onClick={() => setDialog('rate')}>
              Set their own days a year
            </Button>
            <Button variant="outline" size="sm" className="h-8" onClick={() => setDialog('joined')}>
              Joining date
            </Button>
          </div>
          {history.data && history.data.length > 0 && (
            <div className="space-y-1">
              <h3 className="text-xs font-semibold text-muted-foreground">Changes</h3>
              <ol className="space-y-1">
                {history.data.map((c) => (
                  <li key={c.id} className="break-anywhere text-xs">
                    <span className="block font-medium">
                      {c.kind === 'rate'
                        ? c.days === null
                          ? `${c.typeName}: back to the type's days`
                          : `${c.typeName}: own ${daysText(c.days)} a year`
                        : `${c.typeName}: ${c.days! > 0 ? '+' : ''}${daysText(c.days!)} for ${c.year}`}
                    </span>
                    <span className="block text-muted-foreground">
                      {c.reason && `${c.reason}. `}
                      By {c.actor?.name ?? 'somebody who has since left'} on{' '}
                      {new Date(c.at).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })}
                    </span>
                  </li>
                ))}
              </ol>
            </div>
          )}
        </div>
      )}
      {dialog === 'joined' && person && (
        <JoiningDialog userId={person.id} name={person.name} onClose={() => setDialog(null)} />
      )}
      {dialog && dialog !== 'joined' && person && (
        <AllowanceDialog
          kind={dialog}
          userId={person.id}
          name={person.name}
          types={limitedTypes}
          balances={balance.data?.balances ?? []}
          onClose={() => setDialog(null)}
        />
      )}
    </section>
  );
}

function AllowanceDialog({
  kind,
  userId,
  name,
  types,
  balances,
  onClose,
}: {
  kind: 'rate' | 'adjust';
  userId: string;
  name: string;
  types: LeaveType[];
  balances: LeaveBalance[];
  onClose: () => void;
}) {
  const toast = useToast();
  const refresh = useRefresh();
  const [typeId, setTypeId] = useState(types[0]?.id ?? '');
  const [days, setDays] = useState('');
  const [reason, setReason] = useState('');
  const n = parseDays(days);
  const current = balances.find((b) => b.typeId === typeId);
  const problem =
    kind === 'adjust'
      ? n === null || n === 0
        ? 'Say how many days, such as 2 or -1.'
        : Math.abs(n) > 366
          ? 'At most 366 days.'
          : !reason.trim()
            ? 'Say why.'
            : null
      : days.trim() !== '' && (n === null || n < 0 || n > 366)
        ? 'Days a year is a number from 0 to 366.'
        : null;

  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={kind === 'adjust' ? `Add or take away days for ${name}` : `${name}'s own days a year`}
      description={
        kind === 'adjust'
          ? 'For this year. Use a minus to take days away. The change is kept with your name.'
          : 'Instead of the type’s days, for the whole year. Leave it empty to go back to the type’s.'
      }
      submitLabel="Save"
      disabledReason={problem ?? undefined}
      onSubmit={async () => {
        if (kind === 'adjust') await leaveApi.adjust({ userId, typeId, days: n!, reason: reason.trim() });
        else await leaveApi.setRate({ userId, typeId, days: days.trim() === '' ? null : n, reason: reason.trim() });
        refresh();
        toast.success('Allowance changed.');
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="allowanceType">Type of leave</Label>
        <Select value={typeId} onValueChange={setTypeId}>
          <SelectTrigger id="allowanceType">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {types.map((t) => (
              <SelectItem key={t.id} value={t.id}>
                {t.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {current && current.left !== null && (
          <p className="text-xs text-muted-foreground">
            {daysText(current.left)} left now{current.own && current.daysPerYear !== null ? `, on their own ${daysText(current.daysPerYear)} a year` : ''}.
          </p>
        )}
      </div>
      <div className="space-y-2">
        <Label htmlFor="allowanceDays">{kind === 'adjust' ? 'Days' : 'Days a year'}</Label>
        <Input
          id="allowanceDays"
          inputMode="decimal"
          value={days}
          placeholder={kind === 'adjust' ? '2, or -1' : 'The type’s'}
          onChange={(e) => setDays(e.target.value)}
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="allowanceReason">
          Reason {kind === 'rate' && <span className="font-normal text-muted-foreground">(optional)</span>}
        </Label>
        <Input
          id="allowanceReason"
          value={reason}
          maxLength={200}
          placeholder={kind === 'adjust' ? 'Opening balance' : 'Agreed in their contract'}
          onChange={(e) => setReason(e.target.value)}
        />
      </div>
    </FormDialog>
  );
}

// ── everybody's balances ──────────────────────────────────────────────────

/** Everybody's balances this year, with a CSV of all of it. */
export function AllBalances() {
  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['leave', 'balances'],
    queryFn: () => leaveApi.balances(),
  });
  const types = useMemo(() => {
    const seen = new Map<string, string>();
    for (const p of data?.people ?? []) for (const b of p.balances) seen.set(b.typeId, b.typeName);
    return [...seen.entries()].map(([id, name]) => ({ id, name }));
  }, [data]);

  if (!isPending && data && types.length === 0) return null;
  return (
    <section aria-label="Balances" className="space-y-2">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold">Balances{data ? ` in ${data.year}` : ''}</h2>
          <p className="text-sm text-muted-foreground">What everybody has left, after what is used and asked for.</p>
        </div>
        <Button
          variant="outline"
          className="h-9 shrink-0"
          disabled={!data}
          onClick={() => {
            if (!data) return;
            const url = URL.createObjectURL(new Blob([balancesCsv(data.people)], { type: 'text/csv;charset=utf-8' }));
            const link = document.createElement('a');
            link.href = url;
            link.download = `leave-balances-${data.year}.csv`;
            document.body.appendChild(link);
            link.click();
            link.remove();
            URL.revokeObjectURL(url);
          }}
        >
          <Download className="mr-1.5 h-4 w-4" aria-hidden="true" />
          Download CSV
        </Button>
      </div>
      {isPending ? (
        <LoadingState label="Loading balances" />
      ) : !data ? (
        <ErrorState error={error} fallback="Could not load balances." onRetry={() => refetch()} />
      ) : (
        <div className="overflow-x-auto rounded-lg border border-border bg-card">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-border text-left text-xs text-muted-foreground">
                <th scope="col" className="sticky left-0 bg-card px-3 py-2 font-medium">
                  Name
                </th>
                <th scope="col" className="whitespace-nowrap px-3 py-2 font-medium">
                  Joined
                </th>
                {types.map((t) => (
                  <th key={t.id} scope="col" className="whitespace-nowrap px-3 py-2 text-right font-medium">
                    {t.name}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {data.people.map((p) => (
                <tr key={p.userId}>
                  <th scope="row" className="sticky left-0 min-w-32 bg-card px-3 py-2 text-left font-medium">
                    {p.name}
                  </th>
                  <td
                    className={cn('whitespace-nowrap px-3 py-2 tabular-nums', !p.joinedOn && 'text-muted-foreground')}
                    title={p.joinedOn ? undefined : `Not set: earned from when the account was made, ${longDay(p.accountOn)}`}
                  >
                    {p.joinedOn ? longDay(p.joinedOn) : 'Not set'}
                  </td>
                  {types.map((t) => {
                    const b = p.balances.find((x) => x.typeId === t.id);
                    const over = b?.left !== null && b?.left !== undefined && b.left < 0;
                    return (
                      <td
                        key={t.id}
                        className={cn('whitespace-nowrap px-3 py-2 text-right tabular-nums', over && DANGER_TEXT)}
                        title={b ? balanceParts(b) : undefined}
                      >
                        {!b ? '' : b.left === null ? `${daysText(b.used)} used` : `${daysText(b.left)} left`}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

/**
 * Somebody's joining date, which leave is earned from: for whoever manages
 * members or approves leave. Empty clears it, and earning then counts from
 * when their account was made.
 */
export function JoiningDialog({ userId, name, onClose }: { userId: string; name: string; onClose: () => void }) {
  const toast = useToast();
  const refresh = useRefresh();
  const today = localToday();
  const { data } = useQuery({ queryKey: ['leave', 'joining', userId], queryFn: () => leaveApi.joining(userId) });
  const [date, setDate] = useState<string | null>(null);
  const value = date ?? data?.joinedOn ?? '';
  const problem = joiningProblem(value, today);
  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={`${name}'s joining date`}
      description="Leave is earned from the month they joined. Leave it empty to count from when their account was made."
      submitLabel="Save"
      disabledReason={!data ? 'Loading.' : problem ?? undefined}
      onSubmit={async () => {
        await leaveApi.setJoining(userId, value || null);
        refresh();
        toast.success('Joining date saved.');
      }}
    >
      <JoiningField id="joiningDate" value={value} onChange={setDate} today={today} accountOn={data?.accountOn} />
    </FormDialog>
  );
}

/** The joining date box, with what it means said under it. */
export function JoiningField({
  id,
  value,
  onChange,
  today,
  accountOn,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  today: string;
  accountOn?: string;
}) {
  const problem = joiningProblem(value, today);
  return (
    <div className="space-y-2">
      <Label htmlFor={id}>
        Joining date <span className="font-normal text-muted-foreground">(optional)</span>
      </Label>
      <Input id={id} type="date" value={value} min="1970-01-01" onChange={(e) => onChange(e.target.value)} />
      {problem ? (
        <p role="alert" className={cn('text-xs', DANGER_TEXT)}>
          {problem}
        </p>
      ) : (
        <p className="text-xs text-muted-foreground">
          {value
            ? 'Leave is earned from the month of this date. A date still to come earns nothing until then.'
            : accountOn
              ? `Not set: leave is earned from when the account was made, ${longDay(accountOn)}.`
              : 'Leave is earned from the month of this date.'}
        </p>
      )}
    </div>
  );
}
