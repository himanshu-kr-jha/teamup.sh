import { api } from '@/shared/api/client';
import type { Person } from './list';
import type { Recipient } from './compose';

/** What the upload route answers for one attachment. */
export interface UploadedFile {
  blobId: string;
  name: string;
  size: number;
  type: string;
}

/** A Drive file linked from a message. */
export interface DriveLink {
  itemId: string;
  name: string;
}

/**
 * What is saved of a draft: PUT and POST take this (internal/webmail/API-stage4.md).
 * Attachments go as the files the server kept, links as Drive item ids; a
 * forward's original attachments go along by `forwardOf`.
 */
export interface DraftBody {
  from?: string;
  to: Person[];
  cc: Person[];
  bcc: Person[];
  subject: string;
  html: string;
  inReplyTo?: string;
  forwardOf?: string;
  attachments: UploadedFile[];
  driveLinks: string[];
}

/** A saved draft, read back to continue it; `links` names its Drive links. */
export interface DraftDoc {
  id: string;
  from?: string;
  to: Person[];
  cc: Person[];
  bcc: Person[];
  subject: string;
  html: string;
  inReplyTo?: string;
  forwardOf?: string;
  attachments: UploadedFile[];
  driveLinks: string[];
  links: Array<{ id: string; name: string; url: string }>;
  /** A Drive link goes to somebody outside the organization, who cannot open it. */
  outsideRecipients?: boolean;
}

export interface SendAnswer {
  id: string;
  threadId: string;
  sentAt: string;
}

/** Somebody the To field offers: `member` is set for people of the organization. */
export type Contact = Recipient;

export const asPeople = (list: Recipient[]): Person[] =>
  list.map((r) => (r.name?.trim() ? { name: r.name.trim(), address: r.address.trim() } : { address: r.address.trim() }));

/** The routes of writing mail (.scratch/mail/spec.md, section 4). */
export const composeApi = {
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
  /** Saves into Drafts; the first save makes the draft, the next ones replace it. Answers the draft's id. */
  saveDraft: async (box: string, id: string | null, body: DraftBody): Promise<string> => {
    const { data } = id
      ? await api.put<{ id?: string }>(`/mail/boxes/${box}/drafts/${id}`, body)
      : await api.post<{ id: string }>(`/mail/boxes/${box}/drafts`, body);
    return data?.id ?? id ?? '';
  },
  deleteDraft: (box: string, id: string) => api.delete(`/mail/boxes/${box}/drafts/${id}`),
  /** One attachment, streamed; the server checks its bytes are what its name says. */
  upload: async (box: string, file: File, onProgress?: (pct: number) => void, signal?: AbortSignal): Promise<UploadedFile> => {
    const form = new FormData();
    form.append('file', file, file.name);
    const { data } = await api.post<UploadedFile>(`/mail/boxes/${box}/uploads`, form, {
      signal,
      timeout: 0,
      onUploadProgress: (e) => {
        if (e.total) onProgress?.(Math.min(100, Math.round((e.loaded / e.total) * 100)));
      },
    });
    return data;
  },
  /** A copy of a Drive file's bytes as an attachment; answers as an upload does. */
  attachFromDrive: async (box: string, itemId: string): Promise<UploadedFile> => {
    const { data } = await api.post<UploadedFile>(`/mail/boxes/${box}/uploads/drive`, { itemId }, { timeout: 0 });
    return data;
  },
  send: async (box: string, id: string): Promise<SendAnswer> => (await api.post<SendAnswer>(`/mail/boxes/${box}/drafts/${id}/send`)).data,
};
