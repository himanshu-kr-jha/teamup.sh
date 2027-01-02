import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent } from 'react';
import { useSaveForLater } from '@/features/saved/useSaved';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronLeft, Download, Eye, FolderInput, FolderPlus, Info, LayoutGrid, List, LoaderCircle, RotateCcw, RotateCcwClock, Trash, Upload, UserPlus, X } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { Sheet, SheetContent } from '@teamup/ui/sheet';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { DropNotice, DropOverlay } from '@/features/files/DropOverlay';
import { carriesFiles } from '@/features/files/fileDrop';
import { readDroppedTree, treeFromInput } from '@/features/files/folderDrop';
import { useFileDrop } from '@/features/files/useFileDrop';
import { refreshStorage } from '@/features/storage/api';
import { apiErrorMessage } from '@/shared/api/errors';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';
import { useRiskyDownload } from '@/features/files/RiskyDownload';
import { downloadDriveFile, downloadZip, driveApi, isNotFound, itemKey, refreshDrive, useFolder, useSpaces, type DriveItem } from './api';
import { useDriveSection, useUndoTrash, type FolderSection } from './DriveShell';
import { dropLabel, emptyText, originOf, rangeSelect } from './drive';
import { MoveDialog, NameDialog } from './dialogs';
import { SORTS, loadLayout, sortShort, loadSort, saveLayout, saveSort, sortItems, type DriveLayout, type DriveSort } from './find';
import { DetailsPanel } from './DetailsPanel';
import { ItemCard, ItemRow, ListHeader } from './ItemRow';
import { countLabel } from './look';
import { NewMenu, useDriveNew } from './NewMenu';
import { DriveEmpty, ListSkeleton, LoadError } from './states';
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
    <div className="mx-auto flex max-w-sm flex-col items-center gap-4 px-6 py-16 text-center">
      <p data-testid="drive-not-found" className="text-small text-muted-foreground">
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
  // The table or a grid of tiles, on a laptop (Drive board); a phone keeps its list.
  const [layout, setLayoutState] = useState<DriveLayout>(() => loadLayout(localStore()));
  const setLayout = (next: DriveLayout) => {
    setLayoutState(next);
    saveLayout(localStore(), next);
  };
  const grid = laptop && layout === 'grid';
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
  const saveForLater = useSaveForLater();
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
  const upload = useCallback(() => input.current?.click(), []);
  const uploadFolder = useCallback(() => folderInput.current?.click(), []);
  const newFolder = useCallback(() => setOpen({ kind: 'new', serial: Date.now() }), []);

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

  // New at the top of Drive's column adds here, while this folder is open and the person may add to it.
  const setNew = useDriveNew((s) => s.set);
  const newActions = useMemo(
    () => (canEdit && folderId ? { onNewFolder: newFolder, onUpload: upload, onUploadFolder: laptop ? uploadFolder : undefined } : null),
    [canEdit, folderId, laptop, newFolder, upload, uploadFolder]
  );
  useEffect(() => {
    setNew(newActions);
    return () => setNew(null);
  }, [newActions, setNew]);

  // The details panel: beside the table on a wide screen, remembered there; over it, from the right, on a narrower one.
  // Beside it only from 1440 px: at 1280 the app's and Drive's columns leave the table too little room for both.
  const wide = useMediaQuery('(min-width: 1440px)');
  const [detailsWide, setDetailsWide] = useDetailsOpen();
  const [detailsSheet, setDetailsSheet] = useState(false);
  const detailsShown = wide ? detailsWide : detailsSheet;
  const showDetails = (on: boolean) => (wide ? setDetailsWide(on) : setDetailsSheet(on));
  const detailsOf = (item: DriveItem) => {
    setSelected(new Set([item.id]));
    setAnchor(item.id);
    showDetails(true);
  };
  // What the panel shows: the one chosen, a count of several, or the open folder when none is.
  const detailsItem = chosen.length === 1 ? chosen[0] : chosen.length === 0 ? (folder ?? null) : null;
  const detailsPath = !view ? [] : chosen.length === 0 ? view.path.slice(0, -1) : view.path;
  // Everything in a team's or the organization's folder is open to all its members.
  const spaceTeam = spaceRoot ? spaces.data?.teams.find((t) => t.rootId === spaceRoot) : undefined;
  const everyone = spaceTeam ? `Everyone in ${spaceTeam.name}` : spaceRoot ? 'Everyone in the organization' : undefined;
  const allSelected = items.length > 0 && chosen.length === items.length;

  const missing = isNotFound(itemQuery.error) || isNotFound(folderQuery.error);
  const failed = !missing && (spaces.isError || folderQuery.isError || itemQuery.isError);
  const loading = !view && !failed && !missing && !alone;
  const title = folder?.name ?? (alone ? shownItem?.item.name : undefined) ?? (mode === 'root' ? 'My files' : ' ');
  const crumbs = view?.path ?? [];
  const parent = crumbs.length > 1 ? crumbs[crumbs.length - 2] : undefined;
  const crumbHref = (id: string) => (id === myFiles ? '/drive' : `/drive/folder/${id}`);

  const details = detailsShown && !missing && !failed && !alone && view && (
    <DetailsPanel
      item={detailsItem}
      count={chosen.length}
      path={detailsPath}
      everyone={everyone}
      onClose={() => showDetails(false)}
      onManage={detailsItem && !(detailsItem.id === folder?.id && isRoot) ? () => setSharing(detailsItem) : undefined}
      className={wide ? 'w-80 shrink-0 border-l border-border' : 'h-full'}
    />
  );

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1">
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

      <header className="flex min-h-16 shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-border px-2 py-2 sm:px-4 lg:px-6">
        {/* On a phone, Back to the folder above, and its name over the title. */}
        {parent && (
          <IconButton label={`Back to ${parent.name}`} asChild className="size-11 shrink-0 lg:hidden">
            <Link to={crumbHref(parent.id)}>
              <ChevronLeft aria-hidden="true" />
            </Link>
          </IconButton>
        )}
        <div className={cn('flex min-w-0 flex-1 items-center gap-2', !parent && 'pl-2 sm:pl-0')}>
          {crumbs.length > 1 && !missing ? (
            <nav aria-label="Folder path" className="min-w-0 flex-1">
              <ol className="flex min-w-0 flex-col lg:flex-row lg:flex-wrap lg:items-baseline lg:gap-x-2">
                {crumbs.map((crumb, i) => {
                  const last = i === crumbs.length - 1;
                  const isParent = i === crumbs.length - 2;
                  return last ? (
                    <li key={crumb.id} className="flex min-w-0 items-center gap-2">
                      <h1 aria-current="page" className="min-w-0 truncate text-section font-semibold" title={crumb.name}>
                        {crumb.name}
                      </h1>
                      {view && !canEdit && <ViewOnly />}
                    </li>
                  ) : (
                    <li key={crumb.id} className={cn('min-w-0 items-baseline gap-2', isParent ? 'flex' : 'hidden lg:flex')}>
                      <Link
                        to={crumbHref(crumb.id)}
                        className={cn(
                          'truncate rounded-sm text-caption text-muted-foreground hover:text-foreground hover:underline lg:max-w-[16rem] lg:text-section',
                          moveTarget === crumb.id && 'bg-primary-subtle text-foreground ring-2 ring-primary'
                        )}
                        title={crumb.name}
                        {...moveDrop(crumb.id)}
                      >
                        {crumb.name}
                      </Link>
                      <span aria-hidden="true" className="hidden text-section text-muted-foreground lg:inline">
                        /
                      </span>
                    </li>
                  );
                })}
              </ol>
            </nav>
          ) : (
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <h1 className="min-w-0 truncate text-section font-semibold" title={folder?.name}>
                {missing ? ' ' : title}
              </h1>
              {view && !canEdit && <ViewOnly />}
            </div>
          )}
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-1 sm:gap-2">
          {folder && !isRoot && canChange(folder.role) && (
            <Button variant="outline" onClick={() => setSharing(folder)} aria-label={`Share ${folder.name}`} className="max-sm:size-11 max-sm:px-0">
              <UserPlus aria-hidden="true" />
              <span className="hidden sm:inline">Share</span>
            </Button>
          )}
          {/* Share this folder, beside its name (Drive board): a folder inside a space, by somebody who may change it. */}
          {view && laptop && folder && crumbs.length > 1 && canEdit && (
            <Button variant="outline" size="sm" onClick={() => setSharing(folder)}>
              <UserPlus aria-hidden="true" />
              Share
            </Button>
          )}
          {view && laptop && (
            <div role="group" aria-label="View" className="flex items-center rounded-lg bg-muted p-0.5">
              <IconButton label="List" size="sm" variant={layout === 'list' ? 'secondary' : 'ghost'} aria-pressed={layout === 'list'} className={cn(layout === 'list' && 'bg-background shadow-raised')} onClick={() => setLayout('list')}>
                <List aria-hidden="true" />
              </IconButton>
              <IconButton label="Grid" size="sm" variant={layout === 'grid' ? 'secondary' : 'ghost'} aria-pressed={layout === 'grid'} className={cn(layout === 'grid' && 'bg-background shadow-raised')} onClick={() => setLayout('grid')}>
                <LayoutGrid aria-hidden="true" />
              </IconButton>
            </div>
          )}
          {view && !alone && laptop && (
            <IconButton
              label={detailsShown ? 'Hide details' : 'Show details'}
              variant={detailsShown ? 'secondary' : 'ghost'}
              aria-pressed={detailsShown}
              onClick={() => showDetails(!detailsShown)}
            >
              <Info aria-hidden="true" />
            </IconButton>
          )}
        </div>
        {origin && (
          <p data-testid="drive-origin" className="flex w-full min-w-0 items-center gap-1.5 px-2 text-caption text-muted-foreground sm:px-0">
            <RotateCcwClock className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="break-anywhere">{origin}</span>
          </p>
        )}
      </header>

      {chosen.length > 0 && (
        <div
          data-testid="selection-bar"
          className="flex min-h-12 shrink-0 flex-wrap items-center gap-1 border-b border-border bg-primary-subtle px-2 py-1 text-small text-primary-subtle-foreground sm:px-4 lg:px-6"
        >
          <IconButton label="Clear selection" size="sm" className="text-primary-subtle-foreground hover:bg-background/60" onClick={() => setSelected(new Set())}>
            <X aria-hidden="true" />
          </IconButton>
          <span className="mr-auto font-semibold">{chosen.length === 1 ? '1 selected' : `${chosen.length} selected`}</span>
          {/* On a phone the actions are their icons, so the bar stays one line; the words are still their names. */}
          <Button variant="ghost" size="sm" title="Download" className="max-sm:size-11 max-sm:px-0" onClick={() => void download(chosen)}>
            <Download aria-hidden="true" />
            <span className="sr-only sm:not-sr-only">Download</span>
          </Button>
          {mayTakeOut(chosen) && (
            <>
              <Button variant="ghost" size="sm" title="Move" className="max-sm:size-11 max-sm:px-0" onClick={() => setOpen({ kind: 'move', items: chosen })}>
                <FolderInput aria-hidden="true" />
                <span className="sr-only sm:not-sr-only">Move</span>
              </Button>
              <Button
                variant="ghost"
                size="sm"
                title="Move to trash"
                className="text-destructive hover:text-destructive max-sm:size-11 max-sm:px-0"
                onClick={() => void trash(chosen)}
              >
                <Trash aria-hidden="true" />
                <span className="sr-only sm:not-sr-only">Move to trash</span>
              </Button>
            </>
          )}
        </div>
      )}

      {/* Below a laptop the table's header is not shown: the sort and the count stand above the cards. */}
      {view && !missing && !failed && !alone && items.length > 0 && (
        <div className="flex min-h-11 shrink-0 items-center justify-between gap-2 px-4 lg:hidden">
          {/* The board's "Name ↑": the short words show, and the menu under them says each sort in full. */}
          <label className="relative -ml-2 flex h-11 items-center rounded-md px-2 text-small font-semibold text-muted-foreground focus-within:ring-2 focus-within:ring-ring hover:bg-accent hover:text-foreground">
            <span aria-hidden="true" data-testid="drive-sort-short">
              {sortShort(sort)}
            </span>
            <select
              value={sort}
              onChange={(e) => setSort(e.target.value as DriveSort)}
              aria-label="Sort by"
              className="absolute inset-0 cursor-pointer appearance-none opacity-0"
            >
              {SORTS.map((s) => (
                <option key={s.value} value={s.value}>
                  {s.label}
                </option>
              ))}
            </select>
          </label>
          <span className="text-caption text-muted-foreground">{countLabel(items.length)}</span>
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto">
        {missing ? (
          <NotFound />
        ) : failed ? (
          <LoadError message="Could not load this folder." onRetry={() => void (spaces.isError ? spaces.refetch() : folderQuery.refetch())} />
        ) : alone ? (
          <DriveEmpty
            words="This file was shared with you on its own."
            actions={
              <Button variant="outline" asChild>
                <Link to="/drive/shared">Go to Shared with me</Link>
              </Button>
            }
          />
        ) : loading ? (
          <ListSkeleton />
        ) : (
          <div
            data-testid="drive-zone"
            className="relative min-h-full pb-28 lg:pb-6"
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
              <DriveEmpty
                words={emptyText(emptyPlace, canEdit, teamRoot?.name ?? folder?.name)}
                actions={
                  isRoot && canEdit ? (
                    <>
                      <Button onClick={upload}>
                        <Upload aria-hidden="true" />
                        Upload
                      </Button>
                      <Button variant="outline" onClick={newFolder}>
                        <FolderPlus aria-hidden="true" />
                        New folder
                      </Button>
                    </>
                  ) : undefined
                }
              />
            ) : grid ? (
              <div role="list" aria-label={folder?.name ?? 'Files'} className="grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-3 p-4 lg:px-6">
                {items.map((item) => (
                  <ItemCard
                    key={item.id}
                    item={item}
                    selected={selected.has(item.id)}
                    onSelect={(e) => select(item, e)}
                    current={detailsShown && detailsItem?.id === item.id}
                    actions={{
                      onOpen: () => openThing(item),
                      onShare: canChange(item.role) ? () => setSharing(item) : undefined,
                      onRename: canChange(item.role) ? () => setOpen({ kind: 'rename', item }) : undefined,
                      onMove: mayTakeOut([item]) ? () => setOpen({ kind: 'move', items: [item] }) : undefined,
                      onDownload: () => void download([item]),
                      onSendTo: item.kind === 'file' ? () => setSendingTo(item) : undefined,
                      onSaveForLater: item.kind === 'file' ? () => void saveForLater({ kind: 'file', itemId: item.id, label: item.name }) : undefined,
                      onTrash: mayTakeOut([item]) ? () => void trash([item]) : undefined,
                      onDetails: () => detailsOf(item),
                    }}
                  />
                ))}
              </div>
            ) : (
              <div
                role="grid"
                aria-label={folder?.name ?? 'Files'}
                aria-multiselectable="true"
                data-details={wide && detailsShown ? '' : undefined}
                className="group/list lg:px-4"
              >
                <ListHeader
                  sort={sort}
                  onSort={setSort}
                  allSelected={allSelected}
                  someSelected={chosen.length > 0}
                  onSelectAll={() => setSelected(allSelected ? new Set() : new Set(items.map((i) => i.id)))}
                />
                {items.map((item) => (
                  <ItemRow
                    key={item.id}
                    item={item}
                    selected={selected.has(item.id)}
                    onSelect={(e) => select(item, e)}
                    current={detailsShown && detailsItem?.id === item.id}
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
                      onSaveForLater: item.kind === 'file' ? () => void saveForLater({ kind: 'file', itemId: item.id, label: item.name }) : undefined,
                      onTrash: mayTakeOut([item]) ? () => void trash([item]) : undefined,
                      onDetails: () => detailsOf(item),
                    }}
                  />
                ))}
              </div>
            )}
            {/* What the keyboard and mouse can do here, under the list on a laptop (Drive board). */}
            {laptop && !grid && items.length > 0 && (
              <p data-testid="drive-hint" className="px-6 py-3 text-caption text-muted-foreground">
                Right-click any row for the same menu as ⋯ · Space to preview{canEdit ? ' · Drag onto a folder or the path to move' : ''}
              </p>
            )}
          </div>
        )}
      </div>

      {canEdit && newActions && (
        <div className="absolute bottom-4 right-4 z-20 lg:hidden">
          <NewMenu fab actions={newActions} />
        </div>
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
      {wide && details}
      {!wide && (
        <Sheet open={detailsShown} onOpenChange={setDetailsSheet}>
          <SheetContent side="right" title="Details" hideTitle className="max-w-sm p-0 [&>div:last-child]:p-0">
            {details}
          </SheetContent>
        </Sheet>
      )}
    </div>
  );
}

/** The mark beside the name of a folder the person may only look in. */
function ViewOnly() {
  return (
    <span className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-full border border-border px-2 py-0.5 text-caption font-medium text-muted-foreground">
      <Eye className="size-3.5" aria-hidden="true" />
      View only
    </span>
  );
}

/** Where this browser remembers whether the details panel is open on a wide screen. */
const DETAILS_KEY = 'teamup.drive.details';

/** Whether the details panel is open beside the table, remembered in this browser; open at first. */
function useDetailsOpen(): [boolean, (on: boolean) => void] {
  const [on, setOn] = useState(() => localStore()?.getItem(DETAILS_KEY) !== 'closed');
  const set = useCallback((next: boolean) => {
    setOn(next);
    try {
      localStore()?.setItem(DETAILS_KEY, next ? 'open' : 'closed');
    } catch {
      // Remembered for this visit only.
    }
  }, []);
  return [on, set];
}

/** Keeps the storage figures honest after a change that frees space. */
export function useRefreshAll() {
  const client = useQueryClient();
  return useCallback(async () => {
    refreshStorage(client);
    await refreshDrive(client);
  }, [client]);
}
