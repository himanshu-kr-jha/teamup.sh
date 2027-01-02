import { useMemo, useState } from 'react';
import { useSaveForLater } from '@/features/saved/useSaved';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, Search } from 'lucide-react';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { driveApi, refreshDrive, useDriveSearch, type DriveItem, type DriveSearchItem } from './api';
import { useUndoTrash } from './DriveShell';
import { MoveDialog, NameDialog } from './dialogs';
import { noMatchText } from './find';
import { useDriveDownload } from './FolderPage';
import { ItemRow, ListHeader } from './ItemRow';
import { DriveEmpty, ListSkeleton, LoadError, PageHeader } from './states';
import { EmptyState } from '@teamup/ui/empty-state';
import { ShareDialog } from './ShareDialog';
import { SendToDialog } from './SendToDialog';
import { canChange } from './sharing';
import { FileViewer } from './viewers';

type Open = { kind: 'rename'; item: DriveItem } | { kind: 'move'; item: DriveSearchItem } | null;

/**
 * What a search of Drive found, best match first: each file or folder with
 * the folders it sits in. A folder opens as the folder; a file opens here, in
 * its viewer.
 */
export function SearchPage() {
  const [params] = useSearchParams();
  const q = params.get('q') ?? '';
  const navigate = useNavigate();
  const client = useQueryClient();
  const toast = useToast();
  const { download, element: downloadWarning } = useDriveDownload();
  const showUndo = useUndoTrash((s) => s.show);
  const { data, isError, isFetching, refetch } = useDriveSearch(q);
  const items = useMemo(() => data ?? [], [data]);
  const files = useMemo(() => items.filter((i) => i.kind === 'file'), [items]);
  const [viewing, setViewing] = useState<string | null>(null);
  const [open, setOpen] = useState<Open>(null);
  const [sharing, setSharing] = useState<DriveItem | null>(null);
  const [sendingTo, setSendingTo] = useState<DriveItem | null>(null);
  const saveForLater = useSaveForLater();
  const shown = viewing ? items.find((i) => i.id === viewing) : undefined;
  const words = q.trim();

  const trash = async (item: DriveItem) => {
    try {
      await driveApi.trash([item.id]);
      showUndo([item.id]);
      await refreshDrive(client);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not move that to the trash.'));
    }
  };

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <PageHeader title="Search results">
        {isFetching && <LoaderCircle className="size-4 shrink-0 animate-spin text-muted-foreground" aria-label="Searching" />}
      </PageHeader>
      {words && (
        <p className="shrink-0 truncate border-b border-border px-4 py-2 text-caption text-muted-foreground lg:px-6" title={words}>
          Names holding “{words}”, best match first
        </p>
      )}
      <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
        {!words ? (
          <EmptyState icon={<Search />} title="Find files and folders">
            Type a name to find files and folders in Drive.
          </EmptyState>
        ) : isError ? (
          <LoadError message="Could not search Drive." onRetry={() => void refetch()} />
        ) : !data ? (
          <ListSkeleton />
        ) : items.length === 0 ? (
          <DriveEmpty icon={<Search />} words={noMatchText(q)} />
        ) : (
          <div role="grid" aria-label="Search results" className="lg:px-4">
            <ListHeader />
            {items.map((item) => {
              const editable = canChange(item.role);
              // Taking it out of its folder changes that folder too: never
              // offered for something shared alone, whose folder the caller
              // cannot see; the server decides for a folder they only view.
              const takeOut = editable && item.path.length > 0;
              return (
                <ItemRow
                  key={item.id}
                  item={item}
                  path={item.path}
                  actions={{
                    onOpen: () => (item.kind === 'folder' ? void navigate(`/drive/folder/${item.id}`) : setViewing(item.id)),
                    onShare: editable ? () => setSharing(item) : undefined,
                    onRename: editable ? () => setOpen({ kind: 'rename', item }) : undefined,
                    onMove: takeOut ? () => setOpen({ kind: 'move', item }) : undefined,
                    onDownload: () => void download([item]),
                    onSendTo: item.kind === 'file' ? () => setSendingTo(item) : undefined,
                    onSaveForLater: item.kind === 'file' ? () => void saveForLater({ kind: 'file', itemId: item.id, label: item.name }) : undefined,
                    onTrash: takeOut ? () => void trash(item) : undefined,
                  }}
                />
              );
            })}
          </div>
        )}
      </div>

      {shown && shown.kind === 'file' && (
        <FileViewer item={shown} siblings={files} onClose={() => setViewing(null)} onGo={(id) => setViewing(id)} />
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
      {open?.kind === 'move' && (
        <MoveDialog
          open
          onOpenChange={(o) => !o && setOpen(null)}
          items={[open.item]}
          rootId={open.item.path[0]?.id ?? open.item.parentId ?? ''}
          onMoved={() => setOpen(null)}
        />
      )}
      {sharing && <ShareDialog key={sharing.id} item={sharing} onClose={() => setSharing(null)} />}
      {sendingTo && <SendToDialog key={sendingTo.id} item={sendingTo} onClose={() => setSendingTo(null)} />}
      {downloadWarning}
    </div>
  );
}
