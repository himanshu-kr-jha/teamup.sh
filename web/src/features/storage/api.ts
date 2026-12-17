import type { AxiosError } from 'axios';
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { api } from '@/shared/api/client';
import type { StorageMe, StorageState } from './storage';

/** The organization's storage settings and total use (GET /storage/settings). */
export interface StorageSettings {
  defaultQuotaBytes: number;
  orgQuotaBytes: number | null;
  orgUsedBytes: number;
  orgState: StorageState;
}

export interface StoragePerson {
  userId: string;
  name: string;
  usedBytes: number;
  quotaBytes: number | null;
  quotaIsDefault: boolean;
  state: StorageState;
}

export interface StoragePeople {
  people: StoragePerson[];
  formerMembersBytes: number;
  guestBytes: number;
}

export interface StorageTeam {
  teamId: string;
  name: string;
  memberCount: number;
  membersUsedBytes: number;
  teamFolderBytes: number;
}

export interface StorageChange {
  id: string;
  actorId: string | null;
  actorName: string;
  action: 'storage.default_quota_changed' | 'storage.org_quota_changed' | 'storage.person_quota_changed' | string;
  personId: string | null;
  personName: string;
  oldValue: { mode?: QuotaMode; quotaBytes?: number | null } | null;
  newValue: { mode?: QuotaMode; quotaBytes?: number | null } | null;
  createdAt: string;
}

export type QuotaMode = 'default' | 'custom' | 'unlimited';

export const storageApi = {
  me: () => api.get<StorageMe>('/storage/me'),
  settings: () => api.get<StorageSettings>('/storage/settings'),
  setSettings: (data: { defaultQuotaBytes: number; orgQuotaBytes: number | null }) =>
    api.put<StorageSettings>('/storage/settings', data),
  people: () => api.get<StoragePeople>('/storage/people'),
  setPersonQuota: (userId: string, data: { mode: QuotaMode; quotaBytes: number | null }) =>
    api.put<StoragePerson>(`/storage/people/${userId}`, data),
  teams: () => api.get<{ teams: StorageTeam[] }>('/storage/teams'),
  changes: () => api.get<{ changes: StorageChange[] }>('/storage/changes'),
  /** Takes a sent chat or task comment file away from its conversation, for good. */
  removeFile: (attachmentId: string) => api.post(`/files/${attachmentId}/remove`),
};

export const STORAGE_ME_KEY = ['storage', 'me'] as const;

/** Five minutes: the banner's regular look, besides focus and every upload. */
const REFRESH_MS = 5 * 60 * 1000;

/** What the signed-in person uses and may use. Read by the banner and the Settings card. */
export function useStorageMe(enabled = true) {
  return useQuery({
    queryKey: STORAGE_ME_KEY,
    queryFn: async () => (await storageApi.me()).data,
    enabled,
    refetchInterval: REFRESH_MS,
    refetchOnWindowFocus: true,
    staleTime: 30_000,
  });
}

/** After an upload, a removal or a quota change: everybody's figures are read again. */
export function refreshStorage(client: QueryClient) {
  void client.invalidateQueries({ queryKey: ['storage'] });
}

/** The server's words when an upload does not fit, or null for any other failure. */
export function quotaRefusal(err: unknown): string | null {
  const e = err as AxiosError<{ code?: string; error?: string }>;
  if (e?.response?.status === 413 && e.response.data?.code === 'QUOTA_EXCEEDED' && e.response.data.error) {
    return e.response.data.error;
  }
  return null;
}
