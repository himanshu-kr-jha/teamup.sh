import type { AxiosError } from 'axios';
import { useQuery } from '@tanstack/react-query';
import { api } from '@/shared/api/client';
import type { AddressKind, MailConnect } from './settings';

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

export const mailApi = {
  me: () => api.get<MailMe>('/mail/me'),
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
  return useQuery({
    queryKey: MAIL_ME_KEY,
    queryFn: async () => (await mailApi.me()).data,
    retry: (count, err) => !mailNotInstalled(err) && count < 2,
    staleTime: 30_000,
  });
}
