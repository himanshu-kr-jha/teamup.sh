import { useEffect } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { MAIL_KEYS, useHasMailbox } from './readApi';
import { refreshMail } from './moves';

/**
 * Keeps Mail current from wherever you are: when the server says mail arrived
 * (`mail.changed {boxId, unread}`) the open folder, the folder counts and the
 * badge are asked for again, and so is an opened conversation, which may have
 * a new message. Mounted with the layout, because the badge is on every page.
 *
 * Coming back to the window and every five minutes are covered by the queries
 * themselves (readApi, MailPage), in case a live update was missed.
 */
export function MailLive() {
  const has = useHasMailbox();
  const { on, state } = useWebSocket();
  const client = useQueryClient();

  useEffect(() => {
    if (!has) return;
    // The event's own `unread` is one mailbox's; the badge adds them up, so it asks.
    return on('mail.changed', () => {
      refreshMail(client);
      void client.invalidateQueries({ queryKey: MAIL_KEYS.thread });
    });
  }, [has, on, client]);

  // A scheduled message went, or could not: the Scheduled folder is read again.
  useEffect(() => {
    if (!has) return;
    return on('mail.scheduled', () => {
      void client.invalidateQueries({ queryKey: ['mail', 'scheduled'] });
      refreshMail(client);
    });
  }, [has, on, client]);

  // After the socket was down, whatever arrived meanwhile is asked for.
  useEffect(() => {
    if (has && state === 'ready') refreshMail(client);
  }, [has, state, client]);

  return null;
}
