import axios, { AxiosError, InternalAxiosRequestConfig } from 'axios';
import type { TaskNews } from '@/features/notifications/taskNews';
import type {
  ContributionDetail,
  Contributions,
  Dashboard,
  BlockedOnInput,
  Scrum,
  ScrumOrder,
  ScrumSummary,
} from '@/shared/types/dashboard';
import { signOutLocally } from '@/features/auth/session';
import { useAuthStore } from '@/shared/store/authStore';
import type { AvailabilityPerson, CalendarItem, CalendarKind } from '@/features/calendar/layout';
import type { CalendarGroup } from '@/features/calendar/people';
import type { DayMark } from '@/features/calendar/dayMarks';
import type { Repeat, SeriesScope } from '@/features/calendar/recurrence';
import type { CallLog } from '@/features/calls/callLog';
import type { BoardPage } from '@/features/tasks/boardPage';
import type { AttendanceDay, AudienceForm, AudienceOptions, ReviewDecision, StandingForm, StandingMeeting } from '@/features/calls/standing/standing';

export const api = axios.create({
  baseURL: '/api',
  withCredentials: true,
  headers: {
    'Content-Type': 'application/json',
  },
});

// Request interceptor: add CSRF token if needed
api.interceptors.request.use((config: InternalAxiosRequestConfig) => {
  const csrf = document.querySelector('meta[name="csrf-token"]')?.getAttribute('content');
  if (csrf) {
    config.headers.set('X-CSRF-Token', csrf);
  }
  return config;
});

// Response interceptor: handle 401 -> try refresh
let isRefreshing = false;
let failedQueue: Array<{
  resolve: (value: any) => void;
  reject: (reason: any) => void;
}> = [];

const processQueue = (error: any, token: string | null = null) => {
  failedQueue.forEach((prom) => {
    if (error) {
      prom.reject(error);
    } else {
      prom.resolve(token);
    }
  });
  failedQueue = [];
};

api.interceptors.response.use(
  (response) => response,
  async (error: AxiosError) => {
    const originalRequest = error.config as InternalAxiosRequestConfig & { _retry?: boolean };

    // A guest has no session to refresh: their 401 is a wrong passcode. Nor
    // has somebody signing in, whose 401 is the answer to show them: refreshing
    // first used to replace "invalid credentials" with "missing refresh token".
    if (
      error.response?.status === 401 &&
      !originalRequest._retry &&
      !originalRequest.url?.includes('/auth/refresh') &&
      !originalRequest.url?.startsWith('/auth/login') &&
      !originalRequest.url?.startsWith('/guest/')
    ) {
      if (isRefreshing) {
        return new Promise((resolve, reject) => {
          failedQueue.push({ resolve, reject });
        })
          .then(() => api.request(originalRequest))
          .catch((err) => Promise.reject(err));
      }

      originalRequest._retry = true;
      isRefreshing = true;

      try {
        await api.post('/auth/refresh');
        processQueue(null);
        return api.request(originalRequest);
      } catch (err) {
        processQueue(err, null);
        // Off to sign in again, so everything of theirs goes, as on signing out:
        // whoever signs in next on this browser must not be served it. A
        // visitor never signed in, such as a guest on a meeting link, has
        // nothing of theirs here, and clearing would start their page over.
        if (useAuthStore.getState().isAuthenticated) await signOutLocally();
        return Promise.reject(err);
      } finally {
        isRefreshing = false;
      }
    }

    return Promise.reject(error);
  }
);

// API helper functions
export const authApi = {
  me: () => api.get('/auth/me'),
  logout: () => api.post('/auth/logout'),
  linkAccount: (provider: string) => api.post(`/auth/link/${provider}`),
  unlinkAccount: (provider: string) => api.delete(`/auth/link/${provider}`),
  listSessions: () => getList('/auth/sessions', 'sessions'),
  revokeSession: (sessionId: string) => api.delete(`/auth/sessions/${sessionId}`),
  changePassword: (data: { currentPassword: string; newPassword: string }) =>
    api.post('/auth/password', data),
  /** Asks for a reset link. The answer is the same whether or not there is an account. */
  forgotPassword: (email: string) => api.post('/auth/password/forgot', { email }),
  /** Whose account a reset link is for, or a 400 when it no longer works. */
  checkPasswordReset: (token: string) =>
    api.post<{ email: string }>('/auth/password/reset/check', { token }),
  resetPassword: (data: { token: string; newPassword: string }) =>
    api.post('/auth/password/reset', data),
  /** Sends the link that makes email the recovery email (mail stage 9); nothing changes until it is opened. */
  changeRecoveryEmail: (data: { email: string; password: string }) =>
    api.post<{ message: string }>('/auth/recovery-email', data),
  /** Opens that link: the new recovery email, or a 400 when it no longer works. */
  confirmRecoveryEmail: (token: string) =>
    api.post<{ email: string; signInChanged: boolean }>('/auth/recovery-email/confirm', { token }),
  /** The "this was not me" link the old recovery email is sent: stops the change. */
  cancelRecoveryEmail: (token: string) => api.post<{ message: string }>('/auth/recovery-email/cancel', { token }),
  /** An administrator asks for the link that makes email somebody's recovery email; they confirm it. */
  setMemberRecoveryEmail: (userId: string, email: string) =>
    api.post<{ message: string }>(`/users/${userId}/recovery-email`, { email }),
};

/** One permission a role can have (internal/auth/permissions.go). */
export interface PermissionInfo {
  key: string;
  area: string;
  label: string;
  description: string;
}

export interface Role {
  id: string;
  name: string;
  description: string;
  permissions: string[];
  isSystem: boolean;
}

export interface MailSettings {
  host: string;
  port: number;
  user: string;
  from: string;
  passwordSet: boolean;
  configured: boolean;
}

/** The organization's look, readable signed in or not. Empty means TeamUp's own. */
export interface Branding {
  name: string;
  color: string;
  logoUrl: string;
}

export const brandingApi = {
  get: () => api.get<Branding>('/branding'),
};

/** One of the organization's own background pictures, by address. */
export interface CallPicture {
  id: string;
  name: string;
  /** The picture itself, 16:9 and at most 1920 x 1080. */
  url: string;
  /** A small copy for the menu. */
  thumbUrl: string;
}

/**
 * The organization's call backgrounds: the two name templates by address, empty
 * for none, and its own pictures in their order. An older server leaves the
 * pictures out.
 */
export interface CallBackgrounds {
  dark: string;
  light: string;
  pictures?: CallPicture[];
}

export type ServiceState = 'operational' | 'outage';

export interface StatusReport {
  /** Everything working, something not, or nothing that matters. */
  overall: 'operational' | 'degraded' | 'outage';
  checkedAt: string;
  historyAvailable: boolean;
  components: Array<{
    key: string;
    name: string;
    description: string;
    status: ServiceState;
    uptime?: number;
    hours: Array<{ start: string; status: 'up' | 'partial' | 'down' | 'none'; downMinutes: number }>;
    incidents: Array<{ start: string; end?: string; minutes: number }>;
  }>;
}

/** The meeting note-taker's settings, as an administrator sees them: keys only as set or not. */
export interface NotetakerSettings {
  enabled: boolean;
  /** Notes only in calls where somebody turns them on, rather than in every call. */
  onlyWhenAsked: boolean;
  sttProvider: 'sarvam';
  sttModel: string;
  sttLanguage: string;
  sttBaseUrl: string;
  sttKeySet: boolean;
  llmProvider: 'anthropic' | 'openai' | 'nvidia' | 'openai-compatible';
  llmModel: string;
  llmBaseUrl: string;
  llmKeySet: boolean;
  ready: boolean;
  notReady?: string;
}

export interface MeetingMinutes {
  status: 'taking' | 'writing' | 'ready' | 'empty' | 'failed';
  error?: string;
  minutes?: {
    title: string;
    date: string;
    attendees: string[];
    summary: string;
    decisions: string[];
    actionItems: Array<{ owner: string; task: string; due?: string }>;
    openQuestions: string[];
    pauses?: NotesPause[];
  };
  transcript: Array<{ speaker: string; startedAt: string; text: string }>;
  /** When notes were not taken. */
  pauses?: NotesPause[];
}

/** A stretch of a call when notes were off. No from: off from the start; no to: off to the end. */
export interface NotesPause {
  from?: string;
  to?: string;
  by?: string;
  resumedBy?: string;
}

/** Whether a call's notes are on, and every turn of the switch, latest last. */
export interface CallNotesState {
  callId: string;
  /** Whether the organization has a note-taker at all. */
  available: boolean;
  on: boolean;
  changes: Array<{ on: boolean; userId?: string; name: string; at: string }>;
}

/** What a new call or meeting starts with. */
export interface NotesDefault {
  available: boolean;
  everyCall: boolean;
}

export interface MeetingNotesItem {
  callId: string;
  title: string;
  date: string;
  status: MeetingMinutes['status'];
  summary?: string;
  actionItems: number;
  attendees: string[];
  error?: string;
  /** False for a meeting an administrator sees without having been in it. */
  attended: boolean;
}

export const notetakerApi = {
  get: () => api.get<NotetakerSettings>('/org/notetaker'),
  /** Keys left empty keep what is saved. */
  save: (data: {
    enabled: boolean;
    onlyWhenAsked: boolean;
    sttKey?: string;
    sttModel: string;
    sttLanguage: string;
    sttBaseUrl: string;
    llmProvider: string;
    llmKey?: string;
    llmModel: string;
    llmBaseUrl: string;
  }) => api.put<NotetakerSettings>('/org/notetaker', data),
  minutes: (callId: string) => api.get<MeetingMinutes>(`/calls/${callId}/minutes`),
  /** Writes failed minutes again from the saved transcript; they arrive as after a call. */
  retry: (callId: string) => api.post<{ status: 'writing' }>(`/calls/${callId}/minutes/retry`),
  /** Meetings with notes, newest first: the caller's own, or every one for an administrator's `scope: 'all'`. */
  list: (params: { scope?: 'mine' | 'all'; q?: string; before?: string }) =>
    api.get<{ items: MeetingNotesItem[]; hasMore: boolean }>('/meeting-notes', { params }),
};

/** The System tab: how loaded the server is. A null number could not be read. */
export interface SystemReport {
  checkedAt: string;
  server: {
    cpuPercent: number | null;
    stealPercent: number | null;
    cores: number;
    load1: number | null;
    memoryTotal: number;
    memoryAvailable: number;
    diskTotal: number;
    diskFree: number;
    uptimeSeconds: number | null;
    procAvailable: boolean;
    connections: number;
  };
  people: { members: number; online: number; activeLastDay: number };
  calls: {
    active: number;
    peopleInCalls: number;
    busiest: { title: string; people: number } | null;
    comfortableMax: number;
    note: string;
  };
  app: {
    requestsPerMinute: number | null;
    p50ms: number | null;
    p95ms: number | null;
    errorsLastHour: number | null;
    measuredMinutes: number;
  };
  storage: { databaseBytes: number | null; filesReachable: boolean; filesOutside: boolean };
  backup: { finishedAt: string; sizeBytes: number; uploaded: boolean | null; problem?: string } | null;
  warnings: { level: 'warn' | 'alarm'; text: string }[];
}

export interface SystemPoint {
  at: string;
  cpu: number | null;
  steal: number | null;
  memory: number | null;
  disk: number | null;
  connections: number;
  inCalls: number;
  requests: number;
  errors: number;
  p95ms: number | null;
  minutes: number;
}

export const systemApi = {
  get: () => api.get<SystemReport>('/org/system'),
  history: () => api.get<{ points: SystemPoint[]; stepMinutes: number }>('/org/system/history'),
};

export const statusApi = {
  get: () => api.get<StatusReport>('/status'),
};

export const orgApi = {
  get: () => api.get('/org'),
  update: (data: { name?: string; logoUrl?: string }) => api.patch('/org', data),
  listUsers: () => getList('/users', 'users'),
  addMember: (data: { name: string; email: string; role?: string; workLocalPart?: string }) =>
    api.post<{
      user: { id: string; name: string; email: string };
      temporaryPassword: string;
      /** The address they sign in with, while mailboxes are on (mail stage 9). */
      workAddress?: string | null;
      /** Whether the credentials were posted to them, or need passing on by hand. */
      emailed: boolean;
      /** Why not: "not_configured", or what the mail server said. */
      mailProblem?: string;
    }>('/users', data),
  /**
   * Create a whole CSV of colleagues at once. Every row is reported back
   * separately - one bad address does not cost the rest of the batch - and the
   * generated passwords come back with them, which is the only time they are
   * ever visible.
   */
  importMembers: (csv: string) =>
    api.post<{
      created: number;
      reissued: number;
      failed: number;
      outcomes: Array<{
        row: number;
        name: string;
        email: string;
        status: 'created' | 'reissued' | 'not_attempted' | 'duplicate' | 'invalid' | 'failed';
        message?: string;
        temporaryPassword?: string;
        emailed?: boolean;
      }>;
      /** Why the rest were not emailed, once one failed. */
      mailProblem?: string;
    }>('/users/import', { csv }),
  /** The mail server new members' details go through. The password never comes back. */
  getMail: () => api.get<MailSettings>('/org/mail'),
  saveMail: (data: { host: string; port: number; user: string; password: string; from: string }) =>
    api.put<MailSettings>('/org/mail', data),
  /** Sends a test message to whoever asks, with the saved settings. */
  testMail: () => api.post<{ sent: boolean; sentTo: string; problem?: string }>('/org/mail/test'),
  /** The colour and logo. A logo left out is kept; an empty one removes it. */
  saveBranding: (data: { color: string; logo?: string }) => api.put<Branding>('/org/branding', data),
  /** The call backgrounds everybody can choose, with their own name written on. */
  callBackgrounds: () => api.get<CallBackgrounds>('/org/call-backgrounds'),
  /** Puts in or replaces one, sent as the picture itself. */
  setCallBackground: (theme: 'dark' | 'light', picture: Blob) =>
    api.put<CallBackgrounds>(`/org/call-backgrounds/${theme}`, picture, {
      headers: { 'Content-Type': picture.type || 'application/octet-stream' },
    }),
  removeCallBackground: (theme: 'dark' | 'light') => api.delete<CallBackgrounds>(`/org/call-backgrounds/${theme}`),
  /** Adds one of the organization's background pictures, sent as the picture itself. */
  addCallPicture: (picture: Blob, name: string) =>
    api.post<CallBackgrounds>('/org/call-pictures', picture, {
      params: { name },
      headers: { 'Content-Type': picture.type || 'application/octet-stream' },
    }),
  renameCallPicture: (id: string, name: string) => api.patch<CallBackgrounds>(`/org/call-pictures/${id}`, { name }),
  /** Puts the pictures in this order. */
  orderCallPictures: (ids: string[]) => api.put<CallBackgrounds>('/org/call-pictures/order', { ids }),
  removeCallPicture: (id: string) => api.delete<CallBackgrounds>(`/org/call-pictures/${id}`),
  getUser: (id: string) => api.get(`/users/${id}`),
  updateUser: (id: string, data: { name?: string; avatarUrl?: string; jobTitle?: string }) => api.patch(`/users/${id}`, data),
  /** A picture already cut to a small square, as a data URL. */
  setAvatar: (id: string, image: string) => api.put<{ avatarUrl: string }>(`/users/${id}/avatar`, { image }),
  removeAvatar: (id: string) => api.delete(`/users/${id}/avatar`),
  // Deactivating somebody hands their Drive files to filesTo, or without one to
  // their nearest manager (or, with none, to whoever deactivates them).
  // A person with a mailbox also says what happens to their mail: mail=forward|keep|close and, for the first two, mailTo.
  deactivateUser: (id: string, filesTo?: string, mail?: { mail: 'forward' | 'keep' | 'close'; mailTo?: string }) =>
    api.delete(`/users/${id}`, { params: filesTo || mail ? { ...(filesTo ? { filesTo } : {}), ...(mail ?? {}) } : undefined }),
  // What deactivating somebody would hand over from their Drive, to whom by
  // default, and who could receive it with what they use.
  userHandover: (id: string) =>
    api.get<{
      defaultReceiverId: string;
      fileCount: number;
      bytes: number;
      receivers: { id: string; name: string; usedBytes: number; quotaBytes: number | null; hasMailbox?: boolean }[];
      /** Present once TeamUp Mail is installed: whether they have a mailbox; their mail goes to defaultReceiverId by default. */
      mail?: { hasMailbox: boolean };
    }>(`/users/${id}/handover`),
  /** Ends their sessions; the password in the response is never visible again. */
  resetPassword: (id: string) => api.post<{ temporaryPassword: string }>(`/users/${id}/reset-password`),
  listRoles: () => getList('/roles', 'roles'),
  /** Every permission a role can have, for the Roles screen. */
  listPermissions: () => api.get<{ permissions: PermissionInfo[] }>('/permissions'),
  createRole: (data: { name: string; description?: string; permissions?: string[] }) => api.post('/roles', data),
  updateRole: (id: string, data: { name?: string; description?: string; permissions?: string[] }) =>
    api.patch(`/roles/${id}`, data),
  deleteRole: (id: string) => api.delete(`/roles/${id}`),
  assignRole: (userId: string, roleId: string) => api.post(`/users/${userId}/roles`, { roleId }),
  removeRole: (userId: string, roleId: string) => api.delete(`/users/${userId}/roles/${roleId}`),
  listTeams: () => getList('/teams', 'teams'),
  createTeam: (data: { name: string; description?: string; managerId?: string; parentId?: string }) =>
    api.post('/teams', data),
  // parentId: omit to leave the team where it is in the tree, or pass an empty
  // string to lift it to the top level. Without the distinction a team could
  // never be moved back out from under a parent.
  updateTeam: (
    id: string,
    data: { name?: string; description?: string; managerId?: string; parentId?: string },
  ) => api.patch(`/teams/${id}`, data),
  // Deleting a team hands its Drive folder to folderTo, or without one to the
  // team's manager (or, with none, to whoever deletes it).
  deleteTeam: (id: string, folderTo?: string) =>
    api.delete(`/teams/${id}`, { params: folderTo ? { folderTo } : undefined }),
  // What deleting the team would hand over from its Drive folder, and to whom by default.
  teamFolderHandover: (id: string) =>
    api.get<{ defaultReceiverId: string; fileCount: number; bytes: number }>(`/teams/${id}/folder-handover`),
  listTeamMembers: (id: string) => getList(`/teams/${id}/members`, 'users'),
  addTeamMember: (id: string, userId: string) => api.post(`/teams/${id}/members`, { userId }),
  removeTeamMember: (id: string, userId: string) => api.delete(`/teams/${id}/members/${userId}`),
};

// The API wraps collections in a named key ({"channels": [...]}) while the
// pages expect response.data to be the array itself, so an unwrapped response
// made every list render crash with "x.map is not a function". getList
// normalises that in one place and tolerates a null collection.
/** What a request may be cancelled with, as React Query hands a query its signal. */
export interface Cancellable {
  signal?: AbortSignal;
}

/**
 * Query parameters with a list sent as the same name repeated, as the server
 * reads them (projectId=a&projectId=b), not axios's projectId[]=a.
 */
export function repeatedParams(params: Record<string, string | number | string[] | undefined>): URLSearchParams {
  const out = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined) continue;
    if (Array.isArray(value)) value.forEach((v) => out.append(key, v));
    else out.append(key, String(value));
  }
  return out;
}

async function getList<T = any>(url: string, key: string, params?: unknown, opts?: Cancellable) {
  const res = await api.get(url, { params: params as any, signal: opts?.signal });
  const value = res.data?.[key];
  return { ...res, data: (Array.isArray(value) ? value : []) as T[] };
}

export const channelsApi = {
  list: (params?: { orgId?: string }) => getList('/channels', 'channels', params),
  create: (data: { name?: string; type: string; description?: string; teamId?: string }) => api.post('/channels', data),
  /** Opens the one-to-one conversation with somebody, creating it if needed. */
  openDirect: (userId: string) => api.post<{ id: string; name?: string; type: string }>('/channels/direct', { userId }),
  get: (id: string) => api.get(`/channels/${id}`),
  update: (id: string, data: Partial<{ name: string; description: string; isPrivate: boolean }>) => api.patch(`/channels/${id}`, data),
  delete: (id: string) => api.delete(`/channels/${id}`),
  listMembers: (id: string) => getList(`/channels/${id}/members`, 'members'),
  addMember: (id: string, userId: string, role?: string) => api.post(`/channels/${id}/members`, { userId, role }),
  /**
   * One thread: a message and the replies to it. Any message in the thread
   * identifies it, so this works just as well on a reply as on the root.
   */
  thread: (messageId: string) =>
    api.get<{ channelId: string; root: any; replies: any[] }>(`/messages/${messageId}/thread`),
  /** Who has read a particular message. */
  messageReads: (messageId: string) =>
    getList<{ userId: string; name: string; readAt: string }>(`/messages/${messageId}/reads`, 'reads'),
  removeMember: (id: string, userId: string) => api.delete(`/channels/${id}/members/${userId}`),
  markRead: (id: string, messageId: string) => api.post(`/channels/${id}/read`, { messageId }),
  /** You have read a thread as far as this message, its newest reply on your screen. */
  markThreadRead: (messageId: string) => api.post(`/messages/${messageId}/thread/read`),
  /** What you hear about from a conversation: every message, only mentions of you, or nothing. */
  setNotifyLevel: (id: string, level: NotifyLevel) =>
    api.put<{ notifyLevel: NotifyLevel }>(`/channels/${id}/notifications`, { level }),
  /** Takes a conversation with a person, or a feed's, out of your own list until something new is said in it. */
  hide: (id: string) => api.post<{ hiddenAt: string }>(`/channels/${id}/hide`),
  /** Puts a hidden conversation back in your list, as Undo does. */
  unhide: (id: string) => api.delete(`/channels/${id}/hide`),
  getMessages: (id: string, params?: { limit?: number; before?: string; after?: string }) => getList(`/channels/${id}/messages`, 'messages', params),
  /**
   * The newest day with anything in it before the cursor, as days fall where the
   * reader is, and whether anything older is left.
   */
  getMessageDay: async (id: string, cursor?: { before: string; beforeId: string }) => {
    const res = await api.get<{ messages: unknown[]; hasMore: boolean }>(`/channels/${id}/messages`, {
      params: { unit: 'day', tz: Intl.DateTimeFormat().resolvedOptions().timeZone, ...cursor },
    });
    return { data: (res.data?.messages ?? []) as any[], hasMore: !!res.data?.hasMore };
  },
  /**
   * The day that holds a message, or its thread root's when it is a reply,
   * with whether older and newer days exist. Rejects with a 404 for a message
   * that is gone or that this reader may not see.
   */
  getMessagesAround: async (id: string, messageId: string) => {
    const res = await api.get<{ messages: unknown[]; hasMore: boolean; hasNewer: boolean }>(`/channels/${id}/messages`, {
      params: { unit: 'day', tz: Intl.DateTimeFormat().resolvedOptions().timeZone, around: messageId },
    });
    return { data: (res.data?.messages ?? []) as any[], hasMore: !!res.data?.hasMore, hasNewer: !!res.data?.hasNewer };
  },
  /** The next day with anything in it after the cursor, oldest first. */
  getMessagesAfter: async (id: string, cursor: { after: string; afterId: string }) => {
    const res = await api.get<{ messages: unknown[]; hasMore: boolean; hasNewer: boolean }>(`/channels/${id}/messages`, {
      params: { unit: 'day', tz: Intl.DateTimeFormat().resolvedOptions().timeZone, ...cursor },
    });
    return { data: (res.data?.messages ?? []) as any[], hasMore: !!res.data?.hasMore, hasNewer: !!res.data?.hasNewer };
  },
  sendMessage: (id: string, data: { content: string; tempId: string; replyTo?: string; attachmentIds?: string[] }) =>
    api.post(`/channels/${id}/messages`, data),
  editMessage: (messageId: string, content: string) => api.patch(`/messages/${messageId}`, { content }),
  deleteMessage: (messageId: string) => api.delete(`/messages/${messageId}`),
  addReaction: (messageId: string, emoji: string) => api.post(`/messages/${messageId}/reactions`, { emoji }),
  removeReaction: (messageId: string, emoji: string) => api.delete(`/messages/${messageId}/reactions/${emoji}`),
};

export interface SearchParams {
  q: string;
  channelId?: string;
  userId?: string;
  /** An instant: the start of the first day, in the reader's time zone. */
  dateFrom?: string;
  /** An instant: the end of the last day, in the reader's time zone. */
  dateTo?: string;
  limit?: number;
  offset?: number;
}

/** A message that matched a search. */
export interface SearchHit {
  id: string;
  channelId: string;
  channelName: string;
  userId: string;
  userName: string;
  content: string;
  highlight: string;
  createdAt: string;
  /** The thread's root, when the hit is a reply. */
  threadRootId?: string;
}

export const messagesApi = {
  /** Passes a message on to other conversations, marked forwarded, files and all. */
  forward: (messageId: string, channelIds: string[]) =>
    api.post<{ messages: unknown[] }>(`/messages/${messageId}/forward`, { channelIds }),
  /** Passes several messages on together, arriving in the order they were written. */
  forwardMany: (messageIds: string[], channelIds: string[]) =>
    api.post<{ messages: unknown[] }>('/messages/forward', { messageIds, channelIds }),
  search: (params: SearchParams, opts?: Cancellable) => getList<SearchHit>('/search/messages', 'results', params, opts),
  /** A page of results, and whether more come after it. */
  searchPage: async (params: SearchParams) => {
    const res = await api.get<{ results: SearchHit[] | null; hasMore: boolean }>('/search/messages', { params });
    return { results: res.data?.results ?? [], hasMore: !!res.data?.hasMore };
  },
  /** Files shared in channels the caller can read, matched on name. */
  searchFiles: (params: { q: string; channelId?: string; limit?: number; offset?: number }, opts?: Cancellable) =>
    getList<{
      id: string;
      filename: string;
      contentType: string;
      sizeBytes: number;
      objectKey: string;
      channelId: string;
      channelName: string;
      uploaderName: string;
      createdAt: string;
    }>('/search/files', 'results', params, opts),
};

/** Today where you are, as YYYY-MM-DD: what "on leave today" means. */
export function localToday(now: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

export const presenceApi = {
  listOnline: () => getList('/presence/org/online', 'users'),
  /** Everybody in the organization, whether or not they are connected. */
  listAvailability: () =>
    getList<{
      userId: string;
      name: string;
      status: string;
      note?: string;
      until?: string;
    }>('/presence/availability', 'people', { today: localToday() }),
  /**
   * Just the people named, for a page that shows a few of them rather than
   * everybody. What the store in features/presence reads.
   */
  lookupAvailability: async (ids: string[]) => {
    const res = await api.post<{ people?: Array<{ userId: string; name: string; status: string; note?: string; until?: string }> }>(
      '/presence/availability/lookup',
      { ids, today: localToday() }
    );
    return Array.isArray(res.data?.people) ? res.data.people : [];
  },
  /** What the caller has chosen to say about themselves. Choosing on leave
   *  records leave from today; anything else ends leave that covers today. */
  setAvailability: (data: { status: string; note?: string; until?: string | null; leaveTypeId?: string }) =>
    api.put('/presence/availability', { ...data, today: localToday() }),
  /** Your browser's time zone, which is what "on leave today" means for calls that ring you. */
  setZone: (timeZone: string) => api.put('/presence/zone', { timeZone }),
  get: (userId: string) => api.get(`/presence/${userId}`),
  update: (status: string) => api.patch('/presence', { status }),
};

/** A task as the calendar shows it, on the day it is due. */
export interface DueTask {
  id: string;
  key: string;
  title: string;
  status: string;
  priority: string;
  dueDate: string;
}

/** A task as a search result shows it (GET /tasks/find). */
export interface TaskHit {
  id: string;
  key?: string;
  title: string;
  status: string;
  assigneeName?: string;
  projectName?: string;
}

export const tasksApi = {
  /** Your work due in a range: what you hold, made for nobody yet, or were added to. */
  due: (from: string, to: string) => api.get<{ tasks: DueTask[] }>('/tasks/due', { params: { from, to } }),
  list: (params?: {
    projectId?: string;
    assigneeId?: string;
    status?: string;
    labelId?: string;
    /** Every word, in any order, in the title or the key. */
    search?: string;
    /**
     * Up to this many of each status, the board's order. A picker searching
     * the server passes it; without it every matching task comes back.
     */
    limit?: number;
    /** 'mine' is the caller's own work; 'team' is their reports'. */
    scope?: 'mine' | 'team';
    /**
     * With 'mine': assigned to them (the default, with what they raised and
     * gave to nobody), raised by them for somebody else, added to, or all of
     * those, each task then saying which in its `mine`.
     */
    as?: 'assigned' | 'created' | 'added' | 'all';
    teamId?: string;
  }) => getList('/tasks', 'tasks', params),
  /**
   * Tasks whose title or key has every word, open work first: what a search
   * box shows, and nothing a board card needs.
   */
  find: (params: { q: string; limit?: number }, opts?: Cancellable) => getList<TaskHit>('/tasks/find', 'tasks', params, opts),
  /**
   * One page of each column of the board, with how many tasks each column
   * holds in all. The params are those of list plus what boardParams makes.
   */
  board: <T extends { id: string; status: string }>(params: Record<string, string | number | string[] | undefined>) =>
    api.get<BoardPage<T>>('/tasks', { params: repeatedParams(params) }),
  /** The people this caller may actually assign work to, per the org chart. */
  assignableUsers: () =>
    getList<{ userId: string; name: string; email: string }>('/tasks/assignable-users', 'users'),
  managedTeams: () =>
    getList<{ id: string; name: string; members: { userId: string; name: string; email: string }[] }>(
      '/tasks/managed-teams',
      'teams'
    ),
  create: (data: { title: string; description?: string; projectId?: string; assigneeId?: string; priority?: string; taskType?: string; dueDate?: string; labels?: string[] }) => api.post('/tasks', data),
  get: (id: string) => api.get(`/tasks/${id}`),
  /** Puts a task in a project, where it takes the project's key; its old key still finds it. */
  moveToProject: (id: string, projectId: string) => api.post(`/tasks/${id}/project`, { projectId }),
  update: (
    id: string,
    data: Partial<{
      title: string;
      description: string;
      status: string;
      priority: string;
      taskType: string;
      assigneeId: string;
      /** null removes it. */
      dueDate: string | null;
      storyPoints: number;
      /** What it is blocked on, when it is or is being made blocked. */
      blockedOn: BlockedOnInput;
    }>
  ) => api.patch(`/tasks/${id}`, data),
  delete: (id: string) => api.delete(`/tasks/${id}`),
  addComment: (id: string, content: string, attachmentIds?: string[]) =>
    api.post(`/tasks/${id}/comments`, { content, attachmentIds }),
  addLabel: (id: string, labelId: string) => api.post(`/tasks/${id}/labels`, { labelId }),
  removeLabel: (id: string, labelId: string) => api.delete(`/tasks/${id}/labels/${labelId}`),
  listWatchers: (id: string) => getList(`/tasks/${id}/watchers`, 'users'),
  addWatcher: (id: string, userId: string) => api.post(`/tasks/${id}/watchers`, { userId }),
  removeWatcher: (id: string, userId: string) => api.delete(`/tasks/${id}/watchers/${userId}`),
  getActivities: (id: string) => getList(`/tasks/${id}/activities`, 'activities'),
  listComments: (id: string) => getList(`/tasks/${id}/comments`, 'comments'),
  listLabels: () => getList('/labels', 'labels'),
  createLabel: (data: { name: string; color?: string }) => api.post('/labels', data),
  /** The caller's dashboard. The server decides how wide it is, by who is asking. */
  dashboard: (teamId?: string, projectId: string[] = []) =>
    api.get<Dashboard>('/tasks/dashboard', { params: repeatedParams({ teamId, projectId }) }),
  contributions: (params: { from: string; to: string; teamId?: string; projectId?: string[] }) =>
    api.get<Contributions>('/tasks/contributions', { params: repeatedParams(params) }),
  contributionDetail: (userId: string, params: { from: string; to: string; projectId?: string[] }) =>
    api.get<ContributionDetail>(`/tasks/contributions/${userId}`, { params: repeatedParams(params) }),
  /** The caller's own saved board views. */
  listViews: () => getList<SavedTaskView>('/tasks/views', 'views'),
  createView: (data: { name: string; config: unknown }) => api.post<SavedTaskView>('/tasks/views', data),
  updateView: (id: string, data: { name?: string; config?: unknown }) => api.patch<SavedTaskView>(`/tasks/views/${id}`, data),
  deleteView: (id: string) => api.delete(`/tasks/views/${id}`),
};

/** A board view somebody saved: its name, and the filters and display it holds. */
export interface SavedTaskView {
  id: string;
  name: string;
  config: unknown;
  position: number;
  createdAt: string;
  updatedAt: string;
}

export const scrumsApi = {
  /** Saves the snapshot, in the order the table is in. It can never be edited afterwards. */
  complete: (data: { teamId?: string; notes?: string; order?: ScrumOrder }) => api.post<Scrum>('/scrums', data),
  /** The caller's own arrangement of the scrum table for one view. Nobody else sees it. */
  order: (teamId?: string) => api.get<ScrumOrder>('/scrums/order', { params: { teamId } }),
  /** Keeps the order of people for one view: no team is everybody the caller answers for. */
  setPeopleOrder: (data: { teamId?: string; people: string[] }) =>
    api.put<{ people: string[] }>('/scrums/order', data),
  /** Keeps which of a person's tasks is Task 1, 2, 3, in every view. */
  setTaskOrder: (personId: string, tasks: string[]) =>
    api.put<{ tasks: string[] }>(`/scrums/order/tasks/${personId}`, { tasks }),
  get: (id: string) => api.get<Scrum>(`/scrums/${id}`),
  /** Newest first. `before` is the last item's createdAt. */
  list: (params: { teamId?: string; limit?: number; before?: string }) =>
    getList<ScrumSummary>('/scrums', 'scrums', params),
};

export interface GuestLink {
  enabled: boolean;
  /** /join/<token> that needs no passcode, when it is on. */
  directPath?: string;
  /** /join/<token> that asks for the passcode, for when the direct one cannot be used. */
  path?: string;
  passcode?: string;
  canManage: boolean;
  /** People from outside invited by email. */
  invites: Array<{ email: string; emailedAt?: string; response?: 'accepted' | 'declined' | 'tentative' | null; respondedAt?: string | null }>;
  /** Whether invitations can be emailed; without mail they are sent by hand. */
  mailConfigured: boolean;
  /** For a recurring meeting, whose link and invitations are for every meeting in it: "Every Tuesday". */
  repeats?: string;
  /**
   * Hide guest list: each guest's invitation names only the organizer and that
   * guest, and guests see nobody else invited. Off, everybody is listed.
   */
  hideGuestList: boolean;
}

export interface GuestMeeting {
  title: string;
  organization: string;
  startsAt?: string;
  endsAt?: string;
  state: 'waiting' | 'open' | 'ended';
  passcodeRequired: boolean;
  /** Who made the meeting, by name. */
  organizer?: string;
  /** An ended meeting that was called off rather than held. */
  cancelled?: boolean;
  /** How a recurring meeting repeats; the times are those of the meeting the link opens now. */
  repeats?: string;
  /** The note-taker transcribes it; it is being recorded. What joining agrees to. */
  notes: boolean;
  recording: boolean;
  /** Who started the recording running now, for the prompt a guest coming in sees. */
  recordingStartedBy?: string;
  /**
   * Who from the organization is invited, by name, how many more, and how many
   * guests from outside; who is in while it is on. Only on a link that needs no
   * passcode.
   */
  invited?: { name: string }[];
  invitedMore?: number;
  guestsInvited?: number;
  present?: { name: string }[];
}

/** What somebody from outside the organization uses, with a meeting's guest link and no account. */
export const guestApi = {
  meeting: (token: string) => api.get<GuestMeeting>(`/guest/${encodeURIComponent(token)}`),
  /**
   * Into the meeting, by name and passcode, or as the same guest by the rejoin key.
   * Returning (a page reloaded in the meeting) is only ever the same guest: a
   * removed guest gets 403 and a meeting that ended 409, never a new guest.
   */
  join: (token: string, data: { name: string; passcode?: string; rejoinKey?: string; returning?: boolean }) =>
    api.post<{ token: string; roomName: string; identity: string; name: string; rejoinKey: string }>(
      `/guest/${encodeURIComponent(token)}/join`,
      data
    ),
  /** The meeting's chat, for a guest in it. The rejoin key is who they are. */
  chat: (token: string, key: string) =>
    api.get<MeetingChat>(`/guest/${encodeURIComponent(token)}/chat`, { headers: { 'X-Guest-Key': key } }),
  sendChat: (token: string, key: string, content: string, files: string[] = []) =>
    api.post<MeetingChatMessage>(`/guest/${encodeURIComponent(token)}/chat`, { content, files }, { headers: { 'X-Guest-Key': key } }),
  /** Somewhere to put a file a guest is about to share in the meeting's chat. */
  prepareChatFile: (token: string, key: string, file: NewMeetingFile) =>
    api.post<PreparedMeetingFile>(`/guest/${encodeURIComponent(token)}/chat/files`, file, { headers: { 'X-Guest-Key': key } }),
  /** A short-lived link to a file in the meeting's chat, while the guest is in it. */
  chatFileLink: (token: string, key: string, fileId: string, inline: boolean) =>
    api.get<{ url: string }>(`/guest/${encodeURIComponent(token)}/chat/files/${fileId}`, {
      params: inline ? { inline: 1 } : undefined,
      headers: { 'X-Guest-Key': key },
    }),
  /** Throws away a file the guest added and did not send. */
  discardChatFile: (token: string, key: string, fileId: string) =>
    api.delete(`/guest/${encodeURIComponent(token)}/chat/files/${fileId}`, { headers: { 'X-Guest-Key': key } }),
  /** Why a guest's video is paused, or '' now it is not (low-connection mode). */
  setVideoPaused: (token: string, key: string, reason: 'weak' | 'audioOnly' | '') =>
    api.put(`/guest/${encodeURIComponent(token)}/video-paused`, { reason }, { headers: { 'X-Guest-Key': key } }),
  /** Whether notes are being taken in the meeting, for a guest in it. */
  notes: (token: string, key: string) =>
    api.get<CallNotesState>(`/guest/${encodeURIComponent(token)}/notes`, { headers: { 'X-Guest-Key': key } }),
};

/** The browser a call is joined from (features/calls/devices.ts). */
export interface CallDevice {
  id: string;
  kind: 'phone' | 'tablet' | 'laptop';
}

/** A device you are already in a call from, other than this one. */
export interface OtherDevice {
  identity: string;
  kind?: 'phone' | 'tablet' | 'laptop';
}

export interface CallToken {
  token: string;
  roomName: string;
  callType?: 'audio' | 'video';
  /** This device's identity in the room: "<userId>:<deviceId>". */
  identity?: string;
  /** Where else you are in the call right now; a reload of this device is not another. */
  otherDevices?: OtherDevice[];
}

/** One message in a meeting's own chat. senderId is the sender's identity in the room. */
/** The recording a call has running, in the call's own JSON. */
export interface CallRecordingNow {
  active: boolean;
  startedBy: string;
  startedByName: string;
  startedAt: string;
}

/** One recording of a call, as somebody who may watch it sees it. */
export interface CallRecording {
  id: string;
  status: 'starting' | 'recording' | 'finalising' | 'ready' | 'failed';
  startedBy: string | null;
  startedByName: string;
  startedAt: string;
  endedAt: string | null;
  durationMs: number | null;
  sizeBytes: number | null;
  error: string | null;
  /** When it is deleted by itself; null keeps it until somebody deletes it. */
  expiresAt: string | null;
  mayDelete: boolean;
}

/** An organization's recording setting (internal/calls/recording.go). */
export interface RecordingSettings {
  enabled: boolean;
  /** 30, 90, 180 or 365; null keeps recordings until somebody deletes them. */
  retentionDays: number | null;
  /** Whether whoever asked may change it. */
  mayChange: boolean;
  /** Whether this server can record at all. */
  available: boolean;
}

export interface MeetingChatMessage {
  id: string;
  callId: string;
  senderId: string;
  senderName: string;
  guest: boolean;
  /** A line from TeamUp itself, such as a recording starting, from nobody in the call. */
  system?: boolean;
  content: string;
  /** Pictures and files sent with it, in the order they were chosen. */
  files?: MeetingChatFile[];
  createdAt: string;
}

/** A picture or file in a meeting's chat. Where it is kept is never sent. */
export interface MeetingChatFile {
  id: string;
  filename: string;
  contentType: string;
  sizeBytes: number;
  /** Taken back by its sender: the server sends only the id, and nothing can open it. */
  removed?: boolean;
  /** What the virus scanner said of it; absent for a file from before scanning began. */
  scan?: 'clean' | 'too_large' | 'off' | null;
}

/** A meeting's chat, and the largest file it takes (0: files cannot be shared on this server). */
export interface MeetingChat {
  messages: MeetingChatMessage[];
  maxFileBytes?: number;
}

/** A file about to be shared in a meeting's chat. */
export interface NewMeetingFile {
  filename: string;
  contentType: string;
  size: number;
}

/** Where to put a new meeting file's bytes: one PUT, with exactly the size declared. */
export interface PreparedMeetingFile {
  id: string;
  uploadUrl: string;
  headers: Record<string, string>;
  expiresAt: string;
  maxBytes: number;
}

export const callsApi = {
  /** The meeting's chat: while it is on for whoever may join, afterwards for whoever may read its log. */
  chat: (id: string) => api.get<MeetingChat>(`/calls/${id}/chat`),
  sendChat: (id: string, content: string, files: string[] = []) =>
    api.post<MeetingChatMessage>(`/calls/${id}/chat`, { content, files }),
  /** Somewhere to put a file about to be shared in the meeting's chat. */
  prepareChatFile: (id: string, file: NewMeetingFile) => api.post<PreparedMeetingFile>(`/calls/${id}/chat/files`, file),
  /** A short-lived link to a file in the meeting's chat, for whoever may read the chat. */
  chatFileLink: (id: string, fileId: string, inline: boolean) =>
    api.get<{ url: string }>(`/calls/${id}/chat/files/${fileId}`, { params: inline ? { inline: 1 } : undefined }),
  /** Throws away a file added to the chat and not sent. */
  discardChatFile: (id: string, fileId: string) => api.delete(`/calls/${id}/chat/files/${fileId}`),
  /** Takes back a file the caller sent in the meeting's chat, for good. */
  removeChatFile: (id: string, fileId: string) => api.post(`/calls/${id}/chat/files/${fileId}/remove`),
  guestLink: (id: string) => api.get<GuestLink>(`/calls/${id}/guest-link`),
  /** passcode: a new one, '' for none, or left out to keep it. */
  setGuestLink: (id: string, data: { enabled: boolean; passcode?: string; newLink?: boolean }) =>
    api.put<GuestLink>(`/calls/${id}/guest-link`, data),
  removeGuest: (id: string, guestId: string) => api.post(`/calls/${id}/guests/${guestId}/remove`),
  /** Invites people from outside by email, turning the guest link on if it is off. */
  inviteGuests: (id: string, emails: string[]) =>
    api.post<GuestLink>(`/calls/${id}/guest-invites`, { emails, timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone }),
  removeGuestInvite: (id: string, email: string) => api.delete<GuestLink>(`/calls/${id}/guest-invites`, { params: { email } }),
  /** Hides the guest list from the guests, or shows it again; a recurring meeting's is the series'. */
  setGuestListHidden: (id: string, hidden: boolean) => api.put<GuestLink>(`/calls/${id}/guest-list`, { hidden }),
  list: (params?: { status?: string; channelId?: string }) => getList('/calls', 'calls', params),
  create: (data: { title?: string; channelId?: string; callType: 'video' | 'audio'; invitees?: string[]; takeNotes?: boolean }) =>
    api.post<{ id: string; roomName: string }>('/calls', data),
  /** Whether notes are being taken in a call, for somebody who may join it. */
  notes: (id: string) => api.get<CallNotesState>(`/calls/${id}/notes`),
  /** Pauses or resumes the notes, for anybody in the call. */
  setNotes: (id: string, on: boolean) => api.put<CallNotesState>(`/calls/${id}/notes`, { on }),
  /** Whether a new call takes notes unless told otherwise. */
  notesDefault: () => api.get<NotesDefault>('/notes-default'),
  get: (id: string) => api.get(`/calls/${id}`),
  /** Gives a call that is going on a new name, for whoever started it or runs meetings. */
  rename: (id: string, title: string) =>
    api.put<{ id: string; title: string; displayTitle: string }>(`/calls/${id}/title`, { title }),
  /**
   * A token to join from this device (companion mode): its identity, and where
   * else you already are in the call, which asks how this device joins.
   */
  getToken: (id: string, device?: CallDevice) =>
    api.post<CallToken>(`/calls/${id}/token`, device ? { device } : undefined),
  /** Starts recording the call, for somebody who may record it; answers the call, recording included. */
  startRecording: (id: string) => api.post<{ recording: CallRecordingNow | null }>(`/calls/${id}/record`),
  /** Stops the call's recording, for anybody who may record it. */
  stopRecording: (id: string) => api.delete(`/calls/${id}/record`),
  /** The call's recordings this person may watch. */
  recordings: (id: string) => api.get<{ recordings: CallRecording[] }>(`/calls/${id}/recordings`),
  /** A link to play a recording in place, or to download it, that works for 15 minutes. */
  recordingUrl: (id: string, recordingId: string, download = false) =>
    api.get<{ url: string; expiresAt: string }>(`/calls/${id}/recordings/${recordingId}/url`, {
      params: download ? { download: 1 } : undefined,
    }),
  /** Deletes a recording for good, for whoever started it or an organization admin. */
  deleteRecording: (id: string, recordingId: string) => api.delete(`/calls/${id}/recordings/${recordingId}`),
  /** Whether the organization records calls, for how long it keeps them, and whether this server can. */
  recordingSettings: () => api.get<RecordingSettings>('/recording-settings'),
  setRecordingSettings: (data: { enabled: boolean; retentionDays: number | null }) =>
    api.put<RecordingSettings>('/recording-settings', data),
  /** Ends the call if nobody else, on any device, is in it; device is the one asking. */
  /** Ends a call its last person is leaving. `ended: false` is somebody else still in it, so it goes on: not an error. */
  end: (id: string, device?: CallDevice) =>
    api.post<{ message: string; ended?: boolean }>(`/calls/${id}/end`, device ? { device } : undefined),
  /** Quietens somebody's microphone. Only the media server can do this, and
   *  it is one way - nobody turns another person's microphone back on. */
  muteParticipant: (callId: string, identity: string) =>
    api.post(`/calls/${callId}/mute/${identity}`),
  /**
   * Says why this device's video is paused ('weak' connection, or 'audioOnly'
   * chosen), or '' now it is not, for the others' tiles of it (low-connection mode).
   */
  setVideoPaused: (callId: string, identity: string, reason: 'weak' | 'audioOnly' | '') =>
    api.put(`/calls/${callId}/video-paused`, { identity, reason }),
  /**
   * Raises or lowers a hand: your own, or, for the organizer or an admin,
   * lowers somebody else's. The server writes it on the person in the room.
   *
   * A raised hand comes back with a proof of its place. `restore` hands that
   * back to put a hand the room lost where it was; `refresh` only asks for a
   * fresh proof of a hand that is up, and never raises one.
   */
  setHand: (
    callId: string,
    raised: boolean,
    options: { userId?: string; restore?: { raisedAt: string; proof: string }; refresh?: boolean } = {}
  ) =>
    api.put<{ userId: string; raised: boolean; raisedAt?: string; proof?: string; restored?: boolean }>(
      `/calls/${callId}/hand`,
      { raised, ...options }
    ),
  /** Turns a call down and tells whoever started it why. */
  decline: (id: string, reason: 'declined' | 'no_answer' = 'declined') =>
    api.post(`/calls/${id}/decline`, { reason }),
  /** Rings colleagues into a call you are in. */
  ring: (id: string, userIds: string[]) =>
    api.post<{ rung: RungPerson[] }>(`/calls/${id}/ring`, { userIds }),
  /** Stops ringing somebody rung into a call. */
  cancelRing: (id: string, userId: string) => api.delete(`/calls/${id}/ring/${userId}`),
  /** Asks to join a private call. A repeat while one is waiting is the same request. */
  knock: (id: string) => api.post<{ request: KnockRequest }>(`/calls/${id}/knock`),
  /** Who is waiting or has waited. Members only. */
  requests: (id: string) => getList<KnockRequest>(`/calls/${id}/requests`, 'requests'),
  admit: (id: string, requestId: string) => api.post(`/calls/${id}/requests/${requestId}/admit`),
  deny: (id: string, requestId: string) => api.post(`/calls/${id}/requests/${requestId}/deny`),
  /** The audit trail. Anybody who may not read it gets 404. */
  log: (id: string) => api.get<CallLog>(`/calls/${id}/log`),
};

/** Somebody a ring into a call went to: ringing, or why they were not rung. */
export interface RungPerson {
  userId: string;
  name: string;
  status: 'ringing' | 'busy' | 'on_leave';
  backOn?: string;
}

export interface KnockRequest {
  id: string;
  userId: string;
  userName: string;
  status: 'pending' | 'admitted' | 'denied' | 'ended';
  createdAt: string;
}

export interface BlockBody {
  kind: Exclude<CalendarKind, 'busy'>;
  title?: string;
  details?: string;
  startsAt: string;
  endsAt: string;
}

export interface MeetingBody {
  title: string;
  startsAt: string;
  endsAt: string;
  inviteeIds: string[];
  /** Only when it is made; left out, the organization's default. */
  takeNotes?: boolean;
  /** Makes it a recurring meeting, kept at its local time in timeZone. */
  repeat?: Repeat;
  timeZone?: string;
  /** For an occurrence of a recurring meeting: which of them the edit is for. */
  scope?: SeriesScope;
  /**
   * An edit's Hide guest list, saved before the guests are told of the rest of
   * it; for an occurrence of a series, the series' choice whatever the scope.
   */
  hideGuestList?: boolean;
}

export interface MeetingConflict {
  userId: string;
  kind: 'focus' | 'meeting';
}

export const calendarApi = {
  /** One person's calendar: your own, or somebody you manage. Anybody else is a 403. */
  get: (params: { userId?: string; from: string; to: string }) =>
    getList<CalendarItem>('/calendar', 'items', params),
  /** The same calendar with its leave and holidays, which have dates rather than times. */
  getWithDays: async (params: { userId?: string; from: string; to: string }) => {
    const res = await api.get<{ items?: CalendarItem[]; days?: DayMark[] }>('/calendar', { params });
    return { items: res.data.items ?? [], days: res.data.days ?? [] };
  },
  /** Whose calendars besides your own you may open, by team. Empty for somebody who manages nobody. */
  people: () => getList<CalendarGroup>('/calendar/people', 'groups'),
  /** Whether people are free. Never carries a title. */
  availability: (params: { userIds: string; from: string; to: string }) =>
    getList<AvailabilityPerson>('/calendar/availability', 'people', params),
  createBlock: (data: BlockBody) => api.post('/calendar/blocks', data),
  updateBlock: (id: string, data: Partial<BlockBody>) => api.patch(`/calendar/blocks/${id}`, data),
  deleteBlock: (id: string) => api.delete(`/calendar/blocks/${id}`),
  /** Whether a Google Calendar is connected, and how its last sync went. */
  google: () => api.get<GoogleCalendarStatus>('/calendar/google'),
  /** Google's consent page for this person. */
  connectGoogle: () => api.post<{ url: string }>('/calendar/google/connect'),
  syncGoogle: () => api.post<GoogleCalendarStatus>('/calendar/google/sync'),
  disconnectGoogle: () => api.delete('/calendar/google'),
};

export interface GoogleCalendarStatus {
  /** False until an administrator has set Google Calendar up. */
  available: boolean;
  connected: boolean;
  email?: string;
  needsReconnect?: boolean;
  lastSyncedAt?: string;
  lastError?: string;
}

export const meetingsApi = {
  create: (data: MeetingBody) =>
    api.post<{ meeting: { id: string; seriesId?: string; startsAt: string; repeats?: string }; conflicts: MeetingConflict[] | null }>(
      '/meetings',
      data
    ),
  update: (id: string, data: Partial<MeetingBody>) =>
    api.patch<{ meeting: { id: string; seriesId?: string; startsAt: string; repeats?: string }; conflicts: MeetingConflict[] | null }>(
      `/meetings/${id}`,
      data
    ),
  /** For an occurrence of a recurring meeting, scope says which of them. */
  cancel: (id: string, scope?: SeriesScope) => api.delete(`/meetings/${id}`, { params: scope ? { scope } : undefined }),
};

export const standingApi = {
  list: () => getList<StandingMeeting>('/standing-meetings', 'standingMeetings'),
  /** The meetings you may see, and whether you may make one (admins and managers). */
  listWithRights: async () => {
    const res = await api.get<{ standingMeetings?: StandingMeeting[]; canCreate?: boolean }>('/standing-meetings');
    return { meetings: res.data.standingMeetings ?? [], canCreate: !!res.data.canCreate };
  },
  /** The teams and people you may make a standing meeting for. */
  audienceOptions: () => api.get<AudienceOptions>('/standing-audience-options'),
  create: (data: StandingForm & Partial<AudienceForm>) => api.post<{ standingMeeting: StandingMeeting }>('/standing-meetings', data),
  update: (id: string, data: Partial<StandingForm & AudienceForm>) =>
    api.patch<{ standingMeeting: StandingMeeting }>(`/standing-meetings/${id}`, data),
  /** Archives it: the room goes and its history stays. */
  archive: (id: string) => api.delete(`/standing-meetings/${id}`),
  /** Opens today's occurrence. */
  join: (id: string, device?: CallDevice) =>
    api.post<{ callId: string; roomName: string; token: string; date: string; identity?: string; otherDevices?: OtherDevice[] }>(
      `/standing-meetings/${id}/join`,
      device ? { device } : undefined
    ),
  /** Scope is decided by the server, by who is asking. */
  attendance: (id: string, params: { from: string; to: string; teamId?: string }) =>
    getList<AttendanceDay>(`/standing-meetings/${id}/attendance`, 'days', params),
  /** A reviewer decides somebody's day; an empty decision takes it back. */
  review: (
    id: string,
    data: { date: string; userId: string; decision: ReviewDecision | ''; lateMinutes?: number; note?: string }
  ) =>
    api.post<{ days: AttendanceDay[] }>(`/standing-meetings/${id}/attendance/review`, data),
  /** Where the attendance downloads as a spreadsheet; the session cookie goes with the link. */
  exportUrl: (id: string, params: { from: string; to: string; teamId?: string; format: 'xlsx' | 'csv' }) =>
    `/api/standing-meetings/${id}/attendance/export?${new URLSearchParams(
      Object.entries(params).filter((e): e is [string, string] => !!e[1])
    ).toString()}`,
};

/** One thing a stand-up draft was built from. */
export interface StandupSource {
  kind: 'task' | 'comment' | 'pr' | 'branch' | 'message';
  text: string;
  at?: string;
  link?: string;
  part: 'yesterday' | 'today' | 'blocked';
}

/** One person's update for one day of a stand-up. */
export interface StandupUpdate {
  id: string;
  date: string;
  userId: string;
  name?: string;
  yesterday: string;
  today: string;
  blocked: string;
  /** Only on your own: what the draft was built from. */
  sources?: StandupSource[];
  writtenBy?: 'ai' | 'list';
  state: 'draft' | 'posted' | 'skipped';
  since?: string;
  draftedAt?: string;
  postedAt?: string;
}

/** Somebody a stand-up is for, as the others see them on a day. Nothing of a draft. */
export interface StandupPerson {
  userId: string;
  name: string;
  status: 'posted' | 'skipped' | 'onLeave' | 'notYet';
  update?: StandupUpdate;
}

/** One day of a stand-up's updates, as whoever asked sees it. */
export interface StandupDay {
  meetingId: string;
  name: string;
  date: string;
  startsAt: string;
  draftsOn: boolean;
  canPost: boolean;
  aiAvailable: boolean;
  mine: StandupUpdate | null;
  team: StandupPerson[];
  holiday?: string;
}

export interface StandupText {
  date: string;
  yesterday: string;
  today: string;
  blocked: string;
}

/** A stand-up that writes itself: everybody's update for the day. */
export const standupApi = {
  day: (meetingId: string, date?: string) =>
    api.get<StandupDay>(`/standing-meetings/${meetingId}/updates`, { params: date ? { date } : undefined }).then((r) => r.data),
  /** Writes your draft for the day if it is not written yet; again writes it afresh. */
  draft: (meetingId: string, again = false) =>
    api.post<{ update: StandupUpdate }>(`/standing-meetings/${meetingId}/updates/mine/draft`, { again }).then((r) => r.data.update),
  /** Saves an edit: a draft stays yours, a posted update changes where everybody reads it. */
  save: (meetingId: string, text: StandupText) =>
    api.put<{ update: StandupUpdate }>(`/standing-meetings/${meetingId}/updates/mine`, text).then((r) => r.data.update),
  post: (meetingId: string, text: StandupText) =>
    api.post<{ update: StandupUpdate }>(`/standing-meetings/${meetingId}/updates/mine/post`, text).then((r) => r.data.update),
  skip: (meetingId: string, date: string) =>
    api.post<{ update: StandupUpdate }>(`/standing-meetings/${meetingId}/updates/mine/skip`, { date }).then((r) => r.data.update),
  /** Posted updates over a range of days, for the attendance. */
  posted: (meetingId: string, from: string, to: string) =>
    getList<StandupUpdate>(`/standing-meetings/${meetingId}/updates/posted`, 'updates', { from, to }).then((r) => r.data),
  /** The updates posted for the day of the stand-up a call is; none for any other call. */
  forCall: (callId: string) => getList<StandupUpdate>(`/calls/${callId}/standup-updates`, 'updates').then((r) => r.data),
};

/** A field work check-in, without its photo (fieldWorkApi.photoUrl). */
export interface FieldCheckin {
  id: string;
  userId: string;
  name?: string;
  onDate: string;
  takenAt: string;
  latitude: number;
  longitude: number;
  accuracyM: number;
  /** The address around the place, when it could be told; empty when not. */
  address: string;
  note: string;
}

export const fieldWorkApi = {
  settings: () => api.get<{ enabled: boolean; mayChange: boolean }>('/field-work/settings'),
  setEnabled: (enabled: boolean) => api.put<{ enabled: boolean; mayChange: boolean }>('/field-work/settings', { enabled }),
  mine: () => getList<FieldCheckin>('/field-work/checkins/mine', 'checkins', { today: localToday() }),
  /** The address around a place, from the server's geocoder; empty when it cannot tell. */
  place: (latitude: number, longitude: number) =>
    api.get<{ address: string }>('/field-work/place', { params: { lat: latitude.toFixed(6), lon: longitude.toFixed(6) } }).then((r) => r.data.address ?? ''),
  /** Your own check-ins, or for whoever sees attendance, anybody's. */
  list: async (params: { from: string; to: string; userId?: string }) => {
    const res = await api.get<{ checkins?: FieldCheckin[]; everybody?: boolean }>('/field-work/checkins', { params });
    return { checkins: res.data.checkins ?? [], everybody: !!res.data.everybody };
  },
  checkIn: (data: { photo: string; latitude: number; longitude: number; accuracyM: number; note?: string }) =>
    api.post<{ checkin: FieldCheckin }>('/field-work/checkins', { ...data, today: localToday() }),
  remove: (id: string) => api.delete(`/field-work/checkins/${id}`, { params: { today: localToday() } }),
  photoUrl: (id: string) => `/api/field-work/checkins/${id}/photo`,
};

export type LeavePart = 'full' | 'morning' | 'afternoon';

export interface LeavePerson {
  id: string;
  name: string;
}

/** One stretch of somebody's leave. endsOn is null when there is no return date yet. */
export interface LeaveRecord {
  id: string;
  userId: string;
  userName: string;
  startsOn: string;
  endsOn: string | null;
  part: LeavePart;
  note: string;
  addedBy: LeavePerson | null;
  addedAt: string;
  changedBy: LeavePerson | null;
  changedAt: string;
  /** Null on leave from before leave types, which counts against nothing. */
  typeId: string | null;
  typeName: string;
  /** pending is shown as "Leave asked". */
  status: LeaveStatus;
  decidedBy: LeavePerson | null;
  decidedAt: string | null;
  decisionNote: string;
  /** Working days it counts for. */
  days?: number;
}

export type LeaveStatus = 'pending' | 'approved' | 'rejected' | 'withdrawn';

export interface LeaveChange {
  action: 'added' | 'changed' | 'removed' | 'asked' | 'approved' | 'rejected' | 'withdrawn';
  startsOn: string;
  endsOn: string | null;
  part: LeavePart;
  note: string;
  actor: LeavePerson | null;
  at: string;
  typeName: string;
}

export interface LeaveForm {
  userId?: string;
  startsOn: string;
  endsOn: string | null;
  part: LeavePart;
  note: string;
  typeId?: string | null;
}

/** A kind of leave, set by an administrator. daysPerYear is null for no limit. */
export interface LeaveType {
  id: string;
  name: string;
  daysPerYear: number | null;
  carryOverMax: number;
  archived: boolean;
  createdAt: string;
}

/** Somebody's standing in one type of leave this year. left is null for no limit. */
export interface LeaveBalance {
  typeId: string;
  typeName: string;
  daysPerYear: number | null;
  /** Their own yearly days rather than the type's. */
  own: boolean;
  carryOverMax: number;
  carried: number;
  earned: number;
  adjustments: number;
  used: number;
  pending: number;
  left: number | null;
}

/** What some leave does to an allowance. */
export interface LeaveQuote {
  days: number;
  /** Left once it is taken; null when nothing is counted. */
  left: number | null;
  overBy: number;
}

/** A request waiting for a decision, or decided lately. */
export interface LeaveRequest extends LeaveRecord {
  left: number | null;
  overBy: number;
}

export interface LeaveAllowanceChange {
  id: string;
  typeId: string;
  typeName: string;
  kind: 'rate' | 'adjustment';
  days: number | null;
  year: number;
  reason: string;
  actor: LeavePerson | null;
  at: string;
}

export interface PersonBalances {
  userId: string;
  name: string;
  /** Their joining date, null when it is not set. */
  joinedOn: string | null;
  /** The day their account was made, which leave is earned from when there is no joining date. */
  accountOn: string;
  balances: LeaveBalance[];
}

/** When somebody joined, which leave is earned from. */
export interface Joining {
  joinedOn: string | null;
  accountOn: string;
}

export interface Holiday {
  id: string;
  date: string;
  name: string;
}

export const leaveApi = {
  /** Whose leave you may see and write: you first, then whoever you manage. */
  people: () => getList<LeavePerson>('/leave/people', 'people'),
  list: (params: { from: string; to: string; userId?: string }) => getList<LeaveRecord>('/leave', 'leave', params),
  add: (data: LeaveForm) => api.post<LeaveRecord>('/leave', data),
  change: (id: string, data: Omit<LeaveForm, 'userId'>) => api.patch<LeaveRecord>(`/leave/${id}`, data),
  /** Removed, not deleted: its history stays. Your own is withdrawn, or cancelled before it starts. */
  remove: (id: string) => api.delete(`/leave/${id}`, { params: { today: localToday() } }),
  history: (id: string) => getList<LeaveChange>(`/leave/${id}/history`, 'changes'),
  approve: (id: string, note: string) => api.post<LeaveRecord>(`/leave/${id}/approve`, { note }),
  reject: (id: string, note: string) => api.post<LeaveRecord>(`/leave/${id}/reject`, { note }),
  /** What you may decide: waiting first, then the last 30 days' decisions. */
  requests: () =>
    api.get<{ pending: LeaveRequest[]; recent: LeaveRequest[] }>('/leave/requests').then((res) => res.data),
  /** How many requests wait for you, and whether you decide anybody's. */
  requestCount: () => api.get<{ pending: number; approver: boolean }>('/leave/requests/count').then((res) => res.data),
  quote: (data: LeaveForm & { leaveId?: string }) => api.post<LeaveQuote>('/leave/quote', data).then((res) => res.data),
  balance: (userId?: string) =>
    api.get<{ year: number; balances: LeaveBalance[] }>('/leave/balance', { params: userId ? { userId } : {} }).then((res) => res.data),
  balances: (year?: number) =>
    api.get<{ year: number; people: PersonBalances[] }>('/leave/balances', { params: year ? { year } : {} }).then((res) => res.data),
  types: () => api.get<{ types: LeaveType[]; workingDays: number[] }>('/leave/types').then((res) => res.data),
  addType: (data: { name: string; daysPerYear: number | null; carryOverMax: number }) => api.post<LeaveType>('/leave/types', data),
  changeType: (id: string, data: { name: string; daysPerYear: number | null; carryOverMax: number; archived: boolean }) =>
    api.patch<LeaveType>(`/leave/types/${id}`, data),
  setWorkingDays: (days: number[]) => api.put<{ workingDays: number[] }>('/leave/working-days', { days }),
  allowances: (userId: string) => getList<LeaveAllowanceChange>('/leave/allowances', 'changes', { userId }),
  setRate: (data: { userId: string; typeId: string; days: number | null; reason?: string }) => api.post('/leave/allowances/rate', data),
  adjust: (data: { userId: string; typeId: string; days: number; reason: string }) => api.post('/leave/allowances/adjust', data),
  /** Somebody's joining date: your own without a userId. */
  joining: (userId?: string) => api.get<Joining>('/leave/joining', { params: userId ? { userId } : {} }).then((res) => res.data),
  /** Sets it, or with null clears it. For whoever keeps allowances. */
  setJoining: (userId: string, joinedOn: string | null) =>
    api.put<Joining>('/leave/joining', { userId, joinedOn }).then((res) => res.data),
};

export const holidaysApi = {
  list: (params: { from: string; to: string }) => getList<Holiday>('/holidays', 'holidays', params),
  add: (data: { date: string; name: string }) => api.post<Holiday>('/holidays', data),
  remove: (id: string) => api.delete(`/holidays/${id}`),
};

/** An upload in progress, as the server describes it. */
export interface MultipartUpload {
  id: string;
  objectKey: string;
  filename: string;
  contentType: string;
  totalBytes: number;
  /** Every part but the last carries exactly this many bytes. */
  partSize: number;
  partCount: number;
  createdAt: string;
}

/** A part object storage already holds. */
export interface UploadedPart {
  partNumber: number;
  size: number;
  etag: string;
}

/** One presigned part upload. The length is signed in, so the slice must match it exactly. */
export interface PartUpload {
  partNumber: number;
  url: string;
  contentLength: number;
  expiresAt: string;
}

export const filesApi = {
  getUploadUrl: (data: { category: string; refId: string; filename: string; contentType: string; size: number }) => api.post('/files/upload-url', data),
  // Registers a finished upload; without this the file has no record.
  record: (data: { category: string; refId: string; objectKey: string; filename: string; contentType: string; size: number }) =>
    api.post<{ id: string; filename: string; contentType: string; sizeBytes: number; objectKey: string }>(
      '/files/record',
      data
    ),
  list: (category: string, refId: string) => getList('/files', 'attachments', { category, refId }),
  /** Throws away an upload that was staged and then removed before sending. */
  discard: (id: string) => api.delete(`/files/${id}`),
  /**
   * What the server will accept, and where it switches upload paths. The
   * client has to do the same arithmetic the server does, or a file lands in
   * the gap between them.
   */
  limits: () =>
    api.get<{ maxUploadBytes: number; multipartThresholdBytes: number }>('/files/limits'),

  // ── Resumable (multipart) uploads ───────────────────────────────────────
  //
  // Big files go up in parts so that a connection that dies at 80% resumes
  // instead of restarting. The server holds the plan; the browser holds only
  // the file, and asks what is still missing every time it comes back.

  /** Starts a resumable upload and returns its plan. */
  initiateMultipart: (data: {
    category: string;
    refId: string;
    filename: string;
    contentType: string;
    size: number;
  }) => api.post<MultipartUpload>('/files/multipart', data),

  /** The caller's own unfinished uploads for one parent, offered back after a reload. */
  listMultipartUploads: (category: string, refId: string) =>
    getList<MultipartUpload>('/files/multipart', 'uploads', { category, refId }),

  /** The plan plus which parts object storage already holds. */
  multipartStatus: (id: string) =>
    api.get<{ upload: MultipartUpload; uploaded: UploadedPart[] }>(`/files/multipart/${id}`),

  /**
   * Presigned URLs for parts. Omit partNumbers to be given whatever is still
   * missing - which is all a resuming browser knows how to ask for.
   */
  signParts: (id: string, partNumbers?: number[]) =>
    api.post<{ parts: PartUpload[] }>(`/files/multipart/${id}/parts`, { partNumbers: partNumbers ?? [] }),

  /** Assembles the object and records the attachment. Sends no part list: the server reads them from storage. */
  completeMultipart: (id: string) =>
    api.post<{ id: string; filename: string; contentType: string; sizeBytes: number; objectKey: string }>(
      `/files/multipart/${id}/complete`
    ),

  /** Gives up and reclaims the parts now rather than waiting for the hourly sweep. */
  abortMultipart: (id: string) => api.delete(`/files/multipart/${id}`),
  getDownloadUrl: (objectKey: string, filename?: string, inline?: boolean) => api.get('/files/download-url', { params: { objectKey, filename, inline } }),
};

/** The welcome tour shown at somebody's first sign-in: finished or skipped, or wanted again. */
export const tourApi = {
  set: (done: boolean) => api.post<{ tourCompletedAt: string | null }>('/auth/tour', { done }),
};

export const whatsNewApi = {
  /** Records the newest What's new entry seen; the server never moves it backwards. */
  seen: (id: string) => api.post<{ whatsNewSeen: string }>('/auth/whats-new', { seen: id }),
};

export const notificationsApi = {
  unreadCount: () => api.get('/notifications/unread-count'),
  vapidKey: () => api.get('/notifications/vapid-key'),
  list: (params?: { unreadOnly?: boolean; limit?: number; offset?: number }) => getList('/notifications', 'notifications', params),
  markRead: (id: string) => api.patch(`/notifications/${id}/read`),
  markAllRead: () => api.patch('/notifications/read-all'),
  /**
   * The tasks with something unread for you, so they can be marked wherever
   * they show, and for each what happened: who did it and what it changed.
   */
  unreadTasks: () => api.get<{ taskIds: string[]; tasks?: TaskNews[] }>('/notifications/unread-tasks'),
  /** Opening a task reads everything you were told about it. */
  markTaskRead: (taskId: string) => api.patch(`/notifications/tasks/${taskId}/read`),
  archive: (id: string) => api.delete(`/notifications/${id}`),
  subscribe: (data: { endpoint: string; p256dh: string; auth: string; deviceName?: string }) => api.post('/notifications/subscribe', data),
  unsubscribe: (endpoint: string) => api.delete('/notifications/subscribe', { data: { endpoint } }),
};

export const wizardApi = {
  status: () => api.get('/wizard/status'),
  step1: (data: { orgName: string; orgSubdomain: string; orgLogo?: string }) => api.post('/wizard/step1', data),
  step2: (data: { adminName: string; adminEmail: string; adminPassword: string }) => api.post('/wizard/step2', data),
  step3: (data: { oidcProvider: string; googleClientId?: string; googleClientSecret?: string; entraClientId?: string; entraClientSecret?: string; entraTenantId?: string; customIssuer?: string; customClientId?: string; customClientSecret?: string }) => api.post('/wizard/step3', data),
  step4: (data: { minioEndpoint: string; minioAccessKey: string; minioSecretKey: string; minioBucket: string; livekitUrl: string; livekitApiKey: string; livekitApiSecret: string; smtpHost?: string; smtpPort?: number; smtpUser?: string; smtpPass?: string; smtpFrom?: string }) => api.post('/wizard/step4', data),
  step5: () => api.post('/wizard/step5'),
  testService: (service: 'minio' | 'livekit' | 'smtp', config: any) => api.post('/wizard/test-service', { service, ...config }),
};

/** What a member hears about from a conversation (the bell in its header). */
export type NotifyLevel = 'all' | 'mentions' | 'none';

// ── projects and code ─────────────────────────────────────────────────────

export interface ProjectRepo {
  id: string;
  provider: 'github' | 'bitbucket';
  fullName: string;
  url: string;
}

export interface Project {
  id: string;
  name: string;
  /** What its tasks are keyed with: PHO-12. */
  key: string;
  description: string;
  repositories: ProjectRepo[];
  openTasks: number;
}

export const projectsApi = {
  list: () => getList<Project>('/projects', 'projects'),
  create: (data: { name: string; key: string; description?: string }) => api.post<Project>('/projects', data),
  update: (id: string, data: { name?: string; description?: string }) => api.patch(`/projects/${id}`, data),
  archive: (id: string) => api.delete(`/projects/${id}`),
  setRepositories: (id: string, repositoryIds: string[]) => api.put(`/projects/${id}/repositories`, { repositoryIds }),
};

export interface CodeConnection {
  provider: 'github' | 'bitbucket';
  /** False when the server has no secret to keep app keys with. */
  available: boolean;
  status: 'none' | 'pending' | 'active' | 'broken';
  account?: string;
  appUrl?: string;
  installUrl?: string;
  repositories: number;
  lastError?: string;
  /** Bitbucket: where its consumer sends people back to, and what it must be allowed. */
  callbackUrl?: string;
  permissions?: string[];
}

export interface Repository extends ProjectRepo {
  private: boolean;
  projectId?: string;
}

export interface LinkedAccount {
  provider: 'github' | 'bitbucket';
  /** Empty until they link theirs. */
  login: string;
  linkedAt: string;
}

export interface CodePerson {
  login: string;
  userId?: string;
  name?: string;
}

export interface CodePullRequest {
  id: string;
  repository: string;
  number: number;
  title: string;
  state: 'open' | 'draft' | 'merged' | 'closed';
  url: string;
  branch: string;
  checks?: 'passing' | 'failing' | 'pending' | '';
  author: CodePerson;
  reviewers: Array<CodePerson & { state: 'requested' | 'approved' | 'changes_requested' | 'commented' }>;
  openedAt: string;
  mergedAt?: string;
}

export interface CodeCommit {
  repository: string;
  sha: string;
  message: string;
  url: string;
  branch: string;
  author: CodePerson;
  committedAt: string;
}

/** A branch started for a task from TeamUp. */
export interface TaskBranch {
  id: string;
  repository: string;
  provider: 'github' | 'bitbucket';
  name: string;
  base: string;
  url: string;
  by: CodePerson;
  createdAt: string;
}

export const integrationsApi = {
  connections: () => getList<CodeConnection>('/integrations', 'connections'),
  /** Where to post the GitHub App's manifest, and the manifest. */
  githubManifest: (organization: string) => api.post<{ action: string; manifest: string }>('/integrations/github/manifest', { organization }),
  sync: (provider: 'github' | 'bitbucket') => api.post<{ connections: CodeConnection[] }>(`/integrations/${provider}/sync`),
  /** Keeps the consumer, and answers with Bitbucket's sign-in page for the workspace owner. */
  connectBitbucket: (data: { workspace: string; key: string; secret: string }) => api.post<{ url: string }>('/integrations/bitbucket/connect', data),
  linkBitbucket: () => api.post<{ url: string }>('/integrations/bitbucket/identity'),
  disconnect: (provider: string) => api.delete(`/integrations/${provider}`),
  repositories: () => getList<Repository>('/integrations/repositories', 'repositories'),
  myAccounts: () => getList<LinkedAccount>('/integrations/me', 'accounts'),
  linkGitHub: () => api.post<{ url: string }>('/integrations/github/identity'),
  unlink: (provider: string) => api.delete(`/integrations/me/${provider}`),
  taskCode: (taskId: string) =>
    api.get<{ pullRequests: CodePullRequest[]; commits: CodeCommit[]; branches: TaskBranch[]; connected: boolean }>(`/tasks/${taskId}/code`),
  /** Makes the task's branch on one of its project's repositories; base is the default branch when left out. */
  startBranch: (taskId: string, data: { repositoryId: string; base?: string }) =>
    api.post<TaskBranch>(`/tasks/${taskId}/branches`, data),
};

// ── access to projects ────────────────────────────────────────────────────

export type AccessLevel = 'read' | 'write';

export interface AccessRequest {
  id: string;
  projectId: string;
  projectName: string;
  userId: string;
  userName: string;
  level: AccessLevel;
  reason: string;
  status: 'pending' | 'approved' | 'declined' | 'cancelled';
  note?: string;
  createdAt: string;
}

export interface RepoAccess {
  repository: string;
  provider: 'github' | 'bitbucket';
  /**
   * granted, invited (waiting for them to accept on GitHub), failed or revoked;
   * for access found already held: existing, or none on this repository.
   */
  status: 'granted' | 'invited' | 'failed' | 'revoked' | 'existing' | 'none';
  detail?: string;
}

export interface AccessGrant {
  id: string;
  projectId: string;
  userId: string;
  userName: string;
  level: AccessLevel;
  grantedBy?: string;
  /** teamup: given here; found: held on GitHub or Bitbucket already when TeamUp looked. */
  source: 'teamup' | 'found';
  grantedAt: string;
  repositories: RepoAccess[];
}

export interface ProjectAccess {
  grants: AccessGrant[];
  requests: AccessRequest[];
  /** Providers of the project's repositories the caller has linked no account for. */
  unlinked: Array<'github' | 'bitbucket'>;
}

export interface AccessLogEntry {
  id: string;
  projectName?: string;
  subject: string;
  actor?: string;
  action: string;
  detail?: string;
  at: string;
}

export const accessApi = {
  project: (projectId: string) => api.get<ProjectAccess>(`/projects/${projectId}/access`).then((r) => r.data),
  /** Asks GitHub and Bitbucket now who can open the project's repositories already. */
  check: (projectId: string) => api.post<ProjectAccess>(`/projects/${projectId}/access/check`).then((r) => r.data),
  request: (projectId: string, data: { level: AccessLevel; reason: string }) => api.post<AccessRequest>(`/projects/${projectId}/access/requests`, data),
  cancel: (requestId: string) => api.delete(`/access/requests/${requestId}`),
  approve: (requestId: string, note = '') => api.post<AccessGrant | ''>(`/access/requests/${requestId}/approve`, { note }),
  decline: (requestId: string, note = '') => api.post(`/access/requests/${requestId}/decline`, { note }),
  grant: (projectId: string, data: { userId: string; level: AccessLevel }) => api.post<AccessGrant>(`/projects/${projectId}/access/grants`, data),
  revoke: (grantId: string) => api.delete(`/access/grants/${grantId}`),
  pending: () => getList<AccessRequest>('/access/requests', 'requests'),
  log: (projectId?: string) => getList<AccessLogEntry>('/access/log', 'entries', projectId ? { projectId } : undefined),
};
