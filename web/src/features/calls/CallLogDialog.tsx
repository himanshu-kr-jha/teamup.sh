import { useQuery } from '@tanstack/react-query';
import { TriangleExclamationPoint } from 'lucide-react';
import { useDelayedFlag } from '@teamup/ui/skeleton';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { Button } from '@teamup/ui/button';
import { callsApi } from '@/shared/api/client';
import { apiErrorMessage, isClientError } from '@/shared/api/errors';
import { cn, formatDate, formatTime } from '@/shared/utils/cn';
import { CALL_SURFACE } from './controlLook';
import { describeEvent, formatMinutes, orderEvents, peopleFromSessions } from './callLog';
import { callName } from './callTitle';
import { ChatTranscript } from './MeetingChat';
import { CallRecordings } from './Recording';

/**
 * Who asked to join, who let them in, who came, when they left, who shared. The
 * server decides who may read it; anybody else gets a plain answer rather than a
 * button quietly missing.
 */
export function CallLogDialog({
  callId,
  open,
  onOpenChange,
  live,
}: {
  callId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Still going, so keep it up to date while it is open. */
  live?: boolean;
}) {
  // Which call it is, as you call it: the dialog opens from a list of them.
  const { data: call } = useQuery({
    queryKey: ['call', callId],
    queryFn: () => callsApi.get(callId).then((res) => res.data),
    enabled: open,
    staleTime: 60_000,
    retry: false,
  });
  const name = call ? callName(call, '') : '';

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className={cn(live && CALL_SURFACE, 'max-w-xl')}>
        <DialogHeader>
          <DialogTitle>Call log</DialogTitle>
          <DialogDescription className="break-anywhere">
            {name ? `${name}: everything` : 'Everything'} that happened in this call. It cannot be edited.
          </DialogDescription>
        </DialogHeader>
        {open && <CallLogBody callId={callId} live={live} />}
      </DialogContent>
    </Dialog>
  );
}

/** The wait for a log: nothing for 300 ms, so a quick one does not flash, then a quiet row. */
function LoadingRow() {
  const shown = useDelayedFlag(true);
  return (
    <div role="status" aria-label="Loading the log" className="flex min-h-10 items-center gap-2 px-1 py-3 text-small text-muted-foreground">
      {shown && (
        <>
          <span className="size-2 animate-pulse rounded-full bg-muted-foreground/50" aria-hidden="true" />
          Loading the log
        </>
      )}
    </div>
  );
}

/**
 * The log itself: the recording, who was there, what happened and the call's
 * chat. In the dialog, and in the Past calls tab beside the list.
 */
export function CallLogBody({ callId, live }: { callId: string; live?: boolean }) {
  const { data, error, isPending, refetch } = useQuery({
    queryKey: ['call-log', callId],
    queryFn: () => callsApi.log(callId).then((res) => res.data),
    staleTime: 5_000,
    retry: false,
    refetchInterval: live ? 10_000 : false,
  });

  // What was written in the meeting's chat stays with the call.
  const { data: chat } = useQuery({
    queryKey: ['call-chat', callId],
    queryFn: () => callsApi.chat(callId).then((res) => res.data.messages),
    enabled: !!data,
    staleTime: 5_000,
    retry: false,
    refetchInterval: live ? 10_000 : false,
  });

  const people = data ? peopleFromSessions(data.sessions ?? []) : [];
  const events = orderEvents(data?.events ?? []);

  return (
    <>
        {isPending ? (
          <LoadingRow />
        ) : !data ? (
          <div role="alert" className="py-8 text-center text-sm">
            <TriangleExclamationPoint className="mx-auto mb-2 h-5 w-5 text-muted-foreground" aria-hidden="true" />
            {isClientError(error) ? (
              <p>You do not have access to the log of this call.</p>
            ) : (
              <>
                <p>{apiErrorMessage(error, 'Could not load the log.')}</p>
                <Button variant="outline" size="sm" className="mt-3" onClick={() => refetch()}>
                  Try again
                </Button>
              </>
            )}
          </div>
        ) : (
          <div className="min-w-0 space-y-4">
            <CallRecordings callId={callId} />

            {!data.attendanceRecorded && (
              <p className="rounded-md border border-border bg-muted/50 p-3 text-sm" role="note">
                <span className="font-medium">No attendance data for this call.</span>{' '}
                The media server never reported a connection. Either nobody connected, or its reports did
                not reach TeamUp, so this does not show that nobody attended.
              </p>
            )}

            {data.attendanceRecorded && (
              <section>
                <h3 className="mb-1 text-sm font-medium">Who was there</h3>
                <ul className="divide-y divide-border rounded-md border border-border">
                  {people.map((person) => (
                    <li key={person.userId} className="flex flex-wrap items-baseline justify-between gap-x-3 px-3 py-2 text-sm">
                      <span className="min-w-0 break-anywhere font-medium">{person.name}</span>
                      <span className="text-xs tabular-nums text-muted-foreground">
                        {stretchesText(person.stretches)}
                        {', '}
                        {formatMinutes(person.minutes)}
                        {person.sessions > 1 && `, ${person.sessions} connections`}
                      </span>
                    </li>
                  ))}
                </ul>
              </section>
            )}

            <section>
              <h3 className="mb-1 text-sm font-medium">What happened</h3>
              {events.length === 0 ? (
                <p className="text-sm text-muted-foreground">Nothing recorded yet.</p>
              ) : (
                <ol className="max-h-72 divide-y divide-border overflow-y-auto rounded-md border border-border">
                  {events.map((event) => (
                    <li key={event.id} className="flex items-baseline justify-between gap-3 px-3 py-1.5 text-sm">
                      <span className="min-w-0 break-anywhere">{describeEvent(event)}</span>
                      <time
                        dateTime={event.at}
                        title={formatDate(event.at)}
                        className="shrink-0 text-xs tabular-nums text-muted-foreground"
                      >
                        {formatTime(event.at)}
                      </time>
                    </li>
                  ))}
                </ol>
              )}
            </section>

            {!!chat?.length && (
              <section>
                <h3 className="mb-1 text-sm font-medium">Chat</h3>
                <ChatTranscript callId={callId} messages={chat} />
              </section>
            )}
          </div>
        )}
    </>
  );
}

/** Each time they were there: "08:30 to 09:35 and 20:17 to 20:18". */
function stretchesText(stretches: { from: string; to: string | null }[]): string {
  const spans = stretches.map((s) => `${formatTime(s.from)} to ${s.to ? formatTime(s.to) : 'now'}`);
  if (spans.length === 0) return 'Unknown';
  if (spans.length === 1) return spans[0];
  return `${spans.slice(0, -1).join(', ')} and ${spans[spans.length - 1]}`;
}
