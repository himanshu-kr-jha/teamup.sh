import type { AxiosError } from 'axios';
import { useQuery } from '@tanstack/react-query';
import { api } from '@/shared/api/client';
import type { AddressKind, MailConnect } from './settings';
import type { OutOfOffice } from './outOfOffice';
import { useMailOn } from './useMailOn';

/** GET /mail/me for somebody with a mailbox. */
export interface MailMeOn {
  on: true;
  addresses: Array<{ address: string; kind: AddressKind }>;
  mailbox: { id: string; usedBytes: number };
  appPasswords: AppPassword[];
  connect: MailConnect;
}

/** GET /mail/me: off for somebody without a mailbox. */
export type MailMe = MailMeOn | { on: false };

export interface AppPassword {
  id: string;
  label: string;
  createdAt: string;
}

/** What a task made from a message is made of: the task form's fields and the attachments ticked. */
export interface MailTaskBody {
  title: string;
  description?: string;
  priority?: string;
  taskType?: string;
  assigneeId?: string;
  projectId?: string;
  dueDate?: string;
  attachmentIds: string[];
}

export const mailApi = {
  me: () => api.get<MailMe>('/mail/me'),
  outOfOffice: async (): Promise<OutOfOffice> => (await api.get<OutOfOffice>('/mail/me/out-of-office')).data,
  setOutOfOffice: async (o: Omit<OutOfOffice, 'source'>): Promise<OutOfOffice> =>
    (await api.put<OutOfOffice>('/mail/me/out-of-office', o)).data,
  /** Makes a task from a message, remembering the mail; the answer is the task, as POST /tasks gives it. */
  makeTask: async (box: string, message: string, body: MailTaskBody): Promise<{ id: string }> =>
    (await api.post<{ id: string }>(`/mail/boxes/${box}/messages/${message}/task`, body)).data,
  /** Posts a card for the message into each conversation, with the ticked attachments as files. */
  share: (box: string, message: string, body: { channelIds: string[]; attachmentIds: string[] }) =>
    api.post(`/mail/boxes/${box}/messages/${message}/share`, body),
  /** Copies attachments into a Drive folder the person may edit. */
  saveAttachments: (box: string, message: string, body: { attachmentIds: string[]; folderId: string }) =>
    api.post(`/mail/boxes/${box}/messages/${message}/attachments/save`, body),
  makeAppPassword: (label: string) => api.post<AppPassword & { secret: string }>('/mail/me/app-passwords', { label }),
  revokeAppPassword: (id: string) => api.delete(`/mail/me/app-passwords/${id}`),
};

export const MAIL_ME_KEY = ['mail', 'me'] as const;

/** True for the 404 of a server without TeamUp Mail installed. */
export function mailNotInstalled(err: unknown): boolean {
  return (err as AxiosError | undefined)?.response?.status === 404;
}

/**
 * The signed-in person's mail, or null when they have none: TeamUp Mail is not
 * installed (404, never asked again) or they have no mailbox.
 */
export function useMailMe() {
  // On a server without Mail nothing is asked: the answer would only ever be 404.
  const mailOn = useMailOn();
  return useQuery({
    enabled: mailOn,
    queryKey: MAIL_ME_KEY,
    queryFn: async () => (await mailApi.me()).data,
    retry: (count, err) => !mailNotInstalled(err) && count < 2,
    staleTime: 30_000,
  });
}
