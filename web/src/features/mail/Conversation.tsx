import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { bareName, endedAccessName, endedSentence, firstName } from './access';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { useAuthStore } from '@/shared/store/authStore';
import { Link, useNavigate } from 'react-router-dom';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, ArrowLeft, Bookmark, BookmarkCheck, CheckCheck, ChevronDown, ChevronUp, Download, Eye, Forward, HardDrive, ListTodo, LoaderCircle, Mail, MailOpen, OctagonAlert, Ellipsis, Paperclip, Reply, ReplyAll, Share2, ShieldExclamationPoint, ShieldCheck, Trash } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';
import { Badge } from '@teamup/ui/badge';
import { Banner } from '@teamup/ui/banner';
import { EmptyState } from '@teamup/ui/empty-state';
import { Skeleton, useDelayedFlag } from '@teamup/ui/skeleton';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { AttachmentChip, type Attachment } from '@/features/files/AttachmentChip';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { useToast } from '@teamup/ui/use-toast';
import { useOpenCompose } from './composeOpen';
import { useSaveToggle } from '@/features/saved/useSaved';
import { MakeTaskDialog, ShareToChatDialog, useSaveAttachments } from './MailActions';
import { mailApi } from './api';
import { InviteCard } from './InviteCard';
import { SenderAvatar } from './SenderAvatar';
import { unconfirmedNote } from './senders';
import { MessageFrame, textAsHtml } from './MessageFrame';
import {
  folderLabel,
  collapsedLine,
  frameTitle,
  fullTime,
  mailHref,
  offersArchive,
  offersMoves,
  peopleOf,
  rowTime,
  personLabel,
  subjectLine,
  type FolderKey,
  type MailMessage,
  type Person,
} from './list';
import { refreshMail, threadKey, useMailMoves } from './moves';
import { MAIL_KEYS, attachmentUrl, mailError, mailReadApi, mailStatus, mailUnreachable, rawUrl, useMailBoxes } from './readApi';
import { handledLine, isAccess, isShared, mayAnswer, type Handled } from './shared';

/** Conversations opened in this tab, so only the first load marks mail read: a refresh must not undo Mark unread. */
const opened = new Set<string>();

/** The actions that apply to a whole conversation, shared by the bar and the keyboard. */
export interface ConversationActions {
  archive: () => void;
  trash: () => void;
  spam: () => void;
  notSpam: () => void;
  markUnread: () => void;
  toInbox: () => void;
  toArchive: () => void;
  download: () => void;
  /** Make a task, Share to chat and Save attachments to Drive act on the newest message. */
  makeTask: () => void;
  share: () => void;
  /** Absent when the newest message has no attachments: there is nothing to save. */
  saveAttachments?: () => void;
  /** Save for later, private to whoever saves it; absent until the conversation is loaded. */
  saveForLater?: { saved: boolean; toggle: () => void };
}

function addressList(people: Person[] | undefined): string {
  return (people ?? []).map((p) => personLabel(p)).join(', ');
}

/** "to me", "to Ravi Kumar, Asha Patel" under a message's sender. */
function recipientsLine(m: MailMessage): string {
  const to = addressList(m.to);
  const cc = addressList(m.cc);
  if (!to && !cc) return '';
  return [to && `to ${to}`, cc && `cc ${cc}`].filter(Boolean).join('; ');
}

function AttachmentRow({ box, message, readOnly }: { box: string; message: MailMessage; readOnly?: boolean }) {
  const links: FileLinks = useCallback(async (file) => attachmentUrl(box, message.id, file.objectKey), [box, message.id]);
  const sender = peopleOf(message.from)[0];
  if (!message.attachments?.length) return null;
  return (
    <FileLinksContext.Provider value={links}>
      <div className="mt-3 flex flex-wrap items-start gap-2" data-testid="mail-attachments">
        {message.attachments.map((a) => {
          // The server says what it shows in place; anything else is a plain
          // file, so no thumbnail is tried for bytes it will only download.
          const contentType = a.inline === false ? 'application/octet-stream' : a.type;
          const file: Attachment = { id: a.id, objectKey: a.id, filename: a.name, contentType, sizeBytes: a.size };
          return (
            <AttachmentChip
              key={a.id}
              attachment={file}
              from={{ name: personLabel(sender), at: message.date }}
              // Saved from the mail server into Drive: the mail keeps its attachment.
              saveTo={readOnly ? undefined : { save: (folderId) => mailApi.saveAttachments(box, message.id, { attachmentIds: [a.id], folderId }) }}
            />
          );
        })}
      </div>
    </FileLinksContext.Provider>
  );
}

/** Outside pictures held back; "Always" only for a sender the server vouches for, since a From line alone could be anybody's. */
function PicturesBar({ onShow, onAlways, sender }: { onShow: () => void; onAlways?: () => Promise<void>; sender: string }) {
  const [busy, setBusy] = useState(false);
  return (
    <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg bg-muted px-3 py-2 text-small">
      <ShieldExclamationPoint className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span className="min-w-0 flex-1 basis-40 text-muted-foreground">Pictures in this message are not shown.</span>
      <div className="flex min-w-0 max-w-full flex-wrap gap-2">
        <Button size="sm" variant="outline" className="h-8" onClick={onShow}>
          Show pictures
        </Button>
        {onAlways && (
          <Button
            size="sm"
            variant="outline"
            className="h-auto min-h-8 max-w-full whitespace-normal py-1 text-left"
            disabled={busy}
            title={`Always show pictures from ${sender}`}
            onClick={() => {
              setBusy(true);
              void onAlways().finally(() => setBusy(false));
            }}
          >
            {busy ? <LoaderCircle className="mr-2 h-3.5 w-3.5 animate-spin" aria-hidden="true" /> : <ShieldCheck className="mr-2 h-3.5 w-3.5 shrink-0" aria-hidden="true" />}
            Always show pictures from this sender
          </Button>
        )}
      </div>
    </div>
  );
}

function MessageView({
  box,
  message,
  open,
  onToggle,
  pictures,
  onShowPictures,
  readOnly,
  onAnswer,
}: {
  readOnly?: boolean;
  /** Reply, Reply all and Forward beside the message's time on a laptop (MailMain board); absent where the person may not answer. */
  onAnswer?: (kind: 'reply' | 'all' | 'forward') => void;
  box: string;
  message: MailMessage;
  open: boolean;
  onToggle: () => void;
  pictures: boolean;
  onShowPictures: (always?: Person) => Promise<void> | void;
}) {
  const sender = peopleOf(message.from)[0];
  const who = personLabel(sender) || 'Unknown sender';

  if (!open) {
    const line = collapsedLine(message);
    return (
      <Button
        variant="ghost"
        onClick={onToggle}
        data-testid="mail-message-collapsed"
        aria-expanded={false}
        aria-label={`Show message from ${line.who}`}
        className="h-auto w-full min-w-0 justify-start gap-3 rounded-none px-1 py-3 text-left font-normal"
      >
        <SenderAvatar person={sender} />
        <span className="w-24 shrink-0 truncate text-small font-semibold sm:w-32">{line.who}</span>
        <span className="min-w-0 flex-1 truncate text-small text-muted-foreground">{line.said}</span>
        {!!message.attachments?.length && <Paperclip className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-label="Has attachments" />}
        <span className="shrink-0 text-caption text-muted-foreground">{rowTime(message.date)}</span>
      </Button>
    );
  }

  return (
    <article data-testid="mail-message" data-unread={message.unread ? 'true' : 'false'} className="py-2">
      <div className="flex min-w-0 items-start gap-1">
      <Button
        variant="ghost"
        onClick={onToggle}
        aria-expanded={true}
        aria-label={`Hide message from ${who}`}
        className="h-auto min-w-0 flex-1 items-start justify-start gap-3 whitespace-normal rounded-md px-1 py-2 text-left font-normal"
      >
        <SenderAvatar person={sender} className="h-10 w-10" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-body font-semibold">{who}</span>
          <span className="block truncate text-small text-muted-foreground" title={recipientsLine(message)}>
            {[sender?.name ? sender.address : '', recipientsLine(message)].filter(Boolean).join(' \u00b7 ')}
          </span>
        </span>
        {/* On a phone the short time leaves the sender's name room; the full date is its title. */}
        <span className="shrink-0 pt-0.5 text-caption text-muted-foreground" title={fullTime(message.date)}>
          <span className="sm:hidden">{rowTime(message.date)}</span>
          <span className="hidden sm:inline">{fullTime(message.date)}</span>
        </span>
        <ChevronDown className={cn('mt-0.5 h-4 w-4 shrink-0 text-muted-foreground', onAnswer && 'lg:hidden')} aria-hidden="true" />
      </Button>
      {onAnswer && (
        <span className="hidden shrink-0 items-center pt-1 lg:flex">
          <IconButton label="Reply" title="Reply · R" size="sm" className="text-muted-foreground" onClick={() => onAnswer('reply')}>
            <Reply aria-hidden="true" />
          </IconButton>
          <IconButton label="Reply all" title="Reply all · A" size="sm" className="text-muted-foreground" onClick={() => onAnswer('all')}>
            <ReplyAll aria-hidden="true" />
          </IconButton>
          <IconButton label="Forward" title="Forward · F" size="sm" className="text-muted-foreground" onClick={() => onAnswer('forward')}>
            <Forward aria-hidden="true" />
          </IconButton>
        </span>
      )}
      </div>
      <div className="pb-2 pl-1 sm:pl-14">
        {unconfirmedNote(sender) && (
          <Banner tone="warning" className="mb-2">
            <span data-testid="mail-unconfirmed" className="min-w-0">
              {unconfirmedNote(sender)}
            </span>
          </Banner>
        )}
        {message.hasOutsidePictures && !pictures && !readOnly && (
          <PicturesBar
            sender={who}
            onShow={() => void onShowPictures()}
            onAlways={
              message.senderVerified && !readOnly
                ? async () => {
                    if (sender) await onShowPictures(sender);
                  }
                : undefined
            }
          />
        )}
        <MessageFrame
          html={message.html?.trim() ? message.html : textAsHtml(message.text ?? '')}
          plain={!message.html?.trim()}
          title={frameTitle(sender)}
        />
        {message.invite && <InviteCard invite={message.invite} />}
        <AttachmentRow box={box} message={message} readOnly={readOnly} />
      </div>
    </article>
  );
}

/** A conversation's actions: Archive, Move to trash, Report spam (or Not spam), Mark unread and More. */
export interface ListPosition {
  words: string;
  newer?: () => void;
  older?: () => void;
}

export function ActionBar({ folder, actions, back, position }: { folder: FolderKey; actions: ConversationActions; back?: ReactNode; position?: ListPosition }) {
  // Beside the list on a laptop the pane is narrow: the words show where they fit, and stay the buttons' names.
  const word = 'sr-only min-[1360px]:not-sr-only';
  const btn = 'shrink-0 px-2 text-muted-foreground hover:text-foreground min-[1360px]:px-3';
  return (
    <div role="toolbar" aria-label="Conversation actions" className="flex shrink-0 items-center gap-0.5 border-b border-border px-2 py-1.5 lg:px-4">
      {back}
      <span className="flex-1 lg:hidden" />
      {offersArchive(folder) && (
        <Button variant="ghost" size="sm" className={btn} aria-label="Archive" title="Archive · E" onClick={actions.archive}>
          <Archive aria-hidden="true" />
          <span className={word}>Archive</span>
        </Button>
      )}
      {folder !== 'trash' && offersMoves(folder) && (
        <Button variant="ghost" size="sm" className={btn} aria-label="Move to trash" title="Move to trash · #" onClick={actions.trash}>
          <Trash aria-hidden="true" />
          <span className={word}>Trash</span>
        </Button>
      )}
      {folder === 'junk' ? (
        <Button variant="ghost" size="sm" className={btn} aria-label="Not spam" title="Not spam" onClick={actions.notSpam}>
          <ShieldCheck aria-hidden="true" />
          <span className={word}>Not spam</span>
        </Button>
      ) : (
        folder !== 'sent' &&
        folder !== 'drafts' && (
          <Button variant="ghost" size="sm" className={btn} aria-label="Report spam" title="Report spam" onClick={actions.spam}>
            <OctagonAlert aria-hidden="true" />
            <span className={word}>Spam</span>
          </Button>
        )
      )}
      <span className="mx-1 hidden h-5 w-px bg-border lg:block" aria-hidden="true" />
      <IconButton label="Mark unread" title="Mark unread · Shift+U" size="sm" className="text-muted-foreground" onClick={actions.markUnread}>
        <MailOpen aria-hidden="true" />
      </IconButton>
      {/* On a laptop Make a task and Share to chat are a click away (MailMain board); More keeps them too. */}
      <IconButton label="Make a task" title="Make a task · T" size="sm" className="hidden text-muted-foreground lg:inline-flex" onClick={actions.makeTask}>
        <ListTodo aria-hidden="true" />
      </IconButton>
      <IconButton label="Share to chat" size="sm" className="hidden text-muted-foreground lg:inline-flex" onClick={actions.share}>
        <Share2 aria-hidden="true" />
      </IconButton>
      {actions.saveForLater && (
        <IconButton
          label={actions.saveForLater.saved ? 'Remove from Saved' : 'Save for later'}
          aria-pressed={actions.saveForLater.saved}
          size="sm"
          className={cn('hidden lg:inline-flex', actions.saveForLater.saved ? 'text-primary' : 'text-muted-foreground')}
          onClick={actions.saveForLater.toggle}
        >
          {actions.saveForLater.saved ? <BookmarkCheck aria-hidden="true" /> : <Bookmark aria-hidden="true" />}
        </IconButton>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <IconButton label="More" size="sm" className="text-muted-foreground">
            <Ellipsis aria-hidden="true" />
          </IconButton>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-52">
          {folder !== 'inbox' && offersMoves(folder) && <DropdownMenuItem onSelect={actions.toInbox}>Move to Inbox</DropdownMenuItem>}
          {folder !== 'archive' && offersMoves(folder) && <DropdownMenuItem onSelect={actions.toArchive}>Move to Archive</DropdownMenuItem>}
          {offersMoves(folder) && <DropdownMenuSeparator />}
          <DropdownMenuItem onSelect={actions.makeTask}>
            <ListTodo className="mr-2 h-4 w-4" aria-hidden="true" />
            Make a task
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={actions.share}>
            <Share2 className="mr-2 h-4 w-4" aria-hidden="true" />
            Share to chat
          </DropdownMenuItem>
          {actions.saveForLater && (
            <DropdownMenuItem onSelect={actions.saveForLater.toggle}>
              {actions.saveForLater.saved ? <BookmarkCheck className="mr-2 h-4 w-4" aria-hidden="true" /> : <Bookmark className="mr-2 h-4 w-4" aria-hidden="true" />}
              {actions.saveForLater.saved ? 'Remove from Saved' : 'Save for later'}
            </DropdownMenuItem>
          )}
          {actions.saveAttachments && (
            <DropdownMenuItem onSelect={actions.saveAttachments}>
              <HardDrive className="mr-2 h-4 w-4" aria-hidden="true" />
              Save attachments to Drive
            </DropdownMenuItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={actions.download}>
            <Download className="mr-2 h-4 w-4" aria-hidden="true" />
            Download message
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {position?.words && (
        // Where this conversation is in the list, and the ones beside it (MailMain board): on a laptop only.
        <span className="ml-auto hidden items-center gap-0.5 lg:flex">
          <span data-testid="list-position" className="mr-1 whitespace-nowrap text-small text-muted-foreground">
            {position.words}
          </span>
          <IconButton label="Newer conversation" title="Newer conversation · K" size="sm" className="text-muted-foreground" disabled={!position.newer} onClick={position.newer}>
            <ChevronUp aria-hidden="true" />
          </IconButton>
          <IconButton label="Older conversation" title="Older conversation · J" size="sm" className="text-muted-foreground" disabled={!position.older} onClick={position.older}>
            <ChevronDown aria-hidden="true" />
          </IconButton>
        </span>
      )}
    </div>
  );
}

/** A conversation on its way: nothing for a short wait, then blocks in the shape of a message. */
function ConversationSkeleton() {
  const shown = useDelayedFlag(true);
  return (
    <div role="status" aria-label="Loading the conversation" aria-busy="true" className="space-y-3">
      {shown && (
        <>
          <div className="flex items-center gap-3">
            <Skeleton className="h-10 w-10 rounded-full" />
            <div className="flex-1 space-y-2">
              <Skeleton className="h-3.5 w-1/3" />
              <Skeleton className="h-3 w-1/2" />
            </div>
          </div>
          <Skeleton className="h-3.5 w-full" />
          <Skeleton className="h-3.5 w-11/12" />
          <Skeleton className="h-3.5 w-2/3" />
        </>
      )}
    </div>
  );
}

/** What the right-hand pane says before anything is opened. */
export function NothingOpen() {
  return (
    <div className="hidden h-full flex-1 items-center justify-center lg:flex">
      <EmptyState icon={<Mail />} title="Nothing open">
        Choose a conversation to read it. J and K move through the list.
      </EmptyState>
    </div>
  );
}

/**
 * An opened conversation: its messages, one line each except the newest and
 * the unread, and the actions that move it.
 */
export function Conversation({
  box,
  folder,
  threadId,
  q,
  position,
}: {
  box: string;
  folder: FolderKey;
  threadId: string;
  q: string;
  /** Where it is in the list, "3 of 40", and the way to the newer and older conversations beside it. */
  position?: ListPosition;
}) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const toast = useToast();
  const [pictures, setPictures] = useState(false);
  const [openIds, setOpenIds] = useState<Set<string>>(new Set());
  const [known, setKnown] = useState<Set<string>>(new Set());
  const { move, mark } = useMailMoves(box, folder);
  const { compose } = useOpenCompose(box);

  // Another conversation is a fresh start.
  useEffect(() => {
    setPictures(false);
    setOpenIds(new Set());
    setKnown(new Set());
    const key = `${box}/${threadId}`;
    return () => {
      opened.delete(key);
    };
  }, [box, threadId]);

  const boxes = useMailBoxes();
  const here = boxes.data?.find((b) => b.id === box);
  const accessEnded = endedAccessName(box);
  const shared = isShared(here);
  // A mailbox opened for reading: nothing is marked read, nothing can be changed.
  const reading = isAccess(here);
  const [dialog, setDialog] = useState<'task' | 'share' | null>(null);
  const [marked, setMarked] = useState<Handled | null>(null);
  const [marking, setMarking] = useState(false);
  const { data: view, error, isLoading, refetch } = useQuery({
    queryKey: threadKey(box, threadId, pictures, folder),
    queryFn: async () => {
      const key = `${box}/${threadId}`;
      const peek = opened.has(key) || reading;
      const messages = await mailReadApi.thread(box, threadId, { peek, pictures, folder });
      if (!peek) {
        opened.add(key);
        // Opening read it, here and in IMAP: the list and the badge follow.
        refreshMail(client);
      }
      return messages;
    },
    staleTime: 0,
    gcTime: 60_000,
    refetchOnMount: 'always',
    // In a mailbox whose reading is recorded, coming back to the window is not reading it again.
    refetchOnWindowFocus: !reading && here?.kind !== 'left',
    placeholderData: keepPreviousData,
    retry: (count, err) => !mailUnreachable(err) && !(reading && mailStatus(err) === 404) && count < 1,
  });

  const data = view?.messages;
  const handled = view?.handled ?? marked;

  // The newest message and every unread one start open; one that arrives later opens too.
  useEffect(() => {
    if (!data) return;
    const fresh = data.filter((m) => !known.has(m.id));
    if (fresh.length === 0) return;
    // A message that arrives while the conversation is open is read by
    // being shown: the refetch only peeked, so it is marked read here.
    const arrivedUnread = known.size > 0 && !reading ? fresh.filter((m) => m.unread).map((m) => m.id) : [];
    if (arrivedUnread.length > 0) {
      void mailReadApi
        .flags(box, { ids: arrivedUnread }, true)
        .then(() => refreshMail(client))
        .catch(() => undefined);
    }
    setKnown((prev) => new Set([...prev, ...fresh.map((m) => m.id)]));
    setOpenIds((prev) => {
      const next = new Set(prev);
      data.forEach((m, i) => {
        if (!known.has(m.id) && (m.unread || i === data.length - 1)) next.add(m.id);
      });
      return next;
    });
  }, [data, known, box, client, reading]);

  const newest = data?.[data.length - 1];
  const myName = useAuthStore((st) => st.user?.name);
  const replyTo = newest ? peopleOf(newest.from)[0] : undefined;
  const replyWords = `Reply to ${firstName(replyTo?.name || replyTo?.address || '')}`;
  const saving = useSaveAttachments(box, newest);
  const subject = data ? subjectLine(newest?.subject ?? data[0]?.subject) : '';

  const toList = useCallback(() => void navigate(mailHref(box, folder, undefined, q)), [navigate, box, folder, q]);

  const markHandled = async () => {
    setMarking(true);
    try {
      const h = await mailReadApi.markHandled(box, threadId);
      setMarked(h);
      void client.invalidateQueries({ queryKey: MAIL_KEYS.thread });
    } catch (err) {
      toast.error(mailError(err, 'Could not mark that handled.'));
    } finally {
      setMarking(false);
    }
  };

  // An email is saved as "<folder>/<thread>" in its mailbox, so it opens where it was.
  const saveLater = useSaveToggle(data?.length ? { kind: 'email', itemId: `${folder}/${threadId}`, place: box, label: subject } : null);
  const saveToggle = saveLater.toggle;
  const actions: ConversationActions = useMemo(
    () => ({
      archive: () => {
        toList();
        void move([threadId], 'archive');
      },
      trash: () => {
        toList();
        void move([threadId], 'trash');
      },
      spam: () => {
        toList();
        void move([threadId], 'junk');
      },
      notSpam: () => {
        toList();
        void move([threadId], 'notjunk');
      },
      toInbox: () => {
        toList();
        void move([threadId], 'inbox', false);
      },
      toArchive: () => {
        toList();
        void move([threadId], 'archive');
      },
      markUnread: () => {
        toList();
        void mark([threadId], false);
      },
      download: () => {
        const last = data?.[data.length - 1];
        if (!last) return;
        const a = document.createElement('a');
        a.href = rawUrl(box, last.id);
        a.download = `${subject.replace(/[\\/:*?"<>|]+/g, ' ').trim() || 'message'}.eml`;
        a.rel = 'noopener';
        document.body.appendChild(a);
        a.click();
        a.remove();
      },
      makeTask: () => setDialog('task'),
      share: () => setDialog('share'),
      saveAttachments: newest?.attachments?.length ? saving.start : undefined,
      saveForLater: data?.length ? { saved: saveLater.saved, toggle: () => void saveToggle() } : undefined,
    }),
    [toList, move, mark, threadId, data, box, subject, newest, saving.start, saveLater.saved, saveToggle]
  );

  const showPictures = async (always?: Person) => {
    if (always) {
      try {
        await mailReadApi.trustSender(always.address);
        void client.invalidateQueries({ queryKey: MAIL_KEYS.prefs });
      } catch (err) {
        toast.error(mailError(err, 'Could not remember that sender.'));
      }
    }
    setPictures(true);
  };

  const backLink = (
    <Button asChild variant="ghost" size="icon" className="shrink-0 lg:hidden">
      <Link to={mailHref(box, folder, undefined, q)} aria-label={`Back to ${folderLabel(folder)}`}>
        <ArrowLeft aria-hidden="true" />
      </Link>
    </Button>
  );

  return (
    <section data-testid="mail-conversation" aria-label={subject} className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-background">
      {reading ? (
        <div className="flex shrink-0 items-center border-b border-border px-2 py-1.5 lg:hidden">{backLink}</div>
      ) : (
        <ActionBar folder={folder} actions={actions} back={backLink} position={position} />
      )}

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <div className="mx-auto w-full max-w-4xl px-4 py-4 lg:px-6 lg:py-5">
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            <h2 className="min-w-0 break-words text-section font-bold" title={subject}>
              {subject}
            </h2>
            {data && <Badge variant="secondary">{shared ? here?.name || here?.address : folderLabel(folder, here?.otherFolders)}</Badge>}
            {data && data.length > 1 && <span className="ml-auto shrink-0 text-small text-muted-foreground">{data.length} messages</span>}
          </div>
          {reading && (
            <p className="mt-1 flex items-center gap-2 text-small text-muted-foreground" data-testid="read-only-note">
              <Eye className="h-4 w-4 shrink-0" aria-hidden="true" />
              Read-only: you cannot reply, archive or delete here.
            </p>
          )}

          <div className="mt-4 space-y-3">
            {isLoading && !data && <ConversationSkeleton />}
            {error && !data && (reading || accessEnded) && mailStatus(error) === 404 ? (
              <div className="rounded-lg border border-border bg-card p-4 text-small" role="status" data-testid="access-ended">
                <p>{endedSentence(bareName(here?.name || here?.address || accessEnded || ''))}</p>
              </div>
            ) : (
              error &&
              !data && (
                <Banner tone="danger" action={<Button size="sm" variant="outline" onClick={() => void refetch()}>Try again</Button>}>
                  <span role="alert">{mailError(error, 'Could not open that conversation.')}</span>
                </Banner>
              )
            )}
            {shared && newest && (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg bg-muted px-3 py-2 text-small" data-testid="shared-bar">
                {handled ? (
                  <span className="flex min-w-0 flex-1 basis-40 items-center gap-2 font-medium" data-testid="handled-line">
                    <CheckCheck className="h-4 w-4 shrink-0 text-success" aria-hidden="true" />
                    {handledLine(handled)}
                  </span>
                ) : (
                  <span className="flex min-w-0 flex-1 basis-40 items-center gap-2 font-medium">
                    <span className="h-2 w-2 shrink-0 rounded-full bg-warning" aria-hidden="true" />
                    Not handled yet.
                  </span>
                )}
                {handled?.state !== 'handled' && (
                  <Button type="button" size="sm" className="shrink-0 bg-success text-success-foreground hover:bg-success/90" busy={marking} onClick={() => void markHandled()}>
                    <CheckCheck aria-hidden="true" />
                    Mark handled
                  </Button>
                )}
              </div>
            )}
            <div className="divide-y divide-border">
              {data?.map((m) => (
                <MessageView
                  key={m.id}
                  box={box}
                  message={m}
                  open={openIds.has(m.id)}
                  onToggle={() =>
                    setOpenIds((prev) => {
                      const next = new Set(prev);
                      if (next.has(m.id)) next.delete(m.id);
                      else next.add(m.id);
                      return next;
                    })
                  }
                  pictures={pictures}
                  onShowPictures={showPictures}
                  readOnly={reading}
                  onAnswer={folder !== 'drafts' && mayAnswer(here) ? (kind) => void compose(kind, m) : undefined}
                />
              ))}
            </div>
            {newest && folder !== 'drafts' && mayAnswer(here) && (
              // On a laptop the answer starts inside the conversation, under its newest message (MailMain board).
              <div role="group" aria-label="Answer" className="hidden items-center gap-2.5 rounded-xl border border-input px-3 py-2.5 lg:flex">
                <UserAvatar name={myName} className="size-7 text-tiny" decorative />
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => void compose('reply', newest)}
                  className="h-8 min-w-0 flex-1 justify-start truncate px-1 text-body font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
                >
                  {replyWords}…
                </Button>
                <Button type="button" variant="outline" size="sm" className="shrink-0 gap-1.5" onClick={() => void compose('all', newest)}>
                  <ReplyAll aria-hidden="true" />
                  Reply all
                </Button>
                <Button type="button" variant="outline" size="sm" className="shrink-0 gap-1.5" onClick={() => void compose('forward', newest)}>
                  <Forward aria-hidden="true" />
                  Forward
                </Button>
              </div>
            )}
          </div>
        </div>
      </div>
      {newest && folder !== 'drafts' && mayAnswer(here) && (
        // On a phone: Reply to Mia, Reply all and Forward in a bar at the foot (PhoneMailRead board).
        <div role="group" aria-label="Answer" className="flex shrink-0 items-center gap-2 border-t border-border px-3 py-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] lg:hidden">
          <Button type="button" variant="outline" className="h-11 min-w-0 flex-1 justify-start gap-2 rounded-full text-muted-foreground" onClick={() => void compose('reply', newest)}>
            <Reply aria-hidden="true" />
            <span className="truncate">{replyWords}</span>
          </Button>
          <IconButton label="Reply all" variant="outline" className="size-11 rounded-full" onClick={() => void compose('all', newest)}>
            <ReplyAll aria-hidden="true" />
          </IconButton>
          <IconButton label="Forward" variant="outline" className="size-11 rounded-full" onClick={() => void compose('forward', newest)}>
            <Forward aria-hidden="true" />
          </IconButton>
        </div>
      )}
      {dialog === 'task' && newest && <MakeTaskDialog box={box} message={newest} onClose={() => setDialog(null)} />}
      {dialog === 'share' && newest && <ShareToChatDialog box={box} message={newest} onClose={() => setDialog(null)} />}
      {saving.element}
    </section>
  );
}
