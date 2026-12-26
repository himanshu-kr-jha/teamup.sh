import { api } from '@/shared/api/client';

export type KeyScope = 'read' | 'write';

export interface KeyOwner {
  id: string;
  name: string;
  email: string;
  active: boolean;
}

/** An API key as the server shows it: never the secret, only its last four characters. */
export interface ApiKey {
  id: string;
  name: string;
  scope: KeyScope;
  hint: string;
  createdAt: string;
  /** Null for a key that never expires. */
  expiresAt: string | null;
  lastUsedAt: string | null;
  lastUsedIp?: string;
  revokedAt: string | null;
  expired: boolean;
  expiringSoon: boolean;
  /** Only in the administrators' list. */
  owner?: KeyOwner;
}

export interface KeySettings {
  enabled: boolean;
  allowNever: boolean;
}

export interface CreateKeyRequest {
  name: string;
  scope: KeyScope;
  /** 30, 90 or 365, or 0 for never. */
  expiresInDays: number;
}

/** Personal API keys (docs/API-KEYS.md). Only a signed-in session reaches these, never a key. */
export const apiKeysApi = {
  mine: () => api.get<{ keys: ApiKey[]; settings: KeySettings; max: number }>('/api-keys'),
  create: (body: CreateKeyRequest) => api.post<{ key: ApiKey; secret: string }>('/api-keys', body),
  revoke: (id: string) => api.delete(`/api-keys/${id}`),
  all: () => api.get<{ keys: ApiKey[] }>('/api-keys/all'),
  settings: () => api.get<KeySettings>('/api-keys/settings'),
  /** Answers, too, how many keys that never expired were given 90 days. */
  setSettings: (body: KeySettings) => api.put<KeySettings & { keysGivenExpiry: number }>('/api-keys/settings', body),
};
