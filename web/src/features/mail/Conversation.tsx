import { useCallback, useEffect, useMemo, useState } from 'react';
import { bareName, endedAccessName, endedSentence } from './access';
import { Link, useNavigate } from 'react-router-dom';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, ArrowLeft, CheckCheck, ChevronDown, Download, Forward, HardDrive, ListTodo, LoaderCircle, MailX, Ellipsis, Paperclip, Reply, ReplyAll, Share2, ShieldExclamationPoint, ShieldCheck, Trash } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/shared/components/ui/dropdown-menu';
import { AttachmentChip, type Attachment } from '@/features/files/AttachmentChip';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { useToast } from '@/shared/hooks/useToast';
import { useOpenCompose } from './composeOpen';
import { MakeTaskDialog, ShareToChatDialog, useSaveAttachments } from './MailActions';
import { mailApi } from './api';
import { InviteCard } from './InviteCard';
import { SenderAvatar } from './SenderAvatar';
import { unconfirmedNote } from './senders';
import { MessageFrame, textAsHtml } from './MessageFrame';
import {
  FOLDER_LABEL,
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
  type FolderRole,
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
    <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-md border border-border bg-muted/50 px-3 py-2 text-sm">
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
}: {
  readOnly?: boolean;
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
      <button
        type="button"
        onClick={onToggle}
        data-testid="mail-message-collapsed"
        aria-expanded={false}
        aria-label={`Show message from ${line.who}`}
        className="flex w-full min-w-0 items-center gap-3 rounded-lg border border-border bg-card px-3 py-2 text-left text-sm transition-colors hover:bg-accent"
      >
        <SenderAvatar person={sender} />
        <span className="w-24 shrink-0 truncate font-medium sm:w-32">{line.who}</span>
        <span className="min-w-0 flex-1 truncate text-muted-foreground">{line.said}</span>
        {!!message.attachments?.length && <Paperclip className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-label="Has attachments" />}
        <span className="shrink-0 text-xs text-muted-foreground">{rowTime(message.date)}</span>
      </button>
    );
  }

  return (
    <article data-testid="mail-message" data-unread={message.unread ? 'true' : 'false'} className="rounded-lg border border-border bg-card">
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={true}
        aria-label={`Hide message from ${who}`}
        className="flex w-full min-w-0 items-start gap-3 rounded-t-lg px-3 py-3 text-left hover:bg-accent/50"
      >
        <SenderAvatar person={sender} />
        <span className="min-w-0 flex-1">
          <span className="flex min-w-0 items-baseline gap-2">
            <span className="truncate text-sm font-semibold">{who}</span>
          </span>
          <span className="block truncate text-xs text-muted-foreground" title={recipientsLine(message)}>
            {[sender?.name ? sender.address : '', recipientsLine(message)].filter(Boolean).join(' \u00b7 ')}
          </span>
        </span>
        {/* On a phone the short time leaves the sender's name room; the full date is its title. */}
        <span className="shrink-0 pt-0.5 text-xs text-muted-foreground" title={fullTime(message.date)}>
          <span className="sm:hidden">{rowTime(message.date)}</span>
          <span className="hidden sm:inline">{fullTime(message.date)}</span>
        </span>
        <ChevronDown className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      </button>
      <div className="px-3 pb-3">
        {unconfirmedNote(sender) && (
          <p data-testid="mail-unconfirmed" className="mb-2 flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-amber-900 dark:text-amber-200">
            <ShieldExclamationPoint className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <span className="min-w-0">{unconfirmedNote(sender)}</span>
          </p>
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

/** A conversation's actions: Archive, Move to trash, Report spam (or Not spam) and More. */
export function ActionBar({ folder, actions }: { folder: FolderRole; actions: ConversationActions }) {
  const btn =
    'flex h-12 min-w-0 flex-1 flex-col items-center justify-center gap-0.5 rounded-md px-1 text-[11px] font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground lg:h-9 lg:flex-none lg:flex-row lg:gap-2 lg:px-3 lg:text-sm';
  // Beside the list on a laptop the pane is narrow: the words show only
  // where they fit, and stay the buttons' names for everybody else.
  const label = 'lg:sr-only 2xl:not-sr-only';
  return (
    <div
      role="toolbar"
      aria-label="Conversation actions"
      className="flex shrink-0 items-stretch gap-1 border-t border-border bg-card px-2 py-1 lg:order-first lg:items-center lg:border-b lg:border-t-0 lg:py-1.5"
    >
      {offersArchive(folder) && (
        <button type="button" className={btn} title="Archive" onClick={actions.archive}>
          <Archive className="h-5 w-5 lg:h-4 lg:w-4" aria-hidden="true" />
          <span className={label}>Archive</span>
        </button>
      )}
      {folder !== 'trash' && offersMoves(folder) && (
        <button type="button" className={btn} title="Move to trash" onClick={actions.trash}>
          <Trash className="h-5 w-5 lg:h-4 lg:w-4" aria-hidden="true" />
          <span className={label}>Move to trash</span>
        </button>
      )}
      {folder === 'junk' ? (
        <button type="button" className={btn} title="Not spam" onClick={actions.notSpam}>
          <ShieldCheck className="h-5 w-5 lg:h-4 lg:w-4" aria-hidden="true" />
          <span className={label}>Not spam</span>
        </button>
      ) : (
        folder !== 'sent' &&
        folder !== 'drafts' && (
          <button type="button" className={btn} title="Report spam" onClick={actions.spam}>
            <MailX className="h-5 w-5 lg:h-4 lg:w-4" aria-hidden="true" />
            <span className={label}>Report spam</span>
          </button>
        )
      )}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" className={btn} aria-label="More" title="More">
            <Ellipsis className="h-5 w-5 lg:h-4 lg:w-4" aria-hidden="true" />
            <span className={label}>More</span>
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" side="top" className="min-w-52">
          <DropdownMenuItem onSelect={actions.markUnread}>Mark unread</DropdownMenuItem>
          {folder !== 'inbox' && offersMoves(folder) && <DropdownMenuItem onSelect={actions.toInbox}>Move to Inbox</DropdownMenuItem>}
          {folder !== 'archive' && offersMoves(folder) && <DropdownMenuItem onSelect={actions.toArchive}>Move to Archive</DropdownMenuItem>}
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={actions.makeTask}>
            <ListTodo className="mr-2 h-4 w-4" aria-hidden="true" />
            Make a task
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={actions.share}>
            <Share2 className="mr-2 h-4 w-4" aria-hidden="true" />
            Share to chat
          </DropdownMenuItem>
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
    </div>
  );
}

/** What the right-hand pane says before anything is opened. */
export function NothingOpen() {
  return (
    <div className="hidden h-full flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-muted-foreground lg:flex">
      <MailX className="h-8 w-8 opacity-40" aria-hidden="true" />
      <p className="text-sm">Select a conversation to read it.</p>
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
}: {
  box: string;
  folder: FolderRole;
  threadId: string;
  q: string;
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
    }),
    [toList, move, mark, threadId, data, box, subject, newest, saving.start]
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

  return (
    <section data-testid="mail-conversation" aria-label={subject} className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-background">
      <div className="flex shrink-0 items-center gap-2 border-b border-border px-2 py-2 lg:px-6 lg:py-3">
        <Link
          to={mailHref(box, folder, undefined, q)}
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground lg:hidden"
          aria-label={`Back to ${FOLDER_LABEL[folder]}`}
        >
          <ArrowLeft className="h-5 w-5" aria-hidden="true" />
        </Link>
        <h2 className="min-w-0 flex-1 truncate text-base font-semibold lg:text-lg" title={subject}>
          {subject}
        </h2>
        {data && data.length > 1 && <span className="shrink-0 text-xs text-muted-foreground">{data.length} messages</span>}
      </div>

      <div className="flex min-h-0 flex-1 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          <div className="mx-auto w-full max-w-4xl space-y-2 px-3 py-3 lg:px-6 lg:py-4">
            {isLoading && !data && (
              <div className="flex items-center justify-center py-12 text-muted-foreground" role="status">
                <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
                Loading
              </div>
            )}
            {error && !data && (reading || accessEnded) && mailStatus(error) === 404 ? (
              <div className="rounded-lg border border-border bg-card p-4 text-sm" role="status" data-testid="access-ended">
                <p>{endedSentence(bareName(here?.name || here?.address || accessEnded || ''))}</p>
              </div>
            ) : (
              error &&
              !data && (
                <div className="rounded-lg border border-border bg-card p-4 text-sm" role="alert">
                  <p>{mailError(error, 'Could not open that conversation.')}</p>
                  <Button size="sm" variant="outline" className="mt-3" onClick={() => void refetch()}>
                    Try again
                  </Button>
                </div>
              )
            )}
            {shared && newest && (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-sm" data-testid="shared-bar">
                {handled ? (
                  <span className="min-w-0 flex-1 basis-40 font-medium" data-testid="handled-line">
                    {handledLine(handled)}
                  </span>
                ) : (
                  <span className="min-w-0 flex-1 basis-40 text-muted-foreground">Not handled yet.</span>
                )}
                {handled?.state !== 'handled' && (
                  <Button type="button" size="sm" variant="outline" className="h-9 shrink-0 gap-2" disabled={marking} onClick={() => void markHandled()}>
                    {marking ? <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" /> : <CheckCheck className="h-4 w-4" aria-hidden="true" />}
                    Mark handled
                  </Button>
                )}
              </div>
            )}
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
              />
            ))}
            {newest && folder !== 'drafts' && mayAnswer(here) && (
              <div role="group" aria-label="Answer" className="flex flex-wrap gap-2 pt-1">
                <Button type="button" variant="outline" className="h-10 gap-2" onClick={() => void compose('reply', newest)}>
                  <Reply className="h-4 w-4" aria-hidden="true" />
                  Reply
                </Button>
                <Button type="button" variant="outline" className="h-10 gap-2" onClick={() => void compose('all', newest)}>
                  <ReplyAll className="h-4 w-4" aria-hidden="true" />
                  Reply all
                </Button>
                <Button type="button" variant="outline" className="h-10 gap-2" onClick={() => void compose('forward', newest)}>
                  <Forward className="h-4 w-4" aria-hidden="true" />
                  Forward
                </Button>
              </div>
            )}
          </div>
        </div>
        {!reading && <ActionBar folder={folder} actions={actions} />}
      </div>
      {dialog === 'task' && newest && <MakeTaskDialog box={box} message={newest} onClose={() => setDialog(null)} />}
      {dialog === 'share' && newest && <ShareToChatDialog box={box} message={newest} onClose={() => setDialog(null)} />}
      {saving.element}
    </section>
  );
}
