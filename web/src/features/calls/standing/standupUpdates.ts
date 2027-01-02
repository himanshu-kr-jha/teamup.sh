import { useEffect } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { format } from 'date-fns';
import { useWebSocket } from '@/features/websocket/WSProvider';
import type { StandupPerson, StandupUpdate } from '@/shared/api/client';

/**
 * A stand-up that writes itself (Idea 14): the rules of the page and the call
 * card, as plain functions, and the live refresh when somebody posts.
 */

export const standupDayKey = (meetingId: string, date?: string) =>
  ['standup-day', meetingId, date ?? 'current'] as const;
export const callStandupsKey = (callId: string) => ['call-standups', callId] as const;

/** Says who posted out of how many, leaving out whoever is away. */
export function postedCount(team: StandupPerson[]): {
  posted: number;
  expected: number;
} {
  const expected = team.filter((p) => p.status !== 'onLeave').length;
  return { posted: team.filter((p) => p.status === 'posted').length, expected };
}

/** What the team list says beside a name. */
export function statusLabel(p: StandupPerson): string {
  switch (p.status) {
    case 'posted':
      return p.update?.postedAt ? `Posted ${format(new Date(p.update.postedAt), 'HH:mm')}` : 'Posted';
    case 'skipped':
      return 'Skipped today';
    case 'onLeave':
      return 'On leave';
    default:
      return 'Not yet';
  }
}

/** The one line under a name in the team list: what they said, or where they are. */
export function statusLine(p: StandupPerson): string {
  if (p.status === 'posted' && p.update) return firstLine(p.update.today || p.update.yesterday);
  if (p.status === 'onLeave') return 'Away today';
  if (p.status === 'skipped') return 'No update today';
  return 'No update posted yet';
}

/** The first line of a part, without a list's dash. */
export function firstLine(text: string): string {
  const line = text.split('\n').find((l) => l.trim() !== '') ?? '';
  return line.replace(/^\s*[-*]\s+/, '').trim();
}

/** A blocked part that says nothing is blocked. */
export function nothingBlocked(blocked: string): boolean {
  return /^\s*(nothing|none|no|-)?\.?\s*$/i.test(blocked);
}

/** Whether an update says anything at all. */
export function hasWords(u: Pick<StandupUpdate, 'yesterday' | 'today'>): boolean {
  return u.yesterday.trim() !== '' || u.today.trim() !== '';
}

/**
 * Reads the day again whenever somebody posts, changes or skips their update
 * for a stand-up; the message carries no words of it.
 */
export function useStandupLive(meetingId: string | undefined, callId?: string) {
  const { on } = useWebSocket();
  const queryClient = useQueryClient();
  useEffect(() => {
    if (!meetingId && !callId) return;
    return on('standup.updated', (msg) => {
      const p = msg.payload as { standingMeetingId?: string } | undefined;
      if (meetingId && p?.standingMeetingId === meetingId) {
        void queryClient.invalidateQueries({
          queryKey: ['standup-day', meetingId],
        });
      }
      // Every card in the call listens, so a read already under way is shared, not restarted.
      if (callId) void queryClient.invalidateQueries({ queryKey: callStandupsKey(callId) }, { cancelRefetch: false });
    });
  }, [on, queryClient, meetingId, callId]);
}
