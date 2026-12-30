import { useQuery } from '@tanstack/react-query';
import { api } from '@/shared/api/client';
import type { ImportProblem, MailImport } from './importForm';
import type { ConnectionCheck, ImportConnection, ImportPerson, Provider } from './admin/importOrg';

export const IMPORT_KEYS = {
  all: ['mail', 'imports'] as const,
  problems: (id: string) => ['mail', 'imports', id, 'problems'] as const,
  connections: ['mail', 'import', 'connections'] as const,
  people: ['mail', 'import', 'people'] as const,
};

export interface BulkStart {
  connectionId: string;
  people: { userId: string; sourceAddress: string }[];
  options: { trash: boolean; markRead: boolean };
}

export interface StartImport {
  mailboxId: string;
  source: 'gmail_password' | 'imap';
  address: string;
  host?: string;
  port?: number;
  password: string;
  options: { trash: boolean; markRead: boolean };
  /** Sign in and count, and queue nothing. */
  dryRun?: boolean;
}

export const importApi = {
  list: async (): Promise<MailImport[]> => (await api.get<{ imports: MailImport[] }>('/mail/imports')).data.imports,
  /** Starts an import, or with dryRun answers its estimate alone. */
  start: async (body: StartImport): Promise<MailImport> => (await api.post<MailImport>('/mail/imports', body)).data,
  problems: async (id: string): Promise<ImportProblem[]> =>
    (await api.get<{ problems: ImportProblem[] }>(`/mail/imports/${id}/problems`)).data.problems,
  cancel: async (id: string): Promise<MailImport> => (await api.post<MailImport>(`/mail/imports/${id}/cancel`)).data,
  /** Resumes an import; connectionId names the connection a copy whose own was removed reads through now. */
  resume: async (id: string, password?: string, connectionId?: string): Promise<MailImport> => {
    const body = password ? { password } : connectionId ? { connectionId } : undefined;
    return (await api.post<MailImport>(`/mail/imports/${id}/resume`, body)).data;
  },
  catchUp: async (id: string): Promise<MailImport> => (await api.post<MailImport>(`/mail/imports/${id}/catch-up`)).data,
  /** The organization's connections (mail.manage), never their keys. */
  connections: async (): Promise<ImportConnection[]> =>
    (await api.get<{ connections: ImportConnection[] }>('/mail/import/connections')).data.connections,
  addConnection: async (body: { provider: Provider; label: string; key: unknown }): Promise<ImportConnection> =>
    (await api.post<ImportConnection>('/mail/import/connections', body)).data,
  testConnection: async (id: string, address: string): Promise<ConnectionCheck> =>
    (await api.post<ConnectionCheck>(`/mail/import/connections/${id}/test`, { address })).data,
  removeConnection: async (id: string): Promise<void> => {
    await api.delete(`/mail/import/connections/${id}`);
  },
  people: async (): Promise<ImportPerson[]> => (await api.get<{ people: ImportPerson[] }>('/mail/import/people')).data.people,
  bulk: async (body: BulkStart): Promise<MailImport[]> => (await api.post<{ imports: MailImport[] }>('/mail/imports/bulk', body)).data.imports,
};

/** The person's imports, newest first; asked again every few seconds while one is live. */
export function useImports(enabled: boolean) {
  return useQuery({
    queryKey: IMPORT_KEYS.all,
    queryFn: importApi.list,
    enabled,
    refetchInterval: (q) => (q.state.data?.some((i) => i.state === 'queued' || i.state === 'running') ? 3000 : 30000),
    retry: false,
  });
}
