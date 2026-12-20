import { api } from '@/shared/api/client';
import type { DnsCheck } from './checks';

/** GET /mail/admin/settings. */
export interface MailSettings {
  installed: boolean;
  mailboxesOn: boolean;
  noreplyOn: boolean;
  noreplyAddress: string;
  noreplyNeeds: string[];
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
};
