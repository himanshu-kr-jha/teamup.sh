import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useRoomContext } from '@livekit/components-react';
import { RoomEvent, type RemoteParticipant } from 'livekit-client';
import { LoaderCircle, MessageSquareText, Paperclip, SendHorizontal, X } from 'lucide-react';
import {
  callsApi,
  type MeetingChat,
  type MeetingChatFile,
  type MeetingChatMessage,
  type NewMeetingFile,
  type PreparedMeetingFile,
} from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { quotaRefusal, refreshStorage } from '@/features/storage/api';
import { AttachmentChip, type SentBy } from '@/features/files/AttachmentChip';
import { ImageGallery } from '@/features/files/ImageGallery';
import { StagedFiles, type StagedFile } from '@/features/files/StagedFiles';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { pastedAttachments } from '@/features/files/pasted';
import { useFileDrop } from '@/features/files/useFileDrop';
import { DropOverlay } from '@/features/files/DropOverlay';
import { putBlob } from '@/features/files/useUpload';
import { assertContentMatches, contentRefusal } from '@/features/files/contentCheck';
import { Button, IconButton } from '@teamup/ui/button';
import { RichText } from '@/shared/richText/RichText';
import { useFormatting } from '@/shared/richText/composer';
import { useToast } from '@teamup/ui/use-toast';
import { cn, formatDate, formatTime } from '@/shared/utils/cn';
import { controlClass } from './controlLook';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import {
  MAX_CHAT_MESSAGE,
  canSend,
  chatFromPacket,
  fileRefusal,
  mergeChat,
  previewText,
  startsGroup,
  unreadCount,
} from './meetingChatModel';
import { personOf } from './devices';
import { useCloseMore } from './CallBar';
import { CallPanelTabs, LiveNotesPanel, MeetingInfoPanel, PeoplePanel, SIDE_PANEL_CLASS, usePeoplePanel } from './PeoplePanel';

/**
 * A meeting's own chat, beside the video, as in a video meeting's side panel:
 * everybody in the room, guests too, writes and reads it. The server keeps each
 * message and sends it to the room; the page reads what came before on opening,
 * and again after losing its connection, so nothing is missed.
 */

/** How the page reaches the chat: a member through their session, a guest with their key. */
export interface ChatTransport {
  load: () => Promise<MeetingChat>;
  /** A message: words, the ids of files already put in storage, or both. */
  send: (content: string, files: string[]) => Promise<MeetingChatMessage>;
  /** Somewhere to put a file about to be shared. */
  prepareFile: (file: NewMeetingFile) => Promise<PreparedMeetingFile>;
  /** Throws away a file that was added and not sent. */
  discardFile: (id: string) => Promise<unknown>;
  /** A short-lived address for a file in the chat, to show in place (inline) or to save. */
  fileLink: (id: string, inline: boolean) => Promise<string>;
  /**
   * Takes back a file this person sent. Only a member has it: a guest has no
   * account, and their files count against nobody.
   */
  removeFile?: (id: string) => Promise<unknown>;
}

/** A member's way to the chat of a call, by its id. */
export function memberChatTransport(callId: string): ChatTransport {
  return {
    load: async () => (await callsApi.chat(callId)).data,
    send: async (content, files) => (await callsApi.sendChat(callId, content, files)).data,
    prepareFile: async (file) => (await callsApi.prepareChatFile(callId, file)).data,
    discardFile: (id) => callsApi.discardChatFile(callId, id),
    fileLink: async (id, inline) => (await callsApi.chatFileLink(callId, id, inline)).data.url,
    removeFile: (id) => callsApi.removeChatFile(callId, id),
  };
}

/** How the files in a meeting's chat are opened: through the meeting, by their id. */
function linksOf(transport: () => ChatTransport): FileLinks {
  return (file, inline) => transport().fileLink(file.objectKey, inline);
}

interface ChatState {
  messages: MeetingChatMessage[];
  loaded: boolean;
  /** The largest file the chat takes; 0 when this server cannot keep files. */
  maxFileBytes: number;
  transport: () => ChatTransport;
  me: string;
  open: boolean;
  setOpen: (open: boolean) => void;
  unread: number;
  preview: MeetingChatMessage | null;
  dismissPreview: () => void;
  send: (content: string, files: string[]) => Promise<void>;
  /** Takes back a file this person sent, and shows it removed at once. */
  removeFile: ((messageId: string, fileId: string) => Promise<void>) | null;
}

const ChatContext = createContext<ChatState | null>(null);

/** How long a message from somebody else shows over the video while the chat is closed. */
const PREVIEW_FOR = 6_000;

export function MeetingChatProvider({ transport, children }: { transport: ChatTransport; children: ReactNode }) {
  const room = useRoomContext();
  const [messages, setMessages] = useState<MeetingChatMessage[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [maxFileBytes, setMaxFileBytes] = useState(0);
  const [open, setOpenState] = useState(false);
  const [seen, setSeen] = useState<ReadonlySet<string>>(() => new Set());
  const [preview, setPreview] = useState<MeetingChatMessage | null>(null);
  // You by the person, not the device: what you wrote from your phone is yours here too.
  const [me, setMe] = useState(personOf(room.localParticipant.identity));

  const transportRef = useRef(transport);
  transportRef.current = transport;
  const openRef = useRef(open);
  openRef.current = open;
  const firstLoad = useRef(true);

  const markSeen = useCallback((list: MeetingChatMessage[]) => {
    setSeen((prev) => {
      if (list.every((m) => prev.has(m.id))) return prev;
      const next = new Set(prev);
      for (const m of list) next.add(m.id);
      return next;
    });
  }, []);

  const load = useCallback(async () => {
    try {
      const chat = await transportRef.current.load();
      const list = chat.messages;
      setMaxFileBytes(chat.maxFileBytes ?? 0);
      setMessages((known) => mergeChat(known, list));
      // What was written before you came in is there to read, not news.
      if (firstLoad.current) markSeen(list);
      firstLoad.current = false;
      setLoaded(true);
    } catch {
      // The panel says it could not load; the next reconnect tries again.
      setLoaded(true);
    }
  }, [markSeen]);

  useEffect(() => {
    void load();
    const onConnected = () => setMe(personOf(room.localParticipant.identity));
    const onReconnected = () => void load();
    const onData = (payload: Uint8Array, from?: RemoteParticipant, _kind?: unknown, topic?: string) => {
      const m = chatFromPacket(payload, from, topic);
      if (!m) return;
      setMessages((known) => mergeChat(known, [m]));
      if (openRef.current) markSeen([m]);
      // A recording starting or stopping is said by the call itself, not previewed as news.
      else if (!m.system && personOf(m.senderId) !== personOf(room.localParticipant.identity)) setPreview(m);
    };
    room.on(RoomEvent.Connected, onConnected);
    room.on(RoomEvent.Reconnected, onReconnected);
    room.on(RoomEvent.DataReceived, onData);
    return () => {
      room.off(RoomEvent.Connected, onConnected);
      room.off(RoomEvent.Reconnected, onReconnected);
      room.off(RoomEvent.DataReceived, onData);
    };
  }, [room, load, markSeen]);

  useEffect(() => {
    if (!preview) return;
    const t = window.setTimeout(() => setPreview(null), PREVIEW_FOR);
    return () => window.clearTimeout(t);
  }, [preview]);

  // Open, everything in it has been seen.
  useEffect(() => {
    if (open) markSeen(messages);
  }, [open, messages, markSeen]);

  const setOpen = useCallback((next: boolean) => {
    setOpenState(next);
    if (next) setPreview(null);
  }, []);

  const send = useCallback(
    async (content: string, files: string[]) => {
      const m = await transportRef.current.send(content, files);
      markSeen([m]);
      setMessages((known) => mergeChat(known, [m]));
    },
    [markSeen]
  );

  const queryClient = useQueryClient();
  const canRemove = !!transport.removeFile;
  const removeFile = useCallback(
    async (messageId: string, fileId: string) => {
      const remove = transportRef.current.removeFile;
      if (!remove) return;
      await remove(fileId);
      setMessages((known) =>
        known.map((m) =>
          m.id === messageId && m.files
            ? { ...m, files: m.files.map((f) => (f.id === fileId ? { id: f.id, filename: '', contentType: '', sizeBytes: 0, removed: true } : f)) }
            : m
        )
      );
      refreshStorage(queryClient);
    },
    [queryClient]
  );

  const identity = me || personOf(room.localParticipant.identity);
  const currentTransport = useCallback(() => transportRef.current, []);
  const links = useMemo(() => linksOf(currentTransport), [currentTransport]);
  const value = useMemo<ChatState>(
    () => ({
      messages,
      loaded,
      maxFileBytes,
      transport: currentTransport,
      me: identity,
      open,
      setOpen,
      unread: unreadCount(messages, seen, identity),
      preview,
      dismissPreview: () => setPreview(null),
      send,
      removeFile: canRemove ? removeFile : null,
    }),
    [messages, loaded, maxFileBytes, currentTransport, identity, open, setOpen, seen, preview, send, canRemove, removeFile]
  );
  return (
    <ChatContext.Provider value={value}>
      <FileLinksContext.Provider value={links}>{children}</FileLinksContext.Provider>
    </ChatContext.Provider>
  );
}

function useChat(): ChatState | null {
  return useContext(ChatContext);
}

/** Whether the chat is open, and a way to open or close it, for a key to use. */
export function useMeetingChatPanel(): { open: boolean; setOpen: (open: boolean) => void } | null {
  const chat = useChat();
  return chat ? { open: chat.open, setOpen: chat.setOpen } : null;
}

/** How many messages are waiting, for a mark where the chat itself cannot be seen. */
export function useMeetingChatUnread(): number {
  return useChat()?.unread ?? 0;
}

function countLabel(n: number) {
  return n > 9 ? '9+' : String(n);
}

/** The button among the call controls that opens and closes the chat. */
export function MeetingChatButton({ size = 'md' }: { size?: 'sm' | 'md' }) {
  const chat = useChat();
  const closeMore = useCloseMore();
  if (!chat) return null;
  const { open, setOpen, unread } = chat;
  const label = open ? 'Close the chat' : unread ? `Open the chat, ${unread} new` : 'Open the chat';
  return (
    <Button
      type="button"
      variant="secondary"
      // Beside People at the right of the bar it is 40 px, as CallGrid draws it.
      className={cn(controlClass(open ? 'active' : 'normal'), size === 'sm' && 'size-10 [&_svg]:size-[18px]')}
      aria-label={label}
      aria-pressed={open}
      {...shortcutHint('call.chat', open ? 'Close the chat' : 'Chat with everyone')}
      onClick={() => {
        setOpen(!open);
        closeMore();
      }}
      data-testid="meeting-chat-button"
    >
      <MessageSquareText aria-hidden="true" />
      {unread > 0 && !open && (
        <span
          className="absolute -right-1 -top-1 flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-primary px-1 text-tiny font-semibold leading-none text-primary-foreground"
          data-testid="meeting-chat-unread"
          aria-hidden="true"
        >
          {countLabel(unread)}
        </span>
      )}
    </Button>
  );
}

/** A small mark on a button, for the corner window where the chat does not fit. */
export function UnreadChatMark() {
  const unread = useMeetingChatUnread();
  if (!unread) return null;
  return (
    <span
      className="pointer-events-none absolute -right-0.5 -top-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-tiny font-semibold leading-none text-primary-foreground"
      aria-label={`${unread} new in the chat`}
      data-testid="meeting-chat-unread-compact"
    >
      {countLabel(unread)}
    </span>
  );
}

/**
 * Where the stage and the chat share the room: the chat as a column on the right
 * on a wide screen, and over the video on a narrow one, where a column would
 * leave neither enough room.
 */
export function StageWithChat({ children }: { children: ReactNode }) {
  const chat = useChat();
  const people = usePeoplePanel();
  // One column at a time: opening the people closes the chat, and the other way round.
  // The people or the meeting's info: either is the column.
  const peopleOpen = !!people?.view;
  const chatOpen = !!chat?.open;
  const setChatOpen = chat?.setOpen;
  const setPeopleOpen = people?.setOpen;
  useEffect(() => {
    if (peopleOpen && setChatOpen) setChatOpen(false);
  }, [peopleOpen, setChatOpen]);
  useEffect(() => {
    if (chatOpen && setPeopleOpen) setPeopleOpen(false);
  }, [chatOpen, setPeopleOpen]);
  return (
    <div className="relative flex h-full min-h-0 lg:pb-0">
      <div className="relative min-w-0 flex-1">
        {children}
        {chat && !chat.open && !peopleOpen && chat.preview && <ChatPreview message={chat.preview} onOpen={() => chat.setOpen(true)} onDismiss={chat.dismissPreview} />}
      </div>
      {people?.view === 'people' && <PeoplePanel chatUnread={chat?.unread ?? 0} onChat={() => chat?.setOpen(true)} />}
      {people?.view === 'info' && <MeetingInfoPanel chatUnread={chat?.unread ?? 0} onChat={() => chat?.setOpen(true)} />}
      {people?.view === 'notes' && <LiveNotesPanel chatUnread={chat?.unread ?? 0} onChat={() => chat?.setOpen(true)} />}
      {chat?.open && <ChatPanel chat={chat} />}
    </div>
  );
}

/** A message that came while the chat was closed, over the corner of the video. */
function ChatPreview({ message, onOpen, onDismiss }: { message: MeetingChatMessage; onOpen: () => void; onDismiss: () => void }) {
  return (
    <div
      role="status"
      className="absolute bottom-3 right-3 z-10 flex w-[min(20rem,calc(100%-1.5rem))] items-start gap-2 rounded-lg border border-border bg-background p-3 text-left text-foreground shadow-lg"
      data-testid="meeting-chat-preview"
    >
      <Button
        type="button"
        variant="ghost"
        className="h-auto min-w-0 flex-1 shrink flex-col items-start gap-0 whitespace-normal p-0 text-left font-normal hover:bg-transparent"
        onClick={onOpen}
      >
        <span className="block w-full truncate text-sm font-medium">
          {message.senderName}
          {message.guest && <span className="font-normal text-muted-foreground"> (guest)</span>}
        </span>
        <span className="line-clamp-2 break-anywhere text-sm text-muted-foreground">{previewText(message)}</span>
      </Button>
      <IconButton label="Dismiss" size="sm" className="-m-1 text-muted-foreground" onClick={onDismiss}>
        <X aria-hidden="true" />
      </IconButton>
    </div>
  );
}

/** Files being added to the message about to be sent. */
interface Uploads {
  /** Whether files can be shared here at all. */
  enabled: boolean;
  staged: StagedFile[];
  /** The file going up now, and how far it has got. */
  uploading: { name: string; percent: number } | null;
  /** Why the last file could not be added, in plain words. */
  problem: string;
  /** The problem is the person's or the organization's storage being full. */
  problemIsStorage: boolean;
  add: (files: File[]) => Promise<void>;
  remove: (file: StagedFile) => void;
  /** Forgets the staged files once they are sent with a message. */
  sent: () => void;
  /**
   * The server refused to send a staged file for not being what its name
   * says, and threw it away: it leaves the tray, and the words are said.
   */
  refusedOnSend: (filename: string, message: string) => void;
  dismissProblem: () => void;
}

/**
 * Adds files to the next message: each is refused here if it is too large,
 * then put straight into storage, one after another, so each shows its own
 * progress. A file staged and then removed, or left behind when the chat is
 * closed, is thrown away rather than left for the sweep.
 */
function useUploads(transport: () => ChatTransport, maxFileBytes: number): Uploads {
  const [staged, setStaged] = useState<StagedFile[]>([]);
  const [uploading, setUploading] = useState<Uploads['uploading']>(null);
  const [problem, setProblem] = useState('');
  const [problemIsStorage, setProblemIsStorage] = useState(false);
  const queryClient = useQueryClient();
  const stagedRef = useRef(staged);
  stagedRef.current = staged;
  const mounted = useRef(true);
  const queue = useRef<Promise<void>>(Promise.resolve());

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      for (const f of stagedRef.current) transport().discardFile(f.id).catch(() => {});
    };
  }, [transport]);

  const upload = useCallback(
    async (files: File[]) => {
      setProblem('');
      setProblemIsStorage(false);
      for (const file of files) {
        const refusal = fileRefusal(file, maxFileBytes, stagedRef.current.length);
        if (refusal) {
          setProblem(refusal);
          setProblemIsStorage(false);
          continue;
        }
        // An obvious fake (a page named .png) is refused before a byte is sent.
        try {
          await assertContentMatches(file, 'sent');
        } catch (err) {
          const fake = contentRefusal(err);
          if (fake) {
            setProblem(fake.message);
            setProblemIsStorage(false);
            continue;
          }
        }
        const contentType = file.type || 'application/octet-stream';
        setUploading({ name: file.name, percent: 0 });
        try {
          const prepared = await transport().prepareFile({ filename: file.name, contentType, size: file.size });
          await putBlob(prepared.uploadUrl, file, prepared.headers, (loaded) =>
            setUploading({ name: file.name, percent: Math.min(100, Math.round((loaded / file.size) * 100)) })
          );
          const added: StagedFile = { id: prepared.id, objectKey: prepared.id, filename: file.name, contentType, size: file.size, local: file };
          if (!mounted.current) {
            transport().discardFile(added.id).catch(() => {});
            return;
          }
          stagedRef.current = [...stagedRef.current, added];
          setStaged(stagedRef.current);
        } catch (err) {
          // Storage being full is said in the server's own words, with the way to see it.
          const full = quotaRefusal(err);
          if (full) refreshStorage(queryClient);
          if (mounted.current) {
            setProblem(full ?? `Could not add ${file.name}. ${apiErrorMessage(err, 'Try again in a moment.')}`);
            setProblemIsStorage(!!full);
          }
        } finally {
          if (mounted.current) setUploading(null);
        }
      }
    },
    [transport, maxFileBytes, queryClient]
  );

  // One file after another, however they come: a paste or a drop while
  // something is still going up waits its turn.
  const add = useCallback(
    (files: File[]) => {
      queue.current = queue.current.then(() => upload(files));
      return queue.current;
    },
    [upload]
  );

  const remove = useCallback(
    (file: StagedFile) => {
      stagedRef.current = stagedRef.current.filter((f) => f.id !== file.id);
      setStaged(stagedRef.current);
      transport().discardFile(file.id).catch(() => {
        // Best effort: the sweep collects it either way.
      });
    },
    [transport]
  );

  const sent = useCallback(() => {
    stagedRef.current = [];
    setStaged([]);
  }, []);

  const refusedOnSend = useCallback((filename: string, message: string) => {
    stagedRef.current = stagedRef.current.filter((f) => f.filename !== filename);
    setStaged(stagedRef.current);
    setProblem(message);
    setProblemIsStorage(false);
  }, []);

  return {
    enabled: maxFileBytes > 0,
    staged,
    uploading,
    problem,
    problemIsStorage,
    add,
    remove,
    sent,
    refusedOnSend,
    dismissProblem: () => setProblem(''),
  };
}

function ChatPanel({ chat }: { chat: ChatState }) {
  const { messages, loaded, me, setOpen } = chat;
  const people = usePeoplePanel();
  const list = useRef<HTMLOListElement>(null);
  const panel = useRef<HTMLElement>(null);
  const composer = useRef<HTMLDivElement>(null);
  const stuckToBottom = useRef(true);
  const uploads = useUploads(chat.transport, chat.maxFileBytes);
  // Files dragged onto the chat are shared, as the paperclip would.
  const drop = useFileDrop({ enabled: uploads.enabled, onFiles: (files) => void uploads.add(files) });

  // Toasts keep clear of the chat: beside it when it is a column, above where
  // you type when it covers the video.
  useEffect(() => {
    const el = panel.current;
    if (!el) return;
    const root = document.documentElement;
    const place = () => {
      const beside = getComputedStyle(el).position === 'static';
      root.style.setProperty('--toast-right', beside ? `${el.offsetWidth}px` : '0px');
      root.style.setProperty('--toast-lift', beside ? '0px' : `${composer.current?.offsetHeight ?? 0}px`);
    };
    place();
    const observer = new ResizeObserver(place);
    observer.observe(el);
    // Files waiting to be sent make where you type taller.
    if (composer.current) observer.observe(composer.current);
    window.addEventListener('resize', place);
    return () => {
      observer.disconnect();
      window.removeEventListener('resize', place);
      root.style.removeProperty('--toast-right');
      root.style.removeProperty('--toast-lift');
    };
  }, []);

  // New messages come in at the bottom, and the list follows them unless
  // somebody has scrolled up to read something earlier.
  useLayoutEffect(() => {
    const el = list.current;
    if (el && stuckToBottom.current) el.scrollTop = el.scrollHeight;
  }, [messages.length]);

  return (
    <aside
      ref={panel}
      aria-label="Meeting chat"
      className={SIDE_PANEL_CLASS}
      data-testid="meeting-chat"
    >
      {/* In a member's call the chat is a tab beside the people (the Call board). */}
      {people ? (
        <CallPanelTabs active="chat" chatUnread={0} onChat={() => undefined} onClose={() => setOpen(false)} />
      ) : (
        <div className="flex h-11 shrink-0 items-center gap-2 border-b border-border px-3">
          <h2 className="min-w-0 flex-1 truncate text-sm font-semibold">In-call messages</h2>
          <Button variant="ghost" size="icon" className="h-7 w-7" aria-label="Close the chat" onClick={() => setOpen(false)}>
            <X className="h-4 w-4" />
          </Button>
        </div>
      )}
      <p className="shrink-0 border-b border-border bg-muted/50 px-3 py-2 text-xs text-muted-foreground">
        Everyone in the call can see these, guests included. They stay with the call afterwards.
      </p>
      <div className="relative flex min-h-0 flex-1 flex-col" {...drop.zoneProps}>
        <DropOverlay show={drop.dragging} label="Drop to share with everyone in the call" testId="meeting-chat-drop" />
        {/* The call's pictures, stepped through in one viewer, oldest first. */}
        <ImageGallery>
        <ol
          ref={list}
          className="min-h-0 flex-1 space-y-1 overflow-y-auto px-3 py-3"
          aria-live="polite"
          onScroll={(e) => {
            const el = e.currentTarget;
            stuckToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
          }}
        >
          {messages.length === 0 && (
            <li className="py-8 text-center text-sm text-muted-foreground">{loaded ? 'No messages yet.' : 'Loading…'}</li>
          )}
          {messages.map((m, i) => (
            <ChatBubble
              key={m.id}
              message={m}
              prev={messages[i - 1]}
              mine={m.senderId === me}
              // Only a member takes back a file, and only one they sent.
              onRemoveFile={m.senderId === me && !m.guest && chat.removeFile ? chat.removeFile : undefined}
              // A member has a Drive to save a file into; a guest has none.
              member={!!chat.removeFile}
              testId="meeting-chat-message"
            />
          ))}
        </ol>
        </ImageGallery>
        <div ref={composer} className="shrink-0">
          <Composer
            uploads={uploads}
            member={!!chat.removeFile}
            onSend={async (text, files) => {
              stuckToBottom.current = true;
              await chat.send(text, files);
            }}
          />
        </div>
      </div>
    </aside>
  );
}

function Composer({
  uploads,
  onSend,
  member,
}: {
  uploads: Uploads;
  onSend: (text: string, files: string[]) => Promise<void>;
  /** A member has storage of their own to go and look at; a guest does not. */
  member: boolean;
}) {
  const toast = useToast();
  const [text, setText] = useState('');
  const [sending, setSending] = useState(false);
  const box = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);

  useEffect(() => {
    box.current?.focus();
  }, []);

  // As tall as what is written, up to a few lines; formatted text pasted in keeps its formatting.
  const formatting = useFormatting(box, text, setText, { maxHeight: 120 });

  const trimmed = text.trim();
  const tooLong = trimmed.length > MAX_CHAT_MESSAGE;
  const ready = canSend(text, uploads.staged.length, uploads.uploading !== null) && !sending;
  const submit = async () => {
    if (!ready) return;
    setSending(true);
    try {
      await onSend(trimmed, uploads.staged.map((f) => f.id));
      setText('');
      uploads.sent();
    } catch (err) {
      // A file that is not what its name says was thrown away by the server:
      // said under the box, where the file was, and the rest can still go.
      const fake = contentRefusal(err);
      if (fake) uploads.refusedOnSend(fake.filename, fake.message);
      else toast.error(apiErrorMessage(err, 'Could not send the message.'));
    } finally {
      setSending(false);
      box.current?.focus();
    }
  };

  return (
    <form
      className="shrink-0 border-t border-border p-2"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      {uploads.staged.length > 0 && (
        <StagedFiles className="mb-2 px-0.5" files={uploads.staged} onRemove={uploads.remove} />
      )}
      {uploads.uploading && (
        <div
          role="status"
          className="mb-2 rounded-md border border-border bg-muted/40 px-2.5 py-1.5"
          data-testid="meeting-chat-uploading"
        >
          <div className="flex items-center gap-2 text-xs">
            <LoaderCircle className="h-3.5 w-3.5 shrink-0 animate-spin text-muted-foreground" aria-hidden="true" />
            <span className="min-w-0 flex-1 truncate" title={uploads.uploading.name}>
              Uploading {uploads.uploading.name}
            </span>
            <span className="shrink-0 tabular-nums text-muted-foreground">{uploads.uploading.percent}%</span>
          </div>
          <div className="mt-1.5 h-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
            <div className="h-full rounded-full bg-primary transition-[width] duration-200" style={{ width: `${uploads.uploading.percent}%` }} />
          </div>
        </div>
      )}
      <div className="flex items-end gap-1.5 rounded-md border border-input bg-background px-1.5 py-1.5 focus-within:ring-2 focus-within:ring-ring">
        {uploads.enabled && (
          <>
            <input
              ref={picker}
              type="file"
              multiple
              className="hidden"
              aria-label="Attach a picture or file"
              data-testid="meeting-chat-file-input"
              onChange={(e) => {
                const picked = Array.from(e.target.files ?? []);
                e.target.value = '';
                if (picked.length) void uploads.add(picked);
              }}
            />
            <Button
              type="button"
              size="icon"
              variant="ghost"
              className="h-7 w-7 shrink-0 text-muted-foreground hover:text-foreground"
              disabled={uploads.uploading !== null}
              aria-label="Attach a picture or file"
              title="Attach a picture or file"
              onClick={() => picker.current?.click()}
            >
              <Paperclip className="h-4 w-4" />
            </Button>
          </>
        )}
        <textarea
          ref={box}
          rows={1}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onPaste={(e) => {
            // A screenshot on the clipboard is attached, ready to send.
            const pasted = uploads.enabled ? pastedAttachments(e.clipboardData) : [];
            if (pasted.length > 0) {
              e.preventDefault();
              void uploads.add(pasted);
              return;
            }
            formatting.onPaste(e);
          }}
          onKeyDown={(e) => {
            if (formatting.onFormatKey(e)) return;
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void submit();
            }
          }}
          placeholder="Send a message to everyone"
          aria-label="Message to everyone in the call"
          className="max-h-[120px] min-h-[24px] min-w-0 flex-1 resize-none self-center bg-transparent px-0.5 py-0.5 text-sm text-foreground outline-none placeholder:text-muted-foreground"
        />
        <Button
          type="submit"
          size="icon"
          variant="ghost"
          className="h-7 w-7 shrink-0 text-primary"
          disabled={!ready}
          aria-label="Send"
        >
          <SendHorizontal className="h-4 w-4" />
        </Button>
      </div>
      {tooLong && (
        <p className="mt-1 text-xs text-destructive" role="alert">
          {trimmed.length - MAX_CHAT_MESSAGE} characters over the limit of {MAX_CHAT_MESSAGE}.
        </p>
      )}
      {uploads.problem && (
        <p className="mt-1 flex items-start gap-1 text-xs text-destructive" role="alert" data-testid="meeting-chat-file-problem">
          <span className="min-w-0 flex-1 break-anywhere">
            {uploads.problem}
            {uploads.problemIsStorage && member && (
              <>
                {' '}
                <Link to="/settings?tab=storage" className="whitespace-nowrap font-medium underline underline-offset-2">
                  See storage
                </Link>
              </>
            )}
          </span>
          <IconButton label="Dismiss" size="sm" className="-m-1.5 size-6 text-muted-foreground [&_svg]:size-3" onClick={uploads.dismissProblem}>
            <X aria-hidden="true" />
          </IconButton>
        </p>
      )}
    </form>
  );
}

/**
 * One message as its own bubble, with the time it was written, so two messages
 * from the same person still read as two. Your own sit on the right; the name
 * shows once at the start of each run of messages from one person.
 */
function ChatBubble({
  message: m,
  prev,
  mine,
  onRemoveFile,
  member = false,
  testId,
}: {
  message: MeetingChatMessage;
  prev: MeetingChatMessage | undefined;
  mine: boolean;
  /** Present on a message this person sent: each of its files can be taken back. */
  onRemoveFile?: (messageId: string, fileId: string) => Promise<void>;
  /** Read by a member, who can save its files into Drive; a guest cannot. */
  member?: boolean;
  testId?: string;
}) {
  if (m.system) {
    // From TeamUp itself, such as a recording starting: across the chat, not a bubble.
    return (
      <li className={cn('px-2 text-center text-xs text-muted-foreground', prev && 'pt-2')} data-testid={testId} data-system="true">
        {m.content}
      </li>
    );
  }
  const head = startsGroup(prev, m);
  return (
    <li className={cn('flex min-w-0 flex-col', mine ? 'items-end' : 'items-start', head && prev && 'pt-2')} data-testid={testId}>
      {head && (
        <span className="mb-0.5 max-w-full truncate px-1 text-xs font-semibold">
          {mine ? 'You' : m.senderName}
          {m.guest && !mine && <span className="font-normal text-muted-foreground"> (guest)</span>}
        </span>
      )}
      <div
        className={cn(
          'max-w-[85%] rounded-2xl px-3 py-1.5 text-sm',
          mine ? 'bg-primary text-primary-foreground' : 'bg-muted text-foreground',
          head && (mine ? 'rounded-tr-md' : 'rounded-tl-md')
        )}
      >
        {m.content && <RichText text={m.content} onPrimary={mine} />}
        {!!m.files?.length && (
          <ChatFiles
            files={m.files}
            from={{ name: mine ? 'You' : m.senderName, at: m.createdAt, mine }}
            spaced={!!m.content}
            onRemove={onRemoveFile ? (fileId) => onRemoveFile(m.id, fileId) : undefined}
            member={member}
          />
        )}
        <time
          dateTime={m.createdAt}
          title={formatDate(m.createdAt)}
          className={cn('mt-0.5 block text-right text-tiny leading-none tabular-nums', mine ? 'text-primary-foreground/75' : 'text-muted-foreground')}
        >
          {formatTime(m.createdAt)}
        </time>
      </div>
    </li>
  );
}

/**
 * The pictures and files a message carries, as a channel's are shown: a
 * picture shows itself and opens larger, a PDF opens to be read, anything
 * else is a card to download.
 */
function ChatFiles({
  files,
  spaced,
  onRemove,
  member,
  from,
}: {
  files: MeetingChatFile[];
  from: SentBy;
  spaced: boolean;
  onRemove?: (fileId: string) => Promise<void>;
  member: boolean;
}) {
  return (
    <div className={cn('flex min-w-0 flex-col items-start gap-1.5', spaced && 'mt-1.5')} data-testid="meeting-chat-files">
      {files.map((f) => (
        <AttachmentChip
          key={f.id}
          attachment={
            f.removed
              ? { id: f.id, removed: true }
              : { id: f.id, objectKey: f.id, filename: f.filename, contentType: f.contentType, sizeBytes: f.sizeBytes, scan: f.scan ?? null }
          }
          onRemove={onRemove && !f.removed ? () => onRemove(f.id) : undefined}
          saveTo={member && !f.removed ? { kind: 'meetings', id: f.id } : undefined}
          from={from}
        />
      ))}
    </div>
  );
}

/** The chat of a call that is over, read back where its log is, its files opened through the call. */
export function ChatTranscript({ callId, messages }: { callId: string; messages: MeetingChatMessage[] }) {
  const links = useMemo(() => {
    const transport = memberChatTransport(callId);
    return linksOf(() => transport);
  }, [callId]);
  return (
    <FileLinksContext.Provider value={links}>
      <ImageGallery>
        <ol className="max-h-72 space-y-1 overflow-y-auto rounded-md border border-border px-3 py-2" data-testid="call-log-chat">
          {messages.map((m, i) => (
            <ChatBubble key={m.id} message={m} prev={messages[i - 1]} mine={false} member testId="call-log-chat-message" />
          ))}
        </ol>
      </ImageGallery>
    </FileLinksContext.Provider>
  );
}
