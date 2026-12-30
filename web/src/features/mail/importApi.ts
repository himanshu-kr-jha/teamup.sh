import { useQuery } from '@tanstack/react-query';
import { api } from '@/shared/api/client';
import type { ImportProblem, MailImport } from './importForm';

export const IMPORT_KEYS = {
  all: ['mail', 'imports'] as const,
  problems: (id: string) => ['mail', 'imports', id, 'problems'] as const,
};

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
  resume: async (id: string, password?: string): Promise<MailImport> =>
    (await api.post<MailImport>(`/mail/imports/${id}/resume`, password ? { password } : undefined)).data,
  catchUp: async (id: string): Promise<MailImport> => (await api.post<MailImport>(`/mail/imports/${id}/catch-up`)).data,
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
