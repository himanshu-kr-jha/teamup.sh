import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { LoaderCircle, Trash } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { driveApi, trashKey, type DriveItem } from './api';
import { TRASH_DAYS, emptyText } from './drive';
import { ConfirmDialog } from './dialogs';
import { ListHeader, useRefreshAll } from './FolderPage';
import { ItemRow } from './ItemRow';

/**
 * What is in the trash: what the person put there and what is theirs, each
 * with the day it is deleted forever, Restore, and Delete forever; and Empty
 * trash for everything of their own.
 */
export function TrashPage() {
  const toast = useToast();
  const refresh = useRefreshAll();
  const { data, isError, refetch } = useQuery({
    queryKey: trashKey,
    queryFn: async () => (await driveApi.trashList()).data.items,
    refetchOnWindowFocus: true,
    retry: false,
  });
  const [forever, setForever] = useState<DriveItem | null>(null);
  const [emptying, setEmptying] = useState(false);
  const items = data ?? [];

  const restore = async (item: DriveItem) => {
    try {
      await driveApi.restore([item.id]);
      await refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, `Could not restore ${item.name}.`));
    }
  };

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="shrink-0 border-b border-border px-4 py-3 lg:px-6">
        <div className="flex min-w-0 items-center gap-2">
          <h1 className="min-w-0 flex-1 truncate text-xl font-semibold">Trash</h1>
          {items.length > 0 && (
            <Button variant="outline" size="sm" className="h-9 text-destructive hover:text-destructive" onClick={() => setEmptying(true)}>
              <Trash className="mr-2 h-4 w-4" aria-hidden="true" />
              Empty trash
            </Button>
          )}
        </div>
        <p className="mt-1 text-xs text-muted-foreground">Things in the trash are deleted forever after {TRASH_DAYS} days, and count towards your storage until then.</p>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        {isError ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">Could not load the trash.</p>
            <Button variant="outline" onClick={() => void refetch()}>
              Try again
            </Button>
          </div>
        ) : !data ? (
          <div className="flex justify-center py-16">
            <LoaderCircle className="h-6 w-6 animate-spin text-muted-foreground" aria-label="Loading" />
          </div>
        ) : items.length === 0 ? (
          <p data-testid="drive-empty" className="px-4 py-16 text-center text-sm text-muted-foreground">
            {emptyText('trash', true)}
          </p>
        ) : (
          <div role="grid" aria-label="Trash" className="lg:px-4">
            <ListHeader third="" last="Size" />
            {items.map((item) => (
              <ItemRow
                key={item.id}
                item={item}
                inTrash
                actions={{
                  onOpen: () => undefined,
                  onRestore: () => void restore(item),
                  onDeleteForever: item.role === 'owner' ? () => setForever(item) : undefined,
                }}
              />
            ))}
          </div>
        )}
      </div>

      {forever && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setForever(null)}
          title={`Delete ${forever.name} forever?`}
          body={forever.kind === 'folder' ? 'The folder and everything in it are deleted. This cannot be undone.' : 'It is deleted for good. This cannot be undone.'}
          confirmLabel="Delete forever"
          onConfirm={async () => {
            await driveApi.deleteForever([forever.id]);
            await refresh();
          }}
        />
      )}
      {emptying && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setEmptying(false)}
          title="Empty the trash?"
          body="Everything of yours in the trash is deleted forever. This cannot be undone."
          confirmLabel="Empty trash"
          onConfirm={async () => {
            await driveApi.emptyTrash();
            await refresh();
          }}
        />
      )}
    </div>
  );
}
