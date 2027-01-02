import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Trash } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { driveApi, trashKey, type DriveItem } from './api';
import { TRASH_DAYS, emptyText } from './drive';
import { ConfirmDialog } from './dialogs';
import { useRefreshAll } from './FolderPage';
import { ItemRow, ListHeader } from './ItemRow';
import { DriveEmpty, ListSkeleton, LoadError, PageHeader } from './states';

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
      <PageHeader title="Trash">
        {items.length > 0 && (
          <Button variant="outline" className="text-destructive hover:text-destructive" onClick={() => setEmptying(true)}>
            <Trash aria-hidden="true" />
            Empty trash
          </Button>
        )}
      </PageHeader>
      <p className="shrink-0 border-b border-border px-4 py-2 text-caption text-muted-foreground lg:px-6">
        Things in the trash are deleted forever after {TRASH_DAYS} days, and count towards your storage until then.
      </p>
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        {isError ? (
          <LoadError message="Could not load the trash." onRetry={() => void refetch()} />
        ) : !data ? (
          <ListSkeleton />
        ) : items.length === 0 ? (
          <DriveEmpty icon={<Trash />} words={emptyText('trash', true)} />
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
