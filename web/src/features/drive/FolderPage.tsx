import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronRight, Download, FolderInput, FolderPlus, Loader2, RotateCcw, Trash2, Upload, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { DropNotice, DropOverlay } from '@/features/files/DropOverlay';
import { carriesFiles } from '@/features/files/fileDrop';
import { filesFrom } from '@/features/files/pasted';
import { useFileDrop } from '@/features/files/useFileDrop';
import { refreshStorage } from '@/features/storage/api';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { downloadDriveFile, driveApi, itemKey, refreshDrive, useFolder, useSpaces, type DriveItem } from './api';
import { useUndoTrash } from './DriveShell';
import { dropLabel, emptyText, rangeSelect } from './drive';
import { MoveDialog, NameDialog } from './dialogs';
import { ItemRow, ROW_GRID } from './ItemRow';
import { useUploads } from './uploads';
import { FileViewer } from './viewers';

type Open =
  | { kind: 'new'; serial: number }
  | { kind: 'rename'; item: DriveItem }
  | { kind: 'move'; items: DriveItem[] }
  | null;

/** The column names above a list, on a laptop. */
export function ListHeader({ last = 'Size', third = 'Modified' }: { last?: string; third?: string }) {
  return (
    <div
      aria-hidden="true"
      className={cn(ROW_GRID, 'hidden border-b border-border px-2 py-2 text-xs font-medium uppercase tracking-wide text-muted-foreground lg:grid')}
    >
      <span />
      <span>Name</span>
      <span>Owner</span>
      <span>{third}</span>
      <span className="text-right">{last}</span>
      <span />
    </div>
  );
}

/** A file in Drive opened where it is, over its folder, when it is in the trash. */
function TrashedNotice({ item, onClose }: { item: DriveItem; onClose: () => void }) {
  const client = useQueryClient();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const restore = async () => {
    setBusy(true);
    try {
      await driveApi.restore([item.id]);
      await refreshDrive(client);
      onClose();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not restore it.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">{item.name}</DialogTitle>
          <DialogDescription>This file is in the trash. Restore it to open it.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Not now
          </Button>
          <Button onClick={() => void restore()} disabled={busy}>
            {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" /> : <RotateCcw className="mr-2 h-4 w-4" aria-hidden="true" />}
            Restore
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * My files, a folder in it, or a file open over its folder: the path, the
 * list, uploading by button or by dropping files, and each item's actions.
 */
export function FolderPage({ mode }: { mode: 'root' | 'folder' | 'file' }) {
  const params = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const toast = useToast();
  const addUploads = useUploads((s) => s.add);
  const showUndo = useUndoTrash((s) => s.show);

  const spaces = useSpaces();
  const fileId = mode === 'file' ? params.id : undefined;
  // A file opened from its list already knows its folder; a link to it asks.
  const knownFolder = (location.state as { folderId?: string } | null)?.folderId;
  const itemQuery = useQuery({
    queryKey: itemKey(fileId ?? ''),
    queryFn: async () => (await driveApi.item(fileId!)).data,
    enabled: !!fileId && !knownFolder,
    retry: false,
  });
  const folderId =
    mode === 'root'
      ? spaces.data?.myFiles
      : mode === 'folder'
        ? params.id
        : (knownFolder ?? itemQuery.data?.item.parentId ?? undefined);
  const folderQuery = useFolder(folderId);
  const view = folderQuery.data;
  const items = useMemo(() => view?.items ?? [], [view]);
  const folder = view?.folder;
  const canEdit = !!view && view.role !== 'viewer';
  const isRoot = !!folder && folder.parentId === null;
  const here = isRoot || !folder ? '/drive' : `/drive/folder/${folder.id}`;
  const openItem = fileId ? (items.find((i) => i.id === fileId) ?? itemQuery.data?.item) : undefined;

  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [anchor, setAnchor] = useState<string | null>(null);
  const [open, setOpen] = useState<Open>(null);
  const [dropTarget, setDropTarget] = useState<string | null>(null);
  const input = useRef<HTMLInputElement>(null);

  // A selection belongs to the folder it was made in.
  useEffect(() => {
    setSelected(new Set());
    setAnchor(null);
  }, [folderId]);

  const drop = useFileDrop({
    enabled: canEdit,
    onFiles: (files) => folderId && addUploads(folderId, files),
  });
  const dropFolder = dropTarget ? items.find((i) => i.id === dropTarget) : undefined;

  const openThing = (item: DriveItem) => {
    if (item.kind === 'folder') void navigate(`/drive/folder/${item.id}`);
    else void navigate(`/drive/f/${item.id}`, { state: { folderId: item.parentId ?? folderId } });
  };
  const closeFile = useCallback(() => void navigate(here, { replace: false }), [navigate, here]);
  const goTo = useCallback(
    (id: string) => void navigate(`/drive/f/${id}`, { replace: true, state: { folderId } }),
    [navigate, folderId]
  );

  const trash = async (list: DriveItem[]) => {
    const ids = list.map((i) => i.id);
    try {
      await driveApi.trash(ids);
      setSelected(new Set());
      showUndo(ids);
      await refreshDrive(client);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not move that to the trash.'));
    }
  };

  const download = async (list: DriveItem[]) => {
    for (const item of list.filter((i) => i.kind === 'file')) {
      try {
        await downloadDriveFile(item);
      } catch (err) {
        toast.error(apiErrorMessage(err, `Could not download ${item.name}.`));
      }
    }
  };

  const select = (item: DriveItem, e: MouseEvent) => {
    const order = items.map((i) => i.id);
    setSelected((now) => {
      const next = new Set(now);
      if (e.shiftKey && anchor) {
        for (const id of rangeSelect(order, anchor, item.id)) next.add(id);
      } else if (next.has(item.id)) {
        next.delete(item.id);
      } else {
        next.add(item.id);
      }
      return next;
    });
    if (!e.shiftKey) setAnchor(item.id);
  };

  const chosen = items.filter((i) => selected.has(i.id));
  const upload = () => input.current?.click();
  const newFolder = () => setOpen({ kind: 'new', serial: Date.now() });

  const folderDrop = (item: DriveItem) => ({
    onDragEnter: (e: DragEvent) => {
      if (!canEdit || !carriesFiles(e.dataTransfer)) return;
      setDropTarget(item.kind === 'folder' && item.role !== 'viewer' ? item.id : null);
    },
    onDragOver: (e: DragEvent) => {
      if (!canEdit || !carriesFiles(e.dataTransfer) || item.kind !== 'folder') return;
      e.preventDefault();
      if (dropTarget !== item.id) setDropTarget(item.id);
    },
    onDragLeave: (e: DragEvent) => {
      if (item.kind !== 'folder') return;
      if (!e.currentTarget.contains(e.relatedTarget as Node | null) && dropTarget === item.id) setDropTarget(null);
    },
    onDrop: (e: DragEvent) => {
      if (item.kind !== 'folder' || !canEdit) return;
      setDropTarget(null);
      const files = filesFrom(e.dataTransfer);
      if (files.length === 0) return;
      // Taken here, so the list around it does not upload them a second time.
      e.preventDefault();
      addUploads(item.id, files);
    },
  });

  const failed = spaces.isError || folderQuery.isError;
  const missing = itemQuery.isError;
  const loading = !view && !failed && !missing;

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <input
        ref={input}
        type="file"
        multiple
        aria-label="Upload files"
        className="hidden"
        onChange={(e) => {
          const files = Array.from(e.target.files ?? []);
          e.target.value = '';
          if (files.length > 0 && folderId) addUploads(folderId, files);
        }}
      />

      <header className="shrink-0 space-y-1 border-b border-border px-4 py-3 lg:px-6">
        {view && view.path.length > 1 && (
          <nav aria-label="Folder path" className="flex min-w-0 flex-wrap items-center gap-1 text-sm text-muted-foreground">
            {view.path.map((crumb, i) => {
              const last = i === view.path.length - 1;
              return (
                <span key={crumb.id} className="flex min-w-0 items-center gap-1">
                  {i > 0 && <ChevronRight className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />}
                  {last ? (
                    <span aria-current="page" className="break-anywhere text-foreground">
                      {crumb.name}
                    </span>
                  ) : (
                    <Link to={i === 0 ? '/drive' : `/drive/folder/${crumb.id}`} className="break-anywhere hover:text-foreground hover:underline">
                      {crumb.name}
                    </Link>
                  )}
                </span>
              );
            })}
          </nav>
        )}
        <div className="flex min-w-0 items-center gap-2">
          <h1 className="min-w-0 flex-1 truncate text-xl font-semibold" title={folder?.name}>
            {folder?.name ?? (mode === 'root' ? 'My files' : ' ')}
          </h1>
          {canEdit && (
            <>
              <Button variant="outline" size="sm" onClick={newFolder} aria-label="New folder" className="h-9">
                <FolderPlus className="h-4 w-4 sm:mr-2" aria-hidden="true" />
                <span className="hidden sm:inline">New folder</span>
              </Button>
              <Button size="sm" onClick={upload} className="hidden h-9 lg:inline-flex">
                <Upload className="mr-2 h-4 w-4" aria-hidden="true" />
                Upload
              </Button>
            </>
          )}
        </div>
      </header>

      {chosen.length > 0 && (
        <div
          data-testid="selection-bar"
          className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border bg-primary/5 px-4 py-2 text-sm lg:px-6"
        >
          <span className="mr-auto font-medium">{chosen.length === 1 ? '1 selected' : `${chosen.length} selected`}</span>
          {chosen.some((i) => i.kind === 'file') && (
            <Button variant="ghost" size="sm" onClick={() => void download(chosen)}>
              <Download className="mr-1.5 h-4 w-4" aria-hidden="true" />
              Download
            </Button>
          )}
          {canEdit && (
            <>
              <Button variant="ghost" size="sm" onClick={() => setOpen({ kind: 'move', items: chosen })}>
                <FolderInput className="mr-1.5 h-4 w-4" aria-hidden="true" />
                Move
              </Button>
              <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => void trash(chosen)}>
                <Trash2 className="mr-1.5 h-4 w-4" aria-hidden="true" />
                Move to trash
              </Button>
            </>
          )}
          <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Clear selection" onClick={() => setSelected(new Set())}>
            <X className="h-4 w-4" aria-hidden="true" />
          </Button>
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto">
        {failed ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">Could not load this folder.</p>
            <Button variant="outline" onClick={() => void (spaces.isError ? spaces.refetch() : folderQuery.refetch())}>
              Try again
            </Button>
          </div>
        ) : missing ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">This file could not be found. It may have been deleted, or it is not shared with you.</p>
            <Button variant="outline" asChild>
              <Link to="/drive">Go to My files</Link>
            </Button>
          </div>
        ) : loading ? (
          <div className="flex justify-center py-16">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" aria-label="Loading" />
          </div>
        ) : (
          <div
            data-testid="drive-zone"
            className="relative min-h-full pb-24 lg:pb-6"
            {...drop.zoneProps}
            onDragEnter={(e) => {
              // Coming in anywhere but over a folder, the files are for the open folder.
              if (!(e.target as HTMLElement).closest?.('[data-kind="folder"]')) setDropTarget(null);
              drop.zoneProps.onDragEnter(e);
            }}
          >
            <DropOverlay show={drop.dragging} label={dropLabel(dropFolder?.name ?? folder?.name ?? '')} testId="drive-drop" />
            <DropNotice message={drop.message} className="px-4 pt-2 lg:px-6" />
            {items.length === 0 ? (
              <div data-testid="drive-empty" className="flex flex-col items-center gap-4 px-4 py-16 text-center">
                <p className="max-w-sm text-sm text-muted-foreground">{emptyText(isRoot ? 'myFiles' : 'folder', canEdit)}</p>
                {isRoot && canEdit && (
                  <div className="flex flex-wrap justify-center gap-2">
                    <Button onClick={upload}>
                      <Upload className="mr-2 h-4 w-4" aria-hidden="true" />
                      Upload
                    </Button>
                    <Button variant="outline" onClick={newFolder}>
                      <FolderPlus className="mr-2 h-4 w-4" aria-hidden="true" />
                      New folder
                    </Button>
                  </div>
                )}
              </div>
            ) : (
              <div role="grid" aria-label={folder?.name ?? 'Files'} aria-multiselectable="true" className="lg:px-4">
                <ListHeader />
                {items.map((item) => (
                  <ItemRow
                    key={item.id}
                    item={item}
                    selected={selected.has(item.id)}
                    onSelect={(e) => select(item, e)}
                    dropTarget={drop.dragging && dropTarget === item.id}
                    dropProps={folderDrop(item)}
                    actions={{
                      onOpen: () => openThing(item),
                      onRename: canEdit ? () => setOpen({ kind: 'rename', item }) : undefined,
                      onMove: canEdit ? () => setOpen({ kind: 'move', items: [item] }) : undefined,
                      onDownload: item.kind === 'file' ? () => void download([item]) : undefined,
                      onTrash: canEdit ? () => void trash([item]) : undefined,
                    }}
                  />
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      {canEdit && (
        <button
          type="button"
          data-testid="drive-upload-fab"
          aria-label="Upload"
          title="Upload"
          onClick={upload}
          className="absolute bottom-4 right-4 z-20 flex h-14 w-14 items-center justify-center rounded-full bg-primary text-primary-foreground shadow-lg transition-transform hover:scale-105 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 lg:hidden"
        >
          <Upload className="h-6 w-6" aria-hidden="true" />
        </button>
      )}

      {open?.kind === 'new' && folderId && (
        <NameDialog
          key={open.serial}
          open
          onOpenChange={(o) => !o && setOpen(null)}
          title="New folder"
          submitLabel="Create"
          initial=""
          onSave={async (name) => {
            await driveApi.newFolder(folderId, name);
            await refreshDrive(client);
          }}
        />
      )}
      {open?.kind === 'rename' && (
        <NameDialog
          key={open.item.id}
          open
          onOpenChange={(o) => !o && setOpen(null)}
          title={`Rename ${open.item.name}`}
          submitLabel="Rename"
          initial={open.item.name}
          onSave={async (name) => {
            await driveApi.rename(open.item.id, name);
            await refreshDrive(client);
          }}
        />
      )}
      {open?.kind === 'move' && view && (
        <MoveDialog
          open
          onOpenChange={(o) => !o && setOpen(null)}
          items={open.items}
          rootId={view.path[0]?.id ?? folderId ?? ''}
          onMoved={() => setSelected(new Set())}
        />
      )}

      {openItem && openItem.kind === 'file' && !openItem.trashedAt && (
        <FileViewer item={openItem} siblings={items} onClose={closeFile} onGo={goTo} />
      )}
      {openItem && openItem.trashedAt && <TrashedNotice item={openItem} onClose={closeFile} />}
    </div>
  );
}

/** Keeps the storage figures honest after a change that frees space. */
export function useRefreshAll() {
  const client = useQueryClient();
  return useCallback(async () => {
    refreshStorage(client);
    await refreshDrive(client);
  }, [client]);
}
