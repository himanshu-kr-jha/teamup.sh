import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Link } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { BuildingComplex, CircleCheck, ChevronRight, Folder, HardDrive, LoaderCircle, Users, UsersRound, X } from 'lucide-react';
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
import { cn } from '@/shared/utils/cn';
import {
  driveApi,
  refreshDrive,
  useFolder,
  useSharedWithMe,
  useSpaces,
  type ConversationKind,
  type DriveFolder,
  type DriveItem,
} from './api';

/** A file in a conversation that can be saved into Drive. */
export interface SaveSource {
  kind: ConversationKind;
  id: string;
}

/**
 * A file that is not in a conversation, saved by something else: the mail
 * server's attachments say how, given the folder.
 */
export interface SaveAction {
  save: (folderId: string) => Promise<unknown>;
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

/** The place in a picker that lists what is shared with the person rather than a folder. */
const SHARED = 'shared';

interface Place {
  id: string;
  label: string;
  icon: typeof Folder;
}

/**
 * Where a Drive picker is: one of the places (My files, a team's folder, the
 * organization folder, or Shared with me) and the folder open in it, starting
 * at My files. `items` is what is in the open folder, or what is shared with
 * the person while Shared with me is listed.
 *
 * `organization` is the least the person needs there for it to be offered:
 * anybody may take a file from it, but only its editors may save into it.
 */
export function useDrivePicker({ organization }: { organization: 'viewer' | 'editor' }) {
  const { data: spaces } = useSpaces();
  const [place, setPlace] = useState<string | null>(null);
  const [picked, setPicked] = useState<string | null>(null);
  const here = place ?? spaces?.myFiles ?? null;
  const listingShared = here === SHARED && !picked;
  const at = picked ?? (here === SHARED ? undefined : (here ?? undefined));
  const folder = useFolder(at);
  const shared = useSharedWithMe(listingShared);
  const orgFolder = useFolder(organization === 'editor' ? spaces?.organization : undefined);
  const showOrganization = organization === 'viewer' || (!!orgFolder.data && orgFolder.data.role !== 'viewer');

  const places: Place[] = spaces
    ? [
        { id: spaces.myFiles, label: 'My files', icon: HardDrive },
        ...spaces.teams.map((t) => ({ id: t.rootId, label: t.name, icon: UsersRound })),
        ...(showOrganization ? [{ id: spaces.organization, label: 'Organization', icon: BuildingComplex }] : []),
        { id: SHARED, label: 'Shared with me', icon: Users },
      ]
    : [];
  const items: DriveItem[] | undefined = listingShared ? shared.data : folder.data?.items;
  return {
    places,
    here,
    /** The open folder; nothing while Shared with me is listed. */
    folder: listingShared ? undefined : folder.data,
    items,
    isLoading: listingShared ? shared.isLoading : folder.isLoading || !at,
    isError: listingShared ? shared.isError : folder.isError,
    listingShared,
    choosePlace: (id: string) => {
      setPlace(id);
      setPicked(null);
    },
    goTo: (id: string) => setPicked(id),
  };
}

/**
 * The places a Drive picker starts from: a row that scrolls sideways on a
 * phone and wraps on a wider screen.
 */
export function PickerPlaces({ places, here, onChoose }: { places: Place[]; here: string | null; onChoose: (id: string) => void }) {
  if (places.length === 0) return null;
  return (
    <div
      role="group"
      aria-label="Places in Drive"
      data-scroll-x
      className="-mx-1 flex min-w-0 gap-1 overflow-x-auto px-1 pb-1 sm:flex-wrap sm:overflow-visible"
    >
      {places.map((p) => {
        const current = p.id === here;
        return (
          <button
            key={p.id}
            type="button"
            aria-pressed={current}
            title={p.label}
            onClick={() => onChoose(p.id)}
            className={cn(
              'flex min-h-9 max-w-[12rem] shrink-0 items-center gap-1.5 rounded-md border px-2.5 py-1 text-sm transition-colors',
              current
                ? 'border-primary bg-primary text-primary-foreground'
                : 'border-border text-muted-foreground hover:bg-accent hover:text-accent-foreground'
            )}
          >
            <p.icon className="h-4 w-4 shrink-0" aria-hidden="true" />
            <span className="min-w-0 truncate">{p.label}</span>
          </button>
        );
      })}
    </div>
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
  heading,
  onClose,
  onSaved,
}: {
  source: SaveSource | SaveAction;
  filename: string;
  /** In place of "Save <filename> to Drive": for several files at once. */
  heading?: string;
  onClose: () => void;
  onSaved: (folder: { id: string; name: string }) => void;
}) {
  const client = useQueryClient();
  const picker = useDrivePicker({ organization: 'editor' });
  const { folder: data, isLoading, isError } = picker;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [refusal, setRefusal] = useState('');
  const folders = (picker.items ?? []).filter((i) => i.kind === 'folder' && i.role !== 'viewer');
  const canPut = !!data && data.role !== 'viewer';
  // The dialog opens on "Save here", the thing it is for, once the folder is
  // known; until then on the dialog itself rather than on Cancel.
  const saveButton = useRef<HTMLButtonElement>(null);
  const focusedSave = useRef(false);
  useEffect(() => {
    if (canPut && !focusedSave.current && saveButton.current) {
      focusedSave.current = true;
      saveButton.current.focus();
    }
  }, [canPut]);

  const save = async () => {
    if (!data) return;
    setBusy(true);
    setError('');
    setRefusal('');
    try {
      await ('save' in source ? source.save(data.folder.id) : driveApi.save(source, data.folder.id));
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
      <DialogContent
        className="max-w-md"
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          (e.currentTarget as HTMLElement | null)?.focus();
        }}
      >
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">{heading ?? `Save ${filename} to Drive`}</DialogTitle>
          <DialogDescription>Choose a folder. The copy is yours and counts towards your storage.</DialogDescription>
        </DialogHeader>
        <PickerPlaces places={picker.places} here={picker.here} onChoose={picker.choosePlace} />
        <div data-testid="folder-picker" className="min-w-0 space-y-2">
          {data && <FolderSteps data={data} onGo={picker.goTo} label="Folder to save to" />}
          {picker.listingShared && <p className="text-sm font-medium">Folders shared with you that you can edit</p>}
          <ul className="max-h-64 min-h-[6rem] divide-y divide-border overflow-y-auto rounded-md border border-border">
            {isLoading && !isError && (
              <li className="flex items-center gap-2 px-3 py-3 text-sm text-muted-foreground">
                <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
                Loading…
              </li>
            )}
            {isError && <li className="px-3 py-3 text-sm text-muted-foreground">Could not load this folder.</li>}
            {picker.items && !isLoading && folders.length === 0 && (
              <li className="px-3 py-3 text-sm text-muted-foreground">{picker.listingShared ? 'None yet.' : 'No folders in here.'}</li>
            )}
            {folders.map((f) => (
              <li key={f.id}>
                <button
                  type="button"
                  onClick={() => picker.goTo(f.id)}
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
          <Button ref={saveButton} onClick={() => void save()} disabled={busy || !canPut}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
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
      <CircleCheck className="h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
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
export function useSaveToDrive(source: SaveSource | SaveAction | undefined, filename: string, heading?: string) {
  const [choosing, setChoosing] = useState(false);
  const [saved, setSaved] = useState<{ id: string; name: string } | null>(null);
  const element = (
    <>
      {choosing && source && (
        <SaveToDriveDialog
          source={source}
          filename={filename}
          heading={heading}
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
