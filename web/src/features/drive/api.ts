import { useQuery, type QueryClient } from '@tanstack/react-query';
import { api, type MultipartUpload } from '@/shared/api/client';
import { putBlob, sendMissingParts, uploadLimits } from '@/features/files/useUpload';
import { humanSize } from '@/features/files/size';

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
  sharing: (id: string) => api.get<DriveSharing>(`/drive/items/${id}/sharing`),
  setSharing: (id: string, grants: GrantInput[], linkAccess: LinkAccess) =>
    api.put<DriveSharing>(`/drive/items/${id}/sharing`, { grants, linkAccess }),
  shared: () => api.get<{ items: SharedItem[] }>('/drive/shared'),
};

export const DRIVE_KEY = ['drive'] as const;
export const spacesKey = ['drive', 'spaces'] as const;
export const folderKey = (id: string) => ['drive', 'folder', id] as const;
export const itemKey = (id: string) => ['drive', 'item', id] as const;
export const trashKey = ['drive', 'trash'] as const;
export const sharedKey = ['drive', 'shared'] as const;
export const sharingKey = (id: string) => ['drive', 'sharing', id] as const;

export function useSpaces() {
  return useQuery({
    queryKey: spacesKey,
    queryFn: async () => (await driveApi.spaces()).data,
    staleTime: Infinity,
  });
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
  const { data } = await driveApi.completeUpload(up.uploadId);
  return data;
}
