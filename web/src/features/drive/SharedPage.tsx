import { useEffect, useState } from 'react';
import { useSaveForLater } from '@/features/saved/useSaved';
import { useNavigate } from 'react-router-dom';
import { Users } from 'lucide-react';
import { useSharedWithMe, type DriveItem, type SharedItem } from './api';
import { useDriveSection } from './DriveShell';
import { useDriveDownload } from './FolderPage';
import { ItemRow, ListHeader, whenLabel } from './ItemRow';
import { DriveEmpty, ListSkeleton, LoadError, PageHeader } from './states';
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
  const { data, isError, refetch } = useSharedWithMe();
  const [sharing, setSharing] = useState<DriveItem | null>(null);
  const [sendingTo, setSendingTo] = useState<DriveItem | null>(null);
  const saveForLater = useSaveForLater();
  const items = data ?? [];

  // A folder opened from here is shown under Shared with me too.
  useEffect(() => setSection('shared'), [setSection]);

  const open = (item: SharedItem) => void navigate(item.kind === 'folder' ? `/drive/folder/${item.id}` : `/drive/f/${item.id}`);
  // A file downloads as itself, a folder as a zip.
  const { download, element: downloadWarning } = useDriveDownload();

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <PageHeader title="Shared with me" />
      <p className="shrink-0 border-b border-border px-4 py-2 text-caption text-muted-foreground lg:px-6">
        Files and folders other people shared with you or with a team you are on.
      </p>
      <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
        {isError ? (
          <LoadError message="Could not load what was shared with you." onRetry={() => void refetch()} />
        ) : !data ? (
          <ListSkeleton />
        ) : items.length === 0 ? (
          <DriveEmpty icon={<Users />} words={NOTHING_SHARED} />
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
                    onSaveForLater: item.kind === 'file' ? () => void saveForLater({ kind: 'file', itemId: item.id, label: item.name }) : undefined,
                  }}
                />
              );
            })}
          </div>
        )}
      </div>
      {sharing && <ShareDialog key={sharing.id} item={sharing} onClose={() => setSharing(null)} />}
      {sendingTo && <SendToDialog key={sendingTo.id} item={sendingTo} onClose={() => setSendingTo(null)} />}
      {downloadWarning}
    </div>
  );
}
