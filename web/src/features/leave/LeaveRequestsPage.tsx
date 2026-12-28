import { useState } from 'react';
import { RichText } from '@/shared/richText/RichText';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, Check, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Label } from '@/shared/components/ui/label';
import { Textarea } from '@/shared/components/ui/textarea';
import { FormDialog } from '@/shared/components/FormDialog';
import { leaveApi, localToday, type LeaveRequest } from '@/shared/api/client';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { EmptyState, ErrorState, LoadingState } from '@/features/tasks/dashboard/parts';
import { daysText, describeLeave } from './leave';
import { LeaveStatusBadge, decisionText } from './LeavePage';

/**
 * Leave waiting for whoever opens this, from the people whose leave they decide:
 * their reports on the org chart, or, for an approver, anybody. Waiting first,
 * oldest first, each with what it does to the person's allowance; then what
 * was decided in the last 30 days.
 */
export function LeaveRequestsPage() {
  const today = localToday();
  const [deciding, setDeciding] = useState<{ request: LeaveRequest; approve: boolean } | null>(null);
  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['leave', 'requests'],
    queryFn: () => leaveApi.requests(),
  });

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-3xl space-y-6 p-3 md:p-6">
        <div className="min-w-0 space-y-1">
          <Link to="/leave" className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            Leave
          </Link>
          <h1 className="text-xl font-bold">Leave requests</h1>
          <p className="text-sm text-muted-foreground">
            Leave the people you approve have asked for. Until you decide, it shows as Leave asked. Going over an
            allowance is allowed; it is for you to decide.
          </p>
        </div>

        {isPending ? (
          <LoadingState label="Loading requests" />
        ) : !data ? (
          <ErrorState error={error} fallback="Could not load the requests." onRetry={() => refetch()} />
        ) : (
          <>
            <section aria-label="Waiting" className="space-y-2">
              <h2 className="text-sm font-semibold">Waiting for you</h2>
              {data.pending.length === 0 ? (
                <EmptyState title="Nothing waiting." hint="You are told when somebody asks for leave." />
              ) : (
                <ul className="divide-y divide-border rounded-lg border border-border bg-card">
                  {data.pending.map((r) => (
                    <li key={r.id} className="space-y-2 px-3 py-3" aria-label={`${r.userName}, ${describeLeave(r, today)}`}>
                      <RequestSummary request={r} today={today} />
                      <div className="flex flex-wrap gap-2">
                        <Button size="sm" className="h-8" onClick={() => setDeciding({ request: r, approve: true })}>
                          <Check className="mr-1.5 h-4 w-4" aria-hidden="true" />
                          Approve
                        </Button>
                        <Button size="sm" variant="outline" className="h-8" onClick={() => setDeciding({ request: r, approve: false })}>
                          <X className="mr-1.5 h-4 w-4" aria-hidden="true" />
                          Turn down
                        </Button>
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section aria-label="Decided lately" className="space-y-2">
              <h2 className="text-sm font-semibold">Decided in the last 30 days</h2>
              {data.recent.length === 0 ? (
                <EmptyState title="Nothing decided lately." />
              ) : (
                <ul className="divide-y divide-border rounded-lg border border-border bg-card">
                  {data.recent.map((r) => (
                    <li key={r.id} className="space-y-1 px-3 py-2.5">
                      <RequestSummary request={r} today={today} decided />
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </>
        )}
      </div>
      {deciding && <DecideDialog {...deciding} today={today} onClose={() => setDeciding(null)} />}
    </div>
  );
}

/** Who, which days, how many, and what it leaves them, with the over flag. */
function RequestSummary({ request: r, today, decided = false }: { request: LeaveRequest; today: string; decided?: boolean }) {
  const asked = new Date(r.addedAt).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  const decision = decided ? decisionText(r) : null;
  return (
    <div className="min-w-0 space-y-1">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <p className="min-w-0 break-anywhere text-sm font-medium">
          {r.userName}: {describeLeave(r, today)}
        </p>
        {decided && <LeaveStatusBadge status={r.status} />}
      </div>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
        <span>
          {[
            r.typeName,
            r.days !== undefined ? daysText(r.days) : '',
            !decided && r.left !== null && r.overBy === 0 ? `${daysText(r.left)} left after` : '',
            !decided ? `asked on ${asked}` : '',
          ]
            .filter(Boolean)
            .join(', ')
            .replace(/^./, (c) => c.toUpperCase())}
        </span>
        {!decided && r.overBy > 0 && (
          <span
            className="rounded-full bg-amber-100 px-2 py-0.5 font-medium text-amber-900 dark:bg-amber-950 dark:text-amber-200"
            data-testid="over-allowance"
          >
            Over the allowance by {daysText(r.overBy)}
          </span>
        )}
      </div>
      {r.note && <RichText text={r.note} flavor="markdown" className="text-sm text-muted-foreground" />}
      {decision && (
        <p className={cn('break-anywhere text-xs', r.status === 'rejected' ? 'text-red-700 dark:text-red-400' : 'text-muted-foreground')}>
          {decision}
        </p>
      )}
    </div>
  );
}

function DecideDialog({
  request: r,
  approve,
  today,
  onClose,
}: {
  request: LeaveRequest;
  approve: boolean;
  today: string;
  onClose: () => void;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [note, setNote] = useState('');
  const days = r.days !== undefined ? `, ${daysText(r.days)}` : '';
  const over = r.overBy > 0 ? ` It is over the allowance by ${daysText(r.overBy)}.` : '';
  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={approve ? 'Approve this leave?' : 'Turn down this leave?'}
      description={`${r.userName}, ${describeLeave(r, today)}${days}.${over} ${r.userName.split(' ')[0]} is told either way.`}
      submitLabel={approve ? 'Approve' : 'Turn down'}
      destructive={!approve}
      disabledReason={note.trim().length > 200 ? 'Keep the note under 200 characters.' : undefined}
      onSubmit={async () => {
        if (approve) await leaveApi.approve(r.id, note.trim());
        else await leaveApi.reject(r.id, note.trim());
        void queryClient.invalidateQueries({ queryKey: ['leave'] });
        void queryClient.invalidateQueries({ queryKey: ['attendance'] });
        void queryClient.invalidateQueries({ queryKey: ['calendar'] });
        toast.success(approve ? 'Leave approved.' : 'Leave turned down.');
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="decisionNote">
          Note <span className="font-normal text-muted-foreground">(optional)</span>
        </Label>
        <Textarea
          id="decisionNote"
          rows={2}
          maxLength={200}
          value={note}
          onChange={(e) => setNote(e.target.value)}
          placeholder={approve ? 'Enjoy the break' : 'We need you for the release that week'}
        />
        <p className="text-xs text-muted-foreground">{r.userName.split(' ')[0]} reads it with the decision.</p>
      </div>
    </FormDialog>
  );
}
