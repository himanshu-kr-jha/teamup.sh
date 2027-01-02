import { useEffect, useRef } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { plainText } from '@/shared/richText/format';
import { mailCardPreview } from '@/features/mail/mailLinks';
import { useQueryClient } from '@tanstack/react-query';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { useAuth } from '@/features/auth/AuthProvider';
import { useChime } from '@/shared/hooks/useChime';
import { useDesktopNotifications } from '@/shared/hooks/useDesktopNotifications';
import { isEditFrame, watchChatChanges } from './liveChanges';
import { channelsApi, type NotifyLevel } from '@/shared/api/client';
import { interrupts } from './interrupts';
import { touchConversation } from './conversationOrder';
import { countIncomingMention, editMovesMentions } from './mentionCounts';

/**
 * Watches for messages wherever you are in the app.
 *
 * This used to live on the chat page, which meant that on Tasks, Calls or
 * Settings nothing reacted to a message at all — no sound, no badge, no
 * notification. Mounted above the router, it reacts everywhere, and raises a
 * desktop notification whenever the conversation is not the one in front of
 * you: another app tab, another browser tab, or a window behind this one.
 */
export function ChatNotifications() {
  const { on } = useWebSocket();
  const { user } = useAuth();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const { ping } = useChime();
  const { notify } = useDesktopNotifications();

  // Read inside the handler rather than captured, so resubscribing is not
  // needed every time you change page.
  const pathnameRef = useRef(location.pathname);
  pathnameRef.current = location.pathname;

  useEffect(() => watchChatChanges(on, queryClient), [on, queryClient]);

  useEffect(() => {
    return on('chat.message', (msg) => {
      const incoming = ((msg.payload as any)?.message ?? msg.payload) as {
        id?: string;
        channelId?: string;
        userId?: string;
        userName?: string;
        content?: string;
        kind?: string;
        attachments?: unknown[];
        replyTo?: string;
        createdAt?: string;
        card?: { alert?: boolean } | null;
        /** Whom it names, for the red count. */
        mentions?: string[];
      };
      if (!incoming?.id || !incoming.channelId) return;
      // Somebody fixing a typo is not a new message: no sound, no badge. An
      // edit can still add or take out your name, so the red count is read
      // again when it might have moved.
      if (isEditFrame(incoming)) {
        if (
          user?.id &&
          editMovesMentions(queryClient.getQueryData<any>(['channels'])?.data, { channelId: incoming.channelId, mentions: incoming.mentions }, user.id)
        ) {
          void queryClient.invalidateQueries({ queryKey: ['channels'] });
        }
        return;
      }
      // A new message in the timeline takes its conversation to the top of the
      // list, whether or not it is the one open. A thread reply does not: like
      // the unread count, the order follows the timeline.
      if (!incoming.replyTo) touchConversation(queryClient, incoming.channelId, incoming.createdAt);
      // Your own message coming back is not news.
      if (incoming.userId === user?.id) return;

      const watchingThisConversation =
        document.visibilityState === 'visible' &&
        pathnameRef.current === `/chat/${incoming.channelId}`;

      // What this person chose to hear about from this conversation (the bell in
      // its header). The unread count is kept whatever they chose.
      // A feed's message interrupts only when it is an alert (see interrupts).
      const decide = (level: NotifyLevel | null | undefined) => {
        const person = user ? { id: user.id, name: user.name ?? '', email: user.email } : null;
        if (!interrupts(incoming, level, person)) return;
        ping();
        if (watchingThisConversation) return;

        const body = incoming.kind === 'mail_card'
          ? mailCardPreview(incoming.content)
          : incoming.content?.trim()
            ? plainText(incoming.content)
            : incoming.attachments?.length
            ? 'Sent a file'
            : 'Sent a message';

        notify({
          title: incoming.userName || 'New message',
          body,
          // One notification per conversation: a burst replaces itself rather
          // than burying the screen.
          tag: `chat-${incoming.channelId}`,
          url: `/chat/${incoming.channelId}`,
          onClick: () => navigate(`/chat/${incoming.channelId}`),
          // The server pushes every message to every device of the person's.
          alsoPushed: true,
        });
      };

      const channel = ((queryClient.getQueryData(['channels']) as any)?.data ?? []).find(
        (c: any) => c.id === incoming.channelId
      );
      if (!channel) {
        // Not in the list in hand: the list has not arrived yet, as in the moments
        // after a page loads, or this conversation is new to it, as when somebody
        // opens a direct message with you. Either way it is read now, and arrives
        // with this message already in its unread count, so nothing is added here.
        // Deciding without it took every conversation to be All messages, and a
        // conversation set to Only @mentions or Nothing chimed.
        queryClient
          .fetchQuery({ queryKey: ['channels'], queryFn: () => channelsApi.list() })
          .then((list: any) => decide(list?.data?.find((c: any) => c.id === incoming.channelId)?.notifyLevel))
          .catch(() => decide('all'));
        return;
      }

      // Unread counts live on the channel list, which is on screen only in
      // chat, so the badge has to be kept right from wherever you are.
      //
      // Counted rather than re-read: this used to refetch the entire list on
      // every message, for every person connected, which is the single
      // heaviest thing a busy conversation did — and all of it to move one
      // number by one. Somebody actually watching the conversation is not
      // counted at all; it is read as it arrives.
      //
      // A thread reply is not counted, because the server does not count one
      // either: the badge is cleared by reading the channel timeline, a reply
      // is not on it, and a badge nothing can clear sits there for ever. The
      // sound and the notification still happen — you should hear that
      // somebody answered — and the way to see it is the reply count on the
      // parent, which the chat page moves as the frame arrives.
      // A message naming you moves the red count. A reply in a thread counts
      // even with the conversation open, as the server counts it until the
      // thread is read; the thread panel re-reads the list once it is.
      if (user?.id && (!watchingThisConversation || incoming.replyTo)) {
        const me = user.id;
        queryClient.setQueryData(['channels'], (old: any) => {
          if (!old?.data) return old;
          const data = countIncomingMention(old.data, { channelId: incoming.channelId!, mentions: incoming.mentions, replyTo: incoming.replyTo }, me);
          return data === old.data ? old : { ...old, data };
        });
      }
      if (!watchingThisConversation && !incoming.replyTo) {
        queryClient.setQueryData(['channels'], (old: any) => {
          if (!old?.data) return old;
          return {
            ...old,
            data: old.data.map((c: any) =>
              c.id === incoming.channelId ? { ...c, unreadCount: (c.unreadCount ?? 0) + 1 } : c
            ),
          };
        });
      }
      decide(channel.notifyLevel);
    });
  }, [on, user, queryClient, navigate, ping, notify]);

  return null;
}
