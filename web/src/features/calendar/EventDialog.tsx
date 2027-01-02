import { useState } from 'react';
import { RichText } from '@/shared/richText/RichText';
import { PERMS, can, readsNotes } from '@/shared/permissions';
import { GuestAccess } from '@/features/calls/GuestAccess';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { Ellipsis, ExternalLink, FileText, NotebookPen, RotateCcwClock, LoaderCircle, Pencil, Repeat, Timer, Trash, Video } from 'lucide-react';
import { format } from 'date-fns';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { UserAvatar, usePictures } from '@/shared/components/UserAvatar';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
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
import {
  JOIN_EARLY_MINUTES,
  extendedText,
  goingText,
  itemLabel,
  joinTarget,
  kindLabel,
  meetingBadges,
  meetingMissed,
  meetingStillOn,
  shortRange,
  type CalendarItem,
} from './layout';
import { MeetingAnswerButtons } from './MeetingAnswer';
import type { MeetingAnswer, MeetingGoing } from '@/shared/api/client';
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
  entry: 'bg-[var(--calendar-entry)]',
  google: 'bg-info',
  open: 'border border-dashed border-success',
};
/** The colour the thing has on the grid, as a small square beside its name. */
function swatchOf(item: CalendarItem): Swatch {
  if (item.kind === 'focus' || item.kind === 'entry' || item.kind === 'open') return item.kind;
  return item.source === 'google' ? 'google' : 'busy';
}

/** "Mia, Alice and Pat". */
function listWords(words: string[]): string {
  return words.length <= 1 ? (words[0] ?? '') : `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`;
}

const BOX_WIDTH = 320;
/**
 * Where the event box goes on a laptop: beside the meeting, to its right when
 * there is room and to its left when not, its top level with the meeting's and
 * kept on the screen. Without a place (opened by keyboard from a list) it is centred.
 */
function boxPlace(anchor: DOMRect | null): React.CSSProperties | undefined {
  if (!anchor || typeof window === 'undefined') return undefined;
  const gap = 8;
  const right = anchor.right + gap;
  const left = right + BOX_WIDTH + gap <= window.innerWidth ? right : Math.max(gap, anchor.left - gap - BOX_WIDTH);
  const top = Math.min(Math.max(gap, anchor.top - gap), Math.max(gap, window.innerHeight - 420));
  // A tall box (guests, details) scrolls inside itself rather than running off the screen.
  return { left, top, maxHeight: window.innerHeight - top - gap };
}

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
  anchor = null,
}: {
  /** Where the meeting is on screen: the box opens beside it, as on the board. */
  anchor?: DOMRect | null;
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
  const picture = usePictures();
  const [confirming, setConfirming] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [showingLog, setShowingLog] = useState(false);
  // An event made from an invitation by mail: where it stands, and the answer that can change it.
  const [answered, setAnswered] = useState<InviteState | undefined>(undefined);
  const inviteState = item.source === 'mail' ? (answered ?? normalizeInviteState(item.inviteState) ?? 'invited') : undefined;
  // A TeamUp meeting: this person's answer and everybody's, changed here at once when they answer.
  const [rsvp, setRsvp] = useState<{ answer?: MeetingAnswer; going?: MeetingGoing }>({ answer: item.rsvp, going: item.going });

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

  const phone = !useMediaQuery('(min-width: 768px)');
  const place = phone ? undefined : boxPlace(anchor);
  // Who is in it, as the board writes it: the organizer first, first names, "and 2 more".
  const everybody = [...(item.organizerId ? [item.organizerId] : []), ...invited];
  const firstName = (id: string) => (id === user?.id ? 'You' : (people.find((p) => p.id === id)?.name ?? 'Somebody').split(' ')[0]);
  const whoLine =
    everybody.length === 0
      ? ''
      : everybody.length <= 4
        ? listWords(everybody.map(firstName))
        : `${everybody.slice(0, 3).map(firstName).join(', ')} and ${everybody.length - 3} more`;
  const whoTitle = [
    item.organizerId ? `Organizer: ${nameOf(item.organizerId)}` : '',
    invited.length ? `Invited: ${invited.map(nameOf).join(', ')}` : '',
  ]
    .filter(Boolean)
    .join('. ');
  const canRemove = ownBlock || canChangeMeeting;
  const going = item.source === 'meeting' ? goingText(rsvp.going) : '';
  const badges = item.source === 'meeting' || item.source === 'call' ? meetingBadges(item) : [];
  // Invited, not organizing, and the meeting still to come or on.
  const mayAnswer =
    own &&
    item.source === 'meeting' &&
    !!item.callId &&
    !!user &&
    item.organizerId !== user.id &&
    (item.status === 'scheduled' || item.status === 'active' || stillOn) &&
    !missed;
  const more = hasLog || canRemove || (!!notesLink && !!target);

  return (
    <>
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent
          data-testid="event-box"
          data-place={phone ? 'sheet' : 'beside'}
          // No dimming: the box sits beside the meeting on the calendar, as on the board.
          overlayClassName={phone ? undefined : 'bg-transparent'}
          style={place}
          className={cn(
            'gap-2.5 p-4',
            phone
              ? // A phone: a sheet from the bottom, with its handle, in reach of a thumb.
                'inset-x-0 bottom-0 top-auto mb-0 w-full max-w-none rounded-b-none rounded-t-2xl pb-[calc(1rem+env(safe-area-inset-bottom))] data-[state=open]:slide-in-from-bottom'
              : place
                ? 'inset-auto m-0 w-80 max-w-[calc(100vw-1rem)] rounded-[14px] sm:data-[state=open]:zoom-in-100 sm:data-[state=closed]:zoom-out-100'
                : 'w-80 rounded-[14px]'
          )}
        >
          {phone && <div className="mx-auto -mt-1 mb-1 h-1 w-10 shrink-0 rounded-full bg-border" aria-hidden="true" />}
          <DialogHeader className="space-y-0">
            <DialogTitle className="flex items-start gap-2.5 break-anywhere pr-6 text-large font-semibold">
              <span className={cn('mt-[5px] size-3 shrink-0 rounded-[4px]', SWATCH[swatchOf(item)])} aria-hidden="true" />
              <span className="min-w-0">{itemLabel(item)}</span>
            </DialogTitle>
            <DialogDescription className="pl-[1.375rem] text-small tabular-nums">
              {item.allDay ? (
                allDayText(item)
              ) : sameDay ? (
                <>
                  {format(new Date(item.startsAt), 'EEEE, MMM d')} · {shortRange(item.startsAt, item.endsAt)}
                </>
              ) : (
                <>
                  {formatDate(item.startsAt)}, {formatTime(item.startsAt)} to {formatDate(item.endsAt)}, {formatTime(item.endsAt)}
                </>
              )}
            </DialogDescription>
          </DialogHeader>

          <div className="min-w-0 space-y-2.5 text-small text-foreground/80">
            {whoLine && (
              <p className="flex min-w-0 items-center gap-2" title={whoTitle} data-testid="event-people">
                <span className="flex shrink-0" aria-hidden="true">
                  {everybody.slice(0, 3).map((id, i) => (
                    <UserAvatar
                      key={id}
                      name={people.find((p) => p.id === id)?.name ?? (id === user?.id ? user?.name : undefined)}
                      src={picture(id)}
                      decorative
                      // Faces overlap a little, as on the board, so their letters still show.
                      className={cn('size-6 border-2 border-background', i > 0 && '-ml-1.5')}
                      fallbackClassName="bg-primary-subtle text-tiny font-semibold text-primary-subtle-foreground"
                    />
                  ))}
                </span>
                <span className="min-w-0 break-anywhere">
                  {whoLine}
                  {going && <span data-testid="event-going"> · {going}</span>}
                </span>
                <span className="sr-only">{whoTitle}</span>
              </p>
            )}
            <p className="flex flex-wrap items-center gap-x-1 text-muted-foreground">
              <span>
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
              </span>
              {series && item.repeats && (
                <>
                  <span aria-hidden="true">·</span>
                  <span className="inline-flex min-w-0 items-center gap-1 break-anywhere">
                    <Repeat className="size-3.5 shrink-0" aria-hidden="true" />
                    <span data-testid="event-repeats">{item.repeats}</span>
                  </span>
                </>
              )}
              {badges.map((b) => (
                <span key={b} className="contents">
                  <span aria-hidden="true">·</span>
                  <span className="inline-flex items-center gap-1 font-medium text-tile-violet" data-testid="event-notes-badge">
                    <FileText className="size-3.5 shrink-0" aria-hidden="true" />
                    {b}
                  </span>
                </span>
              ))}
            </p>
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
            {mayAnswer && (
              <MeetingAnswerButtons
                callId={item.callId!}
                answer={rsvp.answer}
                onAnswered={(answer, going) => setRsvp({ answer, going })}
              />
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

          {confirming && !series ? (
            <DialogFooter className="mt-1 flex-row flex-wrap items-center gap-2 sm:justify-end">
              <p className="mr-auto w-full self-center text-small sm:w-auto">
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
            (target || canRemove || hasLog || notesLink) && (
              // The board's row: the main action wide, then Edit, then the rest behind "...".
              <div className="mt-1 flex items-center gap-2">
                {target ? (
                  <Button
                    className="min-w-0 flex-1 justify-start"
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
                ) : notesLink ? (
                  <Button variant="outline" asChild className="min-w-0 flex-1 justify-start">
                    <Link to={notesLink} onClick={onClose}>
                      <NotebookPen aria-hidden="true" />
                      Notes
                    </Link>
                  </Button>
                ) : (
                  <span className="flex-1" />
                )}
                {canRemove && (
                  <IconButton label="Edit" variant="outline" onClick={() => (ownBlock ? onEditBlock(item) : onEditMeeting(item))}>
                    <Pencil aria-hidden="true" />
                  </IconButton>
                )}
                {more && (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <IconButton label="More actions" variant="outline">
                        <Ellipsis aria-hidden="true" />
                      </IconButton>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="min-w-44">
                      {notesLink && target && (
                        <DropdownMenuItem asChild>
                          <Link to={notesLink} onClick={onClose}>
                            <NotebookPen aria-hidden="true" />
                            Notes
                          </Link>
                        </DropdownMenuItem>
                      )}
                      {hasLog && (
                        <DropdownMenuItem onSelect={() => setShowingLog(true)}>
                          <RotateCcwClock aria-hidden="true" />
                          Log
                        </DropdownMenuItem>
                      )}
                      {canRemove && (
                        <DropdownMenuItem className="text-destructive focus:text-destructive" onSelect={() => setConfirming(true)}>
                          <Trash aria-hidden="true" />
                          {ownBlock ? 'Remove' : 'Cancel meeting'}
                        </DropdownMenuItem>
                      )}
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
              </div>
            )
          )}

          {/* Guests from outside, for a meeting that is still to come or on: under the board's
              row of actions, so Join stays in sight however long this runs. */}
          {own && item.source === 'meeting' && item.callId && (item.status === 'scheduled' || item.status === 'active' || stillOn) && !missed && (
            <GuestAccess callId={item.callId} title={item.title} />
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
