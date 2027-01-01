import { useState, useEffect, useRef } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Ban, Bot, Check, CheckCheck, Copy, Download, EllipsisVertical, Eye, FaceSlightlySmiling, Forward, ListChecks,
  MessagesSquare, Pencil, PhoneForwarded, PhoneMissed, PhoneOff, Share2, Trash,
} from 'lucide-react';
import { Button } from '@teamup/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { useToast, useToastStore } from '@teamup/ui/use-toast';
import { channelsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { FormattedTextarea } from '@/shared/richText/composer';
import { canShare, copyFormatted, shareText } from '@/shared/richText/share';
import { plainText } from '@/shared/richText/format';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { PresenceDot } from '@/features/presence/PresenceDot';
import type { PresenceStatus } from '@/features/presence/usePresence';
import { AttachmentChip } from '@/features/files/AttachmentChip';
import { downloadAttachment } from '@/features/files/download';
import { useRiskyDownload } from '@/features/files/RiskyDownload';
import { refreshStorage, storageApi } from '@/features/storage/api';
import { MailCardView } from '@/features/mail/MailCardView';
import { mailCardPreview, parseMailCard } from '@/features/mail/mailLinks';
import { FeedCard } from '@/features/feeds/FeedCard';
import { botActions, isBotMessage } from '@/features/feeds/botMessage';
import { useForward } from './ForwardDialog';
import { MessageText } from './MentionUI';
import { replyCountLabel } from './threads';
import { QUICK_EMOJI, reactionSummary, summariseReactions, type ReactionMap } from './reactions';
import { callEventView } from './callEvent';
import { applyDelete, applyEdit, applyFileRemoved } from './liveChanges';
import { useStillChangeable } from './changeWindow';
import type { Message } from './types';

export function sameDay(a: string, b: string) {
  const x = new Date(a);
  const y = new Date(b);
  return x.toDateString() === y.toDateString();
}

/** "Today", "Yesterday", or the date — so a long history is navigable. */
export function DaySeparator({ when }: { when: string }) {
  const day = new Date(when);
  const today = new Date();
  const yesterday = new Date(today);
  yesterday.setDate(today.getDate() - 1);

  const label =
    day.toDateString() === today.toDateString()
      ? 'Today'
      : day.toDateString() === yesterday.toDateString()
        ? 'Yesterday'
        : day.toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });

  return (
    <div className="my-4 flex items-center gap-3">
      <div className="h-px flex-1 bg-border" />
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      <div className="h-px flex-1 bg-border" />
    </div>
  );
}

/**
 * Something that happened rather than something anybody said.
 *
 * Centred and unattributed, because a missed call is not a message from the
 * person who called — it is the conversation telling you what you missed, and
 * dressing it as their message would have you replying to nobody.
 */
export function CallEvent({ message, isOwn }: { message: Message; isOwn: boolean }) {
  // The caller knows they called; what they did not know is how it went. The
  // other person needs to be told it happened at all, and how.
  const view = callEventView(message.content, isOwn, message.userName ?? '');
  const Icon = view.kind === 'declined' ? PhoneOff : view.kind === 'busy' && isOwn ? PhoneForwarded : PhoneMissed;
  return (
    <div className="flex justify-center py-1.5" data-testid="call-event" data-kind={view.kind}>
      <span
        className={cn(
          'flex items-center gap-2 rounded-full px-3 py-1 text-xs',
          view.alert ? 'bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-300' : 'bg-muted text-muted-foreground'
        )}
      >
        <Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>{view.text}</span>
        <span className={view.alert ? 'opacity-80' : undefined}>
          {new Date(message.createdAt).toLocaleTimeString(undefined, {
            hour: '2-digit',
            minute: '2-digit',
          })}
        </span>
      </span>
    </div>
  );
}

export function MessageBubble({
  message,
  isOwn,
  status,
  note,
  grouped,
  currentUserId,
  nameOf,
  onOpenThread,
  readOnlyThread = false,
  onToggleReaction,
  onPatch,
  selection,
  found = false,
  canDeleteBot = false,
  ownChat = false,
}: {
  /**
   * In your own chat nobody else reads along, so a note stays yours to delete
   * whenever, and its files leave your Drive with it. Editing keeps its three
   * minutes, as the server does.
   */
  ownChat?: boolean;
  /** In a read-only conversation its thread opens to be read, and is not offered to reply in. */
  readOnlyThread?: boolean;
  /** Whether the viewer administers this conversation, and so may delete what a feed posted. */
  canDeleteBot?: boolean;
  /** Found by search or linked to: lit for a few seconds, and focusable so it is announced. */
  found?: boolean;
  /**
   * Picking several messages to forward together. Absent in a thread, which
   * has no picking of its own.
   */
  selection?: { active: boolean; selected: boolean; start: () => void; toggle: () => void };
  message: Message;
  isOwn: boolean;
  status: PresenceStatus;
  note?: string;
  /** Part of a run from the same person: no repeated name or picture. */
  grouped: boolean;
  currentUserId?: string;
  nameOf: (userId: string) => string | undefined;
  /**
   * Opens the thread on this message. Absent inside a thread, where there is
   * nowhere further to go: a reply to a reply joins this same conversation, so
   * offering to open another one from in here would be a lie.
   */
  onOpenThread?: () => void;
  onToggleReaction: (messageId: string, emoji: string, current: ReactionMap | undefined) => void;
  onPatch: (messageId: string, update: (message: Message) => Message) => void;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const forward = useForward();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(message.content);
  const [showingReads, setShowingReads] = useState(false);
  const pills = summariseReactions(message.reactions, currentUserId);

  const deleted = !!message.deletedAt;
  // A shared mail is its card; one that cannot be read as a card shows as the text it holds.
  const isCard = message.kind === 'mail_card';
  const mailCard = isCard ? parseMailCard(message.content) : null;
  // A card is what the mail said: it is neither edited nor forwarded, and
  // its words elsewhere (copy, select) are its subject, not its JSON.
  const shownText = isCard ? mailCardPreview(message.content) : message.content;
  // Something a feed posted. Never somebody's own, and shown as a card when it has one.
  const bot = isBotMessage(message) ? message.bot ?? { name: message.userName, feedId: null } : undefined;
  const cardShown = !!bot && !!message.card && !deleted;
  const time = new Date(message.createdAt).toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
  });
  // Editing and deleting close three minutes after sending, for everybody, so
  // a conversation people have already read does not change underneath them.
  // Kept live: the menu greys out the moment the time is up.
  const withinEditWindow = useStillChangeable(message.createdAt);

  // Applied where the message actually is rather than by re-reading the
  // channel: invalidating only re-fetches the newest page, so deleting
  // something from further back used to leave it on screen once history could
  // be scrolled at all.
  const saveEdit = async () => {
    const content = draft.trim();
    if (!content || content === message.content) {
      setEditing(false);
      return;
    }
    try {
      await channelsApi.editMessage(message.id, content);
      setEditing(false);
      onPatch(message.id, (m) => applyEdit(m, { content, editedAt: new Date().toISOString() }));
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not edit that message.'));
    }
  };

  // A file taken back by its sender: the message stays, the file says it was removed.
  const removeFile = async (attachmentId: string) => {
    await storageApi.removeFile(attachmentId);
    onPatch(message.id, (m) => applyFileRemoved(m, attachmentId));
    refreshStorage(queryClient);
  };

  const remove = async () => {
    try {
      await channelsApi.deleteMessage(message.id);
      onPatch(message.id, (m) => applyDelete(m, new Date().toISOString()));
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not delete that message.'));
    }
  };

  // Only what can be forwarded can be picked.
  const selectable = !!selection && !deleted && !message.pending && !editing && !isCard;
  const picking = !!selection?.active;
  // A finger held on a message starts picking, as phones do. The click that
  // ends the press must not then take the pick straight back off.
  const press = useRef<ReturnType<typeof setTimeout>>();
  const pressStarted = useRef(false);
  const endPress = () => clearTimeout(press.current);
  useEffect(() => endPress, []);
  const pressHandlers =
    selectable && !picking
      ? {
          onPointerDown: (e: React.PointerEvent) => {
            if (e.pointerType !== 'touch') return;
            endPress();
            press.current = setTimeout(() => {
              pressStarted.current = true;
              navigator.vibrate?.(20);
              selection!.start();
            }, 500);
          },
          onPointerUp: endPress,
          onPointerCancel: endPress,
          onPointerMove: (e: React.PointerEvent) => {
            // A scroll is not a press.
            if (Math.abs(e.movementX) + Math.abs(e.movementY) > 4) endPress();
          },
        }
      : {};
  const pickHandlers = picking
    ? {
        // Captured, so a link or a file in the message is not opened instead.
        onClickCapture: (e: React.MouseEvent) => {
          e.preventDefault();
          e.stopPropagation();
          if (pressStarted.current) {
            pressStarted.current = false;
            return;
          }
          if (selectable) selection!.toggle();
        },
        onContextMenu: (e: React.MouseEvent) => e.preventDefault(),
      }
    : {};

  const row = (
      <div
        data-message-id={message.id}
        data-found={found ? 'true' : undefined}
        tabIndex={found ? -1 : undefined}
        className={cn(
          // The rule is always there, transparent, so lighting a message moves nothing.
          'group -ml-1 flex w-full items-end gap-2 rounded-md border-l-4 border-l-transparent transition-colors duration-700 focus:outline-none',
          found && 'border-l-primary bg-primary/10',
          isOwn ? 'justify-end' : 'justify-start',
          grouped ? 'mt-0.5' : 'mt-3',
          picking && 'pointer-events-none'
        )}
      >
        {!isOwn &&
          (grouped ? (
            <div className="w-8 shrink-0" aria-hidden="true" />
          ) : bot ? (
            // A feed is not a person: a robot, with no picture of anybody and no presence.
            <div
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary"
              data-testid="bot-avatar"
            >
              <Bot className="h-4 w-4" aria-hidden="true" />
            </div>
          ) : (
            <div className="relative shrink-0">
              <PersonAvatar userId={message.userId} name={message.userName} src={message.userAvatar} />
              <PresenceDot status={status} note={note} className="absolute -bottom-0.5 -right-0.5" />
            </div>
          ))}

        {/* A message takes at most three quarters of the row. On a phone every pixel
            goes to it instead: your own leaves on its left just the room its time
            takes ("07:23 PM ✓", 66px, and the gap), and somebody else's takes the
            whole row beside the avatar, since its time shows only on hover, which a
            phone does not have, and would otherwise be drawn past the screen's edge.
            A feed's card takes the whole row beside the avatar everywhere, so it is
            not squeezed in a thread beside the conversation: it shows its time in
            its own footer, and has none beside it. */}
        <div
          className={cn(
            'flex min-w-0 flex-col',
            !cardShown && 'sm:max-w-[75%]',
            isOwn ? 'max-w-[calc(100%-4.75rem)] items-end' : 'max-w-[calc(100%-2.5rem)] items-start'
          )}
        >
          {!isOwn && !grouped && (
            <p className="mb-1 flex items-center gap-1.5 px-1 text-xs font-medium text-muted-foreground">
              {bot ? bot.name : message.userName}
              {bot && (
                <span className="rounded border border-border px-1 text-tiny font-semibold uppercase tracking-wide">
                  Bot
                </span>
              )}
            </p>
          )}

          {/* The positioning context for the timestamp below, so it stays
              level with the bubble rather than being pushed down the side of
              whatever reactions are underneath it. */}
          <div className="relative flex min-w-0 max-w-full items-end gap-1">
            {/* The menu sits on the side the message came from, so it never
                covers the text. */}
            {isOwn && !deleted && (
              <MessageMenu
                canEdit={withinEditWindow && !isCard}
                canDelete={withinEditWindow || ownChat}
                deleteLabel={ownChat ? 'Delete' : undefined}
                onEdit={() => {
                  setDraft(message.content);
                  setEditing(true);
                }}
                onDelete={remove}
                onReply={readOnlyThread ? undefined : onOpenThread}
                onShowReads={() => setShowingReads(true)}
                content={shownText}
                attachments={message.attachments}
                from={isOwn ? false : message.userName}
                onForward={forward && !message.pending && !isCard ? () => forward(message) : undefined}
                onSelectMessages={selectable ? selection!.start : undefined}
              />
            )}

            <div
              className={cn(
                // min-w-0: a file's name gives way inside the bubble, rather than the bubble
                // pushing past the screen's edge on a phone with the reaction button beyond it.
                'w-fit min-w-0 max-w-full break-anywhere rounded-2xl px-3.5 py-2 text-sm shadow-sm',
                deleted
                  ? 'border border-dashed border-border bg-transparent italic text-muted-foreground'
                  : cardShown
                    ? // The card is its own bubble, with its coloured edge, and a width of
                      // its own to fill, not the width of its words: 28rem where there is room.
                      'w-[28rem] bg-transparent p-0 shadow-none'
                  : isOwn
                    ? 'bg-primary text-primary-foreground'
                    : 'bg-muted text-foreground',
                !grouped && !deleted && !cardShown && (isOwn ? 'rounded-tr-sm' : 'rounded-tl-sm'),
                message.pending && 'opacity-60'
              )}
              data-testid="message"
              data-state={message.pending ? 'sending' : 'sent'}
            >
              {deleted ? (
                <span className="flex items-center gap-1.5">
                  <Ban className="h-3.5 w-3.5" aria-hidden="true" />
                  This message was deleted
                </span>
              ) : editing ? (
                <div className="space-y-2">
                  <FormattedTextarea
                    value={draft}
                    onValueChange={setDraft}
                    aria-label="Edit message"
                    className="min-w-[min(16rem,60vw)] bg-background py-1 text-foreground"
                    autoFocus
                    onFocus={(e) => e.currentTarget.setSelectionRange(e.currentTarget.value.length, e.currentTarget.value.length)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        void saveEdit();
                      }
                      if (e.key === 'Escape') setEditing(false);
                    }}
                  />
                  <div className="flex justify-end gap-1">
                    <Button size="sm" variant="ghost" className="h-6 text-xs" onClick={() => setEditing(false)}>
                      Cancel
                    </Button>
                    <Button size="sm" className="h-6 text-xs" onClick={saveEdit}>
                      Save
                    </Button>
                  </div>
                </div>
              ) : (
                <>
                  {message.forwarded && (
                    <p
                      className={cn(
                        'mb-1 flex items-center gap-1 text-xs italic',
                        isOwn ? 'text-primary-foreground/75' : 'text-muted-foreground'
                      )}
                      data-testid="forwarded-label"
                    >
                      <Forward className="h-3 w-3" aria-hidden="true" />
                      Forwarded
                    </p>
                  )}
                  {mailCard ? (
                    <MailCardView card={mailCard} />
                  ) : cardShown ? (
                    // Drawn as text by the card, never through the Markdown renderer.
                    <FeedCard card={message.card!} messageAt={message.createdAt} />
                  ) : (
                    message.content && <MessageText content={message.content} isOwn={isOwn} />
                  )}
                  {message.attachments?.length > 0 && (
                    <div className={cn('flex flex-wrap gap-2', message.content && 'mt-2')}>
                      {message.attachments.map((a: any) => (
                        <AttachmentChip
                          key={a.id}
                          attachment={a}
                          // Only whoever sent it can take it back, at any time.
                          onRemove={isOwn && !message.pending && !a.removed ? () => removeFile(a.id) : undefined}
                          // Anybody who can open it here can keep a copy of their own in Drive.
                          saveTo={!message.pending && !a.removed ? { kind: 'chat', id: a.id } : undefined}
                          from={{ name: message.userName, at: message.createdAt, mine: isOwn }}
                        />
                      ))}
                    </div>
                  )}
                </>
              )}
            </div>

            {/* Beside a card the two tools stand one above the other, leaving the card the width. */}
            {!deleted && (
              <div className={cn('flex shrink-0 items-end gap-1', cardShown && 'flex-col-reverse')}>
                <ReactionPicker onPick={(emoji) => onToggleReaction(message.id, emoji, message.reactions)} />
                {!isOwn && (
                  <MessageMenu
                    canEdit={false}
                    // A feed's message is deleted at any time by those who administer the
                    // conversation, with none of the three-minute window of a person's own.
                    canDelete={bot ? botActions(canDeleteBot).canDelete : false}
                    onDelete={bot && canDeleteBot ? remove : undefined}
                    onReply={readOnlyThread ? undefined : onOpenThread}
                    onShowReads={() => setShowingReads(true)}
                    content={shownText}
                    attachments={message.attachments}
                    from={bot ? bot.name : message.userName}
                    onForward={forward && !message.pending && !isCard ? () => forward(message) : undefined}
                    onSelectMessages={selectable ? selection!.start : undefined}
                  />
                )}
              </div>
            )}

            {/* Out of the flow: shown on hover without moving anything. A card shows its own. */}
            {!cardShown && (
              <span
                className={cn(
                  'pointer-events-none absolute bottom-0 flex items-center gap-1 whitespace-nowrap text-caption text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100',
                  isOwn ? 'right-full mr-2' : 'left-full ml-2 max-sm:hidden',
                  (message.pending || (isOwn && !deleted)) && 'opacity-100'
                )}
              >
                {message.pending ? (
                  'Sending…'
                ) : (
                  <>
                    {time}
                    {message.editedAt && !deleted && <span>· edited</span>}
                    {/* Only the sender is told whether it landed; showing it to
                        everybody would just be noise. */}
                    {isOwn && !deleted && (
                      <span title={message.readCount ? `Read by ${message.readCount}` : 'Not read yet'}>
                        {message.readCount ? (
                          <CheckCheck className="h-3.5 w-3.5 text-primary" aria-label="Read" />
                        ) : (
                          <Check className="h-3.5 w-3.5" aria-label="Sent" />
                        )}
                      </span>
                    )}
                  </>
                )}
              </span>
            )}
          </div>

          {/* The way into the thread. Under the message and always visible,
              not on hover and not in a menu: it is the only sign that a
              conversation is happening down here, and a reply nobody can see
              a way to reach is the defect this replaced. It survives the
              parent being deleted — the tombstone keeps its place precisely so
              its replies still have somewhere to hang. */}
          {(message.replyCount ?? 0) > 0 && onOpenThread && (
            <button
              type="button"
              onClick={onOpenThread}
              className={cn(
                'mt-1 flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium text-primary transition-colors hover:bg-primary/10',
                isOwn ? 'self-end' : 'self-start'
              )}
            >
              <MessagesSquare className="h-3.5 w-3.5" aria-hidden="true" />
              {replyCountLabel(message.replyCount ?? 0)}
              {message.lastReplyAt && (
                <span className="font-normal text-muted-foreground">
                  · {formatRelativeTime(message.lastReplyAt)}
                </span>
              )}
            </button>
          )}

          {/* Under the message, where a reaction belongs: it is about the
              message, not another one. */}
          {pills.length > 0 && !deleted && (
            <div className={cn('mt-1 flex flex-wrap gap-1', isOwn ? 'justify-end' : 'justify-start')}>
              {pills.map((pill) => {
                const who = reactionSummary(pill.userIds, currentUserId, nameOf);
                return (
                  <button
                    key={pill.emoji}
                    type="button"
                    // Clicking a reaction you are already on takes it back;
                    // that is the whole interaction, in one control.
                    onClick={() => onToggleReaction(message.id, pill.emoji, message.reactions)}
                    title={`${who} reacted with ${pill.emoji}`}
                    aria-label={`${pill.emoji}, ${who}`}
                    aria-pressed={pill.mine}
                    className={cn(
                      'flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs leading-none transition-colors',
                      pill.mine
                        ? 'border-primary/50 bg-primary/10 text-primary'
                        : 'border-border bg-muted/60 text-muted-foreground hover:bg-muted'
                    )}
                  >
                    <span aria-hidden="true">{pill.emoji}</span>
                    <span className="font-medium tabular-nums">{pill.count}</span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>
  );

  return (
    <>
      {picking ? (
        <div
          role="checkbox"
          aria-checked={!!selection?.selected}
          aria-disabled={!selectable}
          aria-label={selectable ? `Select message${shownText ? `: ${plainText(shownText).slice(0, 60)}` : ''}` : 'Cannot be forwarded'}
          tabIndex={selectable ? 0 : -1}
          onKeyDown={(e) => {
            if (selectable && (e.key === ' ' || e.key === 'Enter')) {
              e.preventDefault();
              selection!.toggle();
            }
          }}
          {...pickHandlers}
          className={cn(
            '-mx-2 flex select-none items-end gap-2 rounded-lg px-2 transition-colors',
            selectable ? 'cursor-pointer hover:bg-accent/50' : 'opacity-50',
            selection?.selected && 'bg-primary/10 hover:bg-primary/15',
            'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
          )}
          data-testid="selectable-message"
        >
          <span
            className={cn(
              'mb-1 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border',
              selection?.selected ? 'border-primary bg-primary text-primary-foreground' : 'border-input bg-background',
              !selectable && 'invisible'
            )}
            aria-hidden="true"
          >
            {selection?.selected && <Check className="h-3.5 w-3.5" />}
          </span>
          <div className="min-w-0 flex-1">{row}</div>
        </div>
      ) : (
        <div {...pressHandlers}>{row}</div>
      )}

      <ReadByDialog
        messageId={showingReads ? message.id : null}
        onClose={() => setShowingReads(false)}
      />
    </>
  );
}

/**
 * The look of a message's own small controls. A mouse finds them by hovering;
 * a finger cannot hover, so on a touch screen they were invisible as well as
 * too small to hit. There they stay faintly in sight, at a size a thumb can use.
 */
const MESSAGE_TOOL =
  'h-6 w-6 shrink-0 opacity-0 transition-opacity group-hover:opacity-100 focus:opacity-100 ' +
  '[@media(pointer:coarse)]:h-8 [@media(pointer:coarse)]:w-8 [@media(pointer:coarse)]:opacity-50';

/**
 * The emoji offered on a message.
 *
 * Its own control rather than an item in the actions menu: reacting is meant
 * to be one gesture, and burying it two clicks deep is how a feature ends up
 * unused.
 */
function ReactionPicker({ onPick }: { onPick: (emoji: string) => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label="Add a reaction"
          className={MESSAGE_TOOL}
        >
          <FaceSlightlySmiling className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="center" className="flex min-w-0 gap-0.5 p-1">
        {QUICK_EMOJI.map((emoji) => (
          <button
            key={emoji}
            type="button"
            aria-label={`React with ${emoji}`}
            onClick={() => onPick(emoji)}
            className="rounded p-1.5 text-lg leading-none transition-colors hover:bg-accent"
          >
            {emoji}
          </button>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Saves one of a message's files, saying so if it cannot. */
async function saveAttachment(a: { objectKey: string; filename: string }) {
  try {
    await downloadAttachment(a.objectKey, a.filename);
  } catch (err) {
    useToastStore.getState().push({
      title: 'Something went wrong',
      description: apiErrorMessage(err, 'Could not download that file.'),
      variant: 'destructive',
    });
  }
}

/** The actions available on a single message. */
function MessageMenu({
  canEdit,
  canDelete,
  onEdit,
  onDelete,
  onReply,
  onShowReads,
  attachments,
  onForward,
  onSelectMessages,
  content,
  from,
  deleteLabel = 'Delete for everyone',
}: {
  /** What deleting is called: in your own chat there is nobody else. */
  deleteLabel?: string;
  /** Who wrote it, named in the warning before a program of theirs downloads. */
  from?: string | false;
  /** Starts picking several messages, this one first. */
  onSelectMessages?: () => void;
  /** The words, to copy or share with other apps. */
  content?: string;
  /** Passes it on to other conversations. */
  onForward?: () => void;
  /** Files on the message, each of which can be saved from here. */
  attachments?: Array<{ id: string; objectKey: string; filename: string; removed?: boolean }>;
  canEdit: boolean;
  canDelete: boolean;
  onEdit?: () => void;
  onDelete?: () => void;
  /** Absent inside a thread, where the reply box below is already the answer. */
  onReply?: () => void;
  onShowReads: () => void;
}) {
  // Choosing Edit puts you in the edit box. Opened while the menu is still up,
  // the box cannot take the focus the menu holds, and the menu then hands it
  // back to its own button, so what you type next goes nowhere. So the box
  // opens once the menu has closed, in place of the menu's own focus return.
  const editChosen = useRef(false);
  const toast = useToast();
  // A file its sender removed is not there to save.
  const savable = (attachments ?? []).filter((a) => !a.removed);
  const risky = useRiskyDownload();
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon"
            aria-label="Message actions"
            className={MESSAGE_TOOL}
          >
            <EllipsisVertical className="h-4 w-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          onCloseAutoFocus={(e) => {
            if (!editChosen.current) return;
            editChosen.current = false;
            e.preventDefault();
            onEdit?.();
          }}
        >
          {onReply && (
            <DropdownMenuItem onSelect={onReply}>
              <MessagesSquare className="mr-2 h-4 w-4" />
              Reply in thread
            </DropdownMenuItem>
          )}
          {onForward && (
            <DropdownMenuItem onSelect={onForward}>
              <Forward className="mr-2 h-4 w-4" />
              Forward
            </DropdownMenuItem>
          )}
          {onSelectMessages && (
            <DropdownMenuItem onSelect={onSelectMessages}>
              <ListChecks className="mr-2 h-4 w-4" />
              Select messages
            </DropdownMenuItem>
          )}
          {content?.trim() && (
            <DropdownMenuItem
              onSelect={async () => {
                try {
                  await copyFormatted(content);
                  toast.success('Copied, with its formatting.');
                } catch {
                  toast.error('Could not copy. Select the text instead.');
                }
              }}
            >
              <Copy className="mr-2 h-4 w-4" />
              Copy text
            </DropdownMenuItem>
          )}
          {content?.trim() && canShare() && (
            <DropdownMenuItem onSelect={() => void shareText(content)}>
              <Share2 className="mr-2 h-4 w-4" />
              Share to another app
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onSelect={onShowReads}>
            <Eye className="mr-2 h-4 w-4" />
            Who has read this
          </DropdownMenuItem>
          {savable.map((a) => (
            <DropdownMenuItem key={a.id} onSelect={() => risky.guard(a.filename, () => void saveAttachment(a), from)}>
              <Download className="mr-2 h-4 w-4 shrink-0" />
              <span className="max-w-[14rem] truncate">
                {savable.length === 1 ? 'Download' : `Download ${a.filename}`}
              </span>
            </DropdownMenuItem>
          ))}
          {onEdit && (
            <DropdownMenuItem
              onSelect={() => {
                editChosen.current = true;
              }}
              disabled={!canEdit}
            >
              <Pencil className="mr-2 h-4 w-4" />
              Edit
            </DropdownMenuItem>
          )}
          {onDelete && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                className="text-destructive"
                onSelect={onDelete}
                disabled={!canDelete}
              >
                <Trash className="mr-2 h-4 w-4" />
                {deleteLabel}
              </DropdownMenuItem>
              {/* Saying why they are unavailable is more use than items that
                  simply do nothing. Written out, because a greyed item takes no
                  pointer and so would never show a tooltip. */}
              {!canDelete && (
                <p className="max-w-[14rem] px-2 py-1.5 text-xs text-muted-foreground">
                  Messages can be edited or deleted for 3 minutes after sending.
                </p>
              )}
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {risky.element}
    </>
  );
}


/** Who has read a message, in the order they read it. */
function ReadByDialog({ messageId, onClose }: { messageId: string | null; onClose: () => void }) {
  const { data, isLoading } = useQuery({
    queryKey: ['message-reads', messageId],
    queryFn: () => channelsApi.messageReads(messageId!),
    enabled: !!messageId,
  });
  const reads = data?.data ?? [];

  return (
    <Dialog open={!!messageId} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Read by</DialogTitle>
          <DialogDescription>
            Everybody in this conversation who has read as far as this message.
          </DialogDescription>
        </DialogHeader>
        {isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
        {!isLoading && reads.length === 0 && (
          <p className="text-sm text-muted-foreground">Nobody has read it yet.</p>
        )}
        <ul className="max-h-64 space-y-1 overflow-y-auto">
          {reads.map((r: any) => (
            <li key={r.userId} className="flex items-center justify-between gap-3 text-sm">
              <span className="truncate">{r.name}</span>
              <span className="shrink-0 text-xs text-muted-foreground">
                {formatRelativeTime(r.readAt)}
              </span>
            </li>
          ))}
        </ul>
      </DialogContent>
    </Dialog>
  );
}
