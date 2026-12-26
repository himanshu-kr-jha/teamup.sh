import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowUpDown, ChevronRight, Download, Eye, FolderInput, FolderPlus, FolderUp, RotateCcwClock, LoaderCircle, RotateCcw, Trash, Upload, UserPlus, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { DropNotice, DropOverlay } from '@/features/files/DropOverlay';
import { carriesFiles } from '@/features/files/fileDrop';
import { readDroppedTree, treeFromInput } from '@/features/files/folderDrop';
import { useFileDrop } from '@/features/files/useFileDrop';
import { refreshStorage } from '@/features/storage/api';
import { apiErrorMessage } from '@/shared/api/errors';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { useRiskyDownload } from '@/features/files/RiskyDownload';
import { downloadDriveFile, downloadZip, driveApi, isNotFound, itemKey, refreshDrive, useFolder, useSpaces, type DriveItem } from './api';
import { useDriveSection, useUndoTrash, type FolderSection } from './DriveShell';
import { dropLabel, emptyText, originOf, rangeSelect } from './drive';
import { MoveDialog, NameDialog } from './dialogs';
import { SORTS, loadSort, saveSort, sortItems, type DriveSort } from './find';
import { ItemRow, ROW_GRID } from './ItemRow';
import { ShareDialog } from './ShareDialog';
import { SendToDialog } from './SendToDialog';
import { NOT_FOUND, canChange } from './sharing';
import { useUploads } from './uploads';
import { FileViewer } from './viewers';

/** What a row being dragged to another folder carries: the ids of what moves. */
const MOVE_TYPE = 'application/x-teamup-drive-items';

/** Whether a drag is Drive rows being moved, rather than files from the computer. */
const carriesRows = (data: DataTransfer | null | undefined) => Array.from(data?.types ?? []).includes(MOVE_TYPE);

/** This browser's storage, or null where it is blocked. */
function localStore(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/** The sort this browser remembers for every folder, and a way to change it. */
export function useDriveSort(): [DriveSort, (sort: DriveSort) => void] {
  const [sort, setSort] = useState<DriveSort>(() => loadSort(localStore()));
  const choose = useCallback((next: DriveSort) => {
    setSort(next);
    saveSort(localStore(), next);
  }, []);
  return [sort, choose];
}

/**
 * A file downloads as itself; a folder, or several things at once, as one zip.
 * A single program, script or document with macros downloads only after a
 * warning naming its owner; render `element` once where this is used.
 */
export function useDriveDownload() {
  const toast = useToast();
  const { guard, element } = useRiskyDownload();
  const download = useCallback(
    async (list: DriveItem[]) => {
      if (list.length === 0) return;
      const refused = (message: string) => toast.error(message);
      const fail = (err: unknown) =>
        toast.error(apiErrorMessage(err, list.length === 1 ? `Could not download ${list[0].name}.` : 'Could not download those.'));
      if (list.length === 1 && list[0].kind === 'file') {
        const file = list[0];
        guard(file.name, () => downloadDriveFile(file).catch(fail), file.role === 'owner' ? false : file.ownerName);
        return;
      }
      try {
        if (list.length === 1) await downloadZip({ folderId: list[0].id }, refused);
        else await downloadZip({ ids: list.map((i) => i.id) }, refused);
      } catch (err) {
        fail(err);
      }
    },
    [toast, guard]
  );
  return { download, element };
}

type Open =
  | { kind: 'new'; serial: number }
  | { kind: 'rename'; item: DriveItem }
  | { kind: 'move'; items: DriveItem[] }
  | null;

/** The column names above a list, on a laptop. */
export function ListHeader({
  second = 'Owner',
  third = 'Modified',
  last = 'Size',
  lastAlign = 'right',
}: {
  second?: string;
  third?: string;
  last?: string;
  lastAlign?: 'left' | 'right';
}) {
  return (
    <div
      aria-hidden="true"
      className={cn(ROW_GRID, 'hidden border-b border-border px-2 py-2 text-xs font-medium uppercase tracking-wide text-muted-foreground lg:grid')}
    >
      <span />
      <span>Name</span>
      <span>{second}</span>
      <span>{third}</span>
      <span className={lastAlign === 'right' ? 'text-right' : undefined}>{last}</span>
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
            {busy ? <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" /> : <RotateCcw className="mr-2 h-4 w-4" aria-hidden="true" />}
            Restore
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * What somebody sees at the address of something that is not there for them:
 * the same words whether it never existed or is not shared with them, and
 * nothing about it, not its name, what is in it or whose it is.
 */
export function NotFound() {
  return (
    <div className="flex flex-col items-center gap-4 px-4 py-16 text-center">
      <p data-testid="drive-not-found" className="max-w-sm text-sm text-muted-foreground">
        {NOT_FOUND}
      </p>
      <Button variant="outline" asChild>
        <Link to="/drive">Go to My files</Link>
      </Button>
    </div>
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
  const uploadTree = useUploads((s) => s.uploadTree);
  const showUndo = useUndoTrash((s) => s.show);
  const [sort, setSort] = useDriveSort();
  const { download, element: downloadWarning } = useDriveDownload();
  // Folder upload is for a laptop: phone browsers cannot choose a folder.
  const laptop = useMediaQuery('(min-width: 1024px)');
  const setSection = useDriveSection((s) => s.set);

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
  // A file shared on its own, in a folder the person may not open, opens by itself.
  const shownItem = itemQuery.data;
  const parentSeen = !!shownItem && shownItem.path.length > 0 && shownItem.path[shownItem.path.length - 1].id === shownItem.item.parentId;
  const alone = mode === 'file' && !knownFolder && !!shownItem && !parentSeen;
  const folderId =
    mode === 'root'
      ? spaces.data?.myFiles
      : mode === 'folder'
        ? params.id
        : (knownFolder ?? (parentSeen ? (shownItem?.item.parentId ?? undefined) : undefined));
  const folderQuery = useFolder(folderId);
  const view = folderQuery.data;
  const items = useMemo(() => sortItems(view?.items ?? [], sort), [view, sort]);
  // The level of the open folder below its space's root, which is 0.
  const depth = view ? Math.max(0, view.path.length - 1) : 0;
  const folder = view?.folder;
  const canEdit = !!view && canChange(view.role);
  const isRoot = !!folder && folder.parentId === null;
  // The top of a team's folder, or of the organization's, is a folder like any other, at its own address.
  const isMyFiles = !!folder && folder.id === spaces.data?.myFiles;
  const here = isMyFiles || !folder ? '/drive' : `/drive/folder/${folder.id}`;
  const teamRoot = isRoot ? spaces.data?.teams.find((t) => t.rootId === folder.id) : undefined;
  const orgRoot = isRoot && folder.id === spaces.data?.organization;
  const emptyPlace = teamRoot ? 'team' : orgRoot ? 'organization' : isMyFiles ? 'myFiles' : 'folder';
  // A folder handed over from a deleted team or from somebody who left says so.
  const origin = folder ? originOf(folder) : null;
  const openItem = fileId ? (items.find((i) => i.id === fileId) ?? itemQuery.data?.item) : undefined;

  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [anchor, setAnchor] = useState<string | null>(null);
  const [open, setOpen] = useState<Open>(null);
  const [sharing, setSharing] = useState<DriveItem | null>(null);
  const [sendingTo, setSendingTo] = useState<DriveItem | null>(null);
  const [dropTarget, setDropTarget] = useState<string | null>(null);
  // The rows being dragged to another folder, and the folder under them.
  const [moving, setMoving] = useState<string[] | null>(null);
  const [moveTarget, setMoveTarget] = useState<string | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);

  // A folder is shown under the space it is in: My files, a team's folder or
  // the organization's. Somebody else's folder is reached through Shared with
  // me, and is shown under it.
  const myFiles = spaces.data?.myFiles;
  const top = view?.path[0]?.id;
  const spaceRoot =
    top && spaces.data && (top === spaces.data.organization || spaces.data.teams.some((t) => t.rootId === top)) ? top : undefined;
  // Until the folder and the spaces are read, the section stays as it was.
  const section: FolderSection | undefined = alone
    ? 'shared'
    : !view || !myFiles
      ? mode === 'root'
        ? 'mine'
        : undefined
      : top === myFiles
        ? 'mine'
        : (spaceRoot ?? 'shared');
  useEffect(() => {
    if (section) setSection(section);
  }, [section, setSection]);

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

  /**
   * Takes what a drop carries into a folder: a dropped folder as its whole
   * tree, loose files as they are. Read before anything is waited on, since a
   * drop's contents go once its event is over.
   */
  const takeDrop = (data: DataTransfer, targetId: string, targetDepth: number) => {
    void readDroppedTree(data)
      .then((tree) => uploadTree(targetId, tree, targetDepth))
      .catch((err) => toast.error(apiErrorMessage(err, 'Could not read what was dropped.')));
  };

  const moveInto = async (ids: string[], parentId: string) => {
    const going = ids.filter((id) => id !== parentId);
    if (going.length === 0) return;
    try {
      await driveApi.move(going, parentId);
      setSelected((now) => new Set([...now].filter((id) => !going.includes(id))));
      await refreshDrive(client);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not move that.'));
    }
  };

  /** What picking up a row carries: every selected row when it is one of them, otherwise only it. */
  const movedWith = (item: DriveItem): DriveItem[] => (selected.has(item.id) ? items.filter((i) => selected.has(i.id)) : [item]);
  /** A row picked up, only offered when the caller may move all it carries. */
  const startMove = (item: DriveItem) => (e: DragEvent) => {
    const ids = movedWith(item).map((i) => i.id);
    e.dataTransfer.setData(MOVE_TYPE, JSON.stringify(ids));
    e.dataTransfer.effectAllowed = 'move';
    setMoving(ids);
  };
  const endMove = () => {
    setMoving(null);
    setMoveTarget(null);
  };
  const movedIds = (e: DragEvent): string[] => {
    try {
      const ids = JSON.parse(e.dataTransfer.getData(MOVE_TYPE)) as unknown;
      if (Array.isArray(ids) && ids.every((id) => typeof id === 'string')) return ids;
    } catch {
      // Read from the drag's start instead.
    }
    return moving ?? [];
  };

  /** A folder, or a folder of the path, that rows can be dropped on to move them there. */
  const moveDrop = (targetId: string) => ({
    onDragOver: (e: DragEvent) => {
      if (!canEdit || !carriesRows(e.dataTransfer) || moving?.includes(targetId)) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = 'move';
      if (moveTarget !== targetId) setMoveTarget(targetId);
    },
    onDragLeave: (e: DragEvent) => {
      if (!e.currentTarget.contains(e.relatedTarget as Node | null) && moveTarget === targetId) setMoveTarget(null);
    },
    onDrop: (e: DragEvent) => {
      if (!canEdit || !carriesRows(e.dataTransfer)) return;
      e.preventDefault();
      const ids = movedIds(e);
      endMove();
      void moveInto(ids, targetId);
    },
  });

  const openThing = (item: DriveItem) => {
    if (item.kind === 'folder') void navigate(`/drive/folder/${item.id}`);
    else void navigate(`/drive/f/${item.id}`, { state: { folderId: item.parentId ?? folderId } });
  };
  const closeFile = useCallback(() => void navigate(alone ? '/drive/shared' : here, { replace: false }), [navigate, here, alone]);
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
  // Taking things out of this folder changes it, so it needs the folder too.
  const mayTakeOut = (list: DriveItem[]) => canEdit && list.length > 0 && list.every((i) => canChange(i.role));
  const upload = () => input.current?.click();
  const uploadFolder = () => folderInput.current?.click();
  const newFolder = () => setOpen({ kind: 'new', serial: Date.now() });

  const folderDrop = (item: DriveItem) => {
    const takesRows = item.kind === 'folder' && canChange(item.role);
    const rows = takesRows ? moveDrop(item.id) : undefined;
    return {
      onDragEnter: (e: DragEvent) => {
        if (!canEdit || !carriesFiles(e.dataTransfer)) return;
        setDropTarget(takesRows ? item.id : null);
      },
      onDragOver: (e: DragEvent) => {
        if (carriesRows(e.dataTransfer)) return rows?.onDragOver(e);
        if (!canEdit || !carriesFiles(e.dataTransfer) || item.kind !== 'folder') return;
        e.preventDefault();
        if (dropTarget !== item.id) setDropTarget(item.id);
      },
      onDragLeave: (e: DragEvent) => {
        if (item.kind !== 'folder') return;
        rows?.onDragLeave(e);
        if (!e.currentTarget.contains(e.relatedTarget as Node | null) && dropTarget === item.id) setDropTarget(null);
      },
      onDrop: (e: DragEvent) => {
        if (carriesRows(e.dataTransfer)) return rows?.onDrop(e);
        if (item.kind !== 'folder' || !canEdit) return;
        setDropTarget(null);
        if (!carriesFiles(e.dataTransfer)) return;
        // Taken here, so the list around it does not upload them a second time.
        e.preventDefault();
        takeDrop(e.dataTransfer, item.id, depth + 1);
      },
    };
  };

  const missing = isNotFound(itemQuery.error) || isNotFound(folderQuery.error);
  const failed = !missing && (spaces.isError || folderQuery.isError || itemQuery.isError);
  const loading = !view && !failed && !missing && !alone;
  const title = folder?.name ?? (alone ? shownItem?.item.name : undefined) ?? (mode === 'root' ? 'My files' : ' ');

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      {canEdit && (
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
      )}
      {laptop && canEdit && (
        <input
          ref={folderInput}
          type="file"
          multiple
          aria-label="Upload a folder"
          className="hidden"
          // React passes these on as they are; they make the picker choose a folder.
          {...{ webkitdirectory: '', directory: '' }}
          onChange={(e) => {
            const tree = treeFromInput(e.target.files ?? []);
            e.target.value = '';
            if (tree.files.length > 0 && folderId) void uploadTree(folderId, tree, depth);
          }}
        />
      )}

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
                    <Link
                      to={crumb.id === myFiles ? '/drive' : `/drive/folder/${crumb.id}`}
                      className={cn(
                        'break-anywhere rounded-sm hover:text-foreground hover:underline',
                        moveTarget === crumb.id && 'bg-primary/15 text-foreground ring-2 ring-primary'
                      )}
                      {...moveDrop(crumb.id)}
                    >
                      {crumb.name}
                    </Link>
                  )}
                </span>
              );
            })}
          </nav>
        )}
        {/* The tools move under a name too long to sit beside them, rather than squeezing either to a few letters. */}
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <div className="flex min-w-0 max-w-full items-center gap-2">
            <h1 className="min-w-0 truncate text-xl font-semibold" title={folder?.name}>
              {missing ? ' ' : title}
            </h1>
            {view && !canEdit && (
              <span className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-full border border-border px-2 py-0.5 text-xs font-medium text-muted-foreground">
                <Eye className="h-3.5 w-3.5" aria-hidden="true" />
                View only
              </span>
            )}
          </div>
          <div className="ml-auto flex shrink-0 items-center gap-2">
            <div className="relative flex h-9 shrink-0 items-center">
              <ArrowUpDown className="pointer-events-none absolute left-2.5 h-4 w-4 text-muted-foreground" aria-hidden="true" />
              <select
                value={sort}
                onChange={(e) => setSort(e.target.value as DriveSort)}
                aria-label="Sort by"
                title="Sort by"
                className="h-9 w-full min-w-0 max-w-[9.5rem] cursor-pointer truncate rounded-md border border-input bg-background pl-8 pr-2 text-sm text-foreground hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring sm:max-w-none"
              >
                {SORTS.map((s) => (
                  <option key={s.value} value={s.value}>
                    {s.label}
                  </option>
                ))}
              </select>
            </div>
            {folder && !isRoot && canChange(folder.role) && (
              <Button variant="outline" size="sm" onClick={() => setSharing(folder)} aria-label={`Share ${folder.name}`} className="h-9 shrink-0">
                <UserPlus className="h-4 w-4 sm:mr-2" aria-hidden="true" />
                <span className="hidden sm:inline">Share</span>
              </Button>
            )}
            {canEdit && (
              <>
                <Button variant="outline" size="sm" onClick={newFolder} aria-label="New folder" className="h-9 shrink-0">
                  <FolderPlus className="h-4 w-4 sm:mr-2" aria-hidden="true" />
                  <span className="hidden sm:inline">New folder</span>
                </Button>
                {laptop && (
                  <Button variant="outline" size="sm" onClick={uploadFolder} className="h-9 shrink-0">
                    <FolderUp className="mr-2 h-4 w-4" aria-hidden="true" />
                    Upload folder
                  </Button>
                )}
                <Button size="sm" onClick={upload} className="hidden h-9 shrink-0 lg:inline-flex">
                  <Upload className="mr-2 h-4 w-4" aria-hidden="true" />
                  Upload
                </Button>
              </>
            )}
          </div>
        </div>
        {origin && (
          <p data-testid="drive-origin" className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
            <RotateCcwClock className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            <span className="break-anywhere">{origin}</span>
          </p>
        )}
      </header>

      {chosen.length > 0 && (
        <div
          data-testid="selection-bar"
          className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border bg-primary/5 px-4 py-2 text-sm lg:px-6"
        >
          <span className="mr-auto font-medium">{chosen.length === 1 ? '1 selected' : `${chosen.length} selected`}</span>
          {/* On a phone the actions are their icons, so the bar stays one line; the words are still their names. */}
          <Button variant="ghost" size="sm" title="Download" className="px-2.5 sm:px-3" onClick={() => void download(chosen)}>
            <Download className="h-4 w-4 sm:mr-1.5" aria-hidden="true" />
            <span className="sr-only sm:not-sr-only">Download</span>
          </Button>
          {mayTakeOut(chosen) && (
            <>
              <Button variant="ghost" size="sm" title="Move" className="px-2.5 sm:px-3" onClick={() => setOpen({ kind: 'move', items: chosen })}>
                <FolderInput className="h-4 w-4 sm:mr-1.5" aria-hidden="true" />
                <span className="sr-only sm:not-sr-only">Move</span>
              </Button>
              <Button
                variant="ghost"
                size="sm"
                title="Move to trash"
                className="px-2.5 text-destructive hover:text-destructive sm:px-3"
                onClick={() => void trash(chosen)}
              >
                <Trash className="h-4 w-4 sm:mr-1.5" aria-hidden="true" />
                <span className="sr-only sm:not-sr-only">Move to trash</span>
              </Button>
            </>
          )}
          <Button variant="ghost" size="icon" className="h-8 w-8" aria-label="Clear selection" onClick={() => setSelected(new Set())}>
            <X className="h-4 w-4" aria-hidden="true" />
          </Button>
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto">
        {missing ? (
          <NotFound />
        ) : failed ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">Could not load this folder.</p>
            <Button variant="outline" onClick={() => void (spaces.isError ? spaces.refetch() : folderQuery.refetch())}>
              Try again
            </Button>
          </div>
        ) : alone ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">This file was shared with you on its own.</p>
            <Button variant="outline" asChild>
              <Link to="/drive/shared">Go to Shared with me</Link>
            </Button>
          </div>
        ) : loading ? (
          <div className="flex justify-center py-16">
            <LoaderCircle className="h-6 w-6 animate-spin text-muted-foreground" aria-label="Loading" />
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
            onDrop={(e) => {
              // Files and folders from the computer go up here as a tree; the
              // drop zone is then told the drag is over.
              if (canEdit && folderId && !e.defaultPrevented && carriesFiles(e.dataTransfer)) {
                e.preventDefault();
                takeDrop(e.dataTransfer, folderId, depth);
              }
              drop.zoneProps.onDrop(e);
            }}
          >
            <DropOverlay show={drop.dragging} label={dropLabel(dropFolder?.name ?? folder?.name ?? '')} testId="drive-drop" />
            <DropNotice message={drop.message} className="px-4 pt-2 lg:px-6" />
            {items.length === 0 ? (
              <div data-testid="drive-empty" className="flex flex-col items-center gap-4 px-4 py-16 text-center">
                <p className="max-w-sm text-sm text-muted-foreground">{emptyText(emptyPlace, canEdit, teamRoot?.name ?? folder?.name)}</p>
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
                    dropTarget={(drop.dragging && dropTarget === item.id) || moveTarget === item.id}
                    dropProps={folderDrop(item)}
                    onDragStart={laptop && mayTakeOut(movedWith(item)) ? startMove(item) : undefined}
                    onDragEnd={endMove}
                    dragged={!!moving?.includes(item.id)}
                    actions={{
                      onOpen: () => openThing(item),
                      onShare: canChange(item.role) ? () => setSharing(item) : undefined,
                      onRename: canChange(item.role) ? () => setOpen({ kind: 'rename', item }) : undefined,
                      onMove: mayTakeOut([item]) ? () => setOpen({ kind: 'move', items: [item] }) : undefined,
                      onDownload: () => void download([item]),
                      onSendTo: item.kind === 'file' ? () => setSendingTo(item) : undefined,
                      onTrash: mayTakeOut([item]) ? () => void trash([item]) : undefined,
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

      {sharing && <ShareDialog key={sharing.id} item={sharing} onClose={() => setSharing(null)} />}
      {sendingTo && <SendToDialog key={sendingTo.id} item={sendingTo} onClose={() => setSendingTo(null)} />}
      {downloadWarning}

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
