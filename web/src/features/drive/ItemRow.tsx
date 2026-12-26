import { type DragEvent, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Download, File as FileIcon, FileText, Film, Folder, FolderInput, ImageIcon, EllipsisVertical, EighthNotes, Pencil, RotateCcw, Send, Trash, UserPlus, Users } from 'lucide-react';
import { format, isThisYear, isToday, parseISO } from 'date-fns';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/shared/components/ui/dropdown-menu';
import { formatBytes } from '@/features/storage/storage';
import { cn } from '@/shared/utils/cn';
import type { Crumb, DriveItem } from './api';
import { deletesOnLabel, viewerFor } from './drive';
import { pathLabel } from './find';

/** When something last changed, as short as it can be said. */
export function whenLabel(iso: string): string {
  const d = parseISO(iso);
  if (Number.isNaN(d.getTime())) return '';
  if (isToday(d)) return format(d, 'HH:mm');
  return format(d, isThisYear(d) ? 'd MMM' : 'd MMM yyyy');
}

function KindIcon({ item }: { item: DriveItem }) {
  const cls = 'h-5 w-5 shrink-0';
  if (item.kind === 'folder') return <Folder className={cn(cls, 'fill-primary/15 text-primary')} aria-hidden="true" />;
  switch (viewerFor(item.name)) {
    case 'image':
      return <ImageIcon className={cn(cls, 'text-sky-600 dark:text-sky-400')} aria-hidden="true" />;
    case 'pdf':
      return <FileText className={cn(cls, 'text-red-600 dark:text-red-400')} aria-hidden="true" />;
    case 'video':
      return <Film className={cn(cls, 'text-violet-600 dark:text-violet-400')} aria-hidden="true" />;
    case 'audio':
      return <EighthNotes className={cn(cls, 'text-emerald-600 dark:text-emerald-400')} aria-hidden="true" />;
    default:
      return <FileIcon className={cn(cls, 'text-muted-foreground')} aria-hidden="true" />;
  }
}

/** The grid every row and the header share: box, name, owner, modified, size, menu. */
export const ROW_GRID =
  'grid grid-cols-[2rem_minmax(0,1fr)_2.5rem] items-center gap-x-2 lg:grid-cols-[2rem_minmax(0,1fr)_10rem_7rem_6rem_2.5rem]';

export interface RowActions {
  onOpen: () => void;
  onShare?: () => void;
  onRename?: () => void;
  onMove?: () => void;
  onDownload?: () => void;
  /** A file only: a copy into conversations or onto tasks. */
  onSendTo?: () => void;
  onTrash?: () => void;
  onRestore?: () => void;
  onDeleteForever?: () => void;
}

/** What a row shows in its columns when they are not the usual owner, date and size. */
export interface RowCells {
  owner: string;
  when: string;
  last: string;
  /** The line under the name on a phone. */
  line: string;
}

/** The small mark beside the name of something shared with people, teams or the link. */
function SharedMark() {
  return (
    <span data-testid="shared-icon" role="img" aria-label="Shared" title="Shared" className="flex shrink-0 text-muted-foreground">
      <Users className="h-3.5 w-3.5" aria-hidden="true" />
    </span>
  );
}

/**
 * One file or folder in a list. A folder's name is a link into it and a
 * file's a button that opens it; the row itself takes Enter, F2 and Delete
 * when it has the focus.
 */
export function ItemRow({
  item,
  selected,
  onSelect,
  actions,
  inTrash = false,
  dropTarget = false,
  dropProps,
  path,
  onDragStart,
  onDragEnd,
  dragged = false,
  cells,
}: {
  item: DriveItem;
  cells?: RowCells;
  selected?: boolean;
  onSelect?: (e: MouseEvent) => void;
  actions: RowActions;
  inTrash?: boolean;
  dropTarget?: boolean;
  dropProps?: {
    onDragEnter: (e: DragEvent) => void;
    onDragOver: (e: DragEvent) => void;
    onDragLeave: (e: DragEvent) => void;
    onDrop: (e: DragEvent) => void;
  };
  /** Where a search found it: its folders, from its space down. */
  path?: Crumb[];
  /** Makes the row one that can be dragged onto a folder, to move it there. */
  onDragStart?: (e: DragEvent) => void;
  onDragEnd?: (e: DragEvent) => void;
  /** Being dragged right now, so it is drawn faded. */
  dragged?: boolean;
}) {
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget || e.altKey || e.ctrlKey || e.metaKey) return;
    if (e.key === 'Enter' && !inTrash) {
      e.preventDefault();
      actions.onOpen();
    } else if (e.key === 'F2' && actions.onRename) {
      e.preventDefault();
      actions.onRename();
    } else if (e.key === 'Delete' && actions.onTrash) {
      e.preventDefault();
      actions.onTrash();
    }
  };

  const name =
    inTrash ? (
      <span className="block truncate font-medium" title={item.name}>
        {item.name}
      </span>
    ) : item.kind === 'folder' ? (
      <Link
        to={`/drive/folder/${item.id}`}
        className="block truncate font-medium hover:underline"
        title={item.name}
        tabIndex={-1}
        // The row is what is dragged, not the link's address.
        draggable={false}
      >
        {item.name}
      </Link>
    ) : (
      <button type="button" onClick={actions.onOpen} className="block max-w-full truncate text-left font-medium hover:underline" title={item.name} tabIndex={-1}>
        {item.name}
      </button>
    );

  const size = cells ? cells.last : item.kind === 'file' ? formatBytes(item.sizeBytes) : '';
  const when = cells ? cells.when : whenLabel(item.updatedAt);
  const owner = cells ? cells.owner : item.ownerName;
  const second = cells
    ? cells.line
    : inTrash && item.deletesOn
      ? deletesOnLabel(item.deletesOn)
      : [size, when].filter(Boolean).join(' · ');

  const menu: { label: string; icon: ReactNode; run?: () => void; danger?: boolean }[] = inTrash
    ? [{ label: 'Delete forever', icon: <Trash className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onDeleteForever, danger: true }]
    : [
        { label: 'Share', icon: <UserPlus className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onShare },
        { label: 'Rename', icon: <Pencil className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onRename },
        { label: 'Move', icon: <FolderInput className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onMove },
        { label: 'Download', icon: <Download className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onDownload },
        { label: 'Send to...', icon: <Send className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onSendTo },
        { label: 'Move to trash', icon: <Trash className="mr-2 h-4 w-4" aria-hidden="true" />, run: actions.onTrash, danger: true },
      ];
  const shown = menu.filter((m) => m.run);

  return (
    <div
      role="row"
      tabIndex={0}
      data-testid="drive-row"
      data-name={item.name}
      data-kind={item.kind}
      data-item-id={item.id}
      data-drop-target={dropTarget ? 'true' : undefined}
      draggable={onDragStart ? true : undefined}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      aria-selected={onSelect ? !!selected : undefined}
      onKeyDown={onKeyDown}
      onDoubleClick={(e) => {
        if (!inTrash && (e.target as HTMLElement).closest('button, a, input') === null) actions.onOpen();
      }}
      {...dropProps}
      className={cn(
        ROW_GRID,
        // On a phone a trashed row has a column more, for Restore.
        inTrash && 'grid-cols-[2rem_minmax(0,1fr)_auto_2.5rem]',
        'min-h-14 border-b border-border px-2 py-1.5 text-sm outline-none transition-colors hover:bg-accent/50 focus-visible:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
        selected && 'bg-primary/10',
        dragged && 'opacity-50',
        dropTarget && 'bg-primary/15 ring-2 ring-inset ring-primary'
      )}
    >
      <div role="gridcell" className="flex items-center justify-center">
        {onSelect ? (
          <input
            type="checkbox"
            aria-label={`Select ${item.name}`}
            checked={!!selected}
            onChange={() => undefined}
            onClick={onSelect}
            className="h-4 w-4 cursor-pointer accent-primary"
          />
        ) : (
          <KindIcon item={item} />
        )}
      </div>
      <div role="gridcell" className="flex min-w-0 items-center gap-2">
        {onSelect && <KindIcon item={item} />}
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <div className="min-w-0">{name}</div>
            {item.shared && !inTrash && <SharedMark />}
          </div>
          {path && (
            <p data-testid="drive-row-path" className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground" title={pathLabel(path)}>
              <Folder className="h-3 w-3 shrink-0" aria-hidden="true" />
              <span className="truncate">{pathLabel(path)}</span>
            </p>
          )}
          <p className={cn('truncate text-xs text-muted-foreground', !inTrash && 'lg:hidden')}>{second}</p>
        </div>
      </div>
      <div role="gridcell" className="hidden truncate text-muted-foreground lg:block" title={owner}>
        {owner}
      </div>
      {/* In the trash, Restore stands in the date's column, so the name and when it goes keep their room. */}
      {inTrash ? (
        <div role="gridcell" className="flex items-center">
          {actions.onRestore && (
            <button
              type="button"
              onClick={actions.onRestore}
              aria-label={`Restore ${item.name}`}
              className="flex h-9 shrink-0 items-center gap-1.5 rounded-md border border-border px-2.5 text-xs font-medium hover:bg-accent"
            >
              <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
              <span className="hidden sm:inline">Restore</span>
            </button>
          )}
        </div>
      ) : (
        <div role="gridcell" className="hidden truncate text-muted-foreground lg:block">
          {when}
        </div>
      )}
      <div role="gridcell" className={cn('hidden text-muted-foreground lg:block', cells ? 'text-left' : 'text-right tabular-nums')}>
        {size}
      </div>
      <div role="gridcell" className="flex items-center justify-end">
        {shown.length > 0 && (
          <DropdownMenu modal={false}>
            <DropdownMenuTrigger asChild>
              <button
                type="button"
                aria-label={`More actions for ${item.name}`}
                title="More actions"
                className="flex h-9 w-9 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground"
              >
                <EllipsisVertical className="h-4 w-4" aria-hidden="true" />
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {shown.map((m) => (
                <DropdownMenuItem
                  key={m.label}
                  onSelect={() => m.run?.()}
                  className={cn(m.danger && 'text-destructive focus:text-destructive')}
                >
                  {m.icon}
                  {m.label}
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    </div>
  );
}
