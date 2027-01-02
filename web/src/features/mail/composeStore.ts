import axios from 'axios';
import { waitOrUndo } from './undoSend';
import { create } from 'zustand';
import { ATTACH_LIMIT_BYTES, adoptAttachments, autosaveDue, isBlank, type Recipient, type TooBig } from './compose';
import { asAddresses, composeApi, type DraftBody, type DraftDoc, type DriveLink, type ScheduledMail, type SendAnswer } from './composeApi';
import { mailError } from './readApi';

/** A file on the message: uploading, or kept by the server under `blobId`. */
export interface AttachItem {
  key: string;
  name: string;
  size: number;
  type: string;
  blobId?: string;
  /** 0 to 100 while it goes up. */
  progress: number;
  uploading: boolean;
  /** Kept so a refusal can offer the file as a Drive link instead. */
  file?: File;
  /**
   * The server's sentence for a file it would not take: a virus found in it, or the scanner not
   * answering. The chip stays, saying so, until it is removed; it is never part of the message.
   */
  refused?: string;
  /** A refusal for a scanner that does not answer, which the same file may get past later: the chip offers Retry. */
  retry?: boolean;
  /** The Drive file it was copied from, to try it again. */
  driveItemId?: string;
}

/** The server's words when it refused a file for a virus, or for a scanner that does not answer (retry); null otherwise. */
export function virusRefusal(err: unknown): { words: string; retry: boolean } | null {
  if (!axios.isAxiosError(err)) return null;
  const data = err.response?.data as { code?: string; error?: string } | undefined;
  if ((data?.code === 'INFECTED' || data?.code === 'SCANNER_UNAVAILABLE') && data.error) return { words: data.error, retry: data.code === 'SCANNER_UNAVAILABLE' };
  return null;
}

/** The attachments that are, or will be, part of the message: not the refused ones. */
export function keptAttachments(items: AttachItem[]): AttachItem[] {
  return items.filter((a) => !a.refused);
}

/** One message being written: a panel on a laptop, a screen on a phone. */
export interface ComposeWin {
  key: string;
  box: string;
  /** The saved draft's id, once there is one. */
  draftId: string | null;
  /** A draft being read to continue it. */
  loading: boolean;
  loadError: string;
  from: string;
  to: Recipient[];
  cc: Recipient[];
  bcc: Recipient[];
  showCc: boolean;
  subject: string;
  html: string;
  inReplyTo?: string;
  forwardOf?: string;
  /** Every address the person may send as, when the server said; otherwise their own. */
  fromOptions: string[];
  /** The organization's mail domains: an address on any other is outside. */
  orgDomains: string[];
  /** The most the attachments may weigh in all, as the server says. */
  limit: number;
  /** The server's word that a Drive link is going to somebody outside. */
  outside: boolean;
  attachments: AttachItem[];
  links: DriveLink[];
  tooBig: TooBig[];
  /** The too-big file being sent to Drive, with how far it is. */
  linking: { id: string; progress: number } | null;
  /** Whether the body holds a quoted message, so it is never "blank". */
  quoted: boolean;
  /** What the signature put in, to tell a message with only that in it from one with words. */
  signature: string;
  /** Counts every change, so a save knows whether anything changed while it ran. */
  rev: number;
  savedRev: number;
  saving: boolean;
  /** From the first moment of Send until it is sent or refused: nothing else may act on the message. */
  sending: boolean;
  /** The last save was refused for good (403), as when the From address is no longer the person's. */
  refused: boolean;
  /** The server's words for the last refusal, as returned. */
  error: string;
  minimized: boolean;
  expanded: boolean;
  /** Sent, and waiting the few seconds in which Undo brings it back: the window is out of sight meanwhile. */
  holding?: boolean;
}

export interface SentNote {
  box: string;
  threadId: string;
  serial: number;
}

interface ComposeState {
  windows: ComposeWin[];
  sent: SentNote | null;
  open: (w: Partial<ComposeWin> & { box: string }) => string;
  patch: (key: string, change: Partial<ComposeWin> | ((w: ComposeWin) => Partial<ComposeWin>)) => void;
  /** A change the person made: it needs saving. */
  edit: (key: string, change: Partial<ComposeWin> | ((w: ComposeWin) => Partial<ComposeWin>)) => void;
  close: (key: string) => void;
  showSent: (note: Omit<SentNote, 'serial'>) => void;
  clearSent: () => void;
}

let counter = 0;

let onKept: (() => void) | null = null;
/** What to do when a draft was kept, changed or sent: the lists and counts are read again. */
export function bindKept(fn: (() => void) | null) {
  onKept = fn;
}

export const useCompose = create<ComposeState>((set) => ({
  windows: [],
  sent: null,
  open: (init) => {
    const key = `compose-${Date.now().toString(36)}-${counter++}`;
    const win: ComposeWin = {
      key,
      draftId: null,
      loading: false,
      loadError: '',
      from: '',
      to: [],
      cc: [],
      bcc: [],
      showCc: false,
      subject: '',
      html: '',
      fromOptions: [],
      orgDomains: [],
      outside: false,
      limit: ATTACH_LIMIT_BYTES,
      attachments: [],
      links: [],
      tooBig: [],
      linking: null,
      quoted: false,
      signature: '',
      rev: 0,
      savedRev: 0,
      saving: false,
      sending: false,
      refused: false,
      error: '',
      minimized: false,
      expanded: false,
      ...init,
    };
    set((s) => ({ windows: [...s.windows, win] }));
    return key;
  },
  patch: (key, change) =>
    set((s) => ({
      windows: s.windows.map((w) => (w.key === key ? { ...w, ...(typeof change === 'function' ? change(w) : change) } : w)),
    })),
  edit: (key, change) =>
    set((s) => ({
      windows: s.windows.map((w) =>
        w.key === key
          ? {
              ...w,
              ...(typeof change === 'function' ? change(w) : change),
              rev: w.rev + 1,
              error: '',
              refused: false,
            }
          : w
      ),
    })),
  close: (key) => set((s) => ({ windows: s.windows.filter((w) => w.key !== key) })),
  showSent: (note) => set((s) => ({ sent: { ...note, serial: (s.sent?.serial ?? 0) + 1 } })),
  clearSent: () => set({ sent: null }),
}));

const win = (key: string) => useCompose.getState().windows.find((w) => w.key === key);

/** Whether the message holds nothing worth keeping. */
export function winBlank(w: ComposeWin): boolean {
  return isBlank({
    ...w,
    files: keptAttachments(w.attachments).length + w.links.length + w.tooBig.length,
  });
}

function bodyOf(w: ComposeWin): DraftBody {
  return {
    from: w.from || undefined,
    to: asAddresses(w.to),
    cc: asAddresses(w.cc),
    bcc: asAddresses(w.bcc),
    subject: w.subject,
    html: w.html,
    inReplyTo: w.inReplyTo,
    forwardOf: w.forwardOf,
    attachments: w.attachments
      .filter((a) => a.blobId)
      .map((a) => ({
        blobId: a.blobId!,
        name: a.name,
        type: a.type,
        size: a.size,
      })),
    driveLinks: w.links.map((l) => l.id),
  };
}

// One save at a time per message: the first makes the draft, the rest replace it.
const chain = new Map<string, Promise<void>>();

/** Takes the server's answer to a save: the draft's new id and the blob ids it now holds. */
function applySaved(key: string, at: number, sent: DraftBody['attachments'], saved: DraftDoc) {
  useCompose.getState().patch(key, (w) => ({
    draftId: saved.id,
    savedRev: at,
    saving: false,
    refused: false,
    outside: saved.outsideRecipients,
    attachments: adoptAttachments(w.attachments, sent, saved.attachments ?? []),
  }));
}

/** When each message was last saved, for the timed save. */
const lastSaved = new Map<string, number>();

/** Whether anything on the message is not kept yet. */
export function hasUnsaved(w: ComposeWin): boolean {
  if (w.loading || w.loadError) return false;
  return w.rev !== w.savedRev && !winBlank(w);
}

/**
 * Keeps the message as a draft if anything changed since it was last kept.
 * Saves one after another, so a second edit never makes a second draft.
 * Answers whether the message is kept now; a refusal is left on the message.
 * While the message is being sent only the send's own save runs (`bySend`).
 */
export function saveDraft(key: string, force = false, bySend = false): Promise<boolean> {
  const run = (chain.get(key) ?? Promise.resolve()).then(async () => {
    const w = win(key);
    if (!w || w.loading || (w.sending && !bySend)) return;
    const dirty = w.rev !== w.savedRev;
    // A save the server refused for good is not tried again until something changes.
    if (!force && (!dirty || winBlank(w) || w.refused)) return;
    const at = w.rev;
    const body = bodyOf(w);
    useCompose.getState().patch(key, { saving: true });
    try {
      const saved = await composeApi.saveDraft(w.box, w.draftId, body);
      lastSaved.set(key, Date.now());
      // Every save is a new message to the server: its id is the draft's from now on.
      applySaved(key, at, body.attachments, saved);
      onKept?.();
    } catch (err) {
      lastSaved.set(key, Date.now());
      useCompose.getState().patch(key, {
        saving: false,
        refused: axios.isAxiosError(err) && err.response?.status === 403,
        error: mailError(err, 'Could not save the draft.'),
      });
    }
  });
  chain.set(key, run);
  return run.then(() => {
    const w = win(key);
    return !w || (w.rev === w.savedRev && !w.error);
  });
}

/** The timed save: not before the time since the last save has passed, longer when files are attached. */
export function autosave(key: string): void {
  const w = win(key);
  if (!w || w.sending || w.saving) return;
  const since = Date.now() - (lastSaved.get(key) ?? 0);
  if (!autosaveDue(keptAttachments(w.attachments).length, since)) return;
  void saveDraft(key);
}

/**
 * The save of a page being left: a request that is allowed to outlive the page.
 * A body too big for that takes the normal way.
 */
export function saveOnLeave(key: string): void {
  const w = win(key);
  if (!w || w.sending || w.saving || w.refused || !hasUnsaved(w)) return;
  const at = w.rev;
  const body = bodyOf(w);
  const sent = composeApi.saveDraftOnLeave(w.box, w.draftId, body, (saved) => {
    // Only reached when the page lived on, as when it was kept for going back to.
    if (win(key)) applySaved(key, at, body.attachments, saved);
  });
  if (!sent) void saveDraft(key);
}

/** Saves, then sends. A refusal stays on the message in the server's own words. */
export async function sendMessage(key: string): Promise<SendAnswer | null> {
  const first = win(key);
  if (!first || first.sending || first.loading) return null;
  if (first.attachments.some((a) => a.uploading)) {
    useCompose.getState().patch(key, { error: 'Wait for the attachments to finish uploading.' });
    return null;
  }
  // Set before anything is awaited: a second click or Ctrl+Enter finds it and does nothing.
  useCompose.getState().patch(key, { sending: true, error: '' });
  await saveDraft(key, true, true);
  const w = win(key);
  if (!w) return null;
  if (w.error || !w.draftId) {
    useCompose.getState().patch(key, { sending: false });
    return null;
  }
  // The few seconds in which Undo brings it back (MailCompose board).
  useCompose.getState().patch(key, { holding: true });
  const go = await waitOrUndo(key);
  if (!go) {
    useCompose.getState().patch(key, { holding: false, sending: false });
    return null;
  }
  try {
    const answer = await composeApi.send(w.box, w.draftId);
    useCompose.getState().close(key);
    chain.delete(key);
    lastSaved.delete(key);
    useCompose.getState().showSent({ box: w.box, threadId: answer.threadId });
    onKept?.();
    return answer;
  } catch (err) {
    useCompose.getState().patch(key, {
      sending: false,
      holding: false,
      error: mailError(err, 'Could not send the message.'),
    });
    return null;
  }
}

/**
 * Send later: saves, then hands the draft to the server to send at `at`. The
 * window closes; the message waits in Scheduled, and in Drafts until it goes.
 */
export async function scheduleMessage(key: string, at: Date): Promise<ScheduledMail | null> {
  const first = win(key);
  if (!first || first.sending || first.loading) return null;
  if (first.attachments.some((a) => a.uploading)) {
    useCompose.getState().patch(key, { error: 'Wait for the attachments to finish uploading.' });
    return null;
  }
  useCompose.getState().patch(key, { sending: true, error: '' });
  await saveDraft(key, true, true);
  const w = win(key);
  if (!w) return null;
  if (w.error || !w.draftId) {
    useCompose.getState().patch(key, { sending: false });
    return null;
  }
  try {
    const answer = await composeApi.schedule(w.box, w.draftId, at);
    useCompose.getState().close(key);
    chain.delete(key);
    lastSaved.delete(key);
    onKept?.();
    return answer;
  } catch (err) {
    useCompose.getState().patch(key, { sending: false, error: mailError(err, 'Could not schedule the message.') });
    return null;
  }
}

/** Takes the message away, and its saved draft with it. */
export async function discardMessage(key: string): Promise<boolean> {
  const w = win(key);
  if (!w) return true;
  if (w.sending) return false;
  // A save still running would bring the draft back.
  await (chain.get(key) ?? Promise.resolve());
  const id = win(key)?.draftId;
  if (id) {
    try {
      await composeApi.deleteDraft(w.box, id);
    } catch (err) {
      useCompose.getState().patch(key, { error: mailError(err, 'Could not discard the draft.') });
      return false;
    }
  }
  useCompose.getState().close(key);
  chain.delete(key);
  lastSaved.delete(key);
  onKept?.();
  return true;
}

/** Closing keeps the draft: it is saved, then the message goes from the screen. */
export async function closeMessage(key: string): Promise<void> {
  const w = win(key);
  if (!w || w.sending) return;
  if (!winBlank(w)) {
    const kept = await saveDraft(key);
    if (!kept) {
      // The refusal stays on screen rather than being lost with the message,
      // unless it is one that no retry will change: then the way out is open.
      const now = win(key);
      if (now?.error && !now.refused) return;
    }
  } else if (w.draftId) {
    // Everything was taken out of a kept draft: nothing is left to keep.
    await discardMessage(key);
    return;
  }
  useCompose.getState().close(key);
  chain.delete(key);
  lastSaved.delete(key);
}
