import { create } from 'zustand';
import type { QueryClient } from '@tanstack/react-query';
import { apiErrorMessage } from '@/shared/api/errors';
import { quotaRefusal, refreshStorage } from '@/features/storage/api';
import { driveApi, folderKey, uploadToDrive } from './api';
import { toStart, type UploadStatus } from './drive';

/** One file in the upload panel. */
export interface UploadRow {
  key: string;
  name: string;
  parentId: string;
  status: UploadStatus;
  progress: number;
  /** The server's words when it failed. */
  error: string;
  /** Whether that failure was the storage quota, which gets "See storage". */
  quota: boolean;
}

interface Running {
  file: File;
  controller: AbortController;
  uploadId: string | null;
}

interface UploadState {
  rows: UploadRow[];
  add: (parentId: string, files: File[]) => void;
  cancel: (key: string) => void;
  close: () => void;
}

// Kept outside React, so the panel and its uploads carry on while somebody
// moves between folders, and the Files are not copied into state.
const running = new Map<string, Running>();
let client: QueryClient | null = null;
let serial = 0;

/** The query client the uploads refresh folders and storage through. */
export function bindUploads(queryClient: QueryClient) {
  client = queryClient;
}

export const useUploads = create<UploadState>((set, get) => {
  const patch = (key: string, change: Partial<UploadRow>) =>
    set((s) => ({ rows: s.rows.map((r) => (r.key === key ? { ...r, ...change } : r)) }));

  const run = async (row: UploadRow) => {
    const job = running.get(row.key);
    if (!job) return;
    patch(row.key, { status: 'uploading', progress: 0 });
    try {
      await uploadToDrive(row.parentId, job.file, {
        signal: job.controller.signal,
        onProgress: (progress) => patch(row.key, { progress }),
        onAsked: (id) => {
          job.uploadId = id;
        },
      });
      patch(row.key, { status: 'done', progress: 100 });
      if (client) {
        void client.invalidateQueries({ queryKey: folderKey(row.parentId) });
        refreshStorage(client);
      }
    } catch (err) {
      if (job.controller.signal.aborted) {
        patch(row.key, { status: 'cancelled' });
        // Thrown away on the server too, so its bytes do not wait for the sweep.
        if (job.uploadId) void driveApi.discardUpload(job.uploadId).catch(() => undefined);
      } else {
        const refused = quotaRefusal(err);
        patch(row.key, {
          status: 'failed',
          error: refused ?? apiErrorMessage(err, `Could not upload ${row.name}.`),
          quota: !!refused,
        });
        if (refused && client) refreshStorage(client);
      }
    } finally {
      running.delete(row.key);
      pump();
    }
  };

  const pump = () => {
    const rows = get().rows;
    for (const i of toStart(rows.map((r) => r.status))) {
      void run(rows[i]);
    }
  };

  return {
    rows: [],
    add: (parentId, files) => {
      const added = files.map<UploadRow>((file) => {
        const key = `u${++serial}`;
        running.set(key, { file, controller: new AbortController(), uploadId: null });
        return { key, name: file.name, parentId, status: 'waiting', progress: 0, error: '', quota: false };
      });
      set((s) => ({ rows: [...s.rows, ...added] }));
      pump();
    },
    cancel: (key) => {
      const row = get().rows.find((r) => r.key === key);
      if (!row) return;
      if (row.status === 'waiting') {
        running.delete(key);
        patch(key, { status: 'cancelled' });
        pump();
      } else if (row.status === 'uploading') {
        running.get(key)?.controller.abort();
        // Said at once; the request it stops may take a moment to let go.
        patch(key, { status: 'cancelled' });
      }
    },
    close: () => {
      // Whatever is still going is stopped: closing the panel is letting go of it.
      for (const r of get().rows) {
        if (r.status === 'uploading') running.get(r.key)?.controller.abort();
      }
      running.clear();
      set({ rows: [] });
    },
  };
});
