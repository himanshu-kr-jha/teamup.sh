import { api } from '@/shared/api/client';
import type { DnsCheck } from './checks';
import type { GrantInput, GrantRole } from '../shared';
import type { AccessEntry } from '../access';
import type { VirusScanning } from './virusScanning';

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
  /** The domain's logo for recipients' inboxes (BIMI), null for none. */
  bimi?: BimiView | null;
}

/** A domain's BIMI logo, its public address and the record that names it. */
export interface BimiView {
  /** The public address receivers fetch, which the record's l= names. */
  logoUrl: string;
  /** The same file by this site's own path, with its version, for the preview. */
  previewUrl: string;
  certificateUrl: string;
  recordName: string;
  recordValue: string;
  bytes: number;
  updatedAt: string;
  /** The record's last check, null before it has been checked. */
  check: DnsCheck | null;
}

export const mailAdminApi = {
  settings: () => api.get<MailSettings>('/mail/admin/settings'),
  /** The virus scanner's card, there with TeamUp Mail installed or not. */
  virusScanning: () => api.get<VirusScanning>('/mail/virus-scanning'),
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
  /** Saves a domain's BIMI logo (svg left out keeps the one there) and the certificate's address ('' for none). */
  setBimi: (id: string, data: { svg?: string; certificateUrl: string }) => api.put<MailDomain>(`/mail/admin/domains/${id}/bimi`, data),
  removeBimi: (id: string) => api.delete(`/mail/admin/domains/${id}/bimi`),
  previewMailboxes: () => api.post<MailboxPreview>('/mail/admin/mailboxes/preview'),
  turnOnMailboxes: (overrides: Array<{ userId: string; localPart: string }>) =>
    api.post<{ mailboxes: number }>('/mail/admin/mailboxes/turn-on', { overrides }),
  turnOffMailboxes: () => api.post('/mail/admin/mailboxes/turn-off'),
  /** Everybody's mailbox, and who could not be emailed where they sign in now (stage 9). */
  mailboxes: (q: string) =>
    api.get<{ mailboxes: MailboxRow[]; notTold?: Array<{ userId: string; name: string; email: string; address: string }> }>(
      '/mail/admin/mailboxes',
      { params: q ? { q } : {} }
    ),
  addresses: (q: string) => api.get<{ addresses: AddressRow[] }>('/mail/admin/addresses', { params: q ? { q } : {} }),
  setAddress: (userId: string, data: { localPart: string; domainId: string; confirm?: boolean }) =>
    api.put<{ address: string; old: string }>(`/mail/admin/people/${userId}/address`, data),
  releaseAddress: (id: string) => api.post(`/mail/admin/addresses/${id}/release`, { confirm: true }),
  shared: async () => listOf<SharedInbox>((await api.get('/mail/admin/shared')).data, 'shared'),
  makeShared: (data: { address: string; localPart: string; domainId: string; name: string }) => api.post<SharedInbox>('/mail/admin/shared', data),
  renameShared: (id: string, name: string) => api.patch<SharedInbox>(`/mail/admin/shared/${id}`, { name }),
  removeShared: (id: string) => api.delete(`/mail/admin/shared/${id}`),
  setGrants: (id: string, grants: GrantInput[]) => api.put(`/mail/admin/shared/${id}/grants`, grants),
  aliases: async () => listOf<MailAlias>((await api.get('/mail/admin/aliases')).data, 'aliases'),
  makeAlias: (data: { address: string; localPart: string; domainId: string; userIds: string[] }) => api.post<MailAlias>('/mail/admin/aliases', data),
  setAlias: (id: string, userIds: string[]) => api.put<MailAlias>(`/mail/admin/aliases/${id}`, { userIds }),
  removeAlias: (id: string) => api.delete(`/mail/admin/aliases/${id}`),
  teamAddresses: async () => listOf<TeamAddress>((await api.get('/mail/admin/team-addresses')).data, 'teamAddresses'),
  makeTeamAddress: (data: { address: string; localPart: string; domainId: string; teamId: string }) => api.post<TeamAddress>('/mail/admin/team-addresses', data),
  removeTeamAddress: (id: string) => api.delete(`/mail/admin/team-addresses/${id}`),
  /** Opens somebody's mailbox for reading; `hours` is 1 to 168. The mailbox then shows in Mail's list of boxes until `until`. */
  openAccess: (data: { userId: string; reason: string; hours: number }) =>
    api.post<{ sessionId: string; mailboxId: string; until: string }>('/mail/access', data),
  /** Every opening and what was read in it, newest first. */
  accessLog: async () => listOf<AccessEntry>((await api.get('/mail/access/log')).data, 'entries'),
  /** Everybody whose mailbox may be opened: everybody else with a mailbox but the owner, leavers marked. */
  accessPeople: async () => listOf<AccessPerson>((await api.get('/mail/access/people')).data, 'people'),
  /** Ends a running opening now; the owner and anybody who may read somebody else's mail may end any. */
  endAccess: (sessionId: string) => api.post(`/mail/access/${sessionId}/end`),
  /** Mailboxes an administrator may export: everybody's but the owners' and the caller's own. */
  exportMailboxes: async () => listOf<ExportMailbox>((await api.get('/mail/exports/mailboxes')).data, 'mailboxes'),
  /** The caller's exports, newest first (their own downloads too). */
  exports: async () => listOf<MailExport>((await api.get('/mail/exports')).data, 'exports'),
  /** Asks for an export of other people's mail ("admin") or of every mailbox ("all", the owner alone). */
  startExport: (data: { kind: 'admin' | 'all'; mailboxIds: string[]; reason: string }) => api.post<MailExport>('/mail/exports', data),
  deleteExport: (id: string) => api.delete(`/mail/exports/${id}`),
  /** A link to a ready export that works for 10 minutes; each ask is recorded for good. */
  exportLink: async (id: string) => (await api.get<{ url: string }>(`/mail/exports/${id}/download`, { params: { as: 'link' } })).data.url,
  /** The permanent record of exports: who asked, whose mail, why, and each download. */
  exportLog: async () => listOf<ExportTrailEntry>((await api.get('/mail/exports/log')).data, 'log'),
};

export const EXPORTS_KEY = ['mail', 'exports'] as const;
export const EXPORT_MAILBOXES_KEY = ['mail', 'exports', 'mailboxes'] as const;
export const EXPORT_LOG_KEY = ['mail', 'exports', 'log'] as const;

/** A mailbox the picker offers. */
export interface ExportMailbox {
  id: string;
  name: string;
  address: string;
  kind: 'personal' | 'shared' | 'left';
}

/** An export as the server answers it. */
export interface MailExport {
  id: string;
  kind: 'own' | 'admin' | 'all';
  state: 'queued' | 'running' | 'ready' | 'failed' | 'deleted';
  stateReason?: string;
  messages: number;
  size: number;
  reason?: string;
  people?: string[];
  createdAt: string;
  readyAt?: string;
  expiresAt?: string;
}

/** One export in the permanent record. */
export interface ExportTrailEntry {
  id: string;
  kind: string;
  actorId: string;
  actorName: string;
  people: string[];
  reason: string;
  at: string;
  downloads: string[];
  /** Who removed the file, and when. */
  deletions: { actorId: string; actorName: string; at: string }[];
}

/** Somebody whose mailbox may be opened. */
export interface AccessPerson {
  userId: string;
  name: string;
  address: string;
  /** They have been deactivated. */
  left: boolean;
}

export const ACCESS_PEOPLE_KEY = ['mail', 'access', 'people'] as const;

/** A list the server may send bare or wrapped in an object under `key`. */
export function listOf<T>(data: unknown, key: string): T[] {
  if (Array.isArray(data)) return data as T[];
  const inner = (data as Record<string, unknown> | null | undefined)?.[key];
  return Array.isArray(inner) ? (inner as T[]) : [];
}

/** One grant of a shared inbox: to a person or to a team. */
export interface SharedGrant {
  userId?: string;
  teamId?: string;
  /** The person's or the team's name. */
  name?: string;
  role: GrantRole;
}

/** A shared inbox on the Shared inboxes card. */
export interface SharedInbox {
  id: string;
  name: string;
  address: string;
  grants: SharedGrant[];
  /** False until the mail server has made it. */
  inEngine?: boolean;
}

/** An alias to several people. */
export interface MailAlias {
  id: string;
  address: string;
  people: Array<{ userId: string; name?: string }>;
}

/** The address of a team. */
export interface TeamAddress {
  id: string;
  address: string;
  teamId: string | null;
  teamName?: string;
  /** False once the team is deleted: the address no longer delivers. */
  teamActive?: boolean;
}

export const SHARED_KEY = ['mail', 'admin', 'shared'] as const;
export const ALIASES_KEY = ['mail', 'admin', 'aliases'] as const;
export const TEAM_ADDRESSES_KEY = ['mail', 'admin', 'team-addresses'] as const;

export const ACCESS_LOG_KEY = ['mail', 'access', 'log'] as const;

export const MAIL_SETTINGS_KEY = ['mail', 'settings'] as const;
export const MAIL_DOMAINS_KEY = ['mail', 'domains'] as const;
export const MAILBOXES_KEY = ['mail', 'mailboxes'] as const;

/** POST /mail/admin/mailboxes/preview: every active member with the address they would get. */
export interface MailboxPreview {
  domain: { id: string; name: string };
  /** needsRecovery: their email is on TeamUp Mail, so turning on waits for an outside one (stage 9). */
  people: Array<{ userId: string; name: string; email: string; localPart: string; address: string; needsRecovery?: boolean }>;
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
