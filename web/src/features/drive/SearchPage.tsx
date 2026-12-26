import { useMemo, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, Search } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { driveApi, refreshDrive, useDriveSearch, type DriveItem, type DriveSearchItem } from './api';
import { useUndoTrash } from './DriveShell';
import { MoveDialog, NameDialog } from './dialogs';
import { noMatchText } from './find';
import { ListHeader, useDriveDownload } from './FolderPage';
import { ItemRow } from './ItemRow';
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
      <header className="shrink-0 border-b border-border px-4 py-3 lg:px-6">
        <div className="flex min-w-0 items-center gap-2">
          <h1 className="min-w-0 flex-1 truncate text-xl font-semibold">Search results</h1>
          {isFetching && <LoaderCircle className="h-4 w-4 shrink-0 animate-spin text-muted-foreground" aria-label="Searching" />}
        </div>
        {words && (
          <p className="mt-1 truncate text-xs text-muted-foreground" title={words}>
            Names holding “{words}”, best match first
          </p>
        )}
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
        {!words ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <Search className="h-6 w-6 text-muted-foreground" aria-hidden="true" />
            <p className="max-w-sm text-sm text-muted-foreground">Type a name to find files and folders in Drive.</p>
          </div>
        ) : isError ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">Could not search Drive.</p>
            <Button variant="outline" onClick={() => void refetch()}>
              Try again
            </Button>
          </div>
        ) : !data ? (
          <div className="flex justify-center py-16">
            <LoaderCircle className="h-6 w-6 animate-spin text-muted-foreground" aria-label="Loading" />
          </div>
        ) : items.length === 0 ? (
          <div data-testid="drive-empty" className="px-4 py-16 text-center text-sm text-muted-foreground">
            {noMatchText(q)}
          </div>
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
