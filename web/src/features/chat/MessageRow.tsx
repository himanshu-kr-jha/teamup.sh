import { useState, useEffect, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Ban, Bot, Check, CheckCheck, Copy, Download, Ellipsis, Eye, FaceSlightlySmiling, Forward, ListChecks,
  Bookmark, BookmarkCheck, MessagesSquare, Pencil, PhoneForwarded, PhoneMissed, PhoneOff, Reply, Share2, Trash,
} from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { Badge } from '@teamup/ui/badge';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { Sheet, SheetContent } from '@teamup/ui/sheet';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { useToast, useToastStore } from '@teamup/ui/use-toast';
import { channelsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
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
import { useSaveToggle } from '@/features/saved/useSaved';
import { MessageText } from './MentionUI';
import { replyCountLabel } from './threads';
import { QUICK_EMOJI, reactionSummary, summariseReactions, type ReactionMap } from './reactions';
import { callEventView } from './callEvent';
import { applyDelete, applyEdit, applyFileRemoved } from './liveChanges';
import { useStillChangeable } from './changeWindow';
import { TaskUnfurls } from './TaskUnfurl';
import type { Message } from './types';

/**
 * How a conversation draws its messages. A channel is a room many people talk
 * in, read top to bottom: every message on the left under its author's name.
 * A conversation between two people reads as turns: their words on the left,
 * yours on the right, each in a bubble.
 */
export type MessageLayout = 'channel' | 'bubble';

/** Where a phone's layout starts: below this, message actions come up from the bottom. */
const PHONE = '(max-width: 639px)';

export function sameDay(a: string, b: string) {
  const x = new Date(a);
  const y = new Date(b);
  return x.toDateString() === y.toDateString();
}

const clock = (at: string) => new Date(at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });

/** When a thread last moved: its time of day today, else how long ago. */
function lastReplyText(at: string): string {
  return sameDay(at, new Date().toISOString()) ? clock(at) : formatRelativeTime(at);
}

/** "Today", "Yesterday", or the date, so a long history is navigable. */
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
    <div className="my-3 flex items-center gap-3" role="separator" aria-label={label}>
      <div className="h-px flex-1 bg-border" />
      <span className="text-caption font-semibold text-muted-foreground">{label}</span>
      <div className="h-px flex-1 bg-border" />
    </div>
  );
}

/**
 * Where what you have not read begins, as it was when you opened the
 * conversation: "New messages" and a red rule on a laptop, the rule and
 * "New" at its end on a phone.
 */
export function NewMessagesLine() {
  return (
    <div
      role="separator"
      aria-label="New messages"
      data-testid="new-messages"
      className="flex items-center gap-3 pb-1 pt-2.5 text-caption font-bold text-destructive max-sm:flex-row-reverse max-sm:gap-2.5 max-sm:py-1"
    >
      <span aria-hidden="true">
        <span className="max-sm:hidden">New messages</span>
        <span className="sm:hidden">New</span>
      </span>
      <span className="h-px flex-1 bg-destructive/30" />
    </div>
  );
}

/**
 * Something that happened rather than something anybody said.
 *
 * Centred and unattributed, because a missed call is not a message from the
 * person who called: it is the conversation telling you what you missed, and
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
          'flex items-center gap-2 rounded-full px-3 py-1 text-caption',
          view.alert ? 'bg-destructive-subtle text-destructive-subtle-foreground' : 'bg-muted text-muted-foreground'
        )}
      >
        <Icon className="size-3.5 shrink-0" aria-hidden="true" />
        <span>{view.text}</span>
        <time dateTime={message.createdAt} className={view.alert ? 'opacity-80' : undefined}>
          {clock(message.createdAt)}
        </time>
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
  layout = 'channel',
  oneToOne = false,
}: {
  /**
   * A conversation between two people: the header names the other one, so
   * their name is not said again over each of their turns.
   */
  oneToOne?: boolean;
  /** Channel rows on the left under a name, or bubbles for two people's turns. */
  layout?: MessageLayout;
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
  // The phone's sheet of actions, opened from its button or by a press and hold.
  const [sheetOpen, setSheetOpen] = useState(false);
  const phone = useMediaQuery(PHONE);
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
  const time = clock(message.createdAt);
  // Editing and deleting close three minutes after sending, for everybody, so
  // a conversation people have already read does not change underneath them.
  // Kept live: the menu greys out the moment the time is up.
  const withinEditWindow = useStillChangeable(message.createdAt);
  const bubble = layout === 'bubble';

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
  // A finger held on a message opens its actions on a phone, as phones do, and
  // starts picking on a tablet. The click that ends the press must not then
  // take the pick straight back off.
  const press = useRef<ReturnType<typeof setTimeout>>();
  const pressStarted = useRef(false);
  const endPress = () => clearTimeout(press.current);
  useEffect(() => endPress, []);
  const holdOpensSheet = phone && !deleted && !editing;
  const pressHandlers =
    (selectable || holdOpensSheet) && !picking
      ? {
          onPointerDown: (e: React.PointerEvent) => {
            if (e.pointerType !== 'touch') return;
            endPress();
            press.current = setTimeout(() => {
              pressStarted.current = true;
              navigator.vibrate?.(20);
              if (holdOpensSheet) setSheetOpen(true);
              else selection!.start();
            }, 500);
          },
          onPointerUp: endPress,
          // The phone's own menu for a long press would cover the sheet.
          onContextMenu: holdOpensSheet ? (e: React.MouseEvent) => e.preventDefault() : undefined,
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

  const onReply = readOnlyThread ? undefined : onOpenThread;
  const onForward = forward && !message.pending && !isCard ? () => forward(message) : undefined;
  // Save for later: private to whoever saves it (owner decision, 2 January 2027).
  const saveLater = useSaveToggle(
    deleted || message.pending || isCard ? null : { kind: 'message', itemId: message.id, place: message.channelId, label: plainText(shownText ?? '').slice(0, 300) }
  );
  const actions = messageActions({
    onReply,
    onForward,
    onSaveForLater: deleted || message.pending || isCard ? undefined : () => void saveLater.toggle(),
    savedForLater: saveLater.saved,
    onSelectMessages: selectable ? selection!.start : undefined,
    content: shownText,
    onShowReads: () => setShowingReads(true),
    attachments: message.attachments,
    onEdit: isOwn
      ? () => {
          setDraft(message.content);
          setEditing(true);
        }
      : undefined,
    canEdit: isOwn && withinEditWindow && !isCard,
    // A feed's message is deleted at any time by those who administer the
    // conversation, with none of the three-minute window of a person's own.
    onDelete: isOwn || (bot && canDeleteBot) ? remove : undefined,
    canDelete: isOwn ? withinEditWindow || ownChat : bot ? botActions(canDeleteBot).canDelete : false,
    deleteLabel: isOwn && ownChat ? 'Delete' : 'Delete for everyone',
  });

  const tools = !deleted && (
    <MessageTools
      className={
        bubble
          ? cn('-top-5 coarse:self-end', isOwn ? 'right-0 coarse:order-first' : 'left-0')
          : '-top-3.5 right-5 coarse:absolute coarse:right-2.5 coarse:top-0'
      }
      sheet={{ open: sheetOpen, setOpen: setSheetOpen }}
      onReact={(emoji) => onToggleReaction(message.id, emoji, message.reactions)}
      onReply={onReply}
      onForward={onForward}
      onSaveForLater={deleted || message.pending || isCard ? undefined : () => void saveLater.toggle()}
      savedForLater={saveLater.saved}
      actions={actions}
      from={isOwn ? false : bot ? bot.name : message.userName}
    />
  );

  const status_ = message.pending ? (
    <span>Sending…</span>
  ) : (
    <>
      <time dateTime={message.createdAt}>{time}</time>
      {message.editedAt && !deleted && <span>· edited</span>}
      {/* Only the sender is told whether it landed; showing it to everybody would just be noise. */}
      {/* A phone's channel says it in words, as the board does: "11:24 · Read by 6". */}
      {isOwn && !deleted && phone && !bubble && !!message.readCount && <span>· Read by {message.readCount}</span>}
      {isOwn && !deleted && !(phone && !bubble && message.readCount) && (
        <span title={message.readCount ? `Read by ${message.readCount}` : 'Not read yet'} className="inline-flex">
          {message.readCount ? (
            <CheckCheck className="size-3.5 text-primary" aria-label="Read" />
          ) : (
            <Check className="size-3.5" aria-label="Sent" />
          )}
        </span>
      )}
    </>
  );

  const body = deleted ? (
    <span className="flex items-center gap-1.5 italic text-muted-foreground">
      <Ban className="size-3.5" aria-hidden="true" />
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
        <Button size="sm" variant="ghost" onClick={() => setEditing(false)}>
          Cancel
        </Button>
        <Button size="sm" onClick={saveEdit}>
          Save
        </Button>
      </div>
    </div>
  ) : (
    <>
      {message.forwarded && (
        <p
          className={cn(
            'mb-1 flex items-center gap-1 text-caption italic',
            bubble && isOwn ? 'text-primary-foreground/80' : 'text-muted-foreground'
          )}
          data-testid="forwarded-label"
        >
          <Forward className="size-3" aria-hidden="true" />
          Forwarded
        </p>
      )}
      {mailCard ? (
        <MailCardView card={mailCard} />
      ) : cardShown ? (
        // Drawn as text by the card, never through the Markdown renderer.
        <FeedCard card={message.card!} messageAt={message.createdAt} />
      ) : (
        message.content && <MessageText content={message.content} isOwn={bubble && isOwn} />
      )}
      {!isCard && !cardShown && message.content && !message.pending && (
        <TaskUnfurls content={message.content} className="mt-2" />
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
  );

  /*
   * The way into the thread. Under the message and always visible, not on
   * hover and not in a menu: it is the only sign that a conversation is
   * happening down here. It survives the parent being deleted: the tombstone
   * keeps its place precisely so its replies still have somewhere to hang.
   */
  const threadLink = (message.replyCount ?? 0) > 0 && onOpenThread && (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      onClick={onOpenThread}
      className={cn(
        '-ml-2 mt-1 h-7 gap-1.5 px-2 text-small font-semibold text-primary hover:bg-primary-subtle hover:text-primary-subtle-foreground coarse:h-9 coarse:text-body',
        bubble && isOwn && 'ml-0 self-end'
      )}
    >
      {replyCountLabel(message.replyCount ?? 0)}
      {/* A phone has room for the count alone, and an arrow to say it leads somewhere. */}
      {phone ? (
        <span aria-hidden="true">›</span>
      ) : (
        message.lastReplyAt && (
          <span className="font-normal text-muted-foreground">Last reply {lastReplyText(message.lastReplyAt)}</span>
        )
      )}
    </Button>
  );

  // Under the message, where a reaction belongs: it is about the message, not another one.
  const reactions = pills.length > 0 && !deleted && (
    <div className={cn('mt-1.5 flex flex-wrap gap-1.5', bubble && isOwn ? 'justify-end' : 'justify-start')}>
      {pills.map((pill) => {
        const who = reactionSummary(pill.userIds, currentUserId, nameOf);
        return (
          <Button
            key={pill.emoji}
            type="button"
            variant="outline"
            size="sm"
            // Clicking a reaction you are already on takes it back;
            // that is the whole interaction, in one control.
            // The count changes at once; a busy spinner in place of the emoji
            // while the server answers would only make it flicker.
            onClick={() => void onToggleReaction(message.id, pill.emoji, message.reactions)}
            title={`${who} reacted with ${pill.emoji}`}
            aria-label={`${pill.emoji}, ${who}`}
            aria-pressed={pill.mine}
            className={cn(
              'h-[26px] gap-1 rounded-full px-[9px] text-caption font-normal shadow-none coarse:h-[30px] coarse:px-2.5 coarse:text-small',
              pill.mine
                ? 'border-primary/30 bg-primary-subtle text-primary-subtle-foreground hover:bg-primary-subtle/80'
                : 'border-border bg-background text-foreground'
            )}
          >
            <span aria-hidden="true">{pill.emoji}</span>
            <span className="tabular-nums">{pill.count}</span>
          </Button>
        );
      })}
    </div>
  );

  const avatar = bot ? (
    // A feed is not a person: a robot, with no picture of anybody and no presence.
    <div
      className="flex size-9 shrink-0 items-center justify-center rounded-full bg-primary-subtle text-primary-subtle-foreground"
      data-testid="bot-avatar"
    >
      <Bot className="size-4" aria-hidden="true" />
    </div>
  ) : (
    <div className="relative shrink-0">
      <PersonAvatar userId={message.userId} name={message.userName} src={message.userAvatar} className="size-9 coarse:max-sm:size-[34px]" />
      {/* A channel's rows carry no presence, as the board draws them; a two-person bubble does. */}
      {bubble && <PresenceDot status={status} note={note} className="absolute -bottom-0.5 -right-0.5" />}
    </div>
  );

  const authorName = (
    <span data-testid="message-author" className="flex min-w-0 items-center gap-1.5">
      <span className={cn('truncate text-foreground', bubble ? 'font-semibold' : 'font-bold')}>{bot ? bot.name : isOwn && phone && !bubble ? 'You' : message.userName}</span>
      {bot && (
        <Badge variant="outline" className="px-1.5 py-0 text-tiny font-semibold uppercase tracking-wide">
          Bot
        </Badge>
      )}
    </span>
  );

  const row = bubble ? (
    <div
      data-message-id={message.id}
      data-layout="bubble"
      data-found={found ? 'true' : undefined}
      tabIndex={found ? -1 : undefined}
      className={cn(
        // The rule is always there, transparent, so lighting a message moves nothing.
        'group relative -ml-1 flex w-full items-end gap-2 rounded-md border-l-4 border-l-transparent transition-colors duration-700 focus:outline-none',
        found && 'border-l-primary bg-primary-subtle',
        isOwn ? 'justify-end' : 'justify-start',
        grouped ? 'mt-0.5' : 'mt-3',
        picking && 'pointer-events-none'
      )}
    >
      {!isOwn && (grouped ? <div className="w-9 shrink-0" aria-hidden="true" /> : avatar)}

      {/* A message takes at most three quarters of the row. On a phone every pixel
          goes to it instead: your own leaves on its left just the room its time
          takes, and somebody else's takes the whole row beside the avatar. A
          feed's card takes the whole row beside the avatar everywhere. */}
      <div
        className={cn(
          'flex min-w-0 flex-col',
          !cardShown && 'sm:max-w-[75%]',
          isOwn ? 'max-w-[calc(100%-4.75rem)] items-end' : 'max-w-[calc(100%-2.75rem)] items-start'
        )}
      >
        {!isOwn && !grouped && !oneToOne && <p className="mb-1 px-1 text-caption text-muted-foreground">{authorName}</p>}

        {/* The positioning context for the time and the tools, so they stay level
            with the bubble rather than being pushed down by the reactions under it. */}
        <div className="relative flex min-w-0 max-w-full items-end gap-1">
          <div
            className={cn(
              // min-w-0: a file's name gives way inside the bubble, rather than the bubble
              // pushing past the screen's edge on a phone.
              'w-fit min-w-0 max-w-full break-anywhere rounded-2xl px-3.5 py-2 text-body',
              deleted
                ? 'border border-dashed border-border bg-transparent'
                : cardShown
                  ? // The card is its own bubble, with its coloured edge, and a width of
                    // its own to fill: 28rem where there is room.
                    'w-[28rem] bg-transparent p-0'
                  : isOwn
                    ? 'bg-primary text-primary-foreground'
                    : 'bg-muted text-foreground',
              !grouped && !deleted && !cardShown && (isOwn ? 'rounded-tr-md' : 'rounded-tl-md'),
              message.pending && 'opacity-60'
            )}
            data-testid="message"
            data-state={message.pending ? 'sending' : 'sent'}
          >
            {body}
            {/* Their time, inside the bubble on a phone: beside it there is no room
                and no pointer to bring it up with. Yours is always beside it. */}
            {!isOwn && !cardShown && !message.pending && (
              <time
                dateTime={message.createdAt}
                className="mt-0.5 block text-right text-tiny text-muted-foreground sm:hidden"
              >
                {time}
              </time>
            )}
          </div>

          {tools}

          {/* Out of the flow: shown on hover without moving anything. A card shows its own. */}
          {!cardShown && (
            <span
              className={cn(
                'pointer-events-none absolute bottom-0 flex items-center gap-1 whitespace-nowrap text-caption text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100',
                // On a touch screen the tools sit in this box, before your bubble,
                // so the time goes left of them with no extra room of its own.
                isOwn ? 'right-full mr-2' : 'left-full ml-2 max-sm:hidden coarse:opacity-100',
                (message.pending || (isOwn && !deleted)) && 'opacity-100'
              )}
            >
              {status_}
            </span>
          )}
        </div>

        {threadLink}
        {reactions}
      </div>
    </div>
  ) : (
    <div
      data-message-id={message.id}
      data-layout="channel"
      data-found={found ? 'true' : undefined}
      tabIndex={found ? -1 : undefined}
      className={cn(
        // Full width, so the whole row lights on hover; the rule on its left is
        // always there, transparent, so lighting a found message moves nothing.
        'group relative -mx-4 flex gap-3 border-l-4 border-l-transparent px-4 transition-colors duration-700 coarse:gap-2.5',
        'hover:bg-muted/60 focus-within:bg-muted/60 focus:outline-none has-[[aria-expanded=true]]:bg-muted/60',
        found && 'border-l-primary bg-primary-subtle hover:bg-primary-subtle',
        grouped ? 'py-0.5' : 'mt-2 pb-0.5 pt-1.5',
        picking && 'pointer-events-none'
      )}
    >
      {/* The gutter: the picture on the first of a run, the time on the rest when you point at them. */}
      <div className="w-9 shrink-0">
        {grouped ? (
          <span className="flex h-6 items-center justify-end gap-0.5 whitespace-nowrap text-tiny text-muted-foreground">
            <time
              dateTime={message.createdAt}
              className="opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100"
            >
              {time}
            </time>
          </span>
        ) : (
          avatar
        )}
      </div>

      <div className="min-w-0 flex-1">
        {!grouped && (
          <div className="flex min-w-0 items-baseline gap-2 text-small">
            {authorName}
            {!cardShown && (
              <span className="flex shrink-0 items-center gap-1 text-caption text-muted-foreground">{status_}</span>
            )}
          </div>
        )}
        <div
          className={cn(
            // About 80 characters a line at most, however wide the window.
            'min-w-0 max-w-3xl break-anywhere text-body text-foreground',
            cardShown && 'max-w-[28rem]',
            deleted && 'text-muted-foreground',
            message.pending && 'opacity-60'
          )}
          data-testid="message"
          data-state={message.pending ? 'sending' : 'sent'}
        >
          {body}
        </div>
        {/* A run's later messages have no line of their own for these. */}
        {grouped && !cardShown && (message.pending || message.editedAt || isOwn) && !deleted && (
          <p className="flex items-center gap-1 text-caption text-muted-foreground">
            {message.pending ? 'Sending…' : (
              <>
                {message.editedAt && <span>edited</span>}
                {isOwn &&
                  (message.readCount ? (
                    <CheckCheck className="size-3.5 text-primary" aria-label="Read" />
                  ) : (
                    <Check className="size-3.5" aria-label="Sent" />
                  ))}
              </>
            )}
          </p>
        )}
        {reactions}
        {threadLink}
      </div>

      {tools}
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
            '-mx-2 flex select-none items-center gap-2 rounded-lg px-2 transition-colors',
            selectable ? 'cursor-pointer hover:bg-accent/50' : 'opacity-50',
            selection?.selected && 'bg-primary-subtle hover:bg-primary-subtle',
            'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
          )}
          data-testid="selectable-message"
        >
          <span
            className={cn(
              'flex size-5 shrink-0 items-center justify-center rounded-full border',
              selection?.selected ? 'border-primary bg-primary text-primary-foreground' : 'border-input bg-background',
              !selectable && 'invisible'
            )}
            aria-hidden="true"
          >
            {selection?.selected && <Check className="size-3.5" />}
          </span>
          <div className="min-w-0 flex-1 px-4">{row}</div>
        </div>
      ) : (
        <div {...pressHandlers}>{row}</div>
      )}

      <ReadByDialog messageId={showingReads ? message.id : null} onClose={() => setShowingReads(false)} />
    </>
  );
}

/** One thing that can be done to a message, drawn as a menu item on a laptop and a row in a sheet on a phone. */
interface MessageAction {
  key: string;
  label: string;
  icon: ReactNode;
  onSelect: () => void;
  disabled?: boolean;
  destructive?: boolean;
  /** Done once the menu has closed, because it moves the focus somewhere the menu would take it back from. */
  afterClose?: boolean;
  /** Said under it, written out because a greyed item takes no pointer and so shows no tooltip. */
  note?: string;
  /** Warned about first when it would download something risky. */
  download?: { id: string; objectKey: string; filename: string };
}

/** The actions available on a single message, in the order they are offered. */
function messageActions({
  onReply,
  onForward,
  onSaveForLater,
  savedForLater,
  onSelectMessages,
  content,
  onShowReads,
  attachments,
  onEdit,
  canEdit,
  onDelete,
  canDelete,
  deleteLabel,
}: {
  onReply?: () => void;
  onForward?: () => void;
  onSaveForLater?: () => void;
  savedForLater?: boolean;
  onSelectMessages?: () => void;
  content?: string;
  onShowReads: () => void;
  attachments?: Array<{ id: string; objectKey: string; filename: string; removed?: boolean }>;
  onEdit?: () => void;
  canEdit: boolean;
  onDelete?: () => void;
  canDelete: boolean;
  deleteLabel: string;
}): MessageAction[] {
  const out: MessageAction[] = [];
  if (onReply) out.push({ key: 'reply', label: 'Reply in thread', icon: <MessagesSquare />, onSelect: onReply });
  if (onForward) out.push({ key: 'forward', label: 'Forward', icon: <Forward />, onSelect: onForward });
  if (onSaveForLater) {
    out.push(
      savedForLater
        ? { key: 'save', label: 'Remove from Saved', icon: <BookmarkCheck />, onSelect: onSaveForLater }
        : { key: 'save', label: 'Save for later', icon: <Bookmark />, onSelect: onSaveForLater }
    );
  }
  if (onSelectMessages) out.push({ key: 'select', label: 'Select messages', icon: <ListChecks />, onSelect: onSelectMessages });
  const text = content?.trim();
  if (text) {
    out.push({
      key: 'copy',
      label: 'Copy text',
      icon: <Copy />,
      onSelect: async () => {
        try {
          await copyFormatted(content!);
          useToastStore.getState().push({ description: 'Copied, with its formatting.', variant: 'success' });
        } catch {
          useToastStore.getState().push({ title: 'Something went wrong', description: 'Could not copy. Select the text instead.', variant: 'destructive' });
        }
      },
    });
    if (canShare()) out.push({ key: 'share', label: 'Share to another app', icon: <Share2 />, onSelect: () => void shareText(content!) });
  }
  out.push({ key: 'reads', label: 'Who has read this', icon: <Eye />, onSelect: onShowReads });
  // A file its sender removed is not there to save.
  const savable = (attachments ?? []).filter((a) => !a.removed);
  for (const a of savable) {
    out.push({
      key: `download-${a.id}`,
      label: savable.length === 1 ? 'Download' : `Download ${a.filename}`,
      icon: <Download />,
      onSelect: () => void saveAttachment(a),
      download: a,
    });
  }
  if (onEdit) out.push({ key: 'edit', label: 'Edit', icon: <Pencil />, onSelect: onEdit, disabled: !canEdit, afterClose: true });
  if (onDelete) {
    out.push({
      key: 'delete',
      label: deleteLabel,
      icon: <Trash />,
      onSelect: onDelete,
      disabled: !canDelete,
      destructive: true,
      note: canDelete ? undefined : 'Messages can be edited or deleted for 3 minutes after sending.',
    });
  }
  return out;
}

/**
 * A message's tools: react, reply in its thread, forward, and the rest behind
 * the last one. They float over the message's corner when you point at it or
 * move into them from the keyboard, where they are one Tab stop walked with
 * the arrow keys, as a toolbar is. A phone cannot point, so there only the
 * last stays in sight, in its place beside the message, and opens a sheet.
 */
function MessageTools({
  className,
  onReact,
  onReply,
  onForward,
  onSaveForLater,
  savedForLater,
  actions,
  from,
  sheet,
}: {
  className?: string;
  sheet: SheetState;
  onReact: (emoji: string) => void;
  onReply?: () => void;
  onForward?: () => void;
  onSaveForLater?: () => void;
  savedForLater?: boolean;
  actions: MessageAction[];
  /** Who wrote it, named in the warning before a program of theirs downloads. */
  from: string | false;
}) {
  const ref = useRef<HTMLDivElement>(null);
  // Only the tools in sight: on a touch screen all but the last are hidden, and
  // Tab resting on a hidden one would leave the toolbar with no stop at all.
  const tools = () =>
    Array.from(ref.current?.querySelectorAll<HTMLButtonElement>('button[data-tool]') ?? []).filter(
      (t) => getComputedStyle(t).display !== 'none'
    );

  // One tool takes Tab at a time: the one last used, else the first.
  useLayoutEffect(() => {
    const all = tools();
    const current = all.find((t) => t.tabIndex === 0) ?? all[0];
    for (const t of all) t.tabIndex = t === current ? 0 : -1;
  });

  const onKeyDown = (e: React.KeyboardEvent) => {
    const all = tools();
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    if (at < 0) return;
    const next =
      e.key === 'ArrowRight' ? (at + 1) % all.length
      : e.key === 'ArrowLeft' ? (at - 1 + all.length) % all.length
      : e.key === 'Home' ? 0
      : e.key === 'End' ? all.length - 1
      : -1;
    if (next < 0) return;
    e.preventDefault();
    for (const [i, t] of all.entries()) t.tabIndex = i === next ? 0 : -1;
    all[next].focus();
  };

  const tool = 'coarse:hidden';
  return (
    <div
      ref={ref}
      role="toolbar"
      aria-label="Message actions"
      onKeyDown={onKeyDown}
      className={cn(
        'absolute z-10 flex items-center gap-0.5 rounded-[10px] border border-border bg-popover p-[3px] text-popover-foreground shadow-[0_4px_14px_rgba(20,22,40,.08)] dark:shadow-menu',
        'opacity-0 transition-opacity duration-fast group-hover:opacity-100 group-focus-within:opacity-100 has-[[aria-expanded=true]]:opacity-100',
        'coarse:static coarse:border-0 coarse:bg-transparent coarse:p-0 coarse:opacity-100 coarse:shadow-none',
        className
      )}
    >
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <IconButton label="Add a reaction" size="sm" data-tool className={tool}>
            <FaceSlightlySmiling />
          </IconButton>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="flex min-w-0 gap-0.5 p-1">
          {QUICK_EMOJI.map((emoji) => (
            <DropdownMenuItem
              key={emoji}
              aria-label={`React with ${emoji}`}
              onSelect={() => onReact(emoji)}
              className="justify-center p-1.5 text-large leading-none"
            >
              {emoji}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {onReply && (
        <IconButton label="Reply in thread" size="sm" data-tool className={tool} onClick={onReply}>
          <Reply />
        </IconButton>
      )}
      {onForward && (
        <IconButton label="Forward" size="sm" data-tool className={tool} onClick={onForward}>
          <Forward />
        </IconButton>
      )}
      {onSaveForLater && (
        <IconButton
          label={savedForLater ? 'Remove from Saved' : 'Save for later'}
          aria-pressed={savedForLater}
          size="sm"
          data-tool
          className={cn(tool, savedForLater && 'text-primary')}
          onClick={onSaveForLater}
        >
          {savedForLater ? <BookmarkCheck /> : <Bookmark />}
        </IconButton>
      )}
      <MessageActions actions={actions} onReact={onReact} from={from} sheet={sheet} />
    </div>
  );
}

/** Everything that can be done to a message: a menu on a laptop, a sheet from the bottom on a phone. */
interface SheetState {
  open: boolean;
  setOpen: (open: boolean) => void;
}

function MessageActions({
  actions,
  onReact,
  from,
  sheet,
}: {
  actions: MessageAction[];
  onReact: (emoji: string) => void;
  from: string | false;
  sheet: SheetState;
}) {
  const phone = useMediaQuery(PHONE);
  const { open: sheetOpen, setOpen: setSheetOpen } = sheet;
  const risky = useRiskyDownload();
  // Choosing Edit puts you in the edit box. Opened while the menu is still up,
  // the box cannot take the focus the menu holds, and the menu then hands it
  // back to its own button, so what you type next goes nowhere. So it runs
  // once the menu has closed, in place of the menu's own focus return.
  const afterClose = useRef<(() => void) | null>(null);
  const onCloseAutoFocus = (e: Event) => {
    const run = afterClose.current;
    if (!run) return;
    afterClose.current = null;
    e.preventDefault();
    run();
  };
  const choose = (a: MessageAction) => {
    if (a.afterClose) afterClose.current = a.onSelect;
    else if (a.download) risky.guard(a.download.filename, a.onSelect, from);
    else a.onSelect();
  };
  const trigger = (
    <IconButton
      label="More actions"
      size="sm"
      data-tool
      // On a touch screen a press and hold opens these; the button stays for
      // the keyboard and screen readers, out of sight until it is reached.
      // A tablet's press and hold picks messages instead, so there it stays in sight.
      className={cn('coarse:text-muted-foreground', phone && 'coarse:opacity-0 coarse:focus-visible:opacity-100')}
      // Only on a phone: on a laptop the menu's trigger gives these itself, and
      // an undefined here would take its place.
      {...(phone ? { onClick: () => setSheetOpen(true), 'aria-haspopup': 'dialog' as const, 'aria-expanded': sheetOpen } : {})}
    >
      <Ellipsis />
    </IconButton>
  );
  const notes = actions.filter((a) => a.note);

  return (
    <>
      {phone ? (
        <>
          {trigger}
          <Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
            <SheetContent side="bottom" title="Message actions" hideTitle onCloseAutoFocus={onCloseAutoFocus}>
              <div role="group" aria-label="React" className="-mt-2 flex justify-between gap-1 pb-2">
                {QUICK_EMOJI.map((emoji) => (
                  <Button
                    key={emoji}
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={`React with ${emoji}`}
                    className="size-11 rounded-full text-large"
                    onClick={() => {
                      onReact(emoji);
                      setSheetOpen(false);
                    }}
                  >
                    {emoji}
                  </Button>
                ))}
              </div>
              <div className="-mx-4 border-t border-border py-1">
                {actions.map((a) => (
                  <Button
                    key={a.key}
                    type="button"
                    variant="ghost"
                    disabled={a.disabled}
                    className={cn(
                      'h-12 w-full justify-start gap-3 rounded-none px-5 text-body font-normal [&_svg]:size-5',
                      a.destructive && 'text-destructive hover:text-destructive'
                    )}
                    onClick={() => {
                      choose(a);
                      setSheetOpen(false);
                    }}
                  >
                    {a.icon}
                    <span className="truncate">{a.label}</span>
                  </Button>
                ))}
                {notes.map((a) => (
                  <p key={a.key} className="px-5 pb-2 text-caption text-muted-foreground">
                    {a.note}
                  </p>
                ))}
              </div>
            </SheetContent>
          </Sheet>
        </>
      ) : (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
          <DropdownMenuContent align="end" onCloseAutoFocus={onCloseAutoFocus}>
            {actions.map((a) => (
              <div key={a.key} className="contents">
                {a.destructive && <DropdownMenuSeparator />}
                <DropdownMenuItem
                  onSelect={() => choose(a)}
                  disabled={a.disabled}
                  className={cn('[&_svg]:mr-2 [&_svg]:size-4 [&_svg]:shrink-0', a.destructive && 'text-destructive')}
                >
                  {a.icon}
                  <span className="max-w-[14rem] truncate">{a.label}</span>
                </DropdownMenuItem>
                {a.note && <p className="max-w-[14rem] px-2 py-1.5 text-caption text-muted-foreground">{a.note}</p>}
              </div>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      {risky.element}
    </>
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
        {isLoading && <SkeletonRows rows={3} label="Loading who has read it" className="px-0" />}
        {!isLoading && reads.length === 0 && (
          <p className="text-small text-muted-foreground">Nobody has read it yet.</p>
        )}
        <ul className="max-h-64 space-y-1 overflow-y-auto">
          {reads.map((r: any) => (
            <li key={r.userId} className="flex items-center justify-between gap-3 text-small">
              <span className="truncate">{r.name}</span>
              <span className="shrink-0 text-caption text-muted-foreground">
                {formatRelativeTime(r.readAt)}
              </span>
            </li>
          ))}
        </ul>
      </DialogContent>
    </Dialog>
  );
}
