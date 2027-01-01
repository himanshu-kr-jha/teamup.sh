import { useCallback, useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowUpDown, Download, Ellipsis, Eye, HardDrive, Hash, MessageSquare, SquareCheckBig, Trash, Video } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { apiErrorMessage } from '@/shared/api/errors';
import { callsApi } from '@/shared/api/client';
import { useToast } from '@teamup/ui/use-toast';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { cn } from '@/shared/utils/cn';
import { RemoveFileDialog } from '@/features/files/AttachmentChip';
import { downloadAttachment } from '@/features/files/download';
import { useRiskyDownload } from '@/features/files/RiskyDownload';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { formatBytes } from '@/features/storage/storage';
import { quotaRefusal, refreshStorage, storageApi } from '@/features/storage/api';
import {
  conversationsKey,
  driveApi,
  refreshDrive,
  useSpaces,
  type ConversationFile,
  type ConversationKind,
  type ConversationSort,
  type DriveItem,
} from './api';
import { useDriveSection } from './DriveShell';
import { ActionSheet, KindTile, whenLabel, type MenuEntry } from './ItemRow';
import { DriveEmpty, ListSkeleton, LoadError, PageHeader } from './states';
import { SavedToDriveToast } from './SaveToDrive';
import { FileViewer } from './viewers';

export const CONVERSATIONS_EMPTY =
  'Files you send in chats, task comments and meetings show here. They count towards your storage.';
export const NO_LONGER_IN = 'You are no longer in this conversation';

/** Where a file was sent, as an address in the app. */
export function sourceHref(f: ConversationFile): string | null {
  switch (f.kind) {
    case 'chat':
      return f.channelId ? `/chat/${f.channelId}${f.messageId ? `?message=${f.messageId}` : ''}` : null;
    case 'tasks':
      return f.taskId ? `/tasks/${f.taskId}` : null;
    case 'meetings':
      return f.callId ? `/calls/${f.callId}` : null;
  }
}

const KIND_ICON: Record<ConversationKind, typeof Hash> = { chat: MessageSquare, tasks: SquareCheckBig, meetings: Video };
const KIND_WORD: Record<ConversationKind, string> = { chat: 'Chat', tasks: 'Task', meetings: 'Meeting' };

/** The same columns for the header and every row: icon, name and where, sent, size, menu. */
const GRID = 'grid grid-cols-[2.75rem_minmax(0,1fr)_2.75rem] items-center gap-x-2 lg:grid-cols-[2rem_minmax(0,1fr)_8.5rem_6rem_2.5rem] lg:gap-x-3';

/** A sent file as the viewers take a Drive file. */
function asItem(f: ConversationFile): DriveItem {
  return {
    id: f.id,
    kind: 'file',
    name: f.name,
    parentId: null,
    sizeBytes: f.sizeBytes,
    contentType: f.contentType,
    ownerName: 'You',
    updatedAt: f.sentAt,
    updatedByName: '',
    // Your own file: a program's warning before it downloads names nobody to trust.
    role: 'owner',
    shared: false,
    linkAccess: 'none',
    trashedAt: null,
    trashedByName: '',
    deletesOn: null,
    handedOverFromTeam: null,
    handedOverFrom: null,
    scan: f.scan ?? null,
  };
}

/**
 * Shared in conversations: the files the person sent in chats, task comments
 * and meetings, which count towards their storage, newest or largest first.
 * They belong to their conversations, so there is no renaming, moving or
 * trash here; the sender can preview, download, save a copy to My files, go
 * to where it was sent, or take it out of the conversation.
 */
export function ConversationsPage() {
  const client = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const setSection = useDriveSection((s) => s.set);
  const { data: spaces } = useSpaces();
  const [sort, setSort] = useState<ConversationSort>('date');
  const { data, isError, refetch } = useQuery({
    queryKey: conversationsKey(sort),
    queryFn: async () => (await driveApi.conversations(sort)).data.items,
    placeholderData: (previous) => previous,
    refetchOnWindowFocus: true,
    retry: false,
  });
  const items = useMemo(() => data ?? [], [data]);
  const [viewing, setViewing] = useState<ConversationFile | null>(null);
  // A picture opened here steps through the list's other pictures, in its sort order.
  const listed = useMemo(() => items.map(asItem), [items]);
  const [removing, setRemoving] = useState<ConversationFile | null>(null);
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState<{ id: string; name: string } | null>(null);

  // This is not a folder of somebody else's: no other section is current.
  useEffect(() => setSection('mine'), [setSection]);

  // A sent file is opened through Drive's link for it, which works for its
  // sender even after they have left the conversation.
  const kinds = useMemo(() => new Map(items.map((f) => [f.id, f.kind])), [items]);
  const links = useCallback<FileLinks>(
    async (file, inline) => {
      const kind = kinds.get(file.objectKey);
      if (!kind) throw new Error('That file is no longer here.');
      return (await driveApi.conversationLink(kind, file.objectKey, inline)).data.url;
    },
    [kinds]
  );

  // These are the person's own files, but a program still asks first.
  const risky = useRiskyDownload();
  const download = (f: ConversationFile) =>
    risky.guard(
      f.name,
      () => downloadAttachment(f.id, f.name, links).catch((err) => toast.error(apiErrorMessage(err, 'Could not download that file.'))),
      false,
      f.scan ?? null
    );

  const saveToMyFiles = async (f: ConversationFile) => {
    if (!spaces) return;
    try {
      await driveApi.save({ kind: f.kind, id: f.id }, spaces.myFiles);
      void refreshDrive(client);
      refreshStorage(client);
      setSaved({ id: spaces.myFiles, name: 'My files' });
    } catch (err) {
      toast.error(quotaRefusal(err) ?? apiErrorMessage(err, `Could not save ${f.name} to My files.`));
    }
  };

  const remove = async () => {
    if (!removing) return;
    setBusy(true);
    try {
      if (removing.kind === 'meetings' && removing.callId) await callsApi.removeChatFile(removing.callId, removing.id);
      else await storageApi.removeFile(removing.id);
      // Out of the list at once, then read again with the storage figures.
      for (const s of ['date', 'size'] as const) {
        client.setQueryData<ConversationFile[]>(conversationsKey(s), (old) => old?.filter((f) => f.id !== removing.id));
      }
      setRemoving(null);
      void refreshDrive(client);
      refreshStorage(client);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove that file.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <FileLinksContext.Provider value={links}>
      <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
        <PageHeader title="Shared in conversations">
          {/* A native select, so a phone shows its own picker. */}
          <div className="relative flex shrink-0 items-center">
            <ArrowUpDown className="pointer-events-none absolute left-2.5 size-4 text-muted-foreground" aria-hidden="true" />
            <select
              id="conversations-sort"
              value={sort}
              onChange={(e) => setSort(e.target.value as ConversationSort)}
              aria-label="Sort by"
              title="Sort by"
              className="h-11 cursor-pointer rounded-md border border-input/60 bg-background pl-8 pr-2 text-body text-foreground shadow-raised hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring lg:h-9 lg:text-small"
            >
              <option value="date">Date sent</option>
              <option value="size">Size</option>
            </select>
          </div>
        </PageHeader>
        <p className="shrink-0 border-b border-border px-4 py-2 text-caption text-muted-foreground lg:px-6">
          Files you sent in chats, task comments and meetings. They count towards your storage.
        </p>
        <div className="min-h-0 flex-1 overflow-y-auto pb-24 lg:pb-6">
          {isError ? (
            <LoadError message="Could not load what you sent." onRetry={() => void refetch()} />
          ) : !data ? (
            <ListSkeleton />
          ) : items.length === 0 ? (
            <DriveEmpty icon={<MessageSquare />} words={CONVERSATIONS_EMPTY} />
          ) : (
            <div role="list" aria-label="Shared in conversations" className="lg:px-4">
              <div
                aria-hidden="true"
                className={cn(GRID, 'hidden min-h-10 border-b border-border px-2 text-caption font-medium text-muted-foreground lg:grid')}
              >
                <span />
                <span>Name</span>
                <span>Sent</span>
                <span className="text-right">Size</span>
                <span />
              </div>
              {items.map((f) => (
                <ConversationRow
                  key={`${f.kind}-${f.id}`}
                  file={f}
                  onPreview={() => setViewing(f)}
                  onDownload={() => void download(f)}
                  onOpenSource={() => {
                    const href = sourceHref(f);
                    if (href) void navigate(href);
                  }}
                  onSave={() => void saveToMyFiles(f)}
                  onRemove={() => setRemoving(f)}
                />
              ))}
            </div>
          )}
        </div>

        {viewing && (
          <FileViewer
            item={asItem(viewing)}
            siblings={listed}
            onClose={() => setViewing(null)}
            onGo={(id) => setViewing(items.find((f) => f.id === id) ?? null)}
          />
        )}
        <RemoveFileDialog
          open={!!removing}
          filename={removing?.name ?? ''}
          busy={busy}
          onCancel={() => setRemoving(null)}
          onConfirm={() => void remove()}
        />
        {saved && <SavedToDriveToast folder={saved} onDone={() => setSaved(null)} />}
        {risky.element}
      </div>
    </FileLinksContext.Provider>
  );
}

/** One file the person sent: its name, where it went, when and its size, and its menu (a sheet on a phone). */
export function ConversationRow({
  file: f,
  onPreview,
  onDownload,
  onOpenSource,
  onSave,
  onRemove,
}: {
  file: ConversationFile;
  onPreview: () => void;
  onDownload: () => void;
  onOpenSource: () => void;
  onSave: () => void;
  onRemove: () => void;
}) {
  const KindIcon = KIND_ICON[f.kind];
  const size = formatBytes(f.sizeBytes);
  const when = whenLabel(f.sentAt);
  const phone = !useMediaQuery('(min-width: 640px)');
  const [sheetOpen, setSheetOpen] = useState(false);
  const more = `More actions for ${f.name}`;
  // A phone's sheet lists only what can be done, so going to a conversation the person has left is not offered there.
  const entries: MenuEntry[] = [
    { label: 'Preview', icon: <Eye aria-hidden="true" />, run: onPreview },
    { label: 'Download', icon: <Download aria-hidden="true" />, run: onDownload },
    ...(f.canOpenSource ? [{ label: 'Open where it was sent', icon: <KindIcon aria-hidden="true" />, run: onOpenSource }] : []),
    { label: 'Save to My files', icon: <HardDrive aria-hidden="true" />, run: onSave },
    { label: 'Remove from conversation', icon: <Trash aria-hidden="true" />, run: onRemove, danger: true },
  ];
  return (
    <div
      role="listitem"
      data-testid="conversation-row"
      data-name={f.name}
      data-kind={f.kind}
      data-file-id={f.id}
      className={cn(GRID, 'min-h-16 border-b border-border px-2 py-2 text-small transition-colors duration-fast hover:bg-accent/60 lg:min-h-12 lg:py-1.5')}
    >
      <div className="flex items-center justify-center">
        <KindTile item={{ kind: 'file', name: f.name }} size="md" className="lg:hidden" />
        <KindTile item={{ kind: 'file', name: f.name }} className="hidden lg:flex" />
      </div>
      <div className="min-w-0">
        <Button
          type="button"
          variant="link"
          onClick={onPreview}
          className="block max-w-full truncate text-left text-body font-medium text-foreground lg:text-small"
          title={f.name}
        >
          {f.name}
        </Button>
        <p className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground">
          <KindIcon className="h-3 w-3 shrink-0" aria-label={KIND_WORD[f.kind]} />
          <span data-testid="conversation-where" className="min-w-0 truncate" title={f.where}>
            {f.where}
          </span>
          <span className="shrink-0 lg:hidden" aria-hidden="true">
            ·
          </span>
          <span className="shrink-0 whitespace-nowrap lg:hidden">
            {size} · {when}
          </span>
        </p>
        {!f.canOpenSource && <p className="text-caption italic text-muted-foreground">{NO_LONGER_IN}</p>}
      </div>
      <div className="hidden truncate text-muted-foreground lg:block">{when}</div>
      <div className="hidden text-right tabular-nums text-muted-foreground lg:block">{size}</div>
      <div className="flex items-center justify-end">
        {phone ? (
          <>
            <IconButton label={more} title="More actions" className="size-11 text-muted-foreground" onClick={() => setSheetOpen(true)}>
              <Ellipsis aria-hidden="true" />
            </IconButton>
            <ActionSheet
              item={{ kind: 'file', name: f.name }}
              entries={entries}
              facts={[size, f.where, when].filter(Boolean).join(' · ')}
              open={sheetOpen}
              onOpenChange={setSheetOpen}
            />
          </>
        ) : (
          <DropdownMenu modal={false}>
            <DropdownMenuTrigger asChild>
              <IconButton label={more} title="More actions" className="text-muted-foreground">
                <Ellipsis aria-hidden="true" />
              </IconButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={onPreview}>
                <Eye aria-hidden="true" />
                Preview
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={onDownload}>
                <Download aria-hidden="true" />
                Download
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={onOpenSource} disabled={!f.canOpenSource}>
                <KindIcon aria-hidden="true" />
                Open where it was sent
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={onSave}>
                <HardDrive aria-hidden="true" />
                Save to My files
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={onRemove} className="text-destructive focus:text-destructive">
                <Trash aria-hidden="true" />
                Remove from conversation
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    </div>
  );
}
