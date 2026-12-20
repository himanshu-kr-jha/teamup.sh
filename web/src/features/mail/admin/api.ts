import { api } from '@/shared/api/client';
import type { DnsCheck } from './checks';

/** GET /mail/admin/settings. */
export interface MailSettings {
  installed: boolean;
  mailboxesOn: boolean;
  noreplyOn: boolean;
  noreplyAddress: string;
  noreplyNeeds: string[];
  /** What turning mailboxes on still waits for, such as ["SPF", "DKIM"]; empty when it may. */
  mailboxesNeeds: string[];
  addressPattern: string;
  dailySendLimit: number;
  maxAttachmentBytes: number;
  relay: RelayView;
  port25: { state: 'unknown' | 'open' | 'blocked'; checkedAt: string | null };
  engine: { state: 'ok' | 'down'; pendingChanges: number };
  mailHostname: string;
}

export type RelayKind = 'none' | 'ses' | 'postmark' | 'other';

export interface RelayView {
  kind: RelayKind;
  region?: string;
  host: string;
  port: number;
  username: string;
  hasSecret: boolean;
}

export interface RelayInput {
  kind: RelayKind;
  region?: string;
  host?: string;
  port?: number;
  username?: string;
  secret?: string;
}

export interface MailDomain {
  id: string;
  name: string;
  primary: boolean;
  verified: boolean;
  verifiedAt: string | null;
  verifyName: string;
  verifyValue: string;
  inEngine: boolean;
  checks: DnsCheck[];
}

export const mailAdminApi = {
  settings: () => api.get<MailSettings>('/mail/admin/settings'),
  setLimits: (data: { addressPattern: string; dailySendLimit: number; maxAttachmentBytes: number }) =>
    api.put<MailSettings>('/mail/admin/settings', data),
  port25: () => api.post<{ state: 'open' | 'blocked'; checkedAt: string }>('/mail/admin/port25-test'),
  setRelay: (data: RelayInput) => api.put<MailSettings>('/mail/admin/relay', data),
  testRelay: () => api.post<{ sent: boolean; to: string; message: string }>('/mail/admin/relay/test'),
  domains: () => api.get<{ domains: MailDomain[] }>('/mail/admin/domains'),
  addDomain: (name: string) => api.post<MailDomain>('/mail/admin/domains', { name }),
  verify: (id: string) => api.post<MailDomain>(`/mail/admin/domains/${id}/verify`),
  check: (id: string) => api.post<MailDomain>(`/mail/admin/domains/${id}/check`),
  makePrimary: (id: string) => api.put<MailDomain>(`/mail/admin/domains/${id}/primary`),
  remove: (id: string) => api.delete(`/mail/admin/domains/${id}`),
  setNoreply: (on: boolean) => api.put<MailSettings>('/mail/admin/noreply', { on }),
  previewMailboxes: () => api.post<MailboxPreview>('/mail/admin/mailboxes/preview'),
  turnOnMailboxes: (overrides: Array<{ userId: string; localPart: string }>) =>
    api.post<{ mailboxes: number }>('/mail/admin/mailboxes/turn-on', { overrides }),
  turnOffMailboxes: () => api.post('/mail/admin/mailboxes/turn-off'),
  mailboxes: (q: string) => api.get<{ mailboxes: MailboxRow[] }>('/mail/admin/mailboxes', { params: q ? { q } : {} }),
  addresses: (q: string) => api.get<{ addresses: AddressRow[] }>('/mail/admin/addresses', { params: q ? { q } : {} }),
  setAddress: (userId: string, data: { localPart: string; domainId: string; confirm?: boolean }) =>
    api.put<{ address: string; old: string }>(`/mail/admin/people/${userId}/address`, data),
  releaseAddress: (id: string) => api.post(`/mail/admin/addresses/${id}/release`, { confirm: true }),
};

export const MAIL_SETTINGS_KEY = ['mail', 'settings'] as const;
export const MAIL_DOMAINS_KEY = ['mail', 'domains'] as const;
export const MAILBOXES_KEY = ['mail', 'mailboxes'] as const;

/** POST /mail/admin/mailboxes/preview: every active member with the address they would get. */
export interface MailboxPreview {
  domain: { id: string; name: string };
  people: Array<{ userId: string; name: string; email: string; localPart: string; address: string }>;
  needs: string[];
}

/** One person's mailbox on the Mailboxes card. */
export interface MailboxRow {
  id: string;
  userId: string;
  name: string;
  address: string;
  /** The domain the address is on. */
  domainId: string;
  usedBytes: number;
  state: 'active' | 'leaver';
  /** False until the mail server has made the account. */
  inEngine: boolean;
}

export interface AddressRow {
  id: string;
  address: string;
  kind: 'main' | 'old' | 'alias' | 'team' | 'noreply';
  mailboxId: string | null;
  userId: string | null;
  name: string;
  reserved: boolean;
  state: string;
}
