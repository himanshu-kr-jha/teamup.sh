import { useQuery } from '@tanstack/react-query';
import { standupApi, type StandupUpdate } from '@/shared/api/client';
import { useAuthStore } from '@/shared/store/authStore';
import { personOf } from '../devices';
import { callStandupsKey, firstLine, nothingBlocked, useStandupLive } from './standupUpdates';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Whose card a row of the People panel carries: the member it is, under the
 * first of their devices only, so somebody in on a laptop and a phone has one
 * card. Nobody for a guest or the note-taker.
 */
export function cardUserOf(identity: string, identities: string[]): string | null {
  const user = personOf(identity);
  if (!UUID.test(user)) return null;
  return identities.find((i) => personOf(i) === user) === identity ? user : null;
}

/**
 * What somebody posted for today's stand-up, as a small card under them in the
 * call's People panel (Idea 14). Nothing for a call that is not a stand-up, or
 * for somebody who has not posted: a draft is never shown here. Every card in
 * a call shares one request.
 */
export function StandupUpdateCard({
  callId,
  identity,
  identities,
}: {
  callId: string;
  identity: string;
  identities: string[];
}) {
  const updates = useCallStandups(callId);
  const userId = cardUserOf(identity, identities);
  const update = userId ? updates.find((u) => u.userId === userId) : undefined;
  if (!update) return null;
  return <StandupUpdateCardView update={update} />;
}

export function StandupUpdateCardView({ update }: { update: StandupUpdate }) {
  const rows = [
    { label: 'Yesterday', text: firstLine(update.yesterday) },
    { label: 'Today', text: firstLine(update.today) },
  ].filter((r) => r.text);
  const blocked = !nothingBlocked(update.blocked) ? firstLine(update.blocked) : '';
  return (
    <li
      className="ml-[42px] list-none rounded-lg bg-call-raised px-2.5 py-2 text-caption leading-snug"
      data-testid="standup-card"
      aria-label={`${update.name ?? 'Their'} stand-up update`}
    >
      {rows.map((r) => (
        <p key={r.label} className="break-anywhere">
          <span className="font-semibold text-muted-foreground">{r.label} </span>
          {r.text}
        </p>
      ))}
      {blocked && (
        <p className="break-anywhere">
          <span className="font-semibold text-destructive-subtle-foreground">Blocked </span>
          {blocked}
        </p>
      )}
    </li>
  );
}

function useCallStandups(callId: string): StandupUpdate[] {
  useStandupLive(undefined, callId);
  // A guest has no account, and no stand-up.
  const signedIn = useAuthStore((s) => s.isAuthenticated);
  const { data } = useQuery({
    queryKey: callStandupsKey(callId),
    queryFn: () => standupApi.forCall(callId),
    enabled: !!callId && signedIn,
    staleTime: 60_000,
  });
  return data ?? [];
}

/**
 * The updates posted to a stand-up over a range of days, by day and person,
 * for its attendance. Empty for somebody who may not read them.
 */
export function usePostedStandups(
  meetingId: string,
  from: string,
  to: string,
  enabled = true
): Map<string, StandupUpdate> {
  const { data } = useQuery({
    queryKey: ['standup-posted', meetingId, from, to],
    queryFn: () => standupApi.posted(meetingId, from, to),
    enabled: enabled && !!meetingId && !!from && !!to,
    staleTime: 30_000,
    retry: false,
  });
  return new Map((data ?? []).map((u) => [`${u.date}:${u.userId}`, u]));
}

/** What somebody posted that day, under their name in the attendance. */
export function PostedStandupLine({ update }: { update: StandupUpdate | undefined }) {
  if (!update) return null;
  const blocked = !nothingBlocked(update.blocked) ? firstLine(update.blocked) : '';
  return (
    <p className="mt-0.5 text-xs text-muted-foreground" data-testid="attendance-standup">
      <span className="font-medium text-foreground">Update: </span>
      {[firstLine(update.yesterday), firstLine(update.today)].filter(Boolean).join(' · ')}
      {blocked && <span className="text-destructive-subtle-foreground"> · Blocked: {blocked}</span>}
    </p>
  );
}
