import { api } from '@/shared/api/client';
import type { Person } from './list';
import { fitsKeepalive, formatAddress, fromPerson, parseAddress, type Recipient } from './compose';

/** A file kept by the server for a message: from an upload, from Drive, or a forwarded original's. */
export interface Attached {
  blobId: string;
  name: string;
  type: string;
  size: number;
}

/** A Drive file linked from a message. */
export interface DriveLink {
  id: string;
  name: string;
  url: string;
}

/** What POST and PUT of a draft take (internal/webmail/API-stage4.md). */
export interface DraftBody {
  from?: string;
  to: string[];
  cc: string[];
  bcc: string[];
  subject: string;
  html: string;
  inReplyTo?: string;
  forwardOf?: string;
  attachments: Attached[];
  driveLinks: string[];
}

/** A saved draft. Its id changes with every save. */
export interface DraftDoc extends DraftBody {
  id: string;
  threadId: string;
  savedAt: string;
  links: DriveLink[];
  /** A Drive link is in the message and somebody outside the organization is getting it. */
  outsideRecipients: boolean;
}

export interface SendAnswer {
  id: string;
  threadId: string;
  sentAt: string;
}

/** What a new message, a reply or a forward starts with. */
export interface ComposeStart {
  from: string;
  fromOptions: string[];
  to: Person[];
  cc: Person[];
  subject: string;
  /** An empty line, the signature, then for a reply or a forward the quote. */
  html: string;
  inReplyTo?: string;
  forwardOf?: string;
  attachments: Attached[];
  signature: string;
  orgDomains: string[];
  maxAttachmentBytes: number;
}

/** Somebody the To field offers: `member` is set for people of the organization. */
export type Contact = Recipient;

/** The people of a draft, as the server wrote them ("Name <address>" or bare), as chips. */
export const recipientsOf = (list: string[] | undefined): Recipient[] => (list ?? []).filter((s) => s.trim()).map(parseAddress);

export const peopleAsRecipients = (list: Person[] | undefined): Recipient[] => (list ?? []).map(fromPerson);

/** The routes of writing mail (internal/webmail/API-stage4.md). */
export const composeApi = {
  /** What a new message, or a reply (`mode` reply or all) or forward of message `reply`, starts with. */
  start: async (box: string, from?: { message: string; mode: 'reply' | 'all' | 'forward' }): Promise<ComposeStart> => {
    const params = from ? { reply: from.message, mode: from.mode } : undefined;
    const { data } = await api.get<ComposeStart>(`/mail/boxes/${box}/compose`, {
      params,
    });
    return {
      ...data,
      to: data.to ?? [],
      cc: data.cc ?? [],
      attachments: data.attachments ?? [],
      fromOptions: data.fromOptions ?? [],
      orgDomains: data.orgDomains ?? [],
    };
  },
  /** Members by name first, then the people written to or heard from lately. */
  contacts: async (q: string, signal?: AbortSignal): Promise<Contact[]> => {
    const { data } = await api.get<Contact[] | { contacts: Contact[] }>('/mail/contacts', { params: { q }, signal });
    return Array.isArray(data) ? data : (data?.contacts ?? []);
  },
  draft: async (box: string, id: string): Promise<DraftDoc> => {
    const { data } = await api.get<DraftDoc>(`/mail/boxes/${box}/drafts/${id}`);
    return {
      ...data,
      to: data.to ?? [],
      cc: data.cc ?? [],
      bcc: data.bcc ?? [],
      attachments: data.attachments ?? [],
      driveLinks: data.driveLinks ?? [],
      links: data.links ?? [],
    };
  },
  /** Saves into Drafts: the first save makes the draft, the next ones replace it under a new id. */
  saveDraft: async (box: string, id: string | null, body: DraftBody): Promise<DraftDoc> => {
    const { data } = id ? await api.put<DraftDoc>(`/mail/boxes/${box}/drafts/${id}`, body) : await api.post<DraftDoc>(`/mail/boxes/${box}/drafts`, body);
    return data;
  },
  /**
   * The save of a page being left: a request the browser finishes after the page is gone.
   * It goes the way the client's requests go (same origin, the cookies, the CSRF header).
   * Answers false, sending nothing, when the body is too big for such a request.
   * `onSaved` is called with the answer if the page is still there to take it.
   */
  saveDraftOnLeave: (box: string, id: string | null, body: DraftBody, onSaved?: (saved: DraftDoc) => void): boolean => {
    const json = JSON.stringify(body);
    if (!fitsKeepalive(json)) return false;
    const csrf = document.querySelector('meta[name="csrf-token"]')?.getAttribute('content');
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (csrf) headers['X-CSRF-Token'] = csrf;
    fetch(id ? `/api/mail/boxes/${box}/drafts/${id}` : `/api/mail/boxes/${box}/drafts`, {
      method: id ? 'PUT' : 'POST',
      headers,
      body: json,
      credentials: 'same-origin',
      keepalive: true,
    })
      .then(async (res) => {
        if (res.ok && onSaved) onSaved((await res.json()) as DraftDoc);
      })
      .catch(() => undefined);
    return true;
  },
  deleteDraft: (box: string, id: string) => api.delete(`/mail/boxes/${box}/drafts/${id}`),
  /** One attachment, streamed; the server checks its bytes are what its name says. */
  upload: async (box: string, file: File, onProgress?: (pct: number) => void, signal?: AbortSignal): Promise<Attached> => {
    const form = new FormData();
    form.append('file', file, file.name);
    const { data } = await api.post<Attached>(`/mail/boxes/${box}/uploads`, form, {
      signal,
      timeout: 0,
      // The client's default JSON type would make axios send the form as JSON;
      // with this one it sends the form, and the browser adds the boundary.
      headers: { 'Content-Type': 'multipart/form-data' },
      onUploadProgress: (e) => {
        if (e.total) onProgress?.(Math.min(100, Math.round((e.loaded / e.total) * 100)));
      },
    });
    return data;
  },
  /** A copy of a Drive file's bytes as an attachment. */
  attachFromDrive: async (box: string, itemId: string): Promise<Attached> => {
    const { data } = await api.post<Attached>(`/mail/boxes/${box}/uploads/drive`, { itemId }, { timeout: 0 });
    return data;
  },
  send: async (box: string, id: string): Promise<SendAnswer> => (await api.post<SendAnswer>(`/mail/boxes/${box}/drafts/${id}/send`)).data,
  /** Send later: the draft goes at `at`, sent by the server. */
  schedule: async (box: string, id: string, at: Date): Promise<ScheduledMail> =>
    (await api.post<ScheduledMail>(`/mail/boxes/${box}/drafts/${id}/schedule`, { sendAt: at.toISOString() })).data,
  scheduled: async (box: string): Promise<ScheduledMail[]> => (await api.get<{ scheduled: ScheduledMail[] }>(`/mail/boxes/${box}/scheduled`)).data.scheduled,
  cancelScheduled: async (box: string, id: string): Promise<void> => {
    await api.delete(`/mail/boxes/${box}/scheduled/${id}`);
  },
  sendScheduledNow: async (box: string, id: string): Promise<SendAnswer> =>
    (await api.post<SendAnswer>(`/mail/boxes/${box}/scheduled/${id}/send`)).data,
};

/** A message waiting to be sent later, as the Scheduled folder lists it. */
export interface ScheduledMail {
  id: string;
  draftId: string;
  sendAt: string;
  subject: string;
  to: string[];
  /** Why the send at its time did not go; empty while it waits. */
  failure: string;
  failedAt: string | null;
}

export const scheduledKey = (box: string) => ['mail', 'scheduled', box] as const;

export const asAddresses = (list: Recipient[]): string[] => list.map(formatAddress);
