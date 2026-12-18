import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Link } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, ChevronRight, Folder, Loader2, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { quotaRefusal, refreshStorage } from '@/features/storage/api';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { driveApi, refreshDrive, useFolder, useSpaces, type ConversationKind, type DriveFolder } from './api';

/** A file in a conversation that can be saved into Drive. */
export interface SaveSource {
  kind: ConversationKind;
  id: string;
}

/** How long "Saved to Drive" stays. */
const SAVED_MS = 8000;

/**
 * The way through the folders of Drive: the path back up, and each folder the
 * person can put things in as a button that goes into it.
 */
export function FolderSteps({ data, onGo, label }: { data: DriveFolder; onGo: (id: string) => void; label: string }) {
  return (
    <nav aria-label={label} className="flex min-w-0 flex-wrap items-center gap-1 text-sm">
      {data.path.map((crumb, i) => {
        const last = i === data.path.length - 1;
        return (
          <span key={crumb.id} className="flex min-w-0 items-center gap-1">
            {i > 0 && <ChevronRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />}
            {last ? (
              <span aria-current="page" className="break-anywhere font-medium">
                {crumb.name}
              </span>
            ) : (
              <button type="button" className="break-anywhere text-primary hover:underline" onClick={() => onGo(crumb.id)}>
                {crumb.name}
              </button>
            )}
          </span>
        );
      })}
    </nav>
  );
}

/**
 * Save to Drive: a copy of a file in a conversation, put into a folder the
 * person chooses, starting at My files. The copy is theirs and counts towards
 * their storage; the conversation's file stays as it is.
 */
export function SaveToDriveDialog({
  source,
  filename,
  onClose,
  onSaved,
}: {
  source: SaveSource;
  filename: string;
  onClose: () => void;
  onSaved: (folder: { id: string; name: string }) => void;
}) {
  const client = useQueryClient();
  const { data: spaces } = useSpaces();
  const [picked, setPicked] = useState<string | null>(null);
  const at = picked ?? spaces?.myFiles;
  const { data, isLoading, isError } = useFolder(at);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [refusal, setRefusal] = useState('');
  const folders = (data?.items ?? []).filter((i) => i.kind === 'folder' && i.role !== 'viewer');
  const canPut = !!data && data.role !== 'viewer';

  const save = async () => {
    if (!data) return;
    setBusy(true);
    setError('');
    setRefusal('');
    try {
      await driveApi.save(source, data.folder.id);
      void refreshDrive(client);
      refreshStorage(client);
      onSaved({ id: data.folder.id, name: data.folder.name });
    } catch (err) {
      const quota = quotaRefusal(err);
      if (quota) setRefusal(quota);
      else setError(apiErrorMessage(err, 'Could not save it to Drive.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">Save {filename} to Drive</DialogTitle>
          <DialogDescription>Choose a folder. The copy is yours and counts towards your storage.</DialogDescription>
        </DialogHeader>
        <div data-testid="folder-picker" className="min-w-0 space-y-2">
          {data && <FolderSteps data={data} onGo={setPicked} label="Folder to save to" />}
          <ul className="max-h-64 min-h-[6rem] divide-y divide-border overflow-y-auto rounded-md border border-border">
            {(isLoading || !at) && !isError && (
              <li className="flex items-center gap-2 px-3 py-3 text-sm text-muted-foreground">
                <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                Loading…
              </li>
            )}
            {isError && <li className="px-3 py-3 text-sm text-muted-foreground">Could not load this folder.</li>}
            {data && folders.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground">No folders in here.</li>}
            {folders.map((f) => (
              <li key={f.id}>
                <button
                  type="button"
                  onClick={() => setPicked(f.id)}
                  className="flex min-h-10 w-full min-w-0 items-center gap-2 px-3 py-2 text-left text-sm hover:bg-accent"
                >
                  <Folder className="h-4 w-4 shrink-0 fill-primary/15 text-primary" aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate">{f.name}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
        {refusal && <UploadRefusal text={refusal} />}
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={() => void save()} disabled={busy || !canPut}>
            {busy && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Save here
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** "Saved to Drive, in Plans." with Open, over the page for a few seconds. */
export function SavedToDriveToast({ folder, onDone }: { folder: { id: string; name: string }; onDone: () => void }) {
  const done = useRef(onDone);
  done.current = onDone;
  useEffect(() => {
    const timer = setTimeout(() => done.current(), SAVED_MS);
    return () => clearTimeout(timer);
  }, [folder]);
  return createPortal(
    <div
      role="status"
      data-testid="saved-to-drive"
      className="fixed bottom-[calc(var(--toast-bottom,0px)_+_1rem)] left-1/2 z-[110] flex w-max max-w-[calc(100vw-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-card px-4 py-2 text-sm text-card-foreground shadow-lg"
    >
      <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
      <span className="min-w-0 break-anywhere">Saved to Drive, in {folder.name}.</span>
      <Button variant="ghost" size="sm" className="h-8 shrink-0" asChild>
        <Link to={`/drive/folder/${folder.id}`} onClick={onDone}>
          Open
        </Link>
      </Button>
      <button
        type="button"
        aria-label="Dismiss"
        onClick={onDone}
        className="-mr-1 flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"
      >
        <X className="h-4 w-4" aria-hidden="true" />
      </button>
    </div>,
    document.body
  );
}

/**
 * Save to Drive for one file: the dialog while choosing, then the toast. A
 * menu calls `start`.
 */
export function useSaveToDrive(source: SaveSource | undefined, filename: string) {
  const [choosing, setChoosing] = useState(false);
  const [saved, setSaved] = useState<{ id: string; name: string } | null>(null);
  const element = (
    <>
      {choosing && source && (
        <SaveToDriveDialog
          source={source}
          filename={filename}
          onClose={() => setChoosing(false)}
          onSaved={(folder) => {
            setChoosing(false);
            setSaved(folder);
          }}
        />
      )}
      {saved && <SavedToDriveToast folder={saved} onDone={() => setSaved(null)} />}
    </>
  );
  return { start: () => setChoosing(true), element };
}
