import { useEffect, useState } from 'react';
import { TriangleExclamationPoint, Clock, ExternalLink, Globe, MapPin, RefreshCw, User } from 'lucide-react';
import { Badge } from '@teamup/ui/badge';
import { cn } from '@/shared/utils/cn';
import { AnswerButtons } from './AnswerButtons';
import {
  inviteDayTile,
  inviteOrganizerTime,
  inviteStateWord,
  inviteTime,
  normalizeInviteState,
  organizerLabel,
  viewerZone,
  type InviteState,
  type MailInvite,
} from './invites';

const STATE_BADGE: Record<InviteState, 'secondary' | 'success' | 'warning' | 'destructive'> = {
  invited: 'secondary',
  accepted: 'success',
  tentative: 'warning',
  declined: 'destructive',
  cancelled: 'destructive',
};

/** A link worth opening: a web address and nothing else. */
function webLink(value: string | undefined): string | null {
  if (!value) return null;
  try {
    const u = new URL(value);
    return u.protocol === 'https:' || u.protocol === 'http:' ? u.toString() : null;
  } catch {
    return null;
  }
}

/** The invitation a message carries: what, when in this person's zone, where, who, and the answer. */
export function InviteCard({ invite }: { invite: MailInvite }) {
  const [state, setState] = useState<InviteState>(normalizeInviteState(invite.state) ?? 'invited');
  // The server's word wins whenever the conversation is read again.
  useEffect(() => setState(normalizeInviteState(invite.state) ?? 'invited'), [invite.state, invite.id]);

  const zone = viewerZone();
  const tile = inviteDayTile(invite, zone);
  const theirs = inviteOrganizerTime(invite, zone);
  // An unchecked cancellation took nothing off the calendar, so it is not shown as one.
  const cancelled = state === 'cancelled' && !invite.unverified;
  const reply = invite.method === 'REPLY';
  // Buttons only where the server says they can be pressed: never on a guest's
  // answer, a shared inbox's, an unchecked or a junked invitation.
  const answerable = !!invite.id && invite.canAnswer && !cancelled && !reply;
  const guest = invite.repliedBy ? invite.repliedBy.name?.trim() || invite.repliedBy.address : '';
  const link = webLink(invite.link);
  // A place that is the link itself is said once, as the link.
  const placeLink = webLink(invite.location);
  const place = invite.location && !(placeLink && placeLink === link) ? invite.location : '';

  return (
    <section
      data-testid="invite-card"
      data-state={state}
      aria-label={`Invitation: ${invite.title}`}
      className={cn('mt-3 flex min-w-0 gap-3 rounded-xl border border-border bg-card p-3 text-small shadow-raised sm:gap-4 sm:p-4', cancelled && 'opacity-90')}
    >
      <div
        aria-hidden="true"
        className="flex h-16 w-14 shrink-0 flex-col items-center justify-center rounded-lg bg-primary-subtle text-primary-subtle-foreground"
      >
        <span className="text-tiny font-bold uppercase">{tile.month}</span>
        <span className="text-section font-bold leading-none">{tile.day}</span>
        <span className="text-tiny">{tile.weekday}</span>
      </div>
      <div className="min-w-0 flex-1">
      <div className="flex min-w-0 flex-wrap items-start gap-x-2 gap-y-1">
        <h3 className={cn('min-w-0 flex-1 basis-40 break-words text-body font-semibold', cancelled && 'line-through')}>{invite.title}</h3>
        {!reply && !invite.unverified && (
          <Badge data-testid="invite-card-state" variant={STATE_BADGE[state]} className="shrink-0">
            {inviteStateWord(state)}
          </Badge>
        )}
      </div>
      {reply && (
        <p className="mt-1.5 text-sm" data-testid="invite-reply">
          {guest} {state === 'accepted' ? 'accepted' : state === 'declined' ? 'declined' : state === 'tentative' ? 'might come (Maybe)' : 'answered'}.
        </p>
      )}
      {invite.unverified && (
        <p className="mt-1.5 flex items-start gap-1.5 text-caption font-medium text-warning-subtle-foreground" data-testid="invite-unverified">
          <TriangleExclamationPoint className="mt-px h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {invite.warning}
        </p>
      )}
      {invite.stale && !cancelled && (
        <p className="mt-1.5 flex items-center gap-1.5 text-caption font-medium text-warning-subtle-foreground" data-testid="invite-stale">
          <RefreshCw className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          A newer version of this invitation came since.
        </p>
      )}
      {invite.updated && !invite.stale && !cancelled && (
        <p className="mt-1.5 flex items-center gap-1.5 text-caption font-medium text-warning-subtle-foreground" data-testid="invite-updated">
          <RefreshCw className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {invite.answerCleared ? 'Updated. The time changed, so your earlier answer was cleared.' : 'Updated.'}
        </p>
      )}
      {invite.repeatsUnsupported && (
        <p className="mt-1.5 text-xs text-muted-foreground" data-testid="invite-repeats-unsupported">
          This event repeats in a way TeamUp does not show; only its first time is on your calendar.
        </p>
      )}
      {cancelled && (
        <p className="mt-1.5 text-caption font-medium text-destructive" data-testid="invite-cancelled">
          The organizer cancelled this event. It has been taken off your calendar.
        </p>
      )}
      <dl className="mt-2 space-y-1.5">
        <div className="flex min-w-0 items-start gap-2">
          <dt>
            <Clock className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" role="img" aria-label="When" />
          </dt>
          <dd className={cn('min-w-0 break-words tabular-nums', cancelled && 'line-through')} data-testid="invite-time">
            {inviteTime(invite, zone)}
            {theirs && (
              <span className="block text-xs text-muted-foreground" data-testid="invite-organizer-time">
                {theirs}
              </span>
            )}
          </dd>
        </div>
        {place && (
          <div className="flex min-w-0 items-start gap-2">
            <dt>
              <MapPin className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" role="img" aria-label="Where" />
            </dt>
            <dd className="min-w-0 break-words">{place}</dd>
          </div>
        )}
        {link && (
          <div className="flex min-w-0 items-start gap-2">
            <dt>
              <Globe className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" role="img" aria-label="Link" />
            </dt>
            <dd className="min-w-0">
              <a href={link} target="_blank" rel="noopener noreferrer" className="inline-flex max-w-full items-center gap-1 break-all font-medium text-primary hover:underline">
                <span className="min-w-0">{link}</span>
                <ExternalLink className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              </a>
            </dd>
          </div>
        )}
        {invite.organizer && (
          <div className="flex min-w-0 items-start gap-2">
            <dt>
              <User className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" role="img" aria-label="Organizer" />
            </dt>
            <dd className="min-w-0 break-words" data-testid="invite-organizer">
              {organizerLabel(invite.organizer)}
            </dd>
          </div>
        )}
      </dl>
      {answerable && invite.id && <AnswerButtons inviteId={invite.id} state={state} onState={setState} className="mt-3" />}
      </div>
    </section>
  );
}
