import { create } from 'zustand';
import { ATTACH_LIMIT_BYTES, isBlank, type Recipient, type TooBig } from './compose';
import { asAddresses, composeApi, type DraftBody, type DriveLink, type SendAnswer } from './composeApi';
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
  sending: boolean;
  /** The server's words for the last refusal, as returned. */
  error: string;
  minimized: boolean;
  expanded: boolean;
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
        w.key === key ? { ...w, ...(typeof change === 'function' ? change(w) : change), rev: w.rev + 1, error: '' } : w
      ),
    })),
  close: (key) => set((s) => ({ windows: s.windows.filter((w) => w.key !== key) })),
  showSent: (note) => set((s) => ({ sent: { ...note, serial: (s.sent?.serial ?? 0) + 1 } })),
  clearSent: () => set({ sent: null }),
}));

const win = (key: string) => useCompose.getState().windows.find((w) => w.key === key);

/** Whether the message holds nothing worth keeping. */
export function winBlank(w: ComposeWin): boolean {
  return isBlank({ ...w, files: w.attachments.length + w.links.length + w.tooBig.length });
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
    attachments: w.attachments.filter((a) => a.blobId).map((a) => ({ blobId: a.blobId!, name: a.name, type: a.type, size: a.size })),
    driveLinks: w.links.map((l) => l.id),
  };
}

// One save at a time per message: the first makes the draft, the rest replace it.
const chain = new Map<string, Promise<void>>();

/**
 * Keeps the message as a draft if anything changed since it was last kept.
 * Saves one after another, so a second edit never makes a second draft.
 * Answers whether the message is kept now; a refusal is left on the message.
 */
export function saveDraft(key: string, force = false): Promise<boolean> {
  const run = (chain.get(key) ?? Promise.resolve()).then(async () => {
    const w = win(key);
    if (!w || w.loading || w.sending) return;
    const dirty = w.rev !== w.savedRev;
    if (!force && (!dirty || winBlank(w))) return;
    const at = w.rev;
    useCompose.getState().patch(key, { saving: true });
    try {
      const saved = await composeApi.saveDraft(w.box, w.draftId, bodyOf(w));
      // Every save is a new message to the server: its id is the draft's from now on.
      useCompose.getState().patch(key, { draftId: saved.id, savedRev: at, saving: false, outside: saved.outsideRecipients });
      onKept?.();
    } catch (err) {
      useCompose.getState().patch(key, { saving: false, error: mailError(err, 'Could not save the draft.') });
    }
  });
  chain.set(key, run);
  return run.then(() => {
    const w = win(key);
    return !w || (w.rev === w.savedRev && !w.error);
  });
}

/** Saves, then sends. A refusal stays on the message in the server's own words. */
export async function sendMessage(key: string): Promise<SendAnswer | null> {
  const first = win(key);
  if (!first || first.sending) return null;
  if (first.attachments.some((a) => a.uploading)) {
    useCompose.getState().patch(key, { error: 'Wait for the attachments to finish uploading.' });
    return null;
  }
  useCompose.getState().patch(key, { error: '' });
  await saveDraft(key, true);
  const w = win(key);
  if (!w || w.error || !w.draftId) return null;
  useCompose.getState().patch(key, { sending: true });
  try {
    const answer = await composeApi.send(w.box, w.draftId);
    useCompose.getState().close(key);
    chain.delete(key);
    useCompose.getState().showSent({ box: w.box, threadId: answer.threadId });
    onKept?.();
    return answer;
  } catch (err) {
    useCompose.getState().patch(key, { sending: false, error: mailError(err, 'Could not send the message.') });
    return null;
  }
}

/** Takes the message away, and its saved draft with it. */
export async function discardMessage(key: string): Promise<boolean> {
  const w = win(key);
  if (!w) return true;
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
  onKept?.();
  return true;
}

/** Closing keeps the draft: it is saved, then the message goes from the screen. */
export async function closeMessage(key: string): Promise<void> {
  const w = win(key);
  if (!w) return;
  if (!winBlank(w)) {
    const kept = await saveDraft(key);
    if (!kept) {
      // The refusal stays on screen rather than being lost with the message.
      if (win(key)?.error) return;
    }
  } else if (w.draftId) {
    // Everything was taken out of a kept draft: nothing is left to keep.
    await discardMessage(key);
    return;
  }
  useCompose.getState().close(key);
  chain.delete(key);
}
