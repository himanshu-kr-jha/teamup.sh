import { useState } from 'react';
import { RichText } from '@/shared/richText/RichText';
import { PERMS, can, readsNotes } from '@/shared/permissions';
import { GuestAccess } from '@/features/calls/GuestAccess';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { CalendarClock, ExternalLink, NotebookPen, RotateCcwClock, LoaderCircle, Pencil, Repeat, Timer, Trash, Video } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { calendarApi, meetingsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { cn, formatDate, formatTime } from '@/shared/utils/cn';
import { useAuth } from '@/features/auth/AuthProvider';
import { AnswerButtons } from '@/features/mail/AnswerButtons';
import { inviteStateWord, normalizeInviteState, type InviteState } from '@/features/mail/invites';
import { CallLogDialog } from '@/features/calls/CallLogDialog';
import { useJoinStanding } from '@/features/calls/standing/StandingMeetings';
import { JOIN_EARLY_MINUTES, extendedText, itemLabel, joinTarget, kindLabel, meetingMissed, meetingStillOn, type CalendarItem } from './layout';
import { ScopeDialog } from './ScopeDialog';
import type { SeriesScope } from './recurrence';

const CANCELLED: Record<SeriesScope, string> = {
  one: 'This meeting is cancelled. The others in the series go ahead, and everybody invited has been told.',
  following: 'This and the following meetings are cancelled. Everybody invited has been told.',
  all: 'All the meetings to come are cancelled. Everybody invited has been told.',
};

const SOURCE_LABEL: Record<string, string> = {
  block: 'Your time',
  meeting: 'Scheduled meeting',
  call: 'Call',
  standing: 'Standing meeting',
  google: 'From Google Calendar',
  mail: 'Invitation by mail',
};

type Swatch = 'busy' | 'focus' | 'entry' | 'google' | 'open';
const SWATCH: Record<Swatch, string> = {
  busy: 'bg-primary',
  focus: 'bg-warning',
  entry: 'bg-foreground/50',
  google: 'bg-info',
  open: 'border border-dashed border-success',
};
/** The colour the thing has on the grid, as a small square beside its name. */
function swatchOf(item: CalendarItem): Swatch {
  if (item.kind === 'focus' || item.kind === 'entry' || item.kind === 'open') return item.kind;
  return item.source === 'google' ? 'google' : 'busy';
}

/** One thing on a calendar, and whatever may be done with it. */
/** The days of an event of whole days: "Dec 27, 2026, all day", or from one day to its last. */
function allDayText(item: CalendarItem): string {
  const first = formatDate(item.startsAt);
  const last = formatDate(new Date(new Date(item.endsAt).getTime() - 1).toISOString());
  return last === first ? `${first}, all day` : `${first} to ${last}, all day`;
}

export function EventDialog({
  item,
  own,
  now,
  people,
  onClose,
  onEditBlock,
  onEditMeeting,
}: {
  item: CalendarItem;
  own: boolean;
  now: Date;
  people: { id: string; name: string }[];
  onClose: () => void;
  onEditBlock: (item: CalendarItem) => void;
  onEditMeeting: (item: CalendarItem) => void;
}) {
  const { user } = useAuth();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const toast = useToast();
  const { joinStanding, joining } = useJoinStanding();
  const [confirming, setConfirming] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [showingLog, setShowingLog] = useState(false);
  // An event made from an invitation by mail: where it stands, and the answer that can change it.
  const [answered, setAnswered] = useState<InviteState | undefined>(undefined);
  const inviteState = item.source === 'mail' ? (answered ?? normalizeInviteState(item.inviteState) ?? 'invited') : undefined;

  // The organizer is named on their own line.
  const invited = (item.inviteeIds ?? []).filter((id) => id !== item.organizerId);
  const nameOf = (id: string) => (id === user?.id ? 'You' : people.find((p) => p.id === id)?.name ?? 'Somebody');
  // Somebody else's calendar is only to be read (decision 64): what is on it is
  // changed, joined or shared from the calendar of whoever it belongs to.
  const target = own ? joinTarget(item, now) : null;
  const ownBlock = own && item.source === 'block' && !!item.id;
  const isAdmin = can(user, PERMS.meetingsAll);
  // Both are checked again by the server, which is what really decides.
  const canChangeMeeting =
    own &&
    item.source === 'meeting' &&
    item.status === 'scheduled' &&
    !!item.callId &&
    (item.organizerId === user?.id || isAdmin);
  // Nobody is offered a log that can only refuse them, as a standing meeting's does.
  const hasLog =
    !!item.callId && item.canReadLog !== false && (item.source === 'call' || item.status === 'active' || item.status === 'ended');
  const stillOn = item.source === 'meeting' && meetingStillOn({ status: item.status, scheduledEnd: item.endsAt }, now);
  // Nobody started it, and its time is up. It can still be moved to a new time.
  const missed = item.source === 'meeting' && meetingMissed({ status: item.status, scheduledEnd: item.endsAt }, now);
  const startsLater =
    item.source === 'meeting' &&
    (item.status === 'scheduled' || stillOn) &&
    new Date(item.startsAt).getTime() - JOIN_EARLY_MINUTES * 60_000 > now.getTime();

  const sameDay = new Date(item.startsAt).toDateString() === new Date(item.endsAt).toDateString();
  // The minutes of a meeting that happened, for whoever is given meeting notes.
  const notesLink =
    own && item.callId && item.status === 'ended' && !missed && (item.source === 'meeting' || item.source === 'call') && readsNotes(user)
      ? `/calls/${item.callId}/minutes`
      : null;
  const series = !!item.seriesId && item.source === 'meeting';

  const remove = async (scope?: SeriesScope) => {
    setRemoving(true);
    try {
      if (ownBlock) await calendarApi.deleteBlock(item.id!);
      else await meetingsApi.cancel(item.callId!, scope);
      await queryClient.invalidateQueries({ queryKey: ['calendar'] });
      await queryClient.invalidateQueries({ queryKey: ['calls'] });
      toast.success(
        ownBlock ? 'Removed from your calendar.' : scope ? CANCELLED[scope] : 'Meeting cancelled. Everybody invited has been told.'
      );
      onClose();
    } catch (err) {
      toast.error(apiErrorMessage(err, ownBlock ? 'Could not remove that.' : 'Could not cancel the meeting.'));
      setRemoving(false);
      setConfirming(false);
    }
  };

  return (
    <>
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-start gap-2.5 break-anywhere pr-6 text-section">
              <span className={cn('mt-1.5 size-3 shrink-0 rounded-sm', SWATCH[swatchOf(item)])} aria-hidden="true" />
              <span className="min-w-0">{itemLabel(item)}</span>
            </DialogTitle>
            <DialogDescription className="pl-[1.375rem] tabular-nums">
              {item.allDay ? (
                allDayText(item)
              ) : (
                <>
                  {formatDate(item.startsAt)}, {formatTime(item.startsAt)} to{' '}
                  {sameDay ? formatTime(item.endsAt) : `${formatDate(item.endsAt)}, ${formatTime(item.endsAt)}`}
                </>
              )}
            </DialogDescription>
          </DialogHeader>

          <div className="min-w-0 space-y-2 text-small">
            <p className="flex items-center gap-2 text-muted-foreground">
              <CalendarClock className="h-4 w-4 shrink-0" aria-hidden="true" />
              {item.kind === 'entry'
                ? own
                  ? 'Your entry'
                  : 'Entry'
                : item.source === 'block' && !own
                  ? kindLabel(item.kind)
                  : SOURCE_LABEL[item.source ?? ''] ?? kindLabel(item.kind)}
              {item.status === 'ended' && !stillOn && ', finished'}
              {missed && ', missed'}
              {item.status === 'active' && ', happening now'}
            </p>
            {series && item.repeats && (
              <p className="flex items-start gap-2 text-foreground" data-testid="event-repeats">
                <Repeat className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                <span className="min-w-0 break-anywhere">{item.repeats}</span>
              </p>
            )}
            {inviteState && (
              <p className="flex items-center gap-2 text-foreground">
                <span className="text-muted-foreground">Your answer: </span>
                <span className="rounded-full bg-muted px-2 py-0.5 text-caption font-medium" data-testid="invite-state" data-state={inviteState}>
                  {inviteStateWord(inviteState)}
                </span>
              </p>
            )}
            {item.location && item.source === 'mail' && (
              <p className="break-anywhere">
                <span className="text-muted-foreground">Where: </span>
                {item.location}
              </p>
            )}
            {item.source === 'mail' && item.organizer && (
              <p className="break-anywhere">
                <span className="text-muted-foreground">Organizer: </span>
                {item.organizer}
              </p>
            )}
            {item.details && (
              <RichText text={item.details} flavor="markdown" className="rounded-md bg-muted/50 p-2 text-foreground" />
            )}
            {extendedText(item) && (
              <p className="flex items-center gap-2 font-medium text-foreground">
                <Timer className="h-4 w-4 shrink-0" aria-hidden="true" />
                {extendedText(item)}
              </p>
            )}
            {item.organizerId && (
              <p className="break-anywhere">
                <span className="text-muted-foreground">Organizer: </span>
                {nameOf(item.organizerId)}
              </p>
            )}
            {invited.length > 0 && (
              <p className="break-anywhere">
                <span className="text-muted-foreground">Invited: </span>
                {invited.map(nameOf).join(', ')}
              </p>
            )}
            {item.source === 'google' && own && (
              <p className="text-muted-foreground">Change it in Google Calendar; TeamUp shows it as it is there.</p>
            )}
            {item.link && (
              <a
                href={item.link}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 font-medium text-primary hover:underline"
              >
                <ExternalLink className="h-4 w-4" aria-hidden="true" />
                {item.source === 'mail' ? 'Open the link' : 'Open in Google Calendar'}
              </a>
            )}
            {inviteState && own && item.inviteId && inviteState !== 'cancelled' && (
              <AnswerButtons inviteId={item.inviteId} state={inviteState} onState={setAnswered} />
            )}
            {missed && (
              <p className="text-muted-foreground">
                Nobody joined it before it ended.{canChangeMeeting && ' Edit it to move it to a new time.'}
              </p>
            )}
            {startsLater && own && (
              <p className="text-muted-foreground">You can join from {JOIN_EARLY_MINUTES} minutes before it starts.</p>
            )}
          </div>

          {/* Guests from outside, for a meeting that is still to come or on. */}
          {own && item.source === 'meeting' && item.callId && (item.status === 'scheduled' || item.status === 'active' || stillOn) && !missed && (
            <GuestAccess callId={item.callId} title={item.title} />
          )}

          {confirming && !series ? (
            <DialogFooter className="gap-2">
              <p className="mr-auto self-center text-sm">
                {ownBlock ? 'Remove this from your calendar?' : 'Cancel this meeting for everybody?'}
              </p>
              <Button variant="outline" disabled={removing} onClick={() => setConfirming(false)}>
                Keep it
              </Button>
              <Button variant="destructive" disabled={removing} onClick={() => void remove()}>
                {removing && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                {ownBlock ? 'Remove' : 'Cancel meeting'}
              </Button>
            </DialogFooter>
          ) : (
            (target || ownBlock || canChangeMeeting || hasLog || notesLink) && (
              <DialogFooter className="flex-row flex-wrap items-center gap-2 sm:justify-start sm:space-x-0">
                {target && (
                  <Button
                    className="min-w-32 flex-1"
                    disabled={joining !== null}
                    onClick={() => {
                      if (target.type === 'call') {
                        onClose();
                        navigate(`/calls/${target.callId}`, { state: { join: true } });
                      } else {
                        void joinStanding(target.standingMeetingId).then(onClose);
                      }
                    }}
                  >
                    {joining !== null ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <Video aria-hidden="true" />}
                    Join now
                  </Button>
                )}
                {(ownBlock || canChangeMeeting) && (
                  <IconButton label="Edit" variant="outline" onClick={() => (ownBlock ? onEditBlock(item) : onEditMeeting(item))}>
                    <Pencil aria-hidden="true" />
                  </IconButton>
                )}
                {hasLog && (
                  <Button variant="outline" onClick={() => setShowingLog(true)}>
                    <RotateCcwClock aria-hidden="true" />
                    Log
                  </Button>
                )}
                {notesLink && (
                  <Button variant="outline" asChild>
                    <Link to={notesLink} onClick={onClose}>
                      <NotebookPen aria-hidden="true" />
                      Notes
                    </Link>
                  </Button>
                )}
                {(ownBlock || canChangeMeeting) && (
                  <Button variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setConfirming(true)}>
                    <Trash aria-hidden="true" />
                    {ownBlock ? 'Remove' : 'Cancel meeting'}
                  </Button>
                )}
              </DialogFooter>
            )
          )}
        </DialogContent>
      </Dialog>
      {item.callId && (
        <CallLogDialog callId={item.callId} open={showingLog} onOpenChange={setShowingLog} live={item.status === 'active'} />
      )}
      {series && (
        <ScopeDialog
          open={confirming}
          title="Cancel recurring meeting"
          description="Everybody invited is told, and guests from outside are sent the change."
          confirmLabel="Cancel meetings"
          destructive
          busy={removing}
          onChoose={(scope) => void remove(scope)}
          onCancel={() => setConfirming(false)}
        />
      )}
    </>
  );
}
