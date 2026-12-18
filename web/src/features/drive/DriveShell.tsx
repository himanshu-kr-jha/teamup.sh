import { useEffect } from 'react';
import { Link, Outlet, useLocation } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { HardDrive, Trash2, Users } from 'lucide-react';
import { create } from 'zustand';
import { Button } from '@/shared/components/ui/button';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { useStorageMe } from '@/features/storage/api';
import { usageLine } from '@/features/storage/storage';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { driveApi, driveLink, refreshDrive } from './api';
import { UNDO_MS } from './drive';
import { UploadPanel } from './UploadPanel';
import { bindUploads } from './uploads';

// Drive's files are opened through Drive, by item id, never by storage key.
const driveFileLinks: FileLinks = (file, inline) => driveLink(file.objectKey, inline);

interface UndoState {
  ids: string[];
  serial: number;
  show: (ids: string[]) => void;
  clear: () => void;
}

/** What was last moved to the trash, while it can still be taken back. */
export const useUndoTrash = create<UndoState>((set) => ({
  ids: [],
  serial: 0,
  show: (ids) => set((s) => ({ ids, serial: s.serial + 1 })),
  clear: () => set({ ids: [] }),
}));

/** "Moved to trash." with Undo, for ten seconds. */
function UndoToast() {
  const { ids, serial, clear } = useUndoTrash();
  const client = useQueryClient();
  const toast = useToast();

  useEffect(() => {
    if (ids.length === 0) return;
    const timer = setTimeout(clear, UNDO_MS);
    return () => clearTimeout(timer);
  }, [ids, serial, clear]);

  if (ids.length === 0) return null;
  const undo = async () => {
    clear();
    try {
      await driveApi.restore(ids);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not take that back. It is in the trash.'));
    }
    void refreshDrive(client);
  };
  return (
    <div
      role="status"
      className="absolute bottom-20 left-1/2 z-30 flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-card px-4 py-2 text-sm shadow-lg lg:bottom-6"
    >
      <Trash2 className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span>Moved to trash.</span>
      <Button variant="ghost" size="sm" className="h-8" onClick={() => void undo()}>
        Undo
      </Button>
    </div>
  );
}

type Section = 'mine' | 'shared' | 'trash';

interface SectionState {
  /** Which section a folder or file belongs to: your own, or somebody else's shared with you. */
  section: 'mine' | 'shared';
  set: (section: 'mine' | 'shared') => void;
}

/** Set by the folder page, so somebody else's folder is shown under Shared with me. */
export const useDriveSection = create<SectionState>((set) => ({
  section: 'mine',
  set: (section) => set({ section }),
}));

const SECTIONS: { key: Section; to: string; label: string; icon: typeof HardDrive }[] = [
  { key: 'mine', to: '/drive', label: 'My files', icon: HardDrive },
  { key: 'shared', to: '/drive/shared', label: 'Shared with me', icon: Users },
  { key: 'trash', to: '/drive/trash', label: 'Trash', icon: Trash2 },
];

/**
 * Drive: the sections down the left on a laptop, as a picker along the top on
 * a phone, with the storage line at the foot; the open place beside them; and
 * the upload panel, which stays while somebody moves between folders.
 */
export function DriveShell() {
  const client = useQueryClient();
  const { pathname } = useLocation();
  const { data: me } = useStorageMe();
  useEffect(() => bindUploads(client), [client]);

  const folderSection = useDriveSection((s) => s.section);
  const here: Section = pathname.startsWith('/drive/trash')
    ? 'trash'
    : pathname.startsWith('/drive/shared')
      ? 'shared'
      : folderSection;

  return (
    <FileLinksContext.Provider value={driveFileLinks}>
      <div className="relative flex h-full min-w-0 flex-col lg:flex-row">
        <aside className="shrink-0 border-b border-border bg-card lg:flex lg:w-56 lg:flex-col lg:border-b-0 lg:border-r">
          <nav aria-label="Drive sections" className="flex gap-1 p-2 lg:flex-col">
            {SECTIONS.map((s) => {
              const current = s.key === here;
              return (
                <Link
                  key={s.to}
                  to={s.to}
                  aria-current={current ? 'page' : undefined}
                  className={cn(
                    'flex min-h-10 min-w-0 flex-1 items-center justify-center gap-2 rounded-md px-2 py-2 text-center text-sm font-medium leading-tight transition-colors sm:px-3 lg:flex-none lg:justify-start lg:text-left',
                    current ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
                  )}
                >
                  <s.icon className="hidden h-4 w-4 shrink-0 sm:block" aria-hidden="true" />
                  {s.label}
                </Link>
              );
            })}
          </nav>
          <p data-testid="drive-storage" className="mt-auto hidden border-t border-border p-4 text-xs text-muted-foreground lg:block">
            {me ? usageLine(me.usedBytes, me.quotaBytes) : ' '}
          </p>
        </aside>
        <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
          <Outlet />
        </div>
        <UndoToast />
        <UploadPanel />
      </div>
    </FileLinksContext.Provider>
  );
}
