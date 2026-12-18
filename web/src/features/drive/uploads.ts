import { create } from 'zustand';
import type { QueryClient } from '@tanstack/react-query';
import { apiErrorMessage } from '@/shared/api/errors';
import { quotaRefusal, refreshStorage } from '@/features/storage/api';
import type { DroppedTree } from '@/features/files/folderDrop';
import { driveApi, folderKey, refreshDrive, uploadToDrive } from './api';
import { toStart, type UploadStatus } from './drive';
import { folderOf, treeBytes, treeProblem } from './tree';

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

/** A file to put into a folder, shown in the panel as name: its path, for a file of a folder upload. */
export interface UploadEntry {
  parentId: string;
  file: File;
  name: string;
}

interface UploadState {
  rows: UploadRow[];
  add: (parentId: string, files: File[]) => void;
  /** Files each going into its own folder, as a folder upload's do. */
  addEntries: (entries: UploadEntry[]) => void;
  /** A row for something refused before any of it went up, such as a folder over the limits. */
  refuse: (name: string, error: string, quota: boolean) => void;
  /**
   * A dropped or chosen folder: its limits are checked here, its folders are
   * made in one request, and then each file goes up into its own folder.
   * parentDepth is the level of parentId, My files' root being 0. A drop
   * holding no folder is loose files, uploaded as they are.
   */
  uploadTree: (parentId: string, tree: DroppedTree, parentDepth: number) => Promise<void>;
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
          error: refused ?? apiErrorMessage(err, `Could not upload ${job.file.name}.`),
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
    add: (parentId, files) => get().addEntries(files.map((file) => ({ parentId, file, name: file.name }))),
    addEntries: (entries) => {
      const added = entries.map<UploadRow>(({ parentId, file, name }) => {
        const key = `u${++serial}`;
        running.set(key, { file, controller: new AbortController(), uploadId: null });
        return { key, name, parentId, status: 'waiting', progress: 0, error: '', quota: false };
      });
      set((s) => ({ rows: [...s.rows, ...added] }));
      pump();
    },
    refuse: (name, error, quota) => {
      const row: UploadRow = { key: `u${++serial}`, name, parentId: '', status: 'failed', progress: 0, error, quota };
      set((s) => ({ rows: [...s.rows, row] }));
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
    uploadTree: async (parentId, tree, parentDepth) => {
      if (tree.folders.length === 0) {
        get().addEntries(tree.files.map(({ file, path }) => ({ parentId, file, name: path })));
        return;
      }
      // Named in the panel by its top folder, as the server's refusal names it.
      const top = tree.folders[0].split('/')[0];
      const problem = treeProblem(tree, parentDepth);
      if (problem) {
        get().refuse(top, problem, false);
        return;
      }
      let made: Record<string, string>;
      try {
        made = (
          await driveApi.makeTree({ parentId, folders: tree.folders, fileCount: tree.files.length, totalBytes: treeBytes(tree) })
        ).data.folders;
      } catch (err) {
        const refused = quotaRefusal(err);
        get().refuse(top, refused ?? apiErrorMessage(err, `Could not upload ${top}.`), !!refused);
        if (refused && client) refreshStorage(client);
        return;
      }
      if (client) void refreshDrive(client);
      get().addEntries(
        tree.files.map(({ file, path }) => {
          const folder = folderOf(path);
          return { parentId: folder ? (made[folder] ?? parentId) : parentId, file, name: path };
        })
      );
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
