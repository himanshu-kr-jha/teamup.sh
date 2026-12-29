import { api } from '@/shared/api/client';
import { formatBytes } from '@/features/storage/storage';

/** What POST /mail/exports and GET /mail/exports answer for a person's download of their own mail. */
export interface MailExport {
  id: string;
  kind: string;
  state: 'queued' | 'running' | 'ready' | 'failed' | 'deleted';
  stateReason?: string;
  folders?: string[];
  messages: number;
  size: number;
  createdAt: string;
  readyAt?: string;
  expiresAt?: string;
}

/** A folder that may be chosen, by path, with how many messages it holds. */
export interface ExportFolder {
  path: string;
  messages: number;
}

export const MAIL_EXPORT_KEYS = {
  list: ['mail', 'exports'] as const,
  folders: ['mail', 'exports', 'folders'] as const,
};

export const exportApi = {
  list: async (): Promise<MailExport[]> => (await api.get<{ exports: MailExport[] }>('/mail/exports')).data.exports,
  folders: async (): Promise<ExportFolder[]> => (await api.get<{ folders: ExportFolder[] }>('/mail/exports/folders')).data.folders,
  start: async (folders: string[]): Promise<MailExport> => (await api.post<MailExport>('/mail/exports', { folders })).data,
  remove: (id: string) => api.delete(`/mail/exports/${id}`),
  /** The short-lived link to the zip; asking for it is recorded as a press of Download. */
  link: async (id: string): Promise<string> => (await api.get<{ url: string }>(`/mail/exports/${id}/download`, { params: { as: 'link' } })).data.url,
};

/** True while the server is still making the download. */
export function exportBusy(e: Pick<MailExport, 'state'> | undefined): boolean {
  return e?.state === 'queued' || e?.state === 'running';
}

const dateFormat = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

function dateWords(iso: string | undefined): string {
  const d = iso ? new Date(iso) : null;
  return d && !Number.isNaN(d.getTime()) ? dateFormat.format(d) : '';
}

/** "6 messages", "1 message". */
export function messageCount(n: number): string {
  return n === 1 ? '1 message' : `${n} messages`;
}

/** The words the card says for a download in each state. */
export function exportStateLine(e: MailExport): string {
  switch (e.state) {
    case 'queued':
      return 'Waiting to start';
    case 'running':
      return 'Putting your mail together';
    case 'ready': {
      const until = dateWords(e.expiresAt);
      return `${formatBytes(e.size)}, ${messageCount(e.messages)}${until ? `. Deleted on ${until}` : ''}`;
    }
    case 'failed':
      return e.stateReason || 'Your mail could not be put together; try again.';
    default:
      return '';
  }
}

/** The title of the card's state: "Ready", "Waiting to start", "Could not be made". */
export function exportStateTitle(e: MailExport): string {
  switch (e.state) {
    case 'queued':
      return 'Waiting to start';
    case 'running':
      return 'Preparing';
    case 'ready':
      return 'Ready';
    case 'failed':
      return 'Could not be made';
    default:
      return '';
  }
}

/** Which of the chosen folders are sent: none chosen means every folder but Spam, so nothing is sent. */
export function foldersToSend(all: ExportFolder[], chosen: Set<string>, onlySome: boolean): string[] {
  if (!onlySome) return [];
  return all.map((f) => f.path).filter((p) => chosen.has(p));
}

/** Why "Prepare download" cannot be pressed with the folders chosen, or ''. */
export function exportProblem(onlySome: boolean, chosen: number): string {
  return onlySome && chosen === 0 ? 'Choose at least one folder.' : '';
}
