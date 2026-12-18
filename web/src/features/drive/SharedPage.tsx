import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Loader2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { driveApi, sharedKey, type DriveItem, type SharedItem } from './api';
import { useDriveSection } from './DriveShell';
import { ListHeader, useDriveDownload } from './FolderPage';
import { ItemRow, whenLabel } from './ItemRow';
import { ShareDialog } from './ShareDialog';
import { SendToDialog } from './SendToDialog';
import { NOTHING_SHARED, canChange, roleLabel } from './sharing';

/**
 * Shared with me: what other people shared with the person, or with a team
 * they are on, newest first, with who shared it, when, and what they may do
 * with it. Something only inside a shared folder is found by opening the
 * folder, and something reached only through its link is not listed.
 */
export function SharedPage() {
  const navigate = useNavigate();
  const setSection = useDriveSection((s) => s.set);
  const { data, isError, refetch } = useQuery({
    queryKey: sharedKey,
    queryFn: async () => (await driveApi.shared()).data.items,
    refetchOnWindowFocus: true,
    retry: false,
  });
  const [sharing, setSharing] = useState<DriveItem | null>(null);
  const [sendingTo, setSendingTo] = useState<DriveItem | null>(null);
  const items = data ?? [];

  // A folder opened from here is shown under Shared with me too.
  useEffect(() => setSection('shared'), [setSection]);

  const open = (item: SharedItem) => void navigate(item.kind === 'folder' ? `/drive/folder/${item.id}` : `/drive/f/${item.id}`);
  // A file downloads as itself, a folder as a zip.
  const download = useDriveDownload();

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="shrink-0 border-b border-border px-4 py-3 lg:px-6">
        <h1 className="min-w-0 truncate text-xl font-semibold">Shared with me</h1>
        <p className="mt-1 text-xs text-muted-foreground">Files and folders other people shared with you or with a team you are on.</p>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
        {isError ? (
          <div className="flex flex-col items-center gap-3 px-4 py-16 text-center">
            <p className="text-sm text-muted-foreground">Could not load what was shared with you.</p>
            <Button variant="outline" onClick={() => void refetch()}>
              Try again
            </Button>
          </div>
        ) : !data ? (
          <div className="flex justify-center py-16">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" aria-label="Loading" />
          </div>
        ) : items.length === 0 ? (
          <p data-testid="drive-empty" className="px-4 py-16 text-center text-sm text-muted-foreground">
            {NOTHING_SHARED}
          </p>
        ) : (
          <div role="grid" aria-label="Shared with me" className="lg:px-4">
            <ListHeader second="Shared by" third="Shared" last="Your role" lastAlign="left" />
            {items.map((item) => {
              const role = roleLabel(item.role);
              const when = whenLabel(item.sharedAt);
              return (
                <ItemRow
                  key={item.id}
                  item={item}
                  cells={{
                    owner: item.sharedByName,
                    when,
                    last: role,
                    line: [item.sharedByName, role, when].filter(Boolean).join(' · '),
                  }}
                  actions={{
                    onOpen: () => open(item),
                    onShare: canChange(item.role) ? () => setSharing(item) : undefined,
                    onDownload: () => void download([item]),
                    onSendTo: item.kind === 'file' ? () => setSendingTo(item) : undefined,
                  }}
                />
              );
            })}
          </div>
        )}
      </div>
      {sharing && <ShareDialog key={sharing.id} item={sharing} onClose={() => setSharing(null)} />}
      {sendingTo && <SendToDialog key={sendingTo.id} item={sendingTo} onClose={() => setSendingTo(null)} />}
    </div>
  );
}
