import { useState, useEffect, useLayoutEffect, useRef, useMemo, useCallback } from 'react';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useParams, useNavigate, useLocation, useSearchParams, Link } from 'react-router-dom';
import {
  Hash, Send, Paperclip, FaceSlightlySmiling, Settings, ChevronLeft, MessageSquare, User,
  Megaphone, EllipsisVertical, Pencil, Trash, Eye, Ban, Check, CheckCheck, PhoneMissed, PhoneOff, PhoneForwarded,
  MessagesSquare, X, Download, ArrowDown, Phone, Forward, Mic, Video, Type, Copy, Share2, ListChecks,
  HardDrive, Upload, Bot, Ellipsis, EyeOff,
} from 'lucide-react';
import { DriveFilePicker } from '@/features/drive/DriveFilePicker';
import { driveApi } from '@/features/drive/api';
import { FormatBar, FormattedTextarea, useFormatting } from '@/shared/richText/composer';
import { WordChips, useWordSuggestions } from '@/shared/wordSuggestions/useWordSuggestions';
import { learnFrom } from '@/shared/wordSuggestions/store';
import { canShare, copyFormatted, shareText } from '@/shared/richText/share';
import { Button } from '@/shared/components/ui/button';
import { NotifyMenu } from './NotifyMenu';
import { PersonAvatar, useJobTitles } from '@/shared/components/UserAvatar';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/shared/components/ui/dropdown-menu';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { typingText, useTypingAnnouncer, useTypingIn } from './typing';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { callsApi, channelsApi, filesApi } from '@/shared/api/client';
import { useUpload, type UploadedFile } from '@/features/files/useUpload';
import { useToast, useToastStore } from '@/shared/hooks/useToast';
import { apiErrorMessage } from '@/shared/api/errors';
import { AttachmentChip } from '@/features/files/AttachmentChip';
import { ImageGallery } from '@/features/files/ImageGallery';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { StagedFiles, type StagedFile } from '@/features/files/StagedFiles';
import { pastedAttachments } from '@/features/files/pasted';
import { useFileDrop } from '@/features/files/useFileDrop';
import { DropOverlay } from '@/features/files/DropOverlay';
import { downloadAttachment } from '@/features/files/download';
import { useRiskyDownload } from '@/features/files/RiskyDownload';
import { plainText } from '@/shared/richText/format';
import { ForwardContext, ForwardDialog, MAX_FORWARD_MESSAGES, useForward, type ForwardableMessage } from './ForwardDialog';
import { MentionSuggestions, MessageText, useMentionables } from './MentionUI';
import { insertMention, mentionQuery, suggestPeople, type Mentionable } from './mentions';
import { VideoNoteDialog, VoiceRecorder } from './Recorder';
import { ChannelSettingsDialog } from './ChannelSettingsDialog';
import { NewDirectMessageDialog } from './NewDirectMessageDialog';
import { useAuth } from '@/features/auth/AuthProvider';
import { useUIStore } from '@/shared/store';
import { CreateChannelDialog } from './CreateChannelDialog';
import { usePresence, type PresenceStatus } from '@/features/presence/usePresence';
import { PresenceDot, presenceLabel } from '@/features/presence/PresenceDot';
import { OnLeaveBanner, OnLeaveCallDialog } from '@/features/presence/OnLeaveNotice';
import { backOnText, onLeave } from '@/features/presence/leaveNotice';
import { mergeOlder, olderPosition, upsertSent } from './history';
import {
  bumpReplyCount,
  mergeReplies,
  partitionThreads,
  replyCountLabel,
  threadIdOf,
} from './threads';
import {
  QUICK_EMOJI,
  applyReaction,
  hasReacted,
  reactionSummary,
  summariseReactions,
  type ReactionMap,
} from './reactions';
import { callEventView } from './callEvent';
import { MailCardView } from '@/features/mail/MailCardView';
import { mailCardPreview, parseMailCard } from '@/features/mail/mailLinks';
import { applyReadReceipt, type ReadReceipt } from './readReceipts';
import { restoreDraft, restoreStaged, whenVisible } from './composerDraft';
import { focusWhenFree, typesOnOpen } from './composerFocus';
import { applyDelete, applyEdit, applyFileRemoved, isEditFrame } from './liveChanges';
import { refreshStorage, storageApi } from '@/features/storage/api';
import { byRecentActivity, touchConversation } from './conversationOrder';
import { canHide, listedConversations, withHidden, withShown } from './hidden';
import { useStillChangeable } from './changeWindow';
import { stepConversation, stepUnread } from './conversationKeys';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import type { RingState } from '@/features/calls/CallViewPage';
import { FeedCard } from '@/features/feeds/FeedCard';
import { authorKey, botActions, isBotMessage } from '@/features/feeds/botMessage';
import { watchCardUpdates } from '@/features/feeds/liveCard';
import type { BotAuthor, FeedCardData } from '@/features/feeds/types';
import { PERMS, can } from '@/shared/permissions';

interface Message {
  id: string;
  channelId: string;
  userId: string;
  userName: string;
  userAvatar?: string;
  content: string;
  attachments: any[];
  /** The thread root this is a reply to. Absent on a top-level message. */
  replyTo?: string;
  /** Passed on from another conversation. */
  forwarded?: boolean;
  /** How many replies hang off this message. Only ever set on a root. */
  replyCount?: number;
  /** When this message's thread last moved. */
  lastReplyAt?: string;
  reactions: Record<string, string[]>;
  createdAt: string;
  editedAt?: string;
  deletedAt?: string;
  /** How many other people in the channel have read it. */
  readCount?: number;
  /**
   * "user" for something somebody wrote, "event" for something that happened
   * (a missed call, say), "mail_card" for a mail somebody shared (its content
   * is the card as JSON) and "bot" for something a feed posted. Absent on
   * older messages, which are all "user".
   */
  kind?: string;
  /** Who a "bot" message is from. There is no person: its userId is the nil one. */
  bot?: BotAuthor;
  /** What a feed posted, drawn as a card. */
  card?: FeedCardData;
  pending?: boolean;
  /**
   * The id it was drawn under while sending, kept once the server's id replaces
   * it, so its row stays the same row: a menu opened on a message that was
   * still sending stays open, and offers Forward once it has gone.
   */
  clientKey?: string;
}

/**
 * How long to wait before telling the server how far somebody has read.
 *
 * Long enough that a rapid exchange is one call rather than one per message,
 * short enough that closing the tab straight after reading still records it.
 */
const READ_MARKER_DELAY_MS = 1500;

/** How long a found message stays lit. */
const FOUND_LIT_MS = 3000;

export function ChatPage() {
  const narrowComposer = useMediaQuery('(max-width: 639px)');
  const { user } = useAuth();
  const navigate = useNavigate();
  const { on, state: wsState } = useWebSocket();
  const queryClient = useQueryClient();
  const { activeChannelId, setActiveChannelId } = useUIStore();
  const params = useParams<{ channelId?: string }>();
  // A message found by search, or linked to: /chat/:channelId?message=<id>.
  const [searchParams, setSearchParams] = useSearchParams();
  const location = useLocation();
  const targetId = searchParams.get('message');
  const [message, setMessage] = useState('');
  // There is not room for the list and the conversation at once on a phone,
  // so it shows one: the list until you pick something, the conversation after.
  const [showSidebar, setShowSidebar] = useState(() => {
    if (typeof window === 'undefined' || window.innerWidth >= 1024) return true;
    // Arriving at a conversation by its address should show the conversation,
    // not the list you did not ask for.
    return !params.channelId;
  });
  const [createChannelOpen, setCreateChannelOpen] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  // Uploaded but not yet sent. A file used to appear in the channel the instant
  // it finished uploading; now it waits here until you press Send, so it can go
  // on its own or alongside a message.
  const [staged, setStaged] = useState<StagedFile[]>([]);
  const [newChatOpen, setNewChatOpen] = useState(false);
  const [startingCall, setStartingCall] = useState(false);
  // What we last told the server was read, per channel, so scrolling or a
  // re-render does not repeat the call.
  const lastReadRef = useRef<Record<string, string>>({});
  const readTimersRef = useRef<Record<string, number>>({});

  // A pending marker must still be sent if the page is closed first, or the
  // last thing you read is never recorded as read.
  useEffect(() => {
    const timers = readTimersRef.current;
    const pending = lastReadRef.current;
    const flush = () => {
      for (const [id, messageId] of Object.entries(pending)) {
        window.clearTimeout(timers[id]);
        channelsApi.markRead(id, messageId).catch(() => {});
      }
    };
    window.addEventListener('pagehide', flush);
    return () => {
      window.removeEventListener('pagehide', flush);
      flush();
    };
  }, []);
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const channelId = params.channelId || activeChannelId;

  // Fetch channels
  const { data: channelsResponse, isLoading: channelsLoading, dataUpdatedAt: channelsUpdatedAt } = useQuery({
    queryKey: ['channels'],
    queryFn: () => channelsApi.list(),
  });

  const channels = channelsResponse?.data || [];
  // The message somebody chose to pass on, if any.
  const [forwarding, setForwarding] = useState<ForwardableMessage | null>(null);
  // Picking several messages to pass on together. Null when not picking;
  // in the order they were picked, though they arrive in the order written.
  const [selected, setSelected] = useState<ForwardableMessage[] | null>(null);
  const [forwardingSelected, setForwardingSelected] = useState(false);
  const openConversationShowsUnread =
    (channels.find((c: any) => c.id === (params.channelId || activeChannelId))?.unreadCount ?? 0) > 0;

  // The newest page. Everything live — an optimistic send, a message off the
  // socket, the catch-up refetch after a reconnect — lands here.
  const { data: messagesResponse, isLoading: messagesLoading } = useQuery({
    queryKey: ['messages', channelId],
    // The newest day with anything in it; earlier days come as you scroll up.
    // A whole day reads as one piece, and is usually far less than a fixed
    // page, so a conversation opens faster.
    queryFn: () => channelsApi.getMessageDay(channelId!),
    enabled: !!channelId,
    staleTime: 0,
    refetchOnMount: 'always',
  });

  // Memoised so the fallback [] doesn't produce a new array every render and
  // retrigger the scroll-to-bottom effect below.
  const recent = useMemo<Message[]>(() => messagesResponse?.data || [], [messagesResponse]);

  /**
   * History paged in above the newest page.
   *
   * Deliberately not in the query cache. The reconnect and tab-visibility
   * catch-up both invalidate ['messages'], which re-reads the newest page —
   * if the pages people had scrolled back through lived there too, every
   * reconnect would throw their place in the conversation away.
   */
  const [older, setOlder] = useState<Message[]>([]);
  const [loadingOlder, setLoadingOlder] = useState(false);
  /** The server had no more to give, so stop asking. */
  const [atStart, setAtStart] = useState(false);
  // The newest day says whether there is anything before it.
  const newestDayIsAll = messagesResponse ? (messagesResponse as { hasMore?: boolean }).hasMore === false : false;
  const reachedTheStart = atStart || (older.length === 0 && newestDayIsAll);
  const scrollRef = useRef<HTMLDivElement>(null);

  /**
   * Reading history from a found message: what is on screen is a stretch of
   * the past, not the newest page. Messages that arrive meanwhile wait in the
   * newest page behind "Jump to the newest", and scrolling down loads newer
   * days until the stretch meets it.
   */
  const [reading, setReading] = useState(false);
  const [loadingNewer, setLoadingNewer] = useState(false);
  // For the socket's handler, which outlives the render it was made in.
  const readingRef = useRef(false);
  readingRef.current = reading;
  /** The newest page's messages as they stood when reading began; what came after is what waits. */
  const [baseline, setBaseline] = useState<Set<string> | null>(null);
  /** The message found, and the thread root above it, while they are lit. */
  const [foundIds, setFoundIds] = useState<string[]>([]);
  /** A reply found: lit in the thread. */
  const [foundReplyId, setFoundReplyId] = useState<string | null>(null);
  /** Which link (channel, message, and navigation) has been dealt with. */
  const [handledKey, setHandledKey] = useState('');
  const targetKey = channelId && targetId ? `${channelId}:${targetId}:${location.key}` : '';
  const targetPending = !!targetKey && handledKey !== targetKey;
  // The scroll height just before a prepend, so the position afterwards is
  // arithmetic rather than a guess.
  const heightBeforePrependRef = useRef<number | null>(null);

  /** The thread on screen beside the conversation, if any. */
  const [openThreadId, setOpenThreadId] = useState<string | null>(null);
  // Which replies have already moved a parent's count. A frame can be
  // delivered twice — a reconnect, a duplicate — and one reply must not read
  // as two. Cleared with the channel, because the counts are refetched with it.
  const countedRepliesRef = useRef<Set<string>>(new Set());

  // A different conversation is a different history.
  useEffect(() => {
    setOlder([]);
    setAtStart(false);
    setLoadingOlder(false);
    heightBeforePrependRef.current = null;
    // A thread belongs to the channel it is in; carrying one across to the
    // next conversation would leave it open beside messages it has nothing to
    // do with.
    setOpenThreadId(null);
    countedRepliesRef.current = new Set();
    setReading(false);
    setLoadingNewer(false);
    setBaseline(null);
    setFoundIds([]);
    setFoundReplyId(null);
  }, [channelId]);

  // Reading a stretch of the past, the newest page is not on screen, only waiting.
  const allMessages = useMemo(() => mergeOlder(older, reading ? [] : recent), [older, recent, reading]);
  /**
   * The channel timeline, with anything threaded taken out of it.
   *
   * The server already leaves replies out, so this normally removes nothing.
   * It is here for the rows written before threads existed and for the window
   * during a deploy when the two sides disagree — a reply rendered inline is
   * the exact thing threading is here to fix, so the client refuses to render
   * one rather than trusting it will never be sent one.
   */
  const messages = useMemo(() => partitionThreads(allMessages).timeline, [allMessages]);

  const loadOlder = useCallback(async () => {
    if (!channelId || loadingOlder || reachedTheStart) return;
    const cursor = olderPosition(messages);
    // Nothing accepted by the server yet, so there is no point in the history
    // to ask about.
    if (!cursor) return;

    setLoadingOlder(true);
    heightBeforePrependRef.current = scrollRef.current?.scrollHeight ?? null;
    try {
      // The day before, whichever date that is.
      const page = await channelsApi.getMessageDay(channelId, cursor);
      const rows = (page.data ?? []) as Message[];
      // Without this the spinner sits at the top of a conversation asking for ever.
      if (!page.hasMore) setAtStart(true);
      if (rows.length > 0) {
        setOlder((all) => mergeOlder(rows, all));
      } else {
        heightBeforePrependRef.current = null;
      }
    } catch (err) {
      heightBeforePrependRef.current = null;
      toast.error(apiErrorMessage(err, 'Could not load earlier messages.'));
    } finally {
      setLoadingOlder(false);
    }
    // toast is rebuilt every render; the rest is what actually decides this.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId, loadingOlder, reachedTheStart, messages]);

  /** Reads the next day after what is on screen, while reading history. */
  const loadNewer = useCallback(async () => {
    if (!channelId || loadingNewer || !reading) return;
    const last = [...messages].reverse().find((m) => !m.pending);
    if (!last) return;
    setLoadingNewer(true);
    try {
      const page = await channelsApi.getMessagesAfter(channelId, { after: last.createdAt, afterId: last.id });
      const rows = (page.data ?? []) as Message[];
      if (rows.length > 0) setOlder((all) => mergeOlder(all, rows));
      // Met the newest page: what is on screen and what is live are one list again.
      if (!page.hasNewer) {
        setReading(false);
        setBaseline(null);
      }
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not load newer messages.'));
    } finally {
      setLoadingNewer(false);
    }
    // toast is rebuilt every render; the rest is what actually decides this.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId, loadingNewer, reading, messages]);

  // What waits behind "Jump to the newest" is what the newest page gained since reading began.
  useEffect(() => {
    if (reading && !baseline && messagesResponse) setBaseline(new Set(recent.map((m) => m.id)));
  }, [reading, baseline, messagesResponse, recent]);
  const waiting = reading && baseline ? recent.filter((m) => !baseline.has(m.id) && !m.pending).length : 0;

  /** Back to the newest, dropping the stretch of the past: the days between would be a gap. */
  const jumpToNewest = (refetch = true) => {
    setOlder([]);
    setAtStart(false);
    setReading(false);
    setBaseline(null);
    setFoundIds([]);
    setFoundReplyId(null);
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete('message');
        return next;
      },
      { replace: true }
    );
    if (refetch) void queryClient.invalidateQueries({ queryKey: ['messages', channelId] });
  };

  // Leaving reading, however it ends, puts the newest message in view.
  const wasReading = useRef(false);
  /** Until when a picture finishing loading keeps the newest message in view, after going to it. */
  const pinToEndUntilRef = useRef(0);
  useEffect(() => {
    if (wasReading.current && !reading) {
      messagesEndRef.current?.scrollIntoView({ behavior: 'auto' });
      pinToEndUntilRef.current = performance.now() + 3000;
    }
    wasReading.current = reading;
  }, [reading]);

  /**
   * Opens a message found by search or linked to: scrolled to, lit, and focused.
   * One already on screen is just scrolled to; otherwise the day it was written
   * is read in place of what is on screen, so an old message costs one request
   * rather than one per day since. A reply is found in its thread, which opens
   * beside the conversation.
   */
  const messagesRef = useRef<Message[]>([]);
  messagesRef.current = messages;
  const userMovedRef = useRef(false);
  const startedKeyRef = useRef('');
  useEffect(() => {
    if (!targetKey || startedKeyRef.current === targetKey || !messagesResponse || !channelId || !targetId) return;
    startedKeyRef.current = targetKey;
    userMovedRef.current = false;
    const loaded = messagesRef.current.find((m) => m.id === targetId);
    // A message that is on screen is scrolled to, unless it is only the mark that it was deleted.
    if (loaded && !loaded.deletedAt) {
      setFoundIds([targetId]);
      setHandledKey(targetKey);
      return;
    }
    const gone = () => {
      toast.toast('That message is no longer there.');
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.delete('message');
          return next;
        },
        { replace: true }
      );
    };
    if (loaded) {
      gone();
      setHandledKey(targetKey);
      return;
    }
    void (async () => {
      try {
        const page = await channelsApi.getMessagesAround(channelId, targetId);
        const rows = (page.data ?? []) as Message[];
        setOlder(rows);
        setAtStart(!page.hasMore);
        setReading(page.hasNewer);
        setBaseline(null);
        if (rows.some((m) => m.id === targetId)) {
          setFoundIds([targetId]);
          return;
        }
        // A reply: its thread opens beside the conversation, and its root is lit in it.
        const thread = await channelsApi.thread(targetId);
        const rootId = (thread.data?.root as Message | undefined)?.id;
        if (!rootId) return gone();
        setFoundIds([rootId]);
        setFoundReplyId(targetId);
        setOpenThreadId(rootId);
      } catch (err) {
        if ((err as { response?: { status?: number } })?.response?.status === 404) gone();
        else toast.error(apiErrorMessage(err, 'Could not open that message.'));
      } finally {
        // Until this settles the newest day is not where to be, nor is anything older.
        setHandledKey(targetKey);
      }
    })();
    // The link is what decides this; the rest is read as it stands.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [targetKey, messagesResponse]);

  // The found message is scrolled to the middle of the list, focused so a
  // screen reader says it, and lit for a few seconds. Scrolling again as more
  // loads around it, until the reader scrolls themselves.
  const foundKey = foundIds.join(',');
  // Read by the scroll to the newest, which must not undo the scroll to a found message.
  const foundLitRef = useRef(false);
  foundLitRef.current = foundIds.length > 0;
  const centredRef = useRef('');
  const foundTimerRef = useRef<number>();
  const quietUntilRef = useRef(0);
  useEffect(() => {
    if (foundIds.length === 0) {
      centredRef.current = '';
      return;
    }
    const el = scrollRef.current?.querySelector<HTMLElement>(`[data-message-id="${foundIds[0]}"]`);
    if (!el) return;
    const first = centredRef.current !== foundKey;
    if (!first && userMovedRef.current) return;
    // Our own scrolling is not the reader reaching for older messages.
    quietUntilRef.current = performance.now() + 800;
    el.scrollIntoView({ block: 'center' });
    if (!first) return;
    centredRef.current = foundKey;
    el.focus({ preventScroll: true });
    window.clearTimeout(foundTimerRef.current);
    foundTimerRef.current = window.setTimeout(() => setFoundIds([]), FOUND_LIT_MS);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [foundKey, messages]);
  useEffect(() => () => window.clearTimeout(foundTimerRef.current), []);

  // A stretch of the past too short to scroll gives nobody a way down, so the
  // next days come in until it does, or until the reader takes over.
  useEffect(() => {
    const el = scrollRef.current;
    if (!reading || !el || loadingNewer || userMovedRef.current || foundIds.length === 0) return;
    if (el.scrollHeight <= el.clientHeight + 48) void loadNewer();
  }, [reading, messages, loadingNewer, foundIds, loadNewer]);

  /**
   * Keeps the reader where they were when older messages arrive above them.
   *
   * Everything on screen has moved down by exactly the height of what was
   * inserted, so putting that back is the whole job. Before the layout is
   * painted, or it reads as a jump.
   */
  useLayoutEffect(() => {
    const el = scrollRef.current;
    const before = heightBeforePrependRef.current;
    if (!el || before == null) return;
    heightBeforePrependRef.current = null;
    el.scrollTop += el.scrollHeight - before;
  }, [messages]);

  // A quiet day may not fill the window, and a window with no scrollbar gives
  // nobody a way to scroll up for more, so the day before is brought in until
  // it does or there is nothing left.
  useEffect(() => {
    const el = scrollRef.current;
    // Not while reading a found message: it is meant to stay where it was written.
    if (!el || messagesLoading || loadingOlder || reachedTheStart || messages.length === 0 || reading || targetPending) return;
    if (el.scrollHeight <= el.clientHeight + 48) void loadOlder();
  }, [messages, messagesLoading, loadingOlder, reachedTheStart, loadOlder, reading, targetPending]);

  const activeChannel = channels.find((c) => c.id === channelId);

  /**
   * Hiding a conversation (owner, 31 Dec 2026): out of your own list until
   * something new is said in it. The one being hidden, while its menu closes
   * and the page leaves it.
   */
  const hidingRef = useRef<string | null>(null);
  const [menuFor, setMenuFor] = useState<string | null>(null);
  const patchChannels = useCallback(
    (change: (list: any[]) => any[]) =>
      queryClient.setQueryData(['channels'], (old: any) => (old?.data ? { ...old, data: change(old.data) } : old)),
    [queryClient]
  );
  // Opening a hidden conversation, from a found message or any other link, is
  // talking in it again: it comes back, as opening the person does.
  const openHidden = activeChannel?.hidden && hidingRef.current !== activeChannel.id ? activeChannel.id : null;
  useEffect(() => {
    if (!openHidden) return;
    patchChannels((list) => withShown(list, openHidden));
    channelsApi.unhide(openHidden).catch(() => {});
  }, [openHidden, patchChannels]);
  // A person's feed conversation shows events a feed posted: it is read-only,
  // and has nobody to call, nobody to add and no settings of its own.
  const isFeedConversation = activeChannel?.type === 'feed';
  // Your own chat: notes to yourself, and files that are kept in your Drive too.
  const isOwnChat = activeChannel?.type === 'self';
  // Bot messages are deleted, at any time, by those who administer the
  // conversation. Who that is in a channel is found from its members, and only
  // when there is a bot message to delete, so other channels ask nothing.
  const administersEverything = can(user, PERMS.channelsAll);
  const mayNeedChannelRole =
    !administersEverything && !!channelId && activeChannel?.type !== 'dm' && !isFeedConversation && messages.some(isBotMessage);
  const { data: ownMembership } = useQuery({
    queryKey: ['channel-members', channelId],
    queryFn: () => channelsApi.listMembers(channelId!),
    enabled: mayNeedChannelRole,
  });
  const ownRole = ownMembership?.data.find((m: any) => m.userId === user?.id)?.role;
  const canDeleteBot = administersEverything || ownRole === 'owner' || ownRole === 'admin';
  const typists = useTypingIn(channelId, user?.id);
  // Whose status or name this page shows: the people in the conversation list,
  // the one in the open conversation, whoever wrote or reacted to what is loaded,
  // and whoever is typing. Only they are read and followed.
  const shownPeople = useMemo(() => {
    const ids = new Set<string>();
    for (const c of channelsResponse?.data ?? []) if (c.type === 'dm' && c.counterpartId) ids.add(c.counterpartId);
    if (activeChannel?.counterpartId) ids.add(activeChannel.counterpartId);
    for (const m of allMessages) {
      if (m.userId) ids.add(m.userId);
      for (const who of Object.values(m.reactions ?? {})) for (const id of who ?? []) ids.add(id);
    }
    for (const id of typists) ids.add(id);
    return ids;
  }, [channelsResponse, activeChannel?.counterpartId, allMessages, typists]);
  const { statusOf, personOf } = usePresence(shownPeople);
  const jobTitleOf = useJobTitles();
  // A reaction payload only carries user ids. Availability covers everybody in
  // the organization, including people who are not connected, so it can name
  // whoever reacted — and reactionSummary counts anyone it cannot.
  const nameOf = (id: string) => personOf(id)?.name;
  const typing = useTypingAnnouncer(channelId);
  const toast = useToast();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  const formatting = useFormatting(composerRef, message, setMessage);
  const [showFormatting, setShowFormatting] = useState(false);

  // Opening a conversation, or closing a thread back to it, leaves the cursor
  // in the message box, so nobody has to click it before they can type. Not on
  // a phone, where it would throw the keyboard up over the conversation. A
  // conversation started from a dialog is waited for: the dialog hands focus
  // back to its button as it closes, after this would have run.
  useEffect(() => {
    // Not on the way to a found message, which takes the focus itself.
    if (!channelId || openThreadId || !typesOnOpen() || targetId) return;
    return focusWhenFree(() => composerRef.current);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId, openThreadId]);

  // Who is being named, while an @-word is typed.
  const mentionables = useMentionables();
  const [mention, setMention] = useState<{ query: string; start: number } | null>(null);
  const [mentionIndex, setMentionIndex] = useState(0);
  const mentionChoices = useMemo(
    () => (mention ? suggestPeople(mention.query, mentionables.filter((p) => p.id !== user?.id)) : []),
    [mention, mentionables, user?.id]
  );
  const followCaret = (text: string, caret: number) => {
    const next = mentionQuery(text, caret);
    setMention(next);
    if (next?.query !== mention?.query) setMentionIndex(0);
  };
  const pickMention = (person: Mentionable) => {
    if (!mention) return;
    const caret = composerRef.current?.selectionStart ?? message.length;
    const next = insertMention(message, mention.start, caret, person);
    setMessage(next.text);
    setMention(null);
    mentionCaret.current = next.caret;
  };
  const suggestions = useWordSuggestions(composerRef, message, setMessage, { paused: mentionChoices.length > 0 });
  // The caret goes after the name as soon as the new text is in the box, before
  // the next key. Done a frame later, a fast typist's next letter landed first
  // and was left behind the caret ("thanks @Alice or the notesf").
  const mentionCaret = useRef<number | null>(null);
  useLayoutEffect(() => {
    const caret = mentionCaret.current;
    if (caret === null || !composerRef.current) return;
    mentionCaret.current = null;
    composerRef.current.focus();
    composerRef.current.setSelectionRange(caret, caret);
  }, [message]);

  // Recording a voice message replaces the message box; a video message has a dialog.
  const [recordingVoice, setRecordingVoice] = useState(false);
  const [recordingVideo, setRecordingVideo] = useState(false);
  // The paperclip's From Drive: a copy of Drive files sent as a message here.
  const [fromDrive, setFromDrive] = useState(false);
  /**
   * Uploads one file after another, after any already going up, so several
   * chosen at once each go up with their own progress.
   */
  const attachFiles = (files: File[]) =>
    uploadInTurn(files, (uploaded, local) => setStaged((all) => [...all, { ...uploaded, local }]));
  const {
    uploadInTurn,
    uploading,
    progress,
    error: uploadError,
    refusal: uploadRefusal,
    refusalKind: uploadRefusalKind,
    clearRefusal,
  } = useUpload('chat', channelId || '');
  // A refusal belongs to the conversation it was tried in.
  useEffect(() => {
    clearRefusal();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId]);

  useEffect(() => {
    if (uploadError) toast.error(uploadError);
    // toast is rebuilt each render; the error is the real trigger.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [uploadError]);

  // The messages query goes through getList, so the cache entry is the whole
  // axios response and the array lives on `.data`. Every writer below used to
  // treat the entry itself as the array, which threw inside onMutate and meant
  // the send request was never issued at all.
  const writeMessages = (
    channel: string,
    update: (messages: Message[]) => Message[]
  ) =>
    queryClient.setQueryData(['messages', channel], (old: any) =>
      old ? { ...old, data: update(old.data ?? []) } : old
    );

  /**
   * writeMessages, for a message that may come while the conversation's first
   * read is still on its way: sent by somebody quick, or arriving over the
   * socket. That read may have been answered before the message existed, and
   * until it lands there is no list to put the message in, so the write waits
   * for it. Asking for the read again would not help: a query with nothing in
   * it yet shares the read in flight rather than starting another.
   */
  const writeMessagesWhenLoaded = (channel: string, update: (messages: Message[]) => Message[]) => {
    const key = ['messages', channel];
    const state = queryClient.getQueryState(key);
    if (state?.data === undefined && state?.fetchStatus === 'fetching') {
      void queryClient
        .fetchQuery({ queryKey: key, queryFn: () => channelsApi.getMessageDay(channel) })
        .then(
          () => writeMessages(channel, update),
          () => undefined
        );
      return;
    }
    // Not being read and not held: whoever opens it next reads it fresh, message and all.
    writeMessages(channel, update);
  };

  /**
   * Changes one message wherever it happens to be held.
   *
   * A message is either in the newest page (the query cache) or in the history
   * paged in above it, and a reaction or an edit can land on either. Writing
   * to only one of the two would leave anything older than fifty messages
   * unreactable — which is the same class of bug as not being able to read it.
   */
  const patchMessage = useCallback(
    (messageId: string, update: (message: Message) => Message) => {
      const applyTo = (list: Message[]) => {
        let touched = false;
        const next = list.map((m) => {
          if (m.id !== messageId) return m;
          touched = true;
          return update(m);
        });
        // Same array back when nothing matched, so React has no re-render to do.
        return touched ? next : list;
      };
      setOlder(applyTo);
      queryClient.setQueryData(['messages', channelId], (old: any) =>
        old ? { ...old, data: applyTo(old.data ?? []) } : old
      );
      // A thread is the third place a message can be. Reacting to a reply, or
      // editing one, has to land where the reply actually is — a reply lives
      // in the same channel as its root, so reactions and read receipts work
      // on it unchanged, and this is what makes that true on screen too.
      if (openThreadId) {
        queryClient.setQueryData(['thread', openThreadId], (old: any) => {
          if (!old?.data) return old;
          const replies = applyTo(old.data.replies ?? []);
          const root = old.data.root?.id === messageId ? update(old.data.root) : old.data.root;
          if (replies === old.data.replies && root === old.data.root) return old;
          return { ...old, data: { ...old.data, root, replies } };
        });
      }
    },
    [channelId, openThreadId, queryClient]
  );

  /**
   * Somebody has read up to a point, so the tick under the messages they just
   * crossed becomes a double one, without anybody reloading.
   *
   * A message lives in up to three places on this page — the pages of history
   * above, the newest page in the query cache, and an open thread — and a
   * receipt has to reach all three for the same reason an edit does: a tick
   * that only updates in one of them is a tick that changes when you scroll.
   */
  const applyReceipt = useCallback(
    (receipt: ReadReceipt) => {
      const me = user?.id;
      if (!me || receipt.channelId !== channelId) return;
      const applyTo = (list: Message[]) => applyReadReceipt(list, receipt, me);

      // A thread's marker crosses only that thread's replies.
      if (receipt.threadId) {
        queryClient.setQueryData(['thread', receipt.threadId], (old: any) => {
          if (!old?.data) return old;
          const replies = applyTo(old.data.replies ?? []);
          return replies === old.data.replies ? old : { ...old, data: { ...old.data, replies } };
        });
        return;
      }

      // The conversation's marker crosses the conversation, a thread's root
      // included, and never a reply.
      setOlder(applyTo);
      queryClient.setQueryData(['messages', channelId], (old: any) => {
        if (!old) return old;
        const data = applyTo(old.data ?? []);
        return data === old.data ? old : { ...old, data };
      });
      if (openThreadId) {
        queryClient.setQueryData(['thread', openThreadId], (old: any) => {
          if (!old?.data?.root) return old;
          const [root] = applyTo([old.data.root]);
          return root === old.data.root ? old : { ...old, data: { ...old.data, root } };
        });
      }
    },
    [channelId, openThreadId, queryClient, user?.id]
  );

  useEffect(() => {
    const unsubscribe = on('chat.read.receipt', (msg) => {
      const receipt = msg.payload as unknown as ReadReceipt;
      if (!receipt?.channelId || !receipt.to) return;
      applyReceipt(receipt);
    });
    return unsubscribe;
  }, [on, applyReceipt]);

  /**
   * Puts a reaction on, or takes it off — the same click either way.
   *
   * Optimistic, because a reaction is a gesture and a gesture that waits for a
   * round trip does not feel like one. Put back if the server disagrees.
   */
  const toggleReaction = useCallback(
    async (messageId: string, emoji: string, current: ReactionMap | undefined) => {
      const userId = user?.id;
      if (!userId) return;
      const action = hasReacted(current, emoji, userId) ? 'remove' : 'add';

      patchMessage(messageId, (m) => ({
        ...m,
        reactions: applyReaction(m.reactions, { emoji, userId, action }),
      }));

      try {
        await (action === 'add'
          ? channelsApi.addReaction(messageId, emoji)
          : channelsApi.removeReaction(messageId, emoji));
      } catch (err) {
        // Undo by applying the opposite, not by restoring a snapshot: somebody
        // else's reaction may have arrived in between and is not ours to drop.
        patchMessage(messageId, (m) => ({
          ...m,
          reactions: applyReaction(m.reactions, {
            emoji,
            userId,
            action: action === 'add' ? 'remove' : 'add',
          }),
        }));
        toast.error(apiErrorMessage(err, 'Could not change that reaction.'));
      }
    },
    // toast is rebuilt every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [user?.id, patchMessage]
  );

  // Somebody else reacting, live. The server excludes whoever reacted from the
  // broadcast, so this only ever carries other people — and applyReaction is
  // idempotent regardless, so a duplicate cannot read as two people.
  useEffect(() => {
    return on('chat.reaction', (msg) => {
      const event = msg.payload as {
        messageId?: string;
        emoji?: string;
        action?: 'add' | 'remove';
        userId?: string;
      };
      if (!event?.messageId || !event.emoji || !event.userId || !event.action) return;
      patchMessage(event.messageId, (m) => ({
        ...m,
        reactions: applyReaction(m.reactions, {
          emoji: event.emoji!,
          userId: event.userId!,
          action: event.action!,
        }),
      }));
    });
  }, [on, patchMessage]);

  /**
   * A reply is sent down the same road as any other message — the same
   * endpoint, the same broadcast — and differs only in where its optimistic
   * copy is put while the server thinks about it: into the thread, never into
   * the timeline.
   */
  const writeThread = (rootId: string, update: (replies: Message[]) => Message[]) =>
    queryClient.setQueryData(['thread', rootId], (old: any) =>
      old?.data ? { ...old, data: { ...old.data, replies: update(old.data.replies ?? []) } } : old
    );

  const sendMessageMutation = useMutation({
    mutationFn: (data: {
      channelId: string;
      content: string;
      tempId: string;
      replyTo?: string;
      attachmentIds?: string[];
    }) => channelsApi.sendMessage(data.channelId, data),
    onMutate: async (variables) => {
      const key = variables.replyTo
        ? ['thread', variables.replyTo]
        : ['messages', variables.channelId];
      const previous = queryClient.getQueryData(key);
      // Somebody quick can send before the conversation has loaded. Cancelling
      // that first read then left nothing to cancel back to: the query went
      // idle with no data, the history and the message just sent were never
      // drawn, and the page said "No messages yet" until a reload. So only a
      // read that would overwrite the optimistic copy is cancelled; a first
      // read is left to finish, and onSuccess puts the message into whatever
      // it brings.
      if (previous) await queryClient.cancelQueries({ queryKey: key });
      const tempMessage: Message = {
        id: variables.tempId,
        channelId: variables.channelId,
        userId: user?.id || '',
        userName: user?.name || 'You',
        content: variables.content,
        attachments: variables.attachmentIds?.length ? staged : [],
        replyTo: variables.replyTo,
        reactions: {},
        createdAt: new Date().toISOString(),
        pending: true,
      };
      // History is oldest-first, so a new message belongs at the end.
      if (variables.replyTo) {
        writeThread(variables.replyTo, (replies) => [...replies, tempMessage]);
      } else {
        writeMessages(variables.channelId, (messages) => [...messages, tempMessage]);
      }
      return { previous, key, attachments: tempMessage.attachments as UploadedFile[] };
    },
    onError: (err, variables, context) => {
      if (context?.key) queryClient.setQueryData(context.key, context.previous);
      toast.error(apiErrorMessage(err, 'Could not send that message.'));
      // The composer was cleared on the way out, so a failure hands it back. A
      // reply keeps its own box in the thread panel, and a draft belongs to the
      // conversation it was written in.
      if (variables.replyTo || variables.channelId !== channelId) return;
      setMessage((current) => restoreDraft(current, variables.content));
      setStaged((current) => restoreStaged(current, context?.attachments ?? []));
    },
    onSuccess: (data, variables) => {
      if (user?.id) learnFrom(user.id, variables.content);
      const sent = { ...(data.data as Message), pending: false, clientKey: variables.tempId };
      if (variables.replyTo) {
        writeThread(variables.replyTo, (replies) => upsertSent(replies, variables.tempId, sent));
        // Your own reply does not come back over the socket, so the count on
        // the parent is this side's to move — and only once, which is what the
        // ledger of counted replies is for.
        if (!countedRepliesRef.current.has(sent.id)) {
          countedRepliesRef.current.add(sent.id);
          const rootId = variables.replyTo;
          setOlder((all) => bumpReplyCount(all, rootId, sent.createdAt));
          queryClient.setQueryData(['messages', variables.channelId], (old: any) =>
            old ? { ...old, data: bumpReplyCount(old.data ?? [], rootId, sent.createdAt) } : old
          );
        }
        return;
      }
      // Replaces the optimistic copy, or adds the message when there was none
      // because the conversation was still loading when it was sent.
      writeMessagesWhenLoaded(variables.channelId, (messages) => upsertSent(messages, variables.tempId, sent));
      // Your own message does not come back over the socket either, and
      // writing in a conversation is using it: it goes to the top.
      touchConversation(queryClient, variables.channelId, sent.createdAt);
    },
    // Deliberately no onSettled refetch. onSuccess has already replaced the
    // optimistic copy with the row the server returned, and anything that
    // arrived meanwhile came over the socket — so re-reading the whole history
    // after every message bought nothing and cost a round trip each time.
  });

  // Handle incoming messages via WebSocket
  useEffect(() => {
    const unsubscribe = on('chat.message', (msg) => {
      // The frame carries {message: {...}}; reading the payload directly gave
      // an object with no channelId, so every live message was discarded and
      // the only way to see one was to reload.
      const incoming = ((msg.payload as any)?.message ?? msg.payload) as Message;
      if (!incoming?.id) return;
      // An edit is broadcast on this same type, carrying only the id, the
      // channel and the new text. It is not a new message and must not be
      // appended as one: a message the page is not already holding would
      // otherwise arrive as a ghost with no author and no timestamp. Edits are
      // applied where the message actually is, by the effect below.
      if (isEditFrame(incoming)) return;
      // The sound and the desktop notification are raised by
      // ChatNotifications, which listens wherever you are in the app. This
      // only keeps the conversation on screen up to date.

      // A reply arrives over the same broadcast as anything else — deliberately
      // the same path rather than a second mechanism — and lands in two places
      // instead of the timeline: the parent's reply count, and the thread
      // itself if somebody has it open.
      if (incoming.replyTo) {
        if (!countedRepliesRef.current.has(incoming.id)) {
          countedRepliesRef.current.add(incoming.id);
          const rootId = incoming.replyTo;
          const at = incoming.createdAt;
          setOlder((all) => bumpReplyCount(all, rootId, at));
          queryClient.setQueryData(['messages', incoming.channelId], (old: any) =>
            old ? { ...old, data: bumpReplyCount(old.data ?? [], rootId, at) } : old
          );
        }
        // Anyone with the thread open sees it appear; the cache key is the
        // thread, so this reaches the panel wherever it is mounted.
        queryClient.setQueryData(['thread', incoming.replyTo], (old: any) =>
          old
            ? { ...old, data: { ...old.data, replies: mergeReplies(old.data.replies ?? [], [incoming]) } }
            : old
        );
        return;
      }

      writeMessagesWhenLoaded(incoming.channelId, (messages) =>
        messages.some((m) => m.id === incoming.id) ? messages : [...messages, incoming]
      );

      // You are reading it, so it is already read. In a hidden tab you are not:
      // the effect on the last message below marks it when you come back.
      if (incoming.channelId === channelId && document.visibilityState === 'visible' && !readingRef.current) {
        markChannelRead(incoming.channelId, incoming.id);
      }
      // Anything for another channel is counted by ChatNotifications, which
      // listens wherever you are — doing it here as well counted it twice.
    });
    return unsubscribe;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId, on, queryClient]);

  // Somebody else's edit or delete lands wherever the message is on screen,
  // with the same patch your own does. Its own effect, because patchMessage
  // changes with the open thread and the handler above does not resubscribe.
  useEffect(() => {
    const stopEdits = on('chat.message', (msg) => {
      const frame = (msg.payload as any)?.message as Message | undefined;
      if (!frame?.id || !isEditFrame(frame)) return;
      patchMessage(frame.id, (m) => applyEdit(m, frame));
    });
    const stopDeletes = on('chat.delete', (msg) => {
      const messageId = (msg.payload as { messageId?: string })?.messageId;
      if (!messageId) return;
      patchMessage(messageId, (m) => applyDelete(m, new Date().toISOString()));
    });
    // A change's thread moving its first message's badge on.
    const stopCards = watchCardUpdates<Message>(on, patchMessage);
    return () => {
      stopEdits();
      stopDeletes();
      stopCards();
    };
  }, [on, patchMessage]);

  // Anything sent while the socket was down was never delivered here, so the
  // history is read once when it comes back.
  //
  // Sending used to re-read the whole history every time, which meant a
  // dropped socket was quietly papered over the next time you happened to say
  // something. Catching up when the connection returns is both cheaper and
  // more honest — it does not depend on you being the one to speak next.
  const socketWasDown = useRef(false);
  useEffect(() => {
    if (wsState !== 'ready') {
      socketWasDown.current = true;
      return;
    }
    if (!socketWasDown.current) return;
    socketWasDown.current = false;
    queryClient.invalidateQueries({ queryKey: ['messages'] });
    queryClient.invalidateQueries({ queryKey: ['channels'] });
  }, [wsState, queryClient]);

  // Coming back to the tab after a while, likewise: a socket can be alive and
  // still have missed something while the machine was asleep.
  useEffect(() => {
    const catchUp = () => {
      if (document.visibilityState !== 'visible') return;
      queryClient.invalidateQueries({ queryKey: ['messages'] });
    };
    document.addEventListener('visibilitychange', catchUp);
    return () => document.removeEventListener('visibilitychange', catchUp);
  }, [queryClient]);

  // Handle sent confirmation
  useEffect(() => {
    const unsubscribe = on('chat.sent', (msg) => {
      const { tempId, messageId, timestamp } = msg.payload;
      if (!channelId) return;
      writeMessages(channelId, (messages) =>
        messages.map((m) => (m.id === tempId ? { ...m, id: messageId, createdAt: timestamp, pending: false, clientKey: tempId } : m))
      );
    });
    return unsubscribe;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId, on, queryClient]);

  // Scroll to bottom.
  //
  // Keyed on the newest message rather than the list, because the list also
  // changes when history is paged in above — and being yanked back to the
  // bottom every time you scroll up is the thing that makes reading history
  // impossible. Prepending does not move the end of the conversation, so this
  // does not fire for it.
  //
  // Opening a channel jumps; only a message arriving in one you are already
  // reading animates. Smooth-scrolling the initial position meant travelling
  // through the top of the list, which tripped the load-older handler on the
  // way past and fetched a second page nobody had asked for — every time
  // anybody opened any channel.
  const newestMessageId = messages[messages.length - 1]?.id;
  const positionedChannelRef = useRef<string | null>(null);
  useEffect(() => {
    // Reading a found message, or about to open one, the newest is not where to be.
    if (!newestMessageId || reading || targetPending || foundLitRef.current) return;
    const opening = positionedChannelRef.current !== channelId;
    positionedChannelRef.current = channelId ?? null;
    messagesEndRef.current?.scrollIntoView({ behavior: opening ? 'auto' : 'smooth' });
    // Pictures above that finish loading afterwards grow the list, and would
    // push the newest message back off the bottom: it is kept in view.
    pinToEndUntilRef.current = performance.now() + 3000;
  }, [newestMessageId, channelId, reading, targetPending]);

  // Reading a conversation marks it read. Nothing used to call this, so
  // last_read_at was never set and every message ever sent stayed unread.
  useEffect(() => {
    // A stretch of the past is not the newest: reading it reads nothing newer.
    if (!channelId || messages.length === 0 || reading) return;
    const latest = messages[messages.length - 1];
    if (!latest?.id || latest.pending) return;
    return whenVisible(document, () => markChannelRead(channelId, latest.id));
    // Keyed on the last message so re-reading the same history is one call,
    // and on the open conversation showing as unread: a list read back from
    // the server before it stored the marker brings the old count with it,
    // and the conversation in front of you must not keep a badge for that.
    // A list of conversations that was already on its way when this cleared the
    // count lands with the old one; arriving in the same render as the
    // clearing, it left the flag above unchanged and the badge stuck. So every
    // list that arrives is checked again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channelId, messages[messages.length - 1]?.id, openConversationShowsUnread, channelsUpdatedAt, reading]);

  /**
   * Records how far somebody has read.
   *
   * Best effort: failing to record a read marker must not interrupt reading.
   *
   * Coalesced, because this used to be a request per message per reader, and
   * then a second one — it re-read the whole channel list afterwards purely to
   * set a badge to zero, which is something we already know. In a conversation
   * going back and forth that was the bulk of the traffic, and on a slow link
   * it is traffic competing with the messages themselves.
   */
  const markChannelRead = (id: string, messageId: string) => {
    // The badge is zero the moment you are looking at it, whatever the server
    // has got round to storing.
    // Nothing to clear changes nothing: writing the list anyway would count as
    // a fresh one, and set off the check that called this again.
    queryClient.setQueryData(['channels'], (old: any) => {
      if (!old?.data?.some((c: any) => c.id === id && c.unreadCount)) return undefined;
      return {
        ...old,
        data: old.data.map((c: any) => (c.id === id && c.unreadCount ? { ...c, unreadCount: 0 } : c)),
      };
    });

    if (lastReadRef.current[id] === messageId) return;
    lastReadRef.current[id] = messageId;

    // Only the furthest point matters, so a burst becomes one call rather than
    // one per message.
    window.clearTimeout(readTimersRef.current[id]);
    readTimersRef.current[id] = window.setTimeout(() => {
      const furthest = lastReadRef.current[id];
      if (!furthest) return;
      channelsApi.markRead(id, furthest).catch(() => {
        // It will be marked again on the next message.
        delete lastReadRef.current[id];
      });
    }, READ_MARKER_DELAY_MS);
  };

  const handleSend = (e: React.FormEvent) => {
    e.preventDefault();
    if (!channelId) return;
    // A file on its own is a message, so an empty box is fine if something is
    // attached.
    if (!message.trim() && staged.length === 0) return;
    // Sent while a file chosen for it was still going up, the message went
    // without it, and the file turned up afterwards on its own.
    if (uploading) return;
    const tempId = `temp-${Date.now()}`;
    // What you say goes to the end of the conversation, so you go there too: a
    // message sent while reading a stretch of the past would otherwise not show.
    // The newest page is read again once the send is over, not before, or it
    // would come back without the message that is still on its way.
    const wasReading = reading;
    if (wasReading) jumpToNewest(false);
    sendMessageMutation.mutate(
      {
        channelId,
        // A suggested word brings a space after it.
        content: message.trimEnd(),
        tempId,
        attachmentIds: staged.map((f) => f.id),
      },
      wasReading
        ? { onSettled: () => void queryClient.invalidateQueries({ queryKey: ['messages', channelId] }) }
        : undefined
    );
    setMessage('');
    setStaged([]);
    typing.stopped();
  };

  /**
   * Says something in a thread.
   *
   * The same endpoint as any other message with `replyTo` set, so a reply is
   * stored, broadcast, searched and counted like everything else — the only
   * thing threading changes is where it is read.
   */
  const sendReply = (rootId: string, content: string) => {
    if (!channelId || !content.trim()) return;
    sendMessageMutation.mutate({
      channelId,
      content,
      tempId: `temp-${Date.now()}`,
      replyTo: rootId,
    });
  };

  // Calls the whole channel: everybody in it is rung. A public channel has the
  // whole organization in it, a private one only its members, so the channel
  // decides who can be reached without a separate rule here.
  const startCall = async () => {
    if (!channelId || startingCall) return;
    setStartingCall(true);
    try {
      const { data: call } = await callsApi.create({
        channelId,
        // A call: microphone on, camera off until somebody chooses video.
        callType: 'audio',
        // No title: each person is shown a name worked out for them, "Call
        // with Bob" in a direct message and "#design call" in a channel. The
        // conversation's name as the caller sees it is the other person, which
        // the person called would then see over the call as their own name.
      });
      navigate(`/calls/${call.id}`, { state: { ring: 'placed' } satisfies RingState });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not start that call.'));
    } finally {
      setStartingCall(false);
    }
  };

  // Somebody on leave, in a conversation with them: said above the message box,
  // and before a call that would not ring them anyway.
  const counterpartOnLeave = activeChannel?.type === 'dm' ? onLeave(personOf(activeChannel?.counterpartId)) : undefined;
  const [leaveCallOpen, setLeaveCallOpen] = useState(false);

  const channelSubtitle = !channelId
    ? 'Pick a conversation to start reading'
    : counterpartOnLeave
      ? `On leave, ${backOnText(counterpartOnLeave.until)}`
      : activeChannel?.type === 'dm'
      ? [
          jobTitleOf(activeChannel?.counterpartId),
          presenceLabel(statusOf(activeChannel?.counterpartId), personOf(activeChannel?.counterpartId)?.note),
        ]
          .filter(Boolean)
          .join(' · ')
      : isOwnChat
        ? 'Notes to yourself, files kept in Drive'
      : isFeedConversation
        ? 'Events from a feed. Read-only.'
      : activeChannel?.type === 'announcement'
        ? 'Announcements: only administrators can post'
        : `${activeChannel?.memberCount ?? 0} ${activeChannel?.memberCount === 1 ? 'member' : 'members'}`;

  // Each section with the latest message on top, so whatever is new is the
  // first thing in it, and conversations nobody writes in sink.
  const rooms = byRecentActivity(channels.filter((c: any) => c.type !== 'dm' && c.type !== 'feed' && c.type !== 'self'));
  // Your own chat is pinned above everything, as WhatsApp's "Message yourself".
  const ownChats = channels.filter((c: any) => c.type === 'self');
  // A feed's conversation is listed with the direct messages: it is addressed to you.
  // One somebody hid is left out, unless it is the one open.
  const directMessages = byRecentActivity(
    listedConversations(channels.filter((c: any) => c.type === 'dm' || c.type === 'feed'), channelId)
  );

  const hideConversation = async (channel: any) => {
    const id: string = channel.id;
    const wasOpen = id === channelId;
    // Focus goes on to the conversation below, or above at the end, rather
    // than being lost with the row.
    const at = directMessages.findIndex((c: any) => c.id === id);
    const nextId = (directMessages[at + 1] ?? directMessages[at - 1])?.id as string | undefined;
    hidingRef.current = id;
    if (wasOpen) {
      // Nothing open rather than somebody else's conversation opened for you.
      setActiveChannelId(null);
      setShowSidebar(true);
      navigate('/chat');
    }
    patchChannels((list) => withHidden(list, id, new Date().toISOString()));
    window.requestAnimationFrame(() => {
      const next = nextId && document.querySelector<HTMLElement>(`[data-conversation="${nextId}"]`);
      if (next) next.focus();
    });
    try {
      const { data } = await channelsApi.hide(id);
      // The server's time: a message stamped after it brings the conversation back.
      patchChannels((list) =>
        list.map((c) =>
          c.id === id && c.hidden
            ? { ...c, hiddenAt: data.hiddenAt, hidden: !(Date.parse(c.lastMessageAt ?? '') > Date.parse(data.hiddenAt)) }
            : c
        )
      );
    } catch (err) {
      hidingRef.current = null;
      patchChannels((list) => withShown(list, id));
      toast.error(apiErrorMessage(err, 'Could not hide that conversation.'));
      return;
    } finally {
      if (hidingRef.current === id) hidingRef.current = null;
    }
    toast.undoable('Conversation hidden', {
      label: 'Undo',
      onClick: () => {
        patchChannels((list) => withShown(list, id));
        channelsApi.unhide(id).catch((err) => {
          toast.error(apiErrorMessage(err, 'Could not bring that conversation back.'));
          void queryClient.invalidateQueries({ queryKey: ['channels'] });
        });
        if (wasOpen) {
          setActiveChannelId(id);
          navigate(`/chat/${id}`);
          if (window.innerWidth < 1024) setShowSidebar(false);
        }
      },
    });
  };

  /**
   * Esc closes the open thread, or else the conversation, back to the list.
   *
   * Only when nothing else is using Esc first: a dialog, a menu, a viewer, the
   * mention suggestions or a message being edited all close themselves, and
   * those that do mark the key as handled.
   */
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (document.querySelector('[role="dialog"], [role="menu"], [role="listbox"]')) return;
      const target = e.target as HTMLElement | null;
      if (target?.getAttribute('aria-label') === 'Edit message') return;
      if (openThreadId) {
        setOpenThreadId(null);
        return;
      }
      if (!channelId) return;
      composerRef.current?.blur();
      setActiveChannelId(null);
      setShowSidebar(true);
      navigate('/chat');
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [openThreadId, channelId, navigate, setActiveChannelId]);

  const handleChannelClick = (id: string) => {
    setActiveChannelId(id);
    navigate(`/chat/${id}`);
    // On a phone, picking a conversation is how you get to it.
    if (window.innerWidth < 1024) setShowSidebar(false);
  };

  // Alt+Up and Alt+Down walk the list as it is shown; with Shift as well they
  // skip to the nearest one with anything unread, as in Slack. They work from
  // the message box too, where Option+Shift+arrows would otherwise select text
  // on a Mac: moving between conversations is what somebody pressing them
  // here wants.
  const listed = [...ownChats, ...rooms, ...directMessages];
  useShortcut('chat.previous', () => {
    const id = stepConversation(listed, channelId, -1);
    if (!id) return false;
    handleChannelClick(id);
  });
  useShortcut('chat.next', () => {
    const id = stepConversation(listed, channelId, 1);
    if (!id) return false;
    handleChannelClick(id);
  });
  const toUnread = (step: 1 | -1) => () => {
    const id = stepUnread(listed, channelId, step);
    if (id) handleChannelClick(id);
    else toast.toast('Everything is read.');
  };
  useShortcut('chat.nextUnread', toUnread(1));
  useShortcut('chat.previousUnread', toUnread(-1));

  // Picking belongs to one conversation: going to another puts it down.
  useEffect(() => {
    setSelected(null);
  }, [channelId]);
  const selecting = selected !== null;
  useEffect(() => {
    if (!selecting) return;
    // Esc puts the picking down and nothing more. Heard first and marked
    // handled, or it would also close the conversation behind it.
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      // A dialog or menu open over the page has Escape for itself.
      if (document.querySelector('[role="dialog"], [role="menu"]')) return;
      e.preventDefault();
      setSelected(null);
    };
    document.addEventListener('keydown', onKey, true);
    return () => document.removeEventListener('keydown', onKey, true);
  }, [selecting]);
  const startSelecting = (m: ForwardableMessage) => setSelected([m]);
  const toggleSelected = (m: ForwardableMessage) =>
    setSelected((now) => {
      if (!now) return now;
      if (now.some((x) => x.id === m.id)) return now.filter((x) => x.id !== m.id);
      if (now.length >= MAX_FORWARD_MESSAGES) {
        toast.toast(`${MAX_FORWARD_MESSAGES} messages at most.`);
        return now;
      }
      return [...now, m];
    });

  // Files dragged anywhere over an open conversation are attached to the message
  // being written, as the paperclip would: staged, and sent with Send. One drop
  // waits for the one before it, so each file goes up with its own progress.
  const fileDrop = useFileDrop({
    enabled: !!channelId && !selecting && !isFeedConversation,
    onFiles: (files) => void attachFiles(files),
  });
  const dropLabel = isOwnChat
    ? 'Drop to attach to a note to yourself'
    : activeChannel?.type === 'dm'
      ? `Drop to attach to your message to ${activeChannel?.name ?? 'them'}`
      : activeChannel?.name
        ? `Drop to attach to your message in #${activeChannel.name}`
        : 'Drop to attach to your message';

  if (channelsLoading) {
    return <div className="flex h-full items-center justify-center">Loading channels...</div>;
  }

  return (
    <ForwardContext.Provider value={setForwarding}>
    <div className="flex h-full flex-col bg-background">

      {/* Positioned, so the thread panel's full-screen form on a narrow
          window covers the conversation rather than the whole application. */}
      <div className="relative flex h-full min-w-0">
        {/* Sidebar */}
        <aside className={cn(
          'z-30 w-full shrink-0 border-r border-border bg-card lg:relative lg:w-72',
          // On a phone this is the whole screen, and only one of the two is
          // shown at a time. With a thread open beside the conversation, a laptop
          // has no room for all three: the conversation was squeezed to a third
          // of the window. The list steps aside until the thread is closed.
          // showSidebar is the phone's choice; a laptop always starts with it
          // true, so the thread decides there.
          showSidebar ? 'block' : 'hidden',
          openThreadId ? 'lg:hidden 2xl:block' : 'lg:block'
        )}>
          <div className="flex h-full flex-col">
            {/* Header */}
            <div className="flex h-16 items-center justify-between border-b border-border px-4">
              <Link to="/chat" className="text-lg font-semibold">
                Conversations
              </Link>
              <span className="text-xs text-muted-foreground">
                {/* What the list shows: hidden conversations are not counted. */}
                {listed.length} open
              </span>
            </div>

            {/* Channels and conversations, kept apart: a room and a person
                are not the same kind of thing. */}
            <div className="flex-1 overflow-y-auto p-2">
              {channels.length === 0 && (
                <p className="px-3 py-8 text-center text-sm text-muted-foreground">
                  Nothing here yet. Start a chat or create a channel.
                </p>
              )}

              {[
                // Pinned, with no heading: its name already says it is you.
                { label: 'Your own chat', items: ownChats, heading: false },
                { label: 'Channels', items: rooms, heading: true },
                { label: 'Direct messages', items: directMessages, heading: true },
              ].map((group) =>
                group.items.length === 0 ? null : (
                  <div key={group.label} role="group" aria-label={group.label} className={group.heading ? 'mb-4' : 'mb-2'}>
                    {group.heading && (
                      <p className="px-3 pb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                        {group.label}
                      </p>
                    )}
                    <div className="space-y-0.5">
                      {group.items.map((channel) => {
                        const active = channel.id === channelId;
                        const hideable = canHide(channel);
                        const menuOpen = menuFor === channel.id;
                        return (
                          <div
                            key={channel.id}
                            className={cn(
                              'group/row flex w-full items-center rounded-md text-sm transition-colors',
                              active
                                ? 'bg-primary text-primary-foreground font-medium'
                                : cn(
                                    'text-foreground/80 hover:bg-accent hover:text-accent-foreground',
                                    menuOpen && 'bg-accent text-accent-foreground'
                                  )
                            )}
                            // Right-click, or a long press on a phone, opens the
                            // same menu as the ⋯ beside it.
                            onContextMenu={
                              hideable
                                ? (e) => {
                                    e.preventDefault();
                                    setMenuFor(channel.id);
                                  }
                                : undefined
                            }
                          >
                          <button
                            data-conversation={channel.id}
                            aria-current={active ? 'true' : undefined}
                            onClick={() => handleChannelClick(channel.id)}
                            className={cn(
                              'flex min-w-0 flex-1 items-center gap-2.5 rounded-md py-2 pl-3 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                              hideable ? 'pr-1' : 'pr-3'
                            )}
                          >
                            {channel.type === 'dm' ? (
                              // A conversation with a person shows whether that
                              // person is around, which is the thing you want to
                              // know before starting to type.
                              <span className="relative -my-1 flex shrink-0">
                                <PersonAvatar userId={channel.counterpartId} name={channel.name} className="h-6 w-6" fallbackClassName="text-[10px] text-foreground" />
                                <PresenceDot
                                  status={statusOf(channel.counterpartId)}
                                  note={personOf(channel.counterpartId)?.note}
                                  className="absolute -bottom-0.5 -right-0.5 h-2 w-2"
                                />
                              </span>
                            ) : channel.type === 'self' ? (
                              <span className="-my-1 flex shrink-0">
                                <PersonAvatar userId={channel.counterpartId} name={channel.name} className="h-6 w-6" fallbackClassName="text-[10px] text-foreground" />
                              </span>
                            ) : channel.type === 'feed' ? (
                              <Bot className="h-4 w-4 shrink-0 opacity-70" aria-hidden="true" />
                            ) : channel.type === 'announcement' ? (
                              <Megaphone className="h-4 w-4 shrink-0 opacity-70" />
                            ) : (
                              <Hash className="h-4 w-4 shrink-0 opacity-70" />
                            )}
                            <span className={cn('flex-1 truncate', channel.unreadCount > 0 && !active && 'font-semibold')}>
                              {channel.name || 'Unnamed'}
                            </span>
                            {channel.unreadCount > 0 && (
                              <span
                                className={cn(
                                  'flex h-5 min-w-[1.25rem] items-center justify-center rounded-full px-1.5 text-xs font-semibold',
                                  active ? 'bg-primary-foreground/20 text-primary-foreground' : 'bg-primary text-primary-foreground'
                                )}
                              >
                                {channel.unreadCount > 9 ? '9+' : channel.unreadCount}
                              </span>
                            )}
                          </button>
                          {hideable && (
                            <DropdownMenu modal={false} open={menuOpen} onOpenChange={(open) => setMenuFor(open ? channel.id : null)}>
                              <DropdownMenuTrigger asChild>
                                {/* Always in its place, shown on hover or focus, so
                                    nothing moves when it appears; always shown
                                    where there is no hover. */}
                                <button
                                  type="button"
                                  aria-label="Conversation actions"
                                  title="More"
                                  className={cn(
                                    'mr-1 flex h-7 w-7 shrink-0 items-center justify-center rounded-md opacity-0 transition-opacity focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring group-hover/row:opacity-100 data-[state=open]:opacity-100 [@media(hover:none)]:opacity-100',
                                    active ? 'hover:bg-primary-foreground/20' : 'hover:bg-background/70'
                                  )}
                                >
                                  <Ellipsis className="h-4 w-4" aria-hidden="true" />
                                </button>
                              </DropdownMenuTrigger>
                              <DropdownMenuContent
                                align="end"
                                // Focus moves on to the next conversation instead
                                // of back to a row that is going away.
                                onCloseAutoFocus={(e) => {
                                  if (hidingRef.current === channel.id) e.preventDefault();
                                }}
                              >
                                <DropdownMenuItem onSelect={() => void hideConversation(channel)}>
                                  <EyeOff className="mr-2 h-4 w-4" aria-hidden="true" />
                                  Hide conversation
                                </DropdownMenuItem>
                              </DropdownMenuContent>
                            </DropdownMenu>
                          )}
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )
              )}
            </div>

            {/* New channel button */}
            <div className="space-y-2 p-2 border-t border-border">
              <Button variant="outline" className="w-full" onClick={() => setNewChatOpen(true)}>
                <User className="mr-2 h-4 w-4" />
                New chat
              </Button>
              <Button variant="outline" className="w-full" onClick={() => setCreateChannelOpen(true)}>
                <MessageSquare className="mr-2 h-4 w-4" />
                New Channel
              </Button>
            </div>
          </div>
        </aside>

        {/* Main chat area */}
        <div
          className={cn(
            'relative flex min-w-0 flex-1 flex-col',
            showSidebar ? 'hidden lg:flex' : 'flex'
          )}
          {...fileDrop.zoneProps}
        >
          {/* Below the conversation's header, over its messages and the message box. */}
          <DropOverlay show={fileDrop.dragging} label={dropLabel} className="top-[4.5rem]" testId="chat-drop" />
          {!channelId ? (
            // Nothing open: say so, rather than a conversation's header and a
            // message box with nowhere to send to.
            <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-muted-foreground" data-testid="no-conversation">
              <MessageSquare className="h-12 w-12 opacity-40" aria-hidden="true" />
              <p className="text-lg font-medium text-foreground">Pick a conversation</p>
              <p className="text-sm">Choose one on the left, or start a new chat.</p>
            </div>
          ) : (
          <>
          {/* Channel header */}
          <div className="flex h-16 items-center gap-2 border-b border-border px-2 md:gap-4 md:px-4">
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <Button
                variant="ghost"
                size="icon"
                className="shrink-0 lg:hidden"
                aria-label="Back to conversations"
                onClick={() => setShowSidebar(true)}
              >
                <ChevronLeft className="h-5 w-5" />
              </Button>
              {activeChannel?.type === 'dm' || isOwnChat ? (
                <PersonAvatar userId={activeChannel?.counterpartId} name={activeChannel?.name} className="h-9 w-9" />
              ) : (
                <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary/10">
                  {isFeedConversation ? (
                    <Bot className="h-5 w-5 text-primary" aria-hidden="true" />
                  ) : activeChannel?.type === 'announcement' ? (
                    <Megaphone className="h-5 w-5 text-primary" />
                  ) : (
                    <Hash className="h-5 w-5 text-primary" />
                  )}
                </div>
              )}
              <div className="min-w-0">
                {/* The name is the part that gives, and it says so with an
                    ellipsis; a flex row ignores truncate on bare text, so on a
                    phone a long name was simply cut mid-letter. */}
                <h2 className="flex min-w-0 items-center gap-2 font-semibold leading-tight">
                  <span className="truncate">{activeChannel?.name || (channelId ? 'Channel' : 'No channel selected')}</span>
                  {activeChannel?.type === 'dm' && (
                    <PresenceDot
                      status={statusOf(activeChannel?.counterpartId)}
                      note={personOf(activeChannel?.counterpartId)?.note}
                    />
                  )}
                </h2>
                <p className="truncate text-sm text-muted-foreground">{channelSubtitle}</p>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-0.5 md:gap-2">
              {/* Nobody to call in your own chat, nor in a conversation with
                  nobody else in it who could answer: a channel of one, or one
                  whose other people have left. The server refuses both. */}
              {!isFeedConversation && !isOwnChat && !activeChannel?.nobodyToCall && (
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label="Call"
                  title="Call. Your microphone is on; turn your camera on in the call if you want video."
                  disabled={!activeChannel || startingCall}
                  onClick={counterpartOnLeave ? () => setLeaveCallOpen(true) : startCall}
                >
                  <Phone className="h-5 w-5" />
                </Button>
              )}
              {counterpartOnLeave && (
                <OnLeaveCallDialog
                  open={leaveCallOpen}
                  person={counterpartOnLeave}
                  onClose={() => setLeaveCallOpen(false)}
                  onWrite={() => composerRef.current?.focus()}
                />
              )}
              {/* Your own chat never notifies you, and has no settings. */}
              {!isOwnChat && <NotifyMenu channelId={activeChannel?.id} level={activeChannel?.notifyLevel} />}
              {!isFeedConversation && !isOwnChat && (
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label="Channel settings"
                  disabled={!activeChannel}
                  onClick={() => setShowSettings(true)}
                >
                  <Settings className="h-5 w-5" />
                </Button>
              )}
            </div>
          </div>

          {/* Messages */}
          <div className="relative flex min-h-0 flex-1 flex-col">
          <div
            ref={scrollRef}
            // Room under the last message for the button that goes back to the newest.
            className={cn('flex-1 space-y-1 overflow-y-auto p-4', reading && 'pb-16')}
            // The reader taking over from the scroll that put a found message in the middle.
            // Reaching for more at the very end of a stretch of the past asks for the next day,
            // though a list already at its end has nothing left to scroll, so no scroll event says so.
            onWheel={(e) => {
              userMovedRef.current = true;
              pinToEndUntilRef.current = 0;
              const el = e.currentTarget;
              if (reading && e.deltaY > 0 && el.scrollHeight - el.scrollTop - el.clientHeight < 200) void loadNewer();
            }}
            onTouchMove={(e) => {
              userMovedRef.current = true;
              pinToEndUntilRef.current = 0;
              const el = e.currentTarget;
              if (reading && el.scrollHeight - el.scrollTop - el.clientHeight < 200) void loadNewer();
            }}
            onKeyDown={() => {
              userMovedRef.current = true;
              pinToEndUntilRef.current = 0;
            }}
            // A picture that finishes loading grows the list after the jump to the newest
            // has been made, which would leave the newest message off the bottom of the screen.
            onLoadCapture={() => {
              if (performance.now() < pinToEndUntilRef.current) {
                messagesEndRef.current?.scrollIntoView({ behavior: 'auto' });
              }
            }}
            onScroll={(e) => {
              const el = e.currentTarget;
              // Scrolling that put a found message in the middle is not somebody reading backwards.
              if (performance.now() < quietUntilRef.current) return;
              // Near the top means somebody is reading backwards. Fetching
              // before they hit the very top means the next page is usually
              // already there when they get to it.
              if (el.scrollTop < 200) void loadOlder();
              // And near the bottom of a stretch of the past, forwards.
              if (reading && el.scrollHeight - el.scrollTop - el.clientHeight < 200) void loadNewer();
            }}
          >
            {messagesLoading ? (
              <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
                Loading messages…
              </div>
            ) : messages.length === 0 ? (
              <div className="flex h-full flex-col items-center justify-center text-muted-foreground">
                <MessageSquare className="mb-4 h-12 w-12 opacity-40" aria-hidden="true" />
                <p className="text-lg">No messages yet</p>
                <p className="text-sm">
                  {activeChannel?.type === 'dm'
                    ? `Say hello to ${activeChannel?.name ?? 'them'}.`
                    : isOwnChat
                      ? 'Keep notes, links and files here. Files are kept in your Drive too.'
                    : isFeedConversation
                      ? 'Events appear here as they arrive.'
                      : 'Be the first to say something.'}
                </p>
              </div>
            ) : (
              // The conversation's pictures, stepped through in one viewer, oldest first.
              <ImageGallery>
                {/* One fixed height for all three states. Swapping a 52px
                    button for a 32px line of text would shift everything below
                    it by twenty pixels at exactly the moment somebody is
                    reading — which is the same jump the scroll restoring below
                    exists to prevent.

                    Scrolling is also not the only way up: a keyboard has no
                    scroll gesture, and a channel shorter than the window has
                    no scrollbar to use, so there is a real control here. */}
                <div className="flex h-12 shrink-0 items-center justify-center">
                  {loadingOlder ? (
                    <p className="text-xs text-muted-foreground">Loading earlier messages…</p>
                  ) : reachedTheStart ? (
                    <p className="px-4 text-center text-xs text-muted-foreground">
                      This is the beginning of{' '}
                      {activeChannel?.type === 'dm'
                        ? `your conversation with ${activeChannel?.name ?? 'them'}`
                        : isOwnChat
                          ? 'your own chat'
                        : isFeedConversation
                          ? `the events of ${activeChannel?.name ?? 'this feed'}`
                          : activeChannel?.name
                          ? `#${activeChannel.name}`
                          : 'this conversation'}
                      .
                    </p>
                  ) : (
                    <Button variant="ghost" size="sm" className="text-xs" onClick={() => void loadOlder()}>
                      Load earlier messages
                    </Button>
                  )}
                </div>

                {messages.map((msg, i) => {
                  const previous = messages[i - 1];
                  // A run of messages from one person in quick succession
                  // reads as one turn in the conversation, so only the first
                  // carries their name and picture.
                  const sameAuthor = !!previous && authorKey(previous) === authorKey(msg);
                  const closeInTime =
                    previous != null &&
                    new Date(msg.createdAt).getTime() - new Date(previous.createdAt).getTime() < 5 * 60 * 1000;
                  const newDay = !previous || !sameDay(previous.createdAt, msg.createdAt);

                  if (msg.kind === 'event') {
                    return (
                      <div key={msg.clientKey ?? msg.id}>
                        {newDay && <DaySeparator when={msg.createdAt} />}
                        <CallEvent message={msg} isOwn={msg.userId === user?.id} />
                      </div>
                    );
                  }

                  return (
                    <div key={msg.clientKey ?? msg.id}>
                      {newDay && <DaySeparator when={msg.createdAt} />}
                      <MessageBubble
                        message={msg}
                        isOwn={msg.userId === user?.id}
                        status={statusOf(msg.userId)}
                        note={personOf(msg.userId)?.note}
                        grouped={sameAuthor && closeInTime && !newDay}
                        currentUserId={user?.id}
                        nameOf={nameOf}
                        canDeleteBot={canDeleteBot}
                        ownChat={isOwnChat}
                        selection={{
                          active: selecting,
                          selected: !!selected?.some((x) => x.id === msg.id),
                          start: () => startSelecting(msg),
                          toggle: () => toggleSelected(msg),
                        }}
                        // A feed's conversation is read-only: its threads, a change's later
                        // events, open to be read, and nothing is replied in them.
                        onOpenThread={() => setOpenThreadId(threadIdOf(msg))}
                        readOnlyThread={isFeedConversation}
                        onToggleReaction={toggleReaction}
                        onPatch={patchMessage}
                        found={foundIds.includes(msg.id)}
                      />
                    </div>
                  );
                })}
                {/* A stretch of the past has a way on, as it has one back, for a
                    list too short to scroll. And room to scroll, so that scrolling
                    down is what loads the next day. */}
                {reading && (
                  <div className="flex h-12 shrink-0 items-center justify-center" style={{ minHeight: '4rem' }}>
                    {loadingNewer ? (
                      <p className="text-xs text-muted-foreground">Loading newer messages…</p>
                    ) : (
                      <Button variant="ghost" size="sm" className="text-xs" onClick={() => void loadNewer()}>
                        Load newer messages
                      </Button>
                    )}
                  </div>
                )}
                <div ref={messagesEndRef} />
              </ImageGallery>
            )}
          </div>
          {reading && (
            <Button
              type="button"
              size="sm"
              className="absolute bottom-3 left-1/2 z-10 -translate-x-1/2 gap-1.5 rounded-full shadow-lg"
              onClick={() => jumpToNewest()}
            >
              <ArrowDown className="h-4 w-4" aria-hidden="true" />
              Jump to the newest
              {waiting > 0 && (
                <span
                  className="ml-0.5 rounded-full bg-primary-foreground/25 px-1.5 text-xs tabular-nums"
                  aria-label={`${waiting} new`}
                >
                  {waiting}
                </span>
              )}
            </Button>
          )}
          </div>

          {selecting ? (
            <div
              role="toolbar"
              aria-label="Selected messages"
              className="flex items-center gap-2 border-t border-border p-4"
              data-testid="selection-bar"
            >
              <Button variant="ghost" size="icon" aria-label="Stop selecting" onClick={() => setSelected(null)}>
                <X className="h-4 w-4" />
              </Button>
              <span className="min-w-0 flex-1 truncate text-sm" aria-live="polite">
                {selected.length === 0
                  ? 'Tap messages to select them'
                  : selected.length === 1
                    ? '1 message selected'
                    : `${selected.length} messages selected`}
              </span>
              <Button onClick={() => setForwardingSelected(true)} disabled={selected.length === 0}>
                <Forward className="mr-2 h-4 w-4" />
                Forward
              </Button>
            </div>
          ) : isFeedConversation ? (
            // Nothing is written here: the one line says why, in place of the message box.
            <p
              className="border-t border-border px-4 py-4 text-center text-sm text-muted-foreground"
              data-testid="feed-readonly-note"
            >
              This conversation shows events from {activeChannel?.name ?? 'a feed'}. Mute it from its menu if it is too busy.
            </p>
          ) : (
          <>
          {/* Message input */}
          {staged.length > 0 && (
            <StagedFiles
              className="border-t border-border bg-muted/30 px-4 py-2"
              files={staged}
              onRemove={(file) => {
                setStaged((all) => all.filter((f) => f.id !== file.id));
                // Throw the bytes away too, rather than leaving them in
                // storage for the sweep to find a day later.
                filesApi.discard(file.id).catch(() => {
                  // Best effort: the sweep collects it either way.
                });
              }}
            />
          )}

          {uploadRefusal && (
            <div className="border-t border-border px-4 pt-3">
              <UploadRefusal text={uploadRefusal} kind={uploadRefusalKind} onDismiss={clearRefusal} />
            </div>
          )}

          <form
            onSubmit={handleSend}
            className={cn('relative p-4', uploadRefusal ? 'pt-3' : 'border-t border-border')}
          >
            <WordChips words={suggestions.words} marked={suggestions.marked} onTake={suggestions.take} className="left-[4.25rem]" />
            {counterpartOnLeave && <OnLeaveBanner person={counterpartOnLeave} />}
            <TypingLine names={typists.map((id) => nameOf(id) ?? 'Somebody')} />
            {showFormatting && !recordingVoice && <FormatBar onFormat={formatting.apply} className="mb-1.5 ml-12" />}
            <div className="flex items-end gap-2">
              <input
                ref={fileInputRef}
                type="file"
                multiple
                className="hidden"
                aria-label="Attach a file"
                onChange={async (e) => {
                  const files = Array.from(e.target.files ?? []);
                  e.target.value = '';
                  if (files.length === 0 || !channelId) return;
                  await attachFiles(files);
                }}
              />
              <DropdownMenu modal={false}>
                <DropdownMenuTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="shrink-0"
                    disabled={!channelId || progress !== null}
                    aria-label="Attach a file"
                  >
                    {progress !== null ? (
                      <span className="text-xs font-medium">{progress}%</span>
                    ) : (
                      <Paperclip className="h-5 w-5" />
                    )}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" side="top">
                  <DropdownMenuItem onSelect={() => fileInputRef.current?.click()}>
                    <Upload className="mr-2 h-4 w-4" aria-hidden="true" />
                    From this device
                  </DropdownMenuItem>
                  <DropdownMenuItem onSelect={() => setFromDrive(true)}>
                    <HardDrive className="mr-2 h-4 w-4" aria-hidden="true" />
                    From Drive
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
              {fromDrive && channelId && (
                <DriveFilePicker
                  title="Send from Drive"
                  actionLabel="Send"
                  verb="Sends"
                  onClose={() => setFromDrive(false)}
                  onPick={async (items) => {
                    const { data } = await driveApi.send(
                      items.map((i) => i.id),
                      [channelId],
                      ''
                    );
                    setFromDrive(false);
                    // Your own message does not come back over the socket.
                    for (const sent of data.messages) {
                      writeMessages(sent.channelId, (messages) =>
                        messages.some((m) => m.id === sent.id) ? messages : [...messages, sent as unknown as Message]
                      );
                      touchConversation(queryClient, sent.channelId, sent.createdAt);
                    }
                    if (reading) jumpToNewest(false);
                    refreshStorage(queryClient);
                  }}
                />
              )}
              {recordingVoice ? (
                <VoiceRecorder
                  onDone={(file) => {
                    setRecordingVoice(false);
                    void attachFiles([file]);
                  }}
                  onCancel={(problem) => {
                    setRecordingVoice(false);
                    if (problem) toast.error(problem);
                  }}
                />
              ) : (
              <div className="flex-1 relative">
                {mentionChoices.length > 0 && (
                  <MentionSuggestions
                    people={mentionChoices}
                    active={Math.min(mentionIndex, mentionChoices.length - 1)}
                    onPick={pickMention}
                    onHover={setMentionIndex}
                  />
                )}
                <textarea
                  ref={composerRef}
                  rows={1}
                  onPaste={(e) => {
                    // A screenshot on the clipboard is attached, ready to send.
                    const files = pastedAttachments(e.clipboardData);
                    if (files.length > 0 && channelId) {
                      e.preventDefault();
                      void attachFiles(files);
                      return;
                    }
                    formatting.onPaste(e);
                  }}
                  value={message}
                  onChange={(e) => {
                    setMessage(e.target.value);
                    followCaret(e.target.value, e.target.selectionStart ?? e.target.value.length);
                    suggestions.onType(e.target.selectionStart, e.target.selectionEnd);
                    typing.typed(e.target.value);
                  }}
                  onSelect={(e) => {
                    followCaret(e.currentTarget.value, e.currentTarget.selectionStart ?? 0);
                    suggestions.onMove(e.currentTarget.selectionStart, e.currentTarget.selectionEnd);
                  }}
                  onBlur={() => {
                    setMention(null);
                    suggestions.close();
                    typing.stopped();
                  }}
                  aria-autocomplete="list"
                  aria-expanded={mentionChoices.length > 0}
                  placeholder={
                    // A phone's box has room for one word; a textarea will not
                    // end its placeholder with an ellipsis, so it was cut mid-name.
                    narrowComposer
                      ? 'Message'
                      : isOwnChat
                      ? 'Message yourself'
                      : activeChannel?.type === 'dm'
                      ? `Message ${activeChannel?.name ?? ''}`.trim()
                      : activeChannel?.name
                        ? `Message #${activeChannel.name}`
                        : 'Type a message…'
                  }
                  aria-label="Message"
                  disabled={!channelId}
                  className="flex min-h-10 w-full resize-none rounded-md border border-input bg-background px-3 py-2 pr-[4.5rem] text-sm leading-6 ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
                  onKeyDown={(e) => {
                    if (formatting.onFormatKey(e)) return;
                    if (mentionChoices.length > 0) {
                      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                        e.preventDefault();
                        const step = e.key === 'ArrowDown' ? 1 : -1;
                        setMentionIndex((i) => (i + step + mentionChoices.length) % mentionChoices.length);
                        return;
                      }
                      if (e.key === 'Enter' || e.key === 'Tab') {
                        e.preventDefault();
                        pickMention(mentionChoices[Math.min(mentionIndex, mentionChoices.length - 1)]);
                        return;
                      }
                      if (e.key === 'Escape') {
                        // Closes the suggestions, not the conversation.
                        e.preventDefault();
                        setMention(null);
                        return;
                      }
                    }
                    if (suggestions.onKey(e)) return;
                    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                      e.preventDefault();
                      handleSend(e);
                    }
                  }}
                />
                <div className="absolute bottom-1 right-1 flex items-center gap-0.5">
                  <Button
                    variant="ghost"
                    size="icon"
                    type="button"
                    aria-label="Formatting"
                    title="Formatting"
                    aria-pressed={showFormatting}
                    disabled={!channelId}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => setShowFormatting((v) => !v)}
                    className={cn('h-8 w-8', showFormatting && 'bg-accent text-foreground')}
                  >
                    <Type className="h-4 w-4" />
                  </Button>
                  {/* This did nothing at all. It puts an emoji in what you are
                      writing — reacting to somebody else's message is the
                      picker on the message itself. */}
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button
                        variant="ghost"
                        size="icon"
                        type="button"
                        aria-label="Emoji"
                        disabled={!channelId}
                        className="h-8 w-8"
                      >
                        <FaceSlightlySmiling className="h-4 w-4" />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="flex min-w-0 gap-0.5 p-1">
                      {QUICK_EMOJI.map((emoji) => (
                        <button
                          key={emoji}
                          type="button"
                          aria-label={`Insert ${emoji}`}
                          onClick={() => setMessage((text) => text + emoji)}
                          className="rounded p-1.5 text-lg leading-none transition-colors hover:bg-accent"
                        >
                          {emoji}
                        </button>
                      ))}
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>
              )}
              {!recordingVoice && (
                <>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    // On a phone, while there is something to send, the box has their room.
                    className={cn('shrink-0', message.trim() && 'max-sm:hidden')}
                    disabled={!channelId || progress !== null}
                    onClick={() => setRecordingVoice(true)}
                    aria-label="Record a voice message"
                    title="Record a voice message"
                  >
                    <Mic className="h-5 w-5" />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    // On a phone, while there is something to send, the box has their room.
                    className={cn('shrink-0', message.trim() && 'max-sm:hidden')}
                    disabled={!channelId || progress !== null}
                    onClick={() => setRecordingVideo(true)}
                    aria-label="Record a video message"
                    title="Record a video message"
                  >
                    <Video className="h-5 w-5" />
                  </Button>
                </>
              )}
              <Button
                type="submit"
                size="icon"
                disabled={(!message.trim() && staged.length === 0) || uploading}
                className="shrink-0"
                aria-label="Send"
              >
                <Send className="h-5 w-5" />
              </Button>
            </div>
          </form>
          </>
          )}
          </>
          )}
        </div>

        {/* The thread, beside the conversation it came out of — so the channel
            is still readable while a side conversation happens, which is the
            whole reason for having threads at all. On a narrow screen there is
            no beside, so it takes the space. */}
        {openThreadId && (
          <ThreadPanel
            rootId={openThreadId}
            currentUserId={user?.id}
            statusOf={statusOf}
            personOf={personOf}
            nameOf={nameOf}
            onToggleReaction={toggleReaction}
            onPatch={patchMessage}
            canDeleteBot={canDeleteBot}
            ownChat={isOwnChat}
            onSend={isFeedConversation ? undefined : (content) => sendReply(openThreadId, content)}
            onClose={() => {
              setOpenThreadId(null);
              setFoundReplyId(null);
            }}
            foundId={foundReplyId ?? undefined}
          />
        )}
      </div>

      <CreateChannelDialog
        open={createChannelOpen}
        onOpenChange={setCreateChannelOpen}
        onCreated={(id) => {
          setActiveChannelId(id);
          navigate(`/chat/${id}`);
        }}
      />

      <NewDirectMessageDialog
        open={newChatOpen}
        onOpenChange={setNewChatOpen}
        onOpened={(id) => {
          queryClient.invalidateQueries({ queryKey: ['channels'] });
          setActiveChannelId(id);
          navigate(`/chat/${id}`);
        }}
      />

      <ChannelSettingsDialog
        channel={showSettings ? activeChannel ?? null : null}
        onOpenChange={(open) => !open && setShowSettings(false)}
      />
    </div>
      <ForwardDialog message={forwarding} onClose={() => setForwarding(null)} />
      <ForwardDialog
        messages={forwardingSelected ? selected : null}
        onClose={() => setForwardingSelected(false)}
        onSent={() => setSelected(null)}
      />
      <VideoNoteDialog
        open={recordingVideo}
        onClose={() => setRecordingVideo(false)}
        onDone={(file) => void attachFiles([file])}
      />
    </ForwardContext.Provider>
  );
}

function sameDay(a: string, b: string) {
  const x = new Date(a);
  const y = new Date(b);
  return x.toDateString() === y.toDateString();
}

/** "Today", "Yesterday", or the date — so a long history is navigable. */
function DaySeparator({ when }: { when: string }) {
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
function CallEvent({ message, isOwn }: { message: Message; isOwn: boolean }) {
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
                <span className="rounded border border-border px-1 text-[0.65rem] font-semibold uppercase tracking-wide">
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
                  'pointer-events-none absolute bottom-0 flex items-center gap-1 whitespace-nowrap text-[0.7rem] text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100',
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

/**
 * One thread, beside the conversation it came out of.
 *
 * Fetched by the root's id, and the socket writes new replies straight into
 * the same cache entry, so a reply arriving while this is open appears here
 * rather than being discovered on a refresh. The whole thread comes back in
 * one request: a thread is one conversation about one message, so it is
 * bounded in a way channel history is not, and paging it would be machinery
 * for a case that does not happen. The server caps it at 200 anyway, and the
 * root's reply count still reports the true total, so a pathological thread
 * shows a gap rather than silently losing its beginning.
 */
function ThreadPanel({
  rootId,
  currentUserId,
  statusOf,
  personOf,
  nameOf,
  onToggleReaction,
  onPatch,
  onSend,
  onClose,
  foundId,
  canDeleteBot = false,
  ownChat = false,
}: {
  /** Whether the viewer administers the conversation, and so may delete what a feed posted. */
  canDeleteBot?: boolean;
  /** A thread in your own chat: its replies are yours to delete whenever, as the chat's own messages are. */
  ownChat?: boolean;
  /** A reply found by search: the thread opens at it, and it is lit for a few seconds. */
  foundId?: string;
  rootId: string;
  currentUserId?: string;
  statusOf: (userId: string) => PresenceStatus;
  personOf: (userId: string) => { note?: string } | undefined;
  nameOf: (userId: string) => string | undefined;
  onToggleReaction: (messageId: string, emoji: string, current: ReactionMap | undefined) => void;
  onPatch: (messageId: string, update: (message: Message) => Message) => void;
  /** Absent in a feed's own conversation: its threads are a change's later events, and only read. */
  onSend?: (content: string) => void;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState('');
  const endRef = useRef<HTMLDivElement>(null);
  // A thread is opened to answer in it.
  const replyRef = useRef<HTMLTextAreaElement>(null);
  const suggestions = useWordSuggestions(replyRef, draft, setDraft);
  useEffect(() => {
    // A thread opened at a found reply leaves the focus on that reply.
    if (!typesOnOpen() || foundId || !onSend) return;
    return focusWhenFree(() => replyRef.current);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rootId]);
  const { data, isLoading, error } = useQuery({
    queryKey: ['thread', rootId],
    queryFn: () => channelsApi.thread(rootId),
  });

  const root = data?.data?.root as Message | undefined;
  const replies = useMemo<Message[]>(() => (data?.data?.replies as Message[]) ?? [], [data]);
  // The thread's people are followed too: a reply from somebody not in the
  // conversation's loaded messages would otherwise have no dot or name.
  usePresence(
    [root, ...replies].flatMap((m) => (m ? [m.userId, ...Object.values(m.reactions ?? {}).flat()] : []))
  );

  // A thread is read from the top — the question is the point of it — but a
  // reply arriving while you are in it should be visible without scrolling.
  const newestReplyId = replies[replies.length - 1]?.id;
  // A reply found by search is where the thread opens, rather than at its newest.
  const listRef = useRef<HTMLDivElement>(null);
  const [lit, setLit] = useState<string | null>(foundId ?? null);
  const shownFoundRef = useRef<string | null>(null);
  useEffect(() => setLit(foundId ?? null), [foundId]);
  useEffect(() => {
    if (!foundId || shownFoundRef.current === foundId) return;
    const el = listRef.current?.querySelector<HTMLElement>(`[data-message-id="${foundId}"]`);
    if (!el) return;
    shownFoundRef.current = foundId;
    el.scrollIntoView({ block: 'center' });
    el.focus({ preventScroll: true });
    const t = window.setTimeout(() => setLit(null), FOUND_LIT_MS);
    return () => window.clearTimeout(t);
  }, [foundId, replies]);
  const stayedAtFoundRef = useRef(false);
  useEffect(() => {
    if (!newestReplyId) return;
    // The first time it has replies, a thread opened at a found reply stays there.
    if (foundId && !stayedAtFoundRef.current) {
      stayedAtFoundRef.current = true;
      return;
    }
    endRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [newestReplyId, foundId]);

  // One still on its way out has no id the server knows yet.
  const newestSentId = useMemo(() => replies.filter((m) => !m.pending).pop()?.id, [replies]);

  // An open thread in front of you is read: its replies turn to a double tick
  // for whoever wrote them. A tab in the background has not been read yet.
  useEffect(() => {
    if (!newestSentId) return;
    const read = () => {
      if (document.visibilityState !== 'visible') return;
      channelsApi.markThreadRead(newestSentId).catch(() => {
        // Marked again on the next reply, or the next time the thread opens.
      });
    };
    read();
    document.addEventListener('visibilitychange', read);
    return () => document.removeEventListener('visibilitychange', read);
  }, [newestSentId]);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!draft.trim() || !onSend) return;
    onSend(draft.trimEnd());
    setDraft('');
  };

  return (
    <aside className="absolute inset-0 z-20 flex flex-col bg-background lg:static lg:z-auto lg:w-96 lg:shrink-0 lg:border-l lg:border-border">
      <div className="flex h-16 shrink-0 items-center justify-between border-b border-border px-4">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold">Thread</h2>
          <p className="truncate text-xs text-muted-foreground">
            {replies.length === 0 ? 'No replies yet' : replyCountLabel(replies.length)}
          </p>
        </div>
        <Button variant="ghost" size="icon" aria-label="Close thread" onClick={onClose}>
          <X className="h-5 w-5" />
        </Button>
      </div>

      <div ref={listRef} className="flex-1 space-y-1 overflow-y-auto p-4">
        {isLoading && <p className="text-sm text-muted-foreground">Loading thread…</p>}
        {error && (
          <p className="text-sm text-muted-foreground">
            {apiErrorMessage(error, 'Could not load that thread.')}
          </p>
        )}
        {root && (
          // A thread's pictures are its own: the root's and its replies'.
          <ImageGallery>
            {/* The message the thread is about, whatever became of it: a root
                is soft-deleted and keeps its place precisely so the replies
                under it still have a parent, and it renders as the tombstone
                MessageBubble already knows how to draw. */}
            <MessageBubble
              message={root}
              isOwn={root.userId === currentUserId}
              status={statusOf(root.userId)}
              note={personOf(root.userId)?.note}
              grouped={false}
              currentUserId={currentUserId}
              nameOf={nameOf}
              canDeleteBot={canDeleteBot}
              ownChat={ownChat}
              onToggleReaction={onToggleReaction}
              onPatch={onPatch}
            />
            <div className="my-3 flex items-center gap-3">
              <div className="h-px flex-1 bg-border" />
              <span className="text-xs font-medium text-muted-foreground">
                {replies.length === 0 ? 'No replies yet' : replyCountLabel(replies.length)}
              </span>
              <div className="h-px flex-1 bg-border" />
            </div>
            {replies.map((reply, i) => {
              const previous = replies[i - 1];
              const sameAuthor = !!previous && authorKey(previous) === authorKey(reply);
              const closeInTime =
                previous != null &&
                new Date(reply.createdAt).getTime() - new Date(previous.createdAt).getTime() <
                  5 * 60 * 1000;
              return (
                <MessageBubble
                  key={reply.clientKey ?? reply.id}
                  message={reply}
                  isOwn={reply.userId === currentUserId}
                  status={statusOf(reply.userId)}
                  note={personOf(reply.userId)?.note}
                  grouped={sameAuthor && closeInTime}
                  currentUserId={currentUserId}
                  nameOf={nameOf}
                  canDeleteBot={canDeleteBot}
                  ownChat={ownChat}
                  onToggleReaction={onToggleReaction}
                  onPatch={onPatch}
                  found={lit === reply.id}
                />
              );
            })}
            <div ref={endRef} />
          </ImageGallery>
        )}
      </div>

      {onSend ? (
        <form onSubmit={submit} className="relative shrink-0 border-t border-border p-4">
          <WordChips words={suggestions.words} marked={suggestions.marked} onTake={suggestions.take} className="left-4 right-4" />
          <div className="flex items-end gap-2">
            <FormattedTextarea
              value={draft}
              onValueChange={setDraft}
              placeholder="Reply…"
              aria-label="Reply in thread"
              ref={replyRef}
              className="min-h-10 py-2"
              onTyped={suggestions.onType}
              onSelect={(e) => suggestions.onMove(e.currentTarget.selectionStart, e.currentTarget.selectionEnd)}
              onBlur={suggestions.close}
              onKeyDown={(e) => {
                if (suggestions.onKey(e)) return;
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  submit(e);
                }
              }}
            />
            <Button type="submit" size="icon" disabled={!draft.trim()} className="shrink-0" aria-label="Send reply">
              <Send className="h-5 w-5" />
            </Button>
          </div>
        </form>
      ) : (
        <p className="shrink-0 border-t border-border p-4 text-sm text-muted-foreground">
          Later events of this change appear here.
        </p>
      )}
    </aside>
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

/**
 * Who is typing, in the space under the message box, which is there anyway so
 * nothing moves when it appears.
 */
function TypingLine({ names }: { names: string[] }) {
  const text = typingText(names);
  return (
    <div
      className="pointer-events-none absolute bottom-0.5 left-[4.25rem] right-4 flex h-3.5 items-center gap-1.5 text-[11px] leading-[14px] text-muted-foreground"
      aria-live="polite"
      data-testid="typing-indicator"
    >
      {text && (
        <>
          <span className="flex shrink-0 items-end gap-0.5" aria-hidden="true">
            {[0, 150, 300].map((delay) => (
              <span
                key={delay}
                className="h-1 w-1 animate-bounce rounded-full bg-muted-foreground motion-reduce:animate-none"
                style={{ animationDelay: `${delay}ms` }}
              />
            ))}
          </span>
          <span className="truncate">{text}</span>
        </>
      )}
    </div>
  );
}
