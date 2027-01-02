import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Check, HardDrive, LinkHorizontal, LoaderCircle, Maximize2, Minimize2, Minus, Paperclip, Send, ShieldAlert, Trash, X } from 'lucide-react';
import { UNDO_SEND_MS, holdWords, undoSend } from './undoSend';
import { IS_MAC } from '@/shared/shortcuts/keys';
import { Button, IconButton } from '@teamup/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { formatBytes } from '@/features/storage/storage';
import { quotaRefusal } from '@/features/storage/api';
import { DriveFilePicker } from '@/features/drive/DriveFilePicker';
import { uploadToDrive, useSpaces } from '@/features/drive/api';
import { useMailMe } from './api';
import { BodyEditor, FormatBar, type BodyEditorHandle } from './BodyEditor';
import {
  composeTitle,
  OUTSIDE_DRIVE_WARNING,
  attachmentsTotal,
  fromGone,
  outsideWarning,
  ownDomainsOf,
  recipientCount,
  saveState,
  sizeSum,
  splitByLimit,
  tooBigName,
  tooBigSentence,
  tooManyRecipients,
  type Recipient,
  type TooBig,
  ATTACH_LIMIT_BYTES,
} from './compose';
import { composeApi, scheduledKey } from './composeApi';
import { SendLaterButton } from './SendLaterButton';
import { scheduledWords } from './sendLater';
import { useToast } from '@teamup/ui/use-toast';
import {
  autosave,
  bindKept,
  closeMessage,
  discardMessage,
  hasUnsaved,
  keptAttachments,
  saveDraft,
  saveOnLeave,
  scheduleMessage,
  sendMessage,
  useCompose,
  virusRefusal,
  type AttachItem,
  type ComposeWin,
} from './composeStore';
import { mailHref } from './list';
import { refreshMail } from './moves';
import { MAIL_KEYS, mailError, useMailBoxes } from './readApi';
import { isShared } from './shared';
import { RecipientField } from './RecipientField';

const LAPTOP = '(min-width: 1024px)';

function useLaptop(): boolean {
  const [laptop, setLaptop] = useState(() => (typeof window === 'undefined' ? true : window.matchMedia(LAPTOP).matches));
  useEffect(() => {
    const mq = window.matchMedia(LAPTOP);
    const on = () => setLaptop(mq.matches);
    mq.addEventListener('change', on);
    return () => mq.removeEventListener('change', on);
  }, []);
  return laptop;
}

let fileSerial = 0;
const newKey = (prefix: string) => `${prefix}-${Date.now().toString(36)}-${fileSerial++}`;

/** The things a message's buttons do, for one message. */
function useMessageActions(w: ComposeWin) {
  const { key, box } = w;
  const spaces = useSpaces();
  const patch = useCompose.getState().patch;
  const edit = useCompose.getState().edit;
  const now = () => useCompose.getState().windows.find((x) => x.key === key);

  const upload = useCallback(
    async (item: AttachItem, file: File) => {
      try {
        const done = await composeApi.upload(box, file, (progress) =>
          patch(key, (cur) => ({
            attachments: cur.attachments.map((a) => (a.key === item.key ? { ...a, progress } : a)),
          }))
        );
        edit(key, (cur) => ({
          attachments: cur.attachments.map((a) =>
            a.key === item.key
              ? {
                  ...a,
                  blobId: done.blobId,
                  name: done.name,
                  size: done.size,
                  type: done.type,
                  progress: 100,
                  uploading: false,
                }
              : a
          ),
        }));
        // A new file goes into the draft at once rather than at the next
        // timed save: until then the engine holds it for nobody.
        void saveDraft(key);
      } catch (err) {
        // A virus found, or a scanner that does not answer: said on the file's own chip.
        const refused = virusRefusal(err);
        if (refused) {
          patch(key, (cur) => ({
            attachments: cur.attachments.map((a) => (a.key === item.key ? { ...a, uploading: false, progress: 0, refused: refused.words, retry: refused.retry } : a)),
          }));
          return;
        }
        const words = mailError(err, `Could not attach ${file.name}.`);
        const name = tooBigName(words);
        patch(key, (cur) => ({
          attachments: cur.attachments.filter((a) => a.key !== item.key),
          // The server's own offer of the Drive link, when it makes one.
          tooBig: name ? [...cur.tooBig, { id: newKey('big'), name: file.name, size: file.size, file }] : cur.tooBig,
          error: name ? cur.error : words,
        }));
      }
    },
    [box, key, patch, edit]
  );

  /** Files chosen from the computer: each is attached while the total fits, and offered as a Drive link when it would not. */
  const attach = useCallback(
    (files: File[]) => {
      const cur = now();
      if (!cur || files.length === 0) return;
      const already = attachmentsTotal(keptAttachments(cur.attachments));
      const { fit, offered } = splitByLimit(already, files, cur.limit);
      const items: AttachItem[] = fit.map((f) => ({
        key: newKey('att'),
        name: f.name,
        size: f.size,
        type: f.type || 'application/octet-stream',
        progress: 0,
        uploading: true,
        file: f,
      }));
      patch(key, (c) => ({
        error: '',
        attachments: [...c.attachments, ...items],
        tooBig: [
          ...c.tooBig,
          ...offered.map((f): TooBig => ({
            id: newKey('big'),
            name: f.name,
            size: f.size,
            file: f,
          })),
        ],
      }));
      items.forEach((item) => void upload(item, item.file!));
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, patch, upload]
  );

  /** Files picked in Drive: copied in as attachments while the total fits, offered as links when it would not. */
  const attachDrive = useCallback(
    async (items: Array<{ id: string; name: string; sizeBytes: number }>) => {
      const cur = now();
      if (!cur) return;
      const already = attachmentsTotal(keptAttachments(cur.attachments));
      const { fit, offered } = splitByLimit(
        already,
        items.map((i) => ({ ...i, size: i.sizeBytes })),
        cur.limit
      );
      if (offered.length > 0) {
        patch(key, (c) => ({
          tooBig: [
            ...c.tooBig,
            ...offered.map((i): TooBig => ({
              id: newKey('big'),
              name: i.name,
              size: i.size,
              driveItemId: i.id,
            })),
          ],
        }));
      }
      patch(key, { error: '' });
      try {
        for (const item of fit) {
          let done: Awaited<ReturnType<typeof composeApi.attachFromDrive>>;
          try {
            done = await composeApi.attachFromDrive(box, item.id);
          } catch (err) {
            const refused = virusRefusal(err);
            if (!refused) throw err;
            // Said on the file's own chip, and the other files still come.
            patch(key, (c) => ({
              attachments: [
                ...c.attachments,
                {
                  key: newKey('att'),
                  name: item.name,
                  size: item.size,
                  type: 'application/octet-stream',
                  progress: 0,
                  uploading: false,
                  refused: refused.words,
                  retry: refused.retry,
                  driveItemId: item.id,
                },
              ],
            }));
            continue;
          }
          edit(key, (c) => ({
            attachments: [
              ...c.attachments,
              {
                key: newKey('att'),
                name: done.name,
                size: done.size,
                type: done.type,
                blobId: done.blobId,
                progress: 100,
                uploading: false,
              },
            ],
          }));
        }
        // The copies go into the draft at once, as an upload's do.
        void saveDraft(key);
      } catch (err) {
        // The server's own sentence, shown with the message; what was attached before it stays.
        patch(key, {
          error: mailError(err, 'Could not attach that file from Drive.'),
        });
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [box, key, patch, edit]
  );

  const removeAttachment = (id: string) =>
    edit(key, (c) => ({
      attachments: c.attachments.filter((a) => a.key !== id),
    }));
  /** Tries again a file refused while the scanner did not answer: the same file, or the same Drive file. */
  const retryAttachment = (id: string) => {
    const a = now()?.attachments.find((x) => x.key === id);
    if (!a) return;
    if (a.file) {
      const item: AttachItem = { ...a, uploading: true, progress: 0, refused: undefined, retry: undefined };
      patch(key, (c) => ({ attachments: c.attachments.map((x) => (x.key === id ? item : x)) }));
      void upload(item, a.file);
    } else if (a.driveItemId) {
      patch(key, (c) => ({ attachments: c.attachments.filter((x) => x.key !== id) }));
      void attachDrive([{ id: a.driveItemId, name: a.name, sizeBytes: a.size }]);
    }
  };
  const removeLink = (itemId: string) => edit(key, (c) => ({ links: c.links.filter((l) => l.id !== itemId) }));
  const dropTooBig = (id: string) => patch(key, (c) => ({ tooBig: c.tooBig.filter((t) => t.id !== id) }));

  /** "Send as a Drive link": a file from Drive only needs its link; one from this computer goes up to My files first. */
  const asLink = useCallback(
    async (t: TooBig) => {
      patch(key, { error: '', linking: { id: t.id, progress: 0 } });
      try {
        let itemId = t.driveItemId;
        if (!itemId) {
          const home = spaces.data?.myFiles;
          if (!home || !t.file) throw new Error('Could not find your Drive. Try again.');
          const item = await uploadToDrive(home, t.file, {
            onProgress: (progress) => patch(key, { linking: { id: t.id, progress } }),
          });
          itemId = item.id;
        }
        edit(key, (c) => ({
          tooBig: c.tooBig.filter((x) => x.id !== t.id),
          links: c.links.some((l) => l.id === itemId) ? c.links : [...c.links, { id: itemId!, name: t.name, url: '' }],
          linking: null,
        }));
      } catch (err) {
        patch(key, {
          linking: null,
          error: quotaRefusal(err) ?? apiErrorMessage(err, `Could not put ${t.name} in Drive.`),
        });
      }
    },
    [key, patch, edit, spaces.data?.myFiles]
  );

  /** The server's own sentence for too much attached, acted on for the file it names. */
  const offerFromSentence = (): TooBig | null => {
    const cur = now();
    const name = cur ? tooBigName(cur.error) : null;
    const a = name ? cur!.attachments.find((x) => x.name === name && x.file) : undefined;
    return a ? { id: a.key, name: a.name, size: a.size, file: a.file } : null;
  };

  return {
    attach,
    attachDrive,
    removeAttachment,
    retryAttachment,
    removeLink,
    dropTooBig,
    asLink,
    offerFromSentence,
  };
}

function FileChip({
  icon,
  name,
  size,
  onRemove,
  progress,
  testid,
  refused,
  scannerDown,
  onRetry,
}: {
  icon: ReactNode;
  name: string;
  size?: number;
  onRemove?: () => void;
  progress?: number;
  testid: string;
  refused?: string;
  /** The refusal was SCANNER_UNAVAILABLE, whose sentence names no file. */
  scannerDown?: boolean;
  onRetry?: () => void;
}) {
  if (refused) {
    // The server would not take it: its sentence in place of the chip, the whole row wide, until it is removed.
    return (
      <li
        data-testid={testid}
        data-refused="true"
        className="flex w-full min-w-0 items-start gap-2 rounded-lg border border-destructive/25 bg-destructive-subtle py-1.5 pl-2 pr-1 text-small"
      >
        <ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0 text-destructive" aria-hidden="true" />
        <p role="alert" className="min-w-0 flex-1 break-words text-destructive">
          {/* A scanner that did not answer (SCANNER_UNAVAILABLE) says nothing of which file; the chip names it. */}
          {scannerDown && <span className="font-medium">{name}: </span>}
          {refused}
        </p>
        {onRetry && (
          <Button type="button" size="sm" variant="ghost" className="h-6 shrink-0 px-2" aria-label={`Retry ${name}`} onClick={onRetry}>
            Retry
          </Button>
        )}
        {onRemove && (
          <IconButton label={`Remove ${name}`} size="sm" onClick={onRemove} className="size-6 text-muted-foreground [&_svg]:size-3.5">
            <X aria-hidden="true" />
          </IconButton>
        )}
      </li>
    );
  }
  return (
    <li data-testid={testid} className="relative flex min-w-0 max-w-full items-center gap-2 overflow-hidden rounded-lg border border-border bg-card py-1.5 pl-2.5 pr-1 text-small shadow-raised">
      <span className="shrink-0 text-muted-foreground">{icon}</span>
      <span className="min-w-0 truncate" title={name}>
        {name}
      </span>
      {size !== undefined && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{formatBytes(size)}</span>}
      {onRemove ? (
        <IconButton label={`Remove ${name}`} size="sm" onClick={onRemove} className="size-6 text-muted-foreground [&_svg]:size-3.5">
          <X aria-hidden="true" />
        </IconButton>
      ) : (
        <span className="w-1" aria-hidden="true" />
      )}
      {progress !== undefined && progress < 100 && (
        <span className="absolute inset-x-0 bottom-0 h-0.5 bg-primary/20" aria-hidden="true">
          <span className="block h-full bg-primary transition-all" style={{ width: `${progress}%` }} />
        </span>
      )}
    </li>
  );
}

/** The files and links on a message, what they weigh, and what to do about a file that is too big. */
function Attachments({ w, actions }: { w: ComposeWin; actions: ReturnType<typeof useMessageActions> }) {
  const total = attachmentsTotal(keptAttachments(w.attachments));
  const offer = actions.offerFromSentence();
  const hasFiles = w.attachments.length + w.links.length > 0;
  if (!hasFiles && w.tooBig.length === 0 && !offer) return null;
  return (
    <div className="space-y-2 px-3 pb-2 pt-1" data-testid="compose-attachments">
      {hasFiles && (
        <ul aria-label="Attachments" className="flex flex-wrap gap-1.5">
          {w.attachments.map((a) => (
            <FileChip
              key={a.key}
              testid="attachment"
              icon={a.uploading ? <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" /> : <Paperclip className="h-3.5 w-3.5" aria-hidden="true" />}
              name={a.name}
              size={a.size}
              progress={a.uploading ? a.progress : undefined}
              refused={a.refused}
              scannerDown={!!a.refused && !!a.retry}
              onRetry={a.refused && a.retry && (a.file || a.driveItemId) ? () => actions.retryAttachment(a.key) : undefined}
              onRemove={() => actions.removeAttachment(a.key)}
            />
          ))}
          {w.links.map((l) => (
            <FileChip key={l.id} testid="drive-link" icon={<LinkHorizontal className="h-3.5 w-3.5" aria-hidden="true" />} name={l.name} onRemove={() => actions.removeLink(l.id)} />
          ))}
        </ul>
      )}
      {keptAttachments(w.attachments).length > 0 && (
        <p className="text-xs text-muted-foreground" data-testid="attachment-size">
          {sizeSum(total, w.limit)}
        </p>
      )}
      {[...w.tooBig, ...(offer ? [offer] : [])].map((t) => (
        <div
          key={t.id}
          data-testid="attachment-too-big"
          className="space-y-2 rounded-lg border border-warning/25 bg-warning-subtle p-3 text-small text-warning-subtle-foreground"
          role="group"
          aria-label={`${t.name} is too big to attach`}
        >
          <p className="break-words">{tooBigSentence(t.name, w.limit)}</p>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" size="sm" disabled={w.linking !== null} onClick={() => void actions.asLink(t)}>
              {w.linking?.id === t.id && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Send as a Drive link
            </Button>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={w.linking !== null}
              onClick={() => (offer?.id === t.id ? actions.removeAttachment(t.id) : actions.dropTooBig(t.id))}
            >
              Remove
            </Button>
            {w.linking?.id === t.id && <span className="text-xs tabular-nums text-muted-foreground">{w.linking.progress}%</span>}
          </div>
        </div>
      ))}
    </div>
  );
}

/** A tool button of the footer, with a name for a screen reader and a tooltip. */
function FooterButton({ label, onClick, children, disabled, danger }: { label: string; onClick: () => void; children: ReactNode; disabled?: boolean; danger?: boolean }) {
  return (
    <IconButton label={label} disabled={disabled} onClick={onClick} className={cn('size-10 text-muted-foreground lg:size-8', danger && 'text-destructive hover:text-destructive')}>
      {children}
    </IconButton>
  );
}

function SavedMark({ w }: { w: ComposeWin }) {
  const state = saveState({
    saving: w.saving,
    saved: w.draftId !== null && w.rev === w.savedRev,
  });
  // Always the same width, whatever it says: the buttons beside it must not
  // move while a save starts or ends, or a click begun on Attach (whose
  // pointer-down ends the body's focus, which saves) lands beside it.
  return (
    <span aria-live="polite" className="inline-flex w-16 shrink-0 items-center justify-end text-caption text-success">
      {state === 'saved' && (
        <span data-testid="draft-saved" className="inline-flex items-center gap-1">
          <Check className="h-3 w-3" aria-hidden="true" />
          Saved
        </span>
      )}
      {state === 'saving' && 'Saving...'}
    </span>
  );
}

/** One message on screen: the same fields in a panel on a laptop and on a page on a phone. */
function ComposeWindow({ w, laptop, shown }: { w: ComposeWin; laptop: boolean; shown: 'full' | 'min' | 'expanded' }) {
  const me = useMailMe();
  const editor = useRef<BodyEditorHandle>(null);
  const files = useRef<HTMLInputElement>(null);
  const [picking, setPicking] = useState(false);
  const [dropping, setDropping] = useState(false);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const actions = useMessageActions(w);
  const { edit, patch } = useCompose.getState();
  const key = w.key;
  const title = composeTitle(w);

  const own = me.data?.on === true ? me.data.addresses.map((a) => a.address) : [];
  const addresses = w.fromOptions.length > 0 ? w.fromOptions : own;
  const boxes = useMailBoxes().data;
  const inShared = isShared(boxes?.find((b) => b.id === w.box));
  /**
   * Chooses the From. A message is written in one mailbox and goes from its addresses, so choosing an
   * address of another (a shared inbox the person may reply as, or back to their own) moves the message
   * there: the draft saved so far is deleted from the box it was in. Attachments live in the box they
   * were added to, so they are taken off first.
   */
  const chooseFrom = (address: string) => {
    const lower = address.toLowerCase();
    const sharedBox = boxes?.find((b) => isShared(b) && b.address?.toLowerCase() === lower);
    const ownBox = boxes?.find((b) => !isShared(b));
    const target = sharedBox?.id ?? (own.some((a) => a.toLowerCase() === lower) ? ownBox?.id : undefined) ?? w.box;
    const from = address === main ? '' : address;
    if (target === w.box) {
      edit(key, { from });
      return;
    }
    // An answer stays in the box of the message it answers.
    if (w.inReplyTo || w.forwardOf) return;
    if (w.attachments.length > 0) {
      patch(key, { error: 'Take the attachments off first: they belong to the mailbox the message started in.' });
      return;
    }
    if (w.draftId) void composeApi.deleteDraft(w.box, w.draftId).catch(() => undefined);
    edit(key, { from, box: target, draftId: null, error: '' });
  };
  const main = w.fromOptions[0] ?? (me.data?.on === true ? (me.data.addresses.find((a) => a.kind === 'main')?.address ?? own[0] ?? '') : '');
  const gone = fromGone(w.from, addresses);
  const orgDomains = w.orgDomains.join(',');
  const domains = useMemo(() => (orgDomains ? orgDomains.split(',') : ownDomainsOf(own)), [orgDomains, own.join(',')]); // eslint-disable-line react-hooks/exhaustive-deps
  const everyone: Recipient[] = [...w.to, ...w.cc, ...w.bcc];
  // The screen works it out at once from the organization's domains; a draft opened
  // from Drafts has none yet, and then the server's word from its last save stands.
  const warning = orgDomains
    ? outsideWarning(w.links.length > 0, everyone, domains)
    : outsideWarning(w.links.length > 0, everyone, domains) || (w.links.length > 0 && w.outside ? OUTSIDE_DRIVE_WARNING : '');
  const tooMany = tooManyRecipients(recipientCount(w.to, w.cc, w.bcc));
  const problem = w.error || tooMany;

  // The draft is kept every few seconds while it changes: every 30 when files
  // are attached, as each save sends them again. The clock is checked every second.
  useEffect(() => {
    const t = setInterval(() => autosave(key), 1000);
    return () => clearInterval(t);
  }, [key]);

  // From the first moment of Send, nothing else may act on the message.
  const sending = w.sending;
  const send = () => {
    if (!useCompose.getState().windows.find((x) => x.key === key)?.sending) void sendMessage(key);
  };
  // Send later: the server sends it at the time; Undo takes it back to Drafts.
  const laterClient = useQueryClient();
  const laterToast = useToast();
  const sendLater = async (at: Date) => {
    if (useCompose.getState().windows.find((x) => x.key === key)?.sending) return;
    const box = w.box;
    const done = await scheduleMessage(key, at);
    if (!done) return;
    void laterClient.invalidateQueries({ queryKey: scheduledKey(box) });
    laterToast.undoable(`Scheduled for ${scheduledWords(at)}`, {
      label: 'Undo',
      onClick: () => {
        composeApi
          .cancelScheduled(box, done.id)
          .then(() => {
            void laterClient.invalidateQueries({ queryKey: scheduledKey(box) });
            laterToast.status('Not scheduled. It is in Drafts.');
          })
          .catch((err) => laterToast.error(mailError(err, 'Could not cancel the scheduled message.')));
      },
    });
  };
  const close = () => {
    if (!sending) void closeMessage(key);
  };
  const discard = async () => {
    if (sending) return;
    setBusy(true);
    const gone = await discardMessage(key);
    setBusy(false);
    if (!gone) setAsking(false);
  };

  if (w.loading || w.loadError) {
    const body = (
      <div className="flex flex-1 items-center justify-center p-6 text-sm text-muted-foreground" role={w.loadError ? 'alert' : 'status'}>
        {w.loadError ? (
          <span className="space-x-3">
            <span>{w.loadError}</span>
            <Button size="sm" variant="outline" onClick={close}>
              Close
            </Button>
          </span>
        ) : (
          <>
            <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
            Loading
          </>
        )}
      </div>
    );
    return laptop ? (
      <PanelFrame w={w} shown={shown} title={title} onClose={close}>
        {body}
      </PanelFrame>
    ) : (
      <PageFrame title={title} onClose={close} send={null}>
        {body}
      </PageFrame>
    );
  }

  const fields = (
    <>
      {addresses.length === 1 && !gone && !inShared && (
        // One address to send from: said, not chosen, so it is clear who the mail comes from (MailCompose board).
        <div data-testid="compose-from" className="flex min-h-10 items-center gap-x-2 border-b border-border px-3 py-1">
          <span className="w-10 shrink-0 text-small text-muted-foreground">From</span>
          <span className="min-w-0 flex-1 truncate px-1 text-body">{addresses[0]}</span>
        </div>
      )}
      {(addresses.length > 1 || gone || inShared) && (
        <div className="flex min-h-10 flex-wrap items-center gap-x-2 border-b border-border px-3 py-1">
          <label htmlFor={`from-${key}`} className="w-10 shrink-0 text-small text-muted-foreground">
            From
          </label>
          <select
            id={`from-${key}`}
            aria-label="From"
            value={w.from || main}
            onChange={(e) => chooseFrom(e.target.value)}
            className="h-9 min-w-0 flex-1 truncate rounded-md bg-transparent px-1 pr-7 text-body outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
          >
            {/* An address the person can no longer send as stays visible, so it is clear why saving is refused. */}
            {gone && (
              <option value={w.from} disabled>
                {w.from} (no longer yours)
              </option>
            )}
            {addresses.map((a) => (
              <option key={a} value={a}>
                {a}
              </option>
            ))}
          </select>
          {/* The select cuts a long address short, and with it the reason, so the reason is also said in a line of its own. */}
          {gone && <p className="basis-full pb-1 pl-10 text-xs text-destructive">You can no longer send from this address. Choose another.</p>}
        </div>
      )}
      <RecipientField
        label="To"
        value={w.to}
        onChange={(to) => edit(key, { to })}
        autoFocus={w.to.length === 0}
        trailing={
          !w.showCc ? (
            // Cc and Bcc each by name (MailCompose board); either opens both rows.
            <span className="mt-0.5 flex shrink-0">
              <Button variant="ghost" size="sm" onClick={() => patch(key, { showCc: true })} className="px-2 text-muted-foreground">
                Cc
              </Button>
              <Button variant="ghost" size="sm" onClick={() => patch(key, { showCc: true })} className="px-2 text-muted-foreground">
                Bcc
              </Button>
            </span>
          ) : undefined
        }
      />
      {w.showCc && (
        <>
          <RecipientField label="Cc" value={w.cc} onChange={(cc) => edit(key, { cc })} />
          <RecipientField label="Bcc" value={w.bcc} onChange={(bcc) => edit(key, { bcc })} />
        </>
      )}
      <div className="flex min-h-10 items-center gap-2 border-b border-border px-3 py-1">
        <input
          type="text"
          aria-label="Subject"
          placeholder="Subject"
          value={w.subject}
          maxLength={998}
          onChange={(e) => edit(key, { subject: e.target.value })}
          className="h-9 min-w-0 flex-1 bg-transparent text-body font-medium outline-none placeholder:font-medium placeholder:text-muted-foreground"
        />
      </div>
    </>
  );

  const notes = (
    <div className="max-h-[12rem] shrink-0 overflow-y-auto border-t border-border pt-2 empty:hidden">
      <Attachments w={w} actions={actions} />
      {warning && (
        <p role="status" data-testid="outside-warning" className="mx-3 mb-2 rounded-lg border border-warning/25 bg-warning-subtle px-3 py-2 text-small text-warning-subtle-foreground">
          {warning}
        </p>
      )}
      {problem && (
        <p role="alert" data-testid="compose-error" className="mx-3 mb-2 break-words rounded-lg border border-destructive/25 bg-destructive-subtle px-3 py-2 text-small text-destructive-subtle-foreground">
          {problem}
        </p>
      )}
    </div>
  );

  const picker = picking && (
    <DriveFilePicker
      title="Attach from Drive"
      actionLabel="Attach"
      verb="Attaches"
      onClose={() => setPicking(false)}
      onPick={async (items) => {
        try {
          await actions.attachDrive(items);
        } finally {
          setPicking(false);
        }
      }}
    />
  );
  const confirm = (
    <Dialog open={asking} onOpenChange={(next) => !busy && setAsking(next)}>
      <DialogContent role="alertdialog" className="max-w-md">
        <DialogHeader>
          <DialogTitle>Discard this message?</DialogTitle>
          <DialogDescription>It is deleted from Drafts too. This cannot be undone.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => setAsking(false)} disabled={busy}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={() => void discard()} disabled={busy}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Discard
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );

  const fileInput = (
    <input
      ref={files}
      type="file"
      multiple
      tabIndex={-1}
      aria-hidden="true"
      className="hidden"
      onChange={(e) => {
        actions.attach(Array.from(e.target.files ?? []));
        e.target.value = '';
      }}
    />
  );

  const tools = (
    <>
      <FooterButton label="Attach" onClick={() => files.current?.click()}>
        <Paperclip className="h-4 w-4" aria-hidden="true" />
      </FooterButton>
      <FooterButton label="Attach from Drive" onClick={() => setPicking(true)}>
        <HardDrive className="h-4 w-4" aria-hidden="true" />
      </FooterButton>
    </>
  );
  const discardButton = (
    <FooterButton label="Discard" danger disabled={sending} onClick={() => setAsking(true)}>
      <Trash className="h-4 w-4" aria-hidden="true" />
    </FooterButton>
  );
  const sendButton = (
    <div className="flex shrink-0 items-center">
    <Button
      type="button"
      className="h-10 shrink-0 gap-2 rounded-l-full rounded-r-none px-4 lg:h-9 lg:rounded-l-md"
      disabled={w.attachments.some((a) => a.uploading)}
      busy={w.sending}
      onClick={send}
    >
      <Send aria-hidden="true" />
      Send
      {/* The key that sends, said on the button on a laptop (MailCompose board), where the window is wide enough
          for it and all the tools beside it. */}
      {laptop && (
        <span aria-hidden="true" className="ml-1 text-caption font-normal opacity-70">
          {IS_MAC ? '⌘ Enter' : 'Ctrl+Enter'}
        </span>
      )}
    </Button>
    <SendLaterButton
      disabled={w.sending || w.attachments.some((a) => a.uploading)}
      onPick={(at) => void sendLater(at)}
      className="h-10 rounded-l-none rounded-r-full border-l border-primary-foreground/30 lg:h-9 lg:rounded-r-md"
    />
    </div>
  );

  // Files dragged over the message: a dashed box says where they go (MailCompose board).
  const dropProps = {
    onDragEnter: (e: React.DragEvent) => {
      if (!sending && Array.from(e.dataTransfer.types).includes('Files')) {
        e.preventDefault();
        setDropping(true);
      }
    },
    onDragOver: (e: React.DragEvent) => {
      if (!sending && Array.from(e.dataTransfer.types).includes('Files')) e.preventDefault();
    },
    onDragLeave: (e: React.DragEvent) => {
      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false);
    },
    onDrop: (e: React.DragEvent) => {
      if (!Array.from(e.dataTransfer.types).includes('Files')) return;
      e.preventDefault();
      setDropping(false);
      if (!sending) actions.attach(Array.from(e.dataTransfer.files));
    },
  };
  const dropBox = dropping && (
    <div
      data-testid="compose-drop"
      className="pointer-events-none absolute inset-2 z-10 flex flex-col items-center justify-center gap-1 rounded-lg border-2 border-dashed border-primary bg-primary-subtle/90 text-center"
    >
      <Paperclip className="mb-2 h-6 w-6 text-primary" aria-hidden="true" />
      <p className="text-body font-semibold text-primary-subtle-foreground">Drop to attach</p>
      <p className="text-small text-primary-subtle-foreground">Files over {formatBytes(w.limit || ATTACH_LIMIT_BYTES)} go as a Drive link</p>
    </div>
  );

  const editorEl = <BodyEditor ref={editor} initial={w.html} autoFocus={w.to.length > 0} onHtml={(html) => edit(key, { html })} onSend={send} onBlur={() => void saveDraft(key)} />;

  if (!laptop) {
    return (
      <PageFrame title={title} onClose={close} locked={sending} send={sendButton} saved={<SavedMark w={w} />}>
        <div className="relative min-h-[9rem] flex-1 overflow-y-auto overscroll-contain" {...dropProps}>
          {fields}
          {editorEl}
          {dropBox}
        </div>
        {notes}
        {/* Attach and Drive first, then the formatting, as the PhoneMailWrite board has it. */}
        <div className="flex shrink-0 items-center gap-0.5 border-t border-border bg-card px-2 pb-[max(0.25rem,env(safe-area-inset-bottom))] pt-1">
          {tools}
          <span className="mx-1 h-5 w-px shrink-0 bg-border" aria-hidden="true" />
          <div className="flex min-w-0 flex-1 items-center overflow-x-auto [scrollbar-width:none]">
            <FormatBar editor={editor} few />
          </div>
          {discardButton}
        </div>
        {fileInput}
        {picker}
        {confirm}
      </PageFrame>
    );
  }

  return (
    <PanelFrame w={w} shown={shown} title={title} onClose={close} locked={sending} saved={<SavedMark w={w} />}>
      <div className="relative min-h-[14rem] flex-1 overflow-y-auto overscroll-contain" {...dropProps}>
        {fields}
        {editorEl}
        {dropBox}
      </div>
      {notes}
      <div className="flex shrink-0 items-center gap-0.5 border-t border-border bg-card px-2 py-2">
        {sendButton}
        {/* Scrolls rather than run under Attach when the window is narrow. */}
        <div className="flex min-w-0 flex-1 items-center overflow-x-auto pl-1 [scrollbar-width:none]">
          <FormatBar editor={editor} className="min-w-0 flex-1" />
        </div>
        {tools}
        {discardButton}
      </div>
      {fileInput}
      {picker}
      {confirm}
    </PanelFrame>
  );
}

/** The phone's compose: a screen of its own over the app, Send at the top right. */
function PageFrame({
  children,
  title,
  onClose,
  locked,
  send,
  saved,
}: {
  children: ReactNode;
  title: string;
  onClose: () => void;
  locked?: boolean;
  send: ReactNode;
  saved?: ReactNode;
}) {
  return (
    <div
      data-testid="compose-page"
      className="fixed inset-0 z-50 flex flex-col bg-background pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] pt-[env(safe-area-inset-top)]"
    >
      <header className="flex h-14 shrink-0 items-center gap-1 border-b border-border px-2">
        <IconButton label="Close" title="Close, keeping the draft" onClick={onClose} disabled={locked} className="size-10 text-muted-foreground [&_svg]:size-5">
          <X aria-hidden="true" />
        </IconButton>
        <h1 className="min-w-0 flex-1 truncate text-large font-semibold">{title}</h1>
        {saved}
        {send}
      </header>
      {children}
    </div>
  );
}

/** A laptop's compose: a panel at the bottom right, or just its title bar when minimized. */
function PanelFrame({
  w,
  shown,
  title,
  onClose,
  locked,
  saved,
  children,
}: {
  w: ComposeWin;
  shown: 'full' | 'min' | 'expanded';
  title: string;
  onClose: () => void;
  locked?: boolean;
  saved?: ReactNode;
  children: ReactNode;
}) {
  const { patch } = useCompose.getState();
  const min = shown === 'min';
  const subject = w.subject.trim();
  return (
    <section
      role={min ? 'group' : 'dialog'}
      aria-label={title}
      data-testid="compose-panel"
      // Not modal: the page behind it keeps its keys unless focus is in a field.
      data-nonmodal="true"
      data-state={shown}
      className={cn(
        'pointer-events-auto flex flex-col overflow-hidden rounded-t-xl border border-b-0 border-border bg-card shadow-dialog',
        min
          ? 'h-10 w-64'
          : shown === 'expanded'
            ? 'h-[min(46rem,calc(100dvh-5rem))] w-[min(54rem,calc(100vw-3rem))]'
            : 'max-h-[calc(100dvh-5rem)] min-h-[min(38.75rem,calc(100dvh-5rem))] w-[35rem]'
      )}
    >
      <header className="flex h-11 shrink-0 items-center gap-0.5 border-b border-border pl-1 pr-1">
        <h2 className="min-w-0 flex-1 text-small font-semibold">
          <Button
            variant="ghost"
            tabIndex={min ? 0 : -1}
            onClick={() => patch(w.key, { minimized: !w.minimized, expanded: false })}
            className="h-9 w-full min-w-0 justify-start px-2 font-semibold"
          >
            {/* The message's subject once it has one (MailCompose board); the panel keeps its name. */}
            <span className="truncate">{subject || title}</span>
          </Button>
        </h2>
        {!min && saved}
        <IconButton label={w.minimized ? 'Restore' : 'Minimize'} size="sm" className="text-muted-foreground" onClick={() => patch(w.key, { minimized: !w.minimized, expanded: false })}>
          <Minus aria-hidden="true" />
        </IconButton>
        {!min && (
          <IconButton label={w.expanded ? 'Shrink' : 'Expand'} size="sm" className="text-muted-foreground" onClick={() => patch(w.key, { expanded: !w.expanded })}>
            {w.expanded ? <Minimize2 aria-hidden="true" /> : <Maximize2 aria-hidden="true" />}
          </IconButton>
        )}
        <IconButton label="Close" title="Close, keeping the draft" size="sm" className="text-muted-foreground" onClick={onClose} disabled={locked}>
          <X aria-hidden="true" />
        </IconButton>
      </header>
      {/* A minimized message keeps its fields, so nothing typed is lost. */}
      <div className={cn('flex min-h-0 flex-1 flex-col', min && 'hidden')}>{children}</div>
    </section>
  );
}

/** "Sending your reply to Pat in 5 s" with Undo, while a sent message waits (MailCompose board). */
function HoldToast() {
  const held = useCompose((s) => s.windows.find((w) => w.holding));
  const [left, setLeft] = useState(UNDO_SEND_MS / 1000);
  const key = held?.key;
  useEffect(() => {
    if (!key) return;
    const start = Date.now();
    setLeft(UNDO_SEND_MS / 1000);
    const t = setInterval(() => setLeft(Math.max(1, Math.ceil((UNDO_SEND_MS - (Date.now() - start)) / 1000))), 250);
    return () => clearInterval(t);
  }, [key]);
  if (!held) return null;
  return (
    <div
      role="status"
      data-testid="mail-sending"
      className="fixed bottom-20 left-1/2 z-[70] flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-4 rounded-lg bg-foreground py-2 pl-4 pr-2 text-small text-background shadow-menu lg:bottom-6"
    >
      <span className="min-w-0">{holdWords(held, left)}</span>
      <Button size="sm" className="h-8 shrink-0 bg-background/15 font-semibold text-background hover:bg-background/25" onClick={() => undoSend(held.key)}>
        Undo
      </Button>
    </div>
  );
}

/** "Sent." with View, for a few seconds. */
function SentToast() {
  const sent = useCompose((s) => s.sent);
  const clear = useCompose((s) => s.clearSent);
  const navigate = useNavigate();
  const client = useQueryClient();
  useEffect(() => {
    if (!sent) return;
    // An open conversation shows the reply, and in a shared inbox who replied.
    void client.invalidateQueries({ queryKey: MAIL_KEYS.thread });
    const t = setTimeout(clear, 8000);
    return () => clearTimeout(t);
  }, [sent, clear, client]);
  if (!sent) return null;
  return (
    <div
      role="status"
      data-testid="mail-sent"
      className="fixed bottom-20 left-1/2 z-[70] flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-card px-4 py-2 text-small shadow-menu lg:bottom-6"
    >
      <Check className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span>Sent.</span>
      <Button
        variant="ghost"
        size="sm"
        className="h-8"
        onClick={() => {
          clear();
          void navigate(mailHref(sent.box, 'sent', sent.threadId));
        }}
      >
        View
      </Button>
    </div>
  );
}

/**
 * Every message being written, wherever the person is in the app: panels at
 * the bottom right of a laptop (as many as fit open, the rest as title bars)
 * and one full screen on a phone. Mounted with the layout.
 */
export function ComposeHost() {
  const windows = useCompose((s) => s.windows);
  const laptop = useLaptop();
  const client = useQueryClient();
  const [width, setWidth] = useState(() => (typeof window === 'undefined' ? 1280 : window.innerWidth));

  useEffect(() => {
    bindKept(() => refreshMail(client));
    return () => bindKept(null);
  }, [client]);
  useEffect(() => {
    const on = () => setWidth(window.innerWidth);
    window.addEventListener('resize', on);
    return () => window.removeEventListener('resize', on);
  }, []);
  // Leaving the page keeps what is written: the last save is a request that outlives the page.
  useEffect(() => {
    const leave = () => useCompose.getState().windows.forEach((w) => saveOnLeave(w.key));
    // And while something is not kept yet the browser asks before the page goes.
    const ask = (e: BeforeUnloadEvent) => {
      const open = useCompose.getState().windows.some((w) => hasUnsaved(w) || w.saving || w.attachments.some((a) => a.uploading));
      if (!open) return;
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('pagehide', leave);
    window.addEventListener('beforeunload', ask);
    return () => {
      window.removeEventListener('pagehide', leave);
      window.removeEventListener('beforeunload', ask);
    };
  }, []);

  const shown = useMemo(() => {
    const out = new Map<string, 'full' | 'min' | 'expanded'>();
    const expanded = windows.find((w) => w.expanded && !w.minimized);
    // About as many panels as the screen has room for stay open; the oldest give way.
    const room = Math.max(1, Math.floor((width - 32) / 492));
    const open = windows.filter((w) => !w.minimized);
    const keep = new Set(open.slice(-room).map((w) => w.key));
    for (const w of windows) {
      if (expanded) out.set(w.key, w.key === expanded.key ? 'expanded' : 'min');
      else out.set(w.key, keep.has(w.key) ? 'full' : 'min');
    }
    return out;
  }, [windows, width]);

  const open = windows.filter((w) => !w.holding);
  if (open.length === 0)
    return (
      <>
        <HoldToast />
        <SentToast />
      </>
    );
  const last = open[open.length - 1];
  return (
    <>
      {laptop ? (
        <div className="pointer-events-none fixed bottom-0 right-4 z-40 flex flex-row-reverse items-end gap-3">
          {open.map((w) => (
            <ComposeWindow key={w.key} w={w} laptop shown={shown.get(w.key) ?? 'full'} />
          ))}
        </div>
      ) : (
        <ComposeWindow key={last.key} w={last} laptop={false} shown="full" />
      )}
      <HoldToast />
      <SentToast />
    </>
  );
}
