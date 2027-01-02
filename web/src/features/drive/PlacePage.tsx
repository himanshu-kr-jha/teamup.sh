import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Clock, Star } from 'lucide-react';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { driveApi, refreshDrive, useRecent, useStarred, type DriveItem } from './api';
import { useDriveSection, useUndoTrash } from './DriveShell';
import { useDriveDownload } from './FolderPage';
import { ItemRow, ListHeader } from './ItemRow';
import { DriveEmpty, ListSkeleton, LoadError, PageHeader } from './states';
import { ShareDialog } from './ShareDialog';
import { SendToDialog } from './SendToDialog';
import { canChange } from './sharing';
import { FileViewer } from './viewers';
import { useStarToggle } from './stars';

const PLACES = {
  recent: {
    title: 'Recent',
    line: 'Files you opened or changed in the last 30 days, newest first.',
    empty: 'Files you open or change show here.',
    error: 'Could not load your recent files.',
    icon: <Clock />,
  },
  starred: {
    title: 'Starred',
    line: 'What you starred. Only you see your stars.',
    empty: 'Star a file or folder from its menu to find it here.',
    error: 'Could not load your starred files.',
    icon: <Star />,
  },
} as const;

/**
 * Recent and Starred, the boards' places under My files: each file or folder
 * with the folders it is in. A folder opens as the folder; a file opens here,
 * in its viewer.
 */
export function PlacePage({ which }: { which: keyof typeof PLACES }) {
  const place = PLACES[which];
  const navigate = useNavigate();
  const client = useQueryClient();
  const toast = useToast();
  const setSection = useDriveSection((s) => s.set);
  const { download, element: downloadWarning } = useDriveDownload();
  const showUndo = useUndoTrash((s) => s.show);
  const recent = useRecent();
  const starred = useStarred();
  const { data, isError, refetch } = which === 'recent' ? recent : starred;
  const items = useMemo(() => data ?? [], [data]);
  const files = useMemo(() => items.filter((i) => i.kind === 'file'), [items]);
  const [viewing, setViewing] = useState<string | null>(null);
  const [sharing, setSharing] = useState<DriveItem | null>(null);
  const [sendingTo, setSendingTo] = useState<DriveItem | null>(null);
  const toggleStar = useStarToggle();
  const shown = viewing ? items.find((i) => i.id === viewing) : undefined;

  useEffect(() => setSection(which), [setSection, which]);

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
      <PageHeader title={place.title} />
      <p className="shrink-0 border-b border-border px-4 py-2 text-caption text-muted-foreground lg:px-6">{place.line}</p>
      <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
        {isError ? (
          <LoadError message={place.error} onRetry={() => void refetch()} />
        ) : !data ? (
          <ListSkeleton />
        ) : items.length === 0 ? (
          <DriveEmpty icon={place.icon} words={place.empty} />
        ) : (
          <div role="grid" aria-label={place.title} className="lg:px-4">
            <ListHeader />
            {items.map((item) => {
              const editable = canChange(item.role);
              const takeOut = editable && item.path.length > 0;
              return (
                <ItemRow
                  key={item.id}
                  item={item}
                  path={item.path}
                  actions={{
                    onOpen: () => (item.kind === 'folder' ? void navigate(`/drive/folder/${item.id}`) : setViewing(item.id)),
                    onShare: editable ? () => setSharing(item) : undefined,
                    onStar: () => void toggleStar(item),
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
      {sharing && <ShareDialog key={sharing.id} item={sharing} onClose={() => setSharing(null)} />}
      {sendingTo && <SendToDialog key={sendingTo.id} item={sendingTo} onClose={() => setSendingTo(null)} />}
      {downloadWarning}
    </div>
  );
}
