export type WSMessageType =
  | 'conn.init' | 'conn.ack' | 'conn.ping' | 'conn.pong' | 'conn.close'
  | 'auth.refresh' | 'auth.refreshed'
  | 'task.comment'
  | 'chat.send' | 'chat.sent' | 'chat.message' | 'chat.edit' | 'chat.delete' | 'chat.reaction' | 'chat.typing' | 'chat.read'
  // Outbound only: somebody's read marker moved, so a sender's tick can change
  // while they watch. 'chat.read' is the inbound half.
  | 'chat.read.receipt'
  // Outbound only: somebody was added to a channel, so the channel list is out of date.
  | 'chat.membership.changed'
  // Outbound only: a feed's message shows a new card, a change's thread moving its badge on.
  | 'chat.card'
  | 'presence.update' | 'presence.changed' | 'presence.sync'
  // Inbound: the people this tab shows, the whole set each time. Outbound: their
  // changes, gathered into one frame (docs/PRESENCE.md).
  | 'presence.subscribe' | 'presence.batch'
  | 'call.invite' | 'call.invited' | 'call.pending' | 'call.accept' | 'call.decline' | 'call.ended' | 'call.reach' | 'call.missed' | 'call.signaling.relay'
  // Outbound only: somebody asks to join a private call; the answer, to them; and
  // the prompt clearing for every other member once somebody has answered.
  | 'call.knock' | 'call.knock.result' | 'call.knock.resolved'
  // Outbound only: somebody in a call is ringing a colleague into it, and how that ring ended.
  | 'call.adding' | 'call.ring.result'
  // Outbound only: you picked a call up on one of your devices, so it stops ringing on the others.
  | 'call.answered'
  // Outbound only: somebody renamed the call you are in.
  | 'call.renamed'
  // Outbound only: mail arrived or changed in a mailbox the person may open; {boxId, unread}.
  | 'mail.changed'
  // Outbound only: a download of the person's mail changed state; {id, state, messages, size}.
  | 'mail.export'
  | 'mail.import'
  // Outbound only: somebody posted, changed or skipped their update for a stand-up; {standingMeetingId, date, userId}.
  | 'standup.updated'
  | 'notification.new' | 'notification.read';

export interface Message<T = any> {
  id: string;
  type: WSMessageType;
  payload: T;
  timestamp: string;
  version: number;
}

export const protocol = {
  // Type guards and helpers
  isChatMessage: (msg: Message): msg is Message & { type: 'chat.message' } => msg.type === 'chat.message',
  isPresenceChanged: (msg: Message): msg is Message & { type: 'presence.changed' } => msg.type === 'presence.changed',
  isCallInvite: (msg: Message): msg is Message & { type: 'call.invite' } => msg.type === 'call.invite',
};
