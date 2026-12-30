import type { AxiosError } from 'axios';
import { useQuery } from '@tanstack/react-query';
import { api } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useMailMe } from './api';
import { normalizeInviteState, type InviteAnswer, type InviteState } from './invites';
import { ownUnread, type GrantRole, type Handled } from './shared';
import {
  FOLDER_ROLES,
  MAIL_REFRESH_MS,
  MAIL_UNREACHABLE,
  type FolderRole,
  type FolderKey,
  apiFolder,
  type MailMessage,
  type MoveTo,
  type ThreadItem,
} from './list';

/** One folder of a mailbox, as GET /mail/boxes gives it. */
export interface MailFolder {
  id: string;
  role: FolderRole;
  name: string;
  unread: number;
  total: number;
}

/** A mailbox the person may open, with its folders. */
export interface MailBox {
  id: string;
  /** Its address or name, when the server says it. */
  name?: string;
  address?: string;
  /**
   * "shared" for a shared inbox the person was given, "personal" for their own mailbox, "access" for somebody's
   * mailbox opened for reading with a reason (until `until`), "left" for the mailbox of somebody who has left,
   * read-only for the person it was given to. For the last two `name` is the person's name.
   */
  kind?: 'personal' | 'shared' | 'access' | 'left';
  /** When an opened mailbox closes again, as an ISO time. */
  until?: string;
  /** The opening of an "access" mailbox, which End now ends. */
  sessionId?: string;
  /** What a shared inbox lets the person do. */
  role?: GrantRole;
  /** Whether the person switched on notifications for a shared inbox. */
  watching?: boolean;
  folders: MailFolder[];
  /** The mailbox's folders besides the six (an import's, a mail app's), by path; read and moved out of like Archive. */
  otherFolders?: OtherFolder[];
}

/** A folder besides the six, as GET /mail/boxes gives it. */
export interface OtherFolder {
  id: string;
  name: string;
  unread: number;
  total: number;
}

/** An opened conversation: its messages and, in a shared inbox, who answered or handled it. */
export interface ThreadView {
  messages: MailMessage[];
  handled: Handled | null;
}

/** One page of a folder's conversations; `next` is where the following page starts. */
export interface ThreadPage {
  threads: ThreadItem[];
  next: string | null;
}

export interface UnreadCounts {
  total: number;
  boxes: Array<{ id: string; unread: number }>;
}

export type NotifyLevel = 'all' | 'inside' | 'none';

/**
 * The messages a change acts on: whole conversations, narrowed to their
 * messages in the folder the person is looking at, or messages by id. A
 * move never touches the person's own mail in Sent or Drafts.
 */
export interface Selection {
  ids?: string[];
  threadIds?: string[];
  from?: FolderKey;
}

/** Where a message was before a move, and its spam keywords: what Undo puts back. */
export interface Previous {
  id: string;
  mailboxIds: string[];
  junk: boolean;
  notjunk: boolean;
}

export interface MoveResult {
  moved: number;
  restore: Previous[];
}

export interface MailPrefs {
  level: NotifyLevel;
  trustedSenders: string[];
}

/** The pieces of the stage 3 routes that the web depends on, all in one place. */
export const mailReadApi = {
  boxes: async (): Promise<MailBox[]> => {
    const { data } = await api.get<MailBox[] | { boxes: MailBox[] }>('/mail/boxes');
    const list = Array.isArray(data) ? data : (data?.boxes ?? []);
    return list.map((b) => ({
      ...b,
      folders: [...(b.folders ?? [])].sort((a, b2) => FOLDER_ROLES.indexOf(a.role) - FOLDER_ROLES.indexOf(b2.role)),
    }));
  },
  threads: async (box: string, folder: FolderKey, q: string, before: string | null): Promise<ThreadPage> => {
    const params: Record<string, string> = {};
    // A search looks across the mailbox but Spam and Trash; in those two it
    // looks in the folder itself. A folder lists its own.
    if (q.trim()) {
      params.q = q.trim();
      if (folder === 'junk' || folder === 'trash') params.folder = folder;
    } else params.folder = apiFolder(folder);
    if (before) params.before = before;
    const { data } = await api.get<{ threads: ThreadItem[]; next?: string | null }>(`/mail/boxes/${box}/threads`, { params });
    return { threads: data?.threads ?? [], next: data?.next ?? null };
  },
  thread: async (box: string, id: string, opts: { peek: boolean; pictures: boolean; folder: FolderKey }): Promise<ThreadView> => {
    // The folder says which messages of the conversation show: Spam's own in Spam, everything else elsewhere.
    const params: Record<string, string> = { folder: apiFolder(opts.folder) };
    if (opts.peek) params.peek = '1';
    if (opts.pictures) params.pictures = '1';
    const { data } = await api.get<MailMessage[] | { messages: MailMessage[]; handled?: Handled | null }>(`/mail/boxes/${box}/threads/${id}`, { params });
    if (Array.isArray(data)) return { messages: data, handled: null };
    return { messages: data?.messages ?? [], handled: data?.handled ?? null };
  },
  /** Answers an invitation that came by mail: the server sends the reply from the person's address and records it. */
  answerInvite: async (id: string, response: InviteAnswer): Promise<InviteState | undefined> => {
    const { data } = await api.post<{ state?: string; response?: string } | undefined>(`/mail/invites/${id}/answer`, { response });
    return normalizeInviteState(data?.state ?? data?.response);
  },
  /** Marks a conversation of a shared inbox handled by the person; the answer is who and when. */
  markHandled: async (box: string, id: string): Promise<Handled | null> => {
    const { data } = await api.post<{ handled?: Handled } | Handled | undefined>(`/mail/boxes/${box}/threads/${id}/handled`);
    const h = (data as { handled?: Handled } | undefined)?.handled ?? (data as Handled | undefined);
    return h && h.state ? h : null;
  },
  /** Switches the person's notifications for a shared inbox on or off. */
  watch: (box: string, on: boolean) => api.put(`/mail/boxes/${box}/watch`, { on }),
  flags: (box: string, sel: Selection, read: boolean) =>
    api.post(`/mail/boxes/${box}/messages/flags`, { ...sel, from: sel.from && apiFolder(sel.from), read }),
  /** Moves; the answer says where each message was, for Undo. */
  move: async (box: string, sel: Selection, to: MoveTo): Promise<MoveResult> => {
    const { data } = await api.post<MoveResult>(`/mail/boxes/${box}/messages/move`, { ...sel, from: sel.from && apiFolder(sel.from), to });
    return { moved: data?.moved ?? 0, restore: data?.restore ?? [] };
  },
  /** Puts messages back exactly where a move found them. */
  restore: (box: string, items: Previous[]) => api.post(`/mail/boxes/${box}/messages/restore`, { items }),
  emptyTrash: (box: string) => api.post(`/mail/boxes/${box}/trash/empty`),
  unread: async (): Promise<UnreadCounts> => (await api.get<UnreadCounts>('/mail/unread')).data,
  prefs: async (): Promise<MailPrefs> => {
    const { data } = await api.get<Partial<MailPrefs>>('/mail/prefs');
    return { level: data?.level ?? 'inside', trustedSenders: data?.trustedSenders ?? [] };
  },
  setLevel: (level: NotifyLevel) => api.put('/mail/prefs', { level }),
  /** The person's signature: plain text, added below new messages and above quoted text. */
  signature: async (): Promise<string> => (await api.get<{ signature?: string }>('/mail/signature')).data?.signature ?? '',
  setSignature: (signature: string) => api.put('/mail/signature', { signature }),
  trustSender: (address: string) => api.put('/mail/prefs', { trustSender: address }),
};

export const attachmentUrl = (box: string, message: string, attachment: string) =>
  `/api/mail/boxes/${box}/messages/${message}/attachments/${attachment}`;
export const rawUrl = (box: string, message: string) => `/api/mail/boxes/${box}/messages/${message}/raw`;

export const MAIL_KEYS = {
  all: ['mail'] as const,
  boxes: ['mail', 'boxes'] as const,
  unread: ['mail', 'unread'] as const,
  prefs: ['mail', 'prefs'] as const,
  signature: ['mail', 'signature'] as const,
  threads: ['mail', 'threads'] as const,
  thread: ['mail', 'thread'] as const,
};

/** Whether this person has a mailbox: the only people who see Mail anywhere. */
export function useHasMailbox(): boolean {
  const { data } = useMailMe();
  return data?.on === true;
}

/** The mailboxes the person may open; refetched with the live updates. */
export function useMailBoxes() {
  const has = useHasMailbox();
  return useQuery({
    queryKey: MAIL_KEYS.boxes,
    queryFn: mailReadApi.boxes,
    enabled: has,
    staleTime: 30_000,
    refetchInterval: MAIL_REFRESH_MS,
    refetchOnWindowFocus: true,
  });
}

/** The number on Mail's tab, of the person's own mailbox. Zero until it is known, and for people without a mailbox. */
export function useUnreadMail(): number {
  const has = useHasMailbox();
  const me = useMailMe();
  const own = me.data?.on === true ? me.data.mailbox.id : undefined;
  const { data } = useQuery({
    queryKey: MAIL_KEYS.unread,
    queryFn: mailReadApi.unread,
    enabled: has,
    staleTime: 30_000,
    refetchInterval: MAIL_REFRESH_MS,
    refetchOnWindowFocus: true,
  });
  // Only the person's own mailbox: a shared inbox is the team's, and its number stays inside Mail.
  return ownUnread(data, own);
}

export function mailStatus(err: unknown): number | undefined {
  return (err as AxiosError | undefined)?.response?.status;
}

/** Whether the mail engine is down, which the server says with a 503. */
export function mailUnreachable(err: unknown): boolean {
  return mailStatus(err) === 503;
}

/** The server's own words for a failed mail request, the engine's 503 included. */
export function mailError(err: unknown, fallback = 'Something went wrong. Please try again.'): string {
  if (mailUnreachable(err)) {
    return (err as AxiosError<{ error?: string }>).response?.data?.error || MAIL_UNREACHABLE;
  }
  return apiErrorMessage(err, fallback);
}
