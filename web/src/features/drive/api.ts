import { useQuery, type QueryClient } from '@tanstack/react-query';
import { api, type MultipartUpload } from '@/shared/api/client';
import { putBlob, sendMissingParts, uploadLimits } from '@/features/files/useUpload';
import { humanSize } from '@/features/files/size';
import { assertContentMatches } from '@/features/files/contentCheck';
import { finishWhileScannerDown } from '@/features/files/scannerRetry';
import type { ScanMark } from '@/features/files/risky';

/** A file or folder as /api/drive answers it. */
export interface DriveItem {
  id: string;
  kind: 'file' | 'folder';
  name: string;
  parentId: string | null;
  sizeBytes: number;
  contentType: string;
  ownerName: string;
  updatedAt: string;
  updatedByName: string;
  role: DriveRole;
  shared: boolean;
  linkAccess: 'none' | 'viewer';
  trashedAt: string | null;
  trashedByName: string;
  deletesOn: string | null;
  /** The deleted team whose folder this came from, with the team's name then. */
  handedOverFromTeam: Named | null;
  /** The person who left whose Drive this came from, with their name. */
  handedOverFrom: Named | null;
  /** What the virus scanner said of a file; null for a folder, or a file from before scanning began. */
  scan?: ScanMark;
  /** Whether the person starred it; their stars are theirs alone. */
  starred?: boolean;
  /** How many files a folder holds, outside the trash; null for a file and where a list does not count. */
  fileCount?: number | null;
}

/** One line of a file's history, newest first from the server. */
export interface DriveEvent {
  action: 'uploaded' | 'created' | 'renamed' | 'moved' | 'shared' | 'sent' | 'trashed' | 'restored' | 'opened' | (string & {});
  actorName: string;
  /** The old name of a rename, the folder of a move, where it was sent. */
  detail: string;
  at: string;
}

export type DriveRole = 'owner' | 'editor' | 'viewer';

export interface Crumb {
  id: string;
  name: string;
}

export interface DriveSpaces {
  myFiles: string;
  teams: { teamId: string; name: string; rootId: string }[];
  organization: string;
}

export interface DriveFolder {
  folder: DriveItem;
  /** From the space's root to the folder itself, both included. */
  path: Crumb[];
  role: DriveRole;
  items: DriveItem[];
}

export interface DriveItemView {
  item: DriveItem;
  path: Crumb[];
}

export type GrantRole = 'viewer' | 'editor';
export type LinkAccess = 'none' | 'viewer';

export interface Named {
  id: string;
  name: string;
}

/** A person or team with access to an item: its own, or from a folder above it. */
export interface DriveGrant {
  id: string;
  user: Named | null;
  team: Named | null;
  role: GrantRole;
  inherited: boolean;
  fromFolder: Named | null;
}

export interface DriveSharing {
  owner: Named;
  linkAccess: LinkAccess;
  grants: DriveGrant[];
}

/** One grant as saving the sharing sends it. */
export type GrantInput = { userId: string; role: GrantRole } | { teamId: string; role: GrantRole };

/** Something shared with the person, as Shared with me lists it. */
export interface SharedItem extends DriveItem {
  sharedByName: string;
  sharedAt: string;
}

/** One PUT for a small file, or a plan of parts for a large one. */
interface UploadAnswer {
  uploadId: string;
  uploadUrl?: string;
  headers?: Record<string, string>;
  expiresAt?: string;
  multipart?: MultipartUpload;
}

export const driveApi = {
  spaces: () => api.get<DriveSpaces>('/drive/spaces'),
  folder: (id: string) => api.get<DriveFolder>(`/drive/folders/${id}`),
  item: (id: string) => api.get<DriveItemView>(`/drive/items/${id}`),
  newFolder: (parentId: string, name: string) => api.post<DriveItem>('/drive/folders', { parentId, name }),
  rename: (id: string, name: string) => api.patch<DriveItem>(`/drive/items/${id}`, { name }),
  move: (ids: string[], parentId: string) => api.post<{ items: DriveItem[] }>('/drive/items/move', { ids, parentId }),
  link: (id: string, inline: boolean) =>
    api.get<{ url: string; expiresAt: string }>(`/drive/items/${id}/link`, { params: inline ? { inline: 1 } : undefined }),
  trash: (ids: string[]) => api.post('/drive/items/trash', { ids }),
  trashList: () => api.get<{ items: DriveItem[] }>('/drive/trash'),
  restore: (ids: string[]) => api.post<{ items: DriveItem[] }>('/drive/items/restore', { ids }),
  deleteForever: (ids: string[]) => api.post('/drive/items/delete-forever', { ids }),
  emptyTrash: () => api.post<{ deleted: number }>('/drive/trash/empty'),
  askUpload: (data: { parentId: string; filename: string; size: number; contentType: string }) =>
    api.post<UploadAnswer>('/drive/uploads', data),
  completeUpload: (uploadId: string) => api.post<DriveItem>(`/drive/uploads/${uploadId}/complete`),
  discardUpload: (uploadId: string) => api.delete(`/drive/uploads/${uploadId}`),
  search: (q: string) => api.get<{ items: DriveSearchItem[] }>('/drive/search', { params: { q } }),
  makeTree: (data: { parentId: string; folders: string[]; fileCount: number; totalBytes: number }) =>
    api.post<{ folders: Record<string, string> }>('/drive/folders/tree', data),
  sharing: (id: string) => api.get<DriveSharing>(`/drive/items/${id}/sharing`),
  setSharing: (id: string, grants: GrantInput[], linkAccess: LinkAccess) =>
    api.put<DriveSharing>(`/drive/items/${id}/sharing`, { grants, linkAccess }),
  shared: () => api.get<{ items: SharedItem[] }>('/drive/shared'),
  recent: () => api.get<{ items: DriveSearchItem[] }>('/drive/recent'),
  starred: () => api.get<{ items: DriveSearchItem[] }>('/drive/starred'),
  setStar: (id: string, on: boolean) => (on ? api.put(`/drive/items/${id}/star`) : api.delete(`/drive/items/${id}/star`)),
  activity: (id: string) => api.get<{ events: DriveEvent[] }>(`/drive/items/${id}/activity`),
  conversations: (sort: ConversationSort) =>
    api.get<{ items: ConversationFile[] }>('/drive/conversations', { params: { sort } }),
  conversationLink: (kind: ConversationKind, id: string, inline: boolean) =>
    api.get<{ url: string; expiresAt: string }>(`/drive/conversations/${kind}/${id}/link`, {
      params: inline ? { inline: 1 } : undefined,
    }),
  save: (source: { kind: ConversationKind; id: string }, parentId: string) =>
    api.post<DriveItem>('/drive/save', { source, parentId }),
  send: (itemIds: string[], channelIds: string[], message: string) =>
    api.post<{ messages: SentMessage[] }>('/drive/send', { itemIds, channelIds, message }),
  attach: (itemId: string, taskId: string) => api.post(`/drive/items/${itemId}/attach`, { taskId }),
};

/** Where a file was sent: a channel or direct message, a task comment, or a meeting's chat. */
export type ConversationKind = 'chat' | 'tasks' | 'meetings';
export type ConversationSort = 'date' | 'size';

/** A file the person sent, as Shared in conversations lists it. */
export interface ConversationFile {
  id: string;
  kind: ConversationKind;
  name: string;
  sizeBytes: number;
  contentType: string;
  sentAt: string;
  /** The channel's name, "Direct message with ...", the task's title or the meeting's. */
  where: string;
  /** Whether the person can still open the conversation it was sent in. */
  canOpenSource: boolean;
  channelId: string | null;
  messageId: string | null;
  taskId: string | null;
  commentId: string | null;
  callId: string | null;
  /** What the virus scanner said of it; null for a file from before scanning began. */
  scan?: ScanMark;
}

/** A message a send from Drive posted, in chat's own shape. */
export interface SentMessage {
  id: string;
  channelId: string;
  userId: string;
  content: string;
  attachments: { id: string; filename: string; contentType: string; sizeBytes: number; objectKey: string }[];
  createdAt: string;
}

/** An item a search found, with its folders from its space's root to the one holding it. */
export interface DriveSearchItem extends DriveItem {
  path: Crumb[];
}

export const DRIVE_KEY = ['drive'] as const;
export const spacesKey = ['drive', 'spaces'] as const;
export const folderKey = (id: string) => ['drive', 'folder', id] as const;
export const itemKey = (id: string) => ['drive', 'item', id] as const;
export const trashKey = ['drive', 'trash'] as const;
export const sharedKey = ['drive', 'shared'] as const;
export const recentKey = ['drive', 'recent'] as const;
export const starredKey = ['drive', 'starred'] as const;
export const activityKey = (id: string) => ['drive', 'activity', id] as const;
export const sharingKey = (id: string) => ['drive', 'sharing', id] as const;
export const searchKey = (q: string) => ['drive', 'search', q] as const;
export const conversationsKey = (sort: ConversationSort) => ['drive', 'conversations', sort] as const;

/** What a search finds, read again after every change of one's own. */
export function useDriveSearch(q: string) {
  return useQuery({
    queryKey: searchKey(q.trim()),
    queryFn: async () => (await driveApi.search(q.trim())).data.items,
    enabled: q.trim() !== '',
    placeholderData: (previous) => previous,
    retry: false,
  });
}

export function useSpaces() {
  return useQuery({
    queryKey: spacesKey,
    queryFn: async () => (await driveApi.spaces()).data,
    // My files and the organization folder never move, but somebody may be
    // put on a team, or taken off one, while Drive is open, and a team may be
    // renamed: the team folders follow on the next look.
    staleTime: 60_000,
    refetchOnWindowFocus: true,
  });
}

/** What is shared with the person, as Shared with me lists it; only fetched while `enabled`. */
export function useSharedWithMe(enabled = true) {
  return useQuery({
    queryKey: sharedKey,
    queryFn: async () => (await driveApi.shared()).data.items,
    enabled,
    refetchOnWindowFocus: true,
    retry: false,
  });
}

/** The files the person opened or changed lately, newest first. */
export function useRecent() {
  return useQuery({ queryKey: recentKey, queryFn: async () => (await driveApi.recent()).data.items, refetchOnWindowFocus: true, retry: false });
}

/** The person's starred files and folders, the latest starred first. */
export function useStarred() {
  return useQuery({ queryKey: starredKey, queryFn: async () => (await driveApi.starred()).data.items, refetchOnWindowFocus: true, retry: false });
}

/** A folder and what is in it, read again on focus and after every change of one's own. */
export function useFolder(id: string | undefined) {
  return useQuery({
    queryKey: folderKey(id ?? ''),
    queryFn: async () => (await driveApi.folder(id!)).data,
    enabled: !!id,
    refetchOnWindowFocus: true,
    retry: false,
  });
}

/** The address that opens an item, to copy and send. */
export function itemAddress(item: { id: string; kind: 'file' | 'folder' }, origin = window.location.origin): string {
  return `${origin}/drive/${item.kind === 'folder' ? 'folder' : 'f'}/${item.id}`;
}

/** Whether a request failed because the thing is not there for this person. */
export function isNotFound(err: unknown): boolean {
  return (err as { response?: { status?: number } } | null)?.response?.status === 404;
}

/** After a change: every folder, item and the trash are read again. */
export function refreshDrive(client: QueryClient): Promise<void> {
  return client.invalidateQueries({ queryKey: DRIVE_KEY, predicate: (q) => q.queryKey[1] !== 'spaces' && q.queryKey[1] !== 'link' });
}

/** A short-lived address of a stored file: in place, or to save under its name. */
export async function driveLink(id: string, inline: boolean): Promise<string> {
  return (await driveApi.link(id, inline)).data.url;
}

/** Saves a Drive file under its own name. */
export async function downloadDriveFile(item: { id: string; name: string }) {
  const url = await driveLink(item.id, false);
  const a = document.createElement('a');
  a.href = url;
  a.download = item.name;
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  a.remove();
}

/** How long a zip's hidden frame waits for a refusal before it is cleared away. */
const ZIP_FRAME_MS = 10 * 60 * 1000;

/**
 * Saves a folder, or several items, as one zip. The zip is built on the
 * server as it downloads and can be gigabytes, so it is fetched by a form into
 * a hidden frame: the browser streams it straight to disk under the name the
 * server gives, where a request from script would have to hold all of it in
 * memory first. A refusal (too much at once, another zip being built) loads
 * in the frame instead, and onRefused hears its words.
 */
export async function downloadZip(target: { folderId: string } | { ids: string[] }, onRefused: (message: string) => void): Promise<void> {
  // A request through the client renews a session that has run out, which a form cannot do.
  await api.get('/auth/me');
  const frame = document.createElement('iframe');
  frame.name = `drive-zip-${Date.now()}-${Math.random().toString(36).slice(2)}`;
  frame.hidden = true;
  frame.tabIndex = -1;
  frame.setAttribute('aria-hidden', 'true');
  const form = document.createElement('form');
  form.hidden = true;
  form.target = frame.name;
  if ('folderId' in target) {
    form.method = 'get';
    form.action = `/api/drive/items/${encodeURIComponent(target.folderId)}/zip`;
  } else {
    form.method = 'post';
    form.action = '/api/drive/zip';
    for (const id of target.ids) {
      const field = document.createElement('input');
      field.type = 'hidden';
      field.name = 'ids';
      field.value = id;
      form.appendChild(field);
    }
  }
  const remove = () => {
    clearTimeout(timer);
    frame.remove();
  };
  const timer = setTimeout(remove, ZIP_FRAME_MS);
  // A download never loads the frame; only a refusal, a page of JSON, does.
  frame.addEventListener('load', () => {
    // The empty page a new frame starts with loads too, in some browsers after it is added.
    let where = '';
    try {
      where = frame.contentWindow?.location.href ?? '';
    } catch {
      // A page from elsewhere: not one of ours.
    }
    if (where === '' || where === 'about:blank') return;
    let message = '';
    try {
      const body = JSON.parse(frame.contentDocument?.body?.textContent ?? '') as { error?: unknown };
      if (typeof body.error === 'string') message = body.error;
    } catch {
      // Not the server's JSON: said in general words below.
    }
    remove();
    onRefused(message || 'Could not download that. Try again.');
  });
  document.body.append(frame, form);
  form.submit();
  form.remove();
}

/**
 * Puts one file into a folder: ask, send the bytes in one PUT or in parts,
 * and complete, which records the item. `onAsked` hears the upload's id as
 * soon as there is one, so a cancel can throw it away.
 */
export async function uploadToDrive(
  parentId: string,
  file: File,
  opts: { onProgress: (pct: number) => void; signal?: AbortSignal; onAsked?: (uploadId: string) => void }
): Promise<DriveItem> {
  // An obvious fake (a page named .pdf) is refused before a byte is sent; the
  // server checks every upload again when it is completed.
  await assertContentMatches(file, 'added');
  const limits = await uploadLimits();
  if (file.size > limits.maxUploadBytes) {
    throw new Error(`${file.name} is ${humanSize(file.size)}. The largest file this server accepts is ${humanSize(limits.maxUploadBytes)}.`);
  }
  const contentType = file.type || 'application/octet-stream';
  const { data: up } = await driveApi.askUpload({ parentId, filename: file.name, size: file.size, contentType });
  opts.onAsked?.(up.uploadId);
  if (opts.signal?.aborted) throw new DOMException('Cancelled', 'AbortError');
  if (up.multipart) {
    await sendMissingParts(file, up.multipart, opts.onProgress, opts.signal);
  } else {
    await putBlob(
      up.uploadUrl ?? '',
      file,
      up.headers,
      (loaded) => opts.onProgress(file.size > 0 ? Math.min(100, Math.round((loaded / file.size) * 100)) : 100),
      opts.signal
    );
  }
  if (opts.signal?.aborted) throw new DOMException('Cancelled', 'AbortError');
  // Finishing scans the file for viruses; while the scanner does not answer,
  // the same completion is asked for again rather than the file sent again.
  const { data } = await finishWhileScannerDown(() => driveApi.completeUpload(up.uploadId));
  return data;
}
