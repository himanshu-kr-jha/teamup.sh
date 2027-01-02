import { useState, type DragEvent, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import {
  ArrowDown,
  ArrowUp,
  Check,
  Download,
  EighthNotes,
  Ellipsis,
  Eye,
  File as FileIcon,
  FileArchive,
  FileSpreadsheet,
  FileText,
  Film,
  Folder,
  FolderInput,
  ImageIcon,
  Info,
  Pencil,
  RotateCcw,
  Send,
  Star,
  Trash,
  UserPlus,
  Users,
} from 'lucide-react';
import { format, isThisYear, isToday, isYesterday, parseISO } from 'date-fns';
import { Button, IconButton } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { Sheet, SheetContent } from '@teamup/ui/sheet';
import { formatBytes } from '@/features/storage/storage';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useAuthStore } from '@/shared/store/authStore';
import { cn } from '@/shared/utils/cn';
import type { Crumb, DriveItem } from './api';
import { deletesOnLabel } from './drive';
import { pathLabel, type DriveSort } from './find';
import { columnSort, fileCountLabel, fileKind, KIND_TONE, nextSort, whenLong, type FileKind, type SortColumn } from './look';

/** When something last changed, as the board's table says it: "Today, 10:40", "Yesterday", "28 Dec", "28 Dec 2025". */
export function whenLabel(iso: string): string {
  const d = parseISO(iso);
  if (Number.isNaN(d.getTime())) return '';
  if (isToday(d)) return `Today, ${format(d, 'HH:mm')}`;
  if (isYesterday(d)) return 'Yesterday';
  return format(d, isThisYear(d) ? 'd MMM' : 'd MMM yyyy');
}

/** The owner's column: "You" for what the person owns, as the board draws it, else the owner's name. */
export function ownerLabel(ownerName: string, myName: string | undefined): string {
  return myName && ownerName === myName ? 'You' : ownerName;
}

const KIND_ICON: Record<FileKind, typeof FileIcon> = {
  folder: Folder,
  pdf: FileText,
  image: ImageIcon,
  video: Film,
  audio: EighthNotes,
  sheet: FileSpreadsheet,
  doc: FileText,
  archive: FileArchive,
  other: FileIcon,
};

/** A file's or folder's icon on a tile of its kind's colour: small in the table, larger on a phone card. */
export function KindTile({ item, size = 'sm', className }: { item: Pick<DriveItem, 'kind' | 'name'>; size?: 'sm' | 'md' | 'lg'; className?: string }) {
  const kind = fileKind(item);
  const Icon = KIND_ICON[kind];
  return (
    <span
      aria-hidden="true"
      className={cn(
        'flex shrink-0 items-center justify-center',
        KIND_TONE[kind],
        size === 'sm' && 'size-7 rounded-md [&_svg]:size-4',
        size === 'md' && 'size-10 rounded-lg [&_svg]:size-5',
        size === 'lg' && 'size-16 rounded-xl [&_svg]:size-8',
        className
      )}
    >
      <Icon />
    </span>
  );
}

/**
 * The grid every row and the header share: box, name, owner, modified, size, menu. On a phone: tile, name, menu.
 * Inside a list marked data-details (the details panel beside it, which names the owner) the owner's column goes,
 * leaving the name its room.
 */
export const ROW_GRID =
  'grid grid-cols-[2.75rem_minmax(0,1fr)_2.75rem] items-center gap-x-2 lg:grid-cols-[2rem_minmax(0,1fr)_10rem_8.5rem_6rem_2.5rem] lg:gap-x-3 lg:group-data-[details]/list:grid-cols-[2rem_minmax(0,1fr)_8.5rem_6rem_2.5rem]';

/** The owner's column, which gives way to the details panel. */
const OWNER_COLUMN = 'lg:group-data-[details]/list:hidden';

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
  /** Shows the item in the details panel. */
  onDetails?: () => void;
  /** Stars or unstars it, for the person alone. */
  onStar?: () => void;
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
      <Users className="size-3.5" aria-hidden="true" />
    </span>
  );
}

export interface MenuEntry {
  label: string;
  icon: ReactNode;
  run?: () => void;
  danger?: boolean;
  /** Only on a laptop, where the details panel is. */
  laptopOnly?: boolean;
}

/** A row's actions, in the order the boards draw them, with the ones the person may not use left out. */
function menuOf(actions: RowActions, inTrash: boolean, starred = false): MenuEntry[] {
  const all: MenuEntry[] = inTrash
    ? [{ label: 'Delete forever', icon: <Trash aria-hidden="true" />, run: actions.onDeleteForever, danger: true }]
    : [
        { label: 'Open', icon: <Eye aria-hidden="true" />, run: actions.onOpen },
        { label: 'Send to...', icon: <Send aria-hidden="true" />, run: actions.onSendTo },
        { label: 'Share', icon: <UserPlus aria-hidden="true" />, run: actions.onShare },
        { label: starred ? 'Remove star' : 'Add star', icon: <Star aria-hidden="true" />, run: actions.onStar },
        { label: 'Download', icon: <Download aria-hidden="true" />, run: actions.onDownload },
        { label: 'Rename', icon: <Pencil aria-hidden="true" />, run: actions.onRename },
        { label: 'Move', icon: <FolderInput aria-hidden="true" />, run: actions.onMove },
        { label: 'Details', icon: <Info aria-hidden="true" />, run: actions.onDetails, laptopOnly: true },
        { label: 'Move to trash', icon: <Trash aria-hidden="true" />, run: actions.onTrash, danger: true },
      ];
  return all.filter((m) => m.run);
}

/**
 * A phone's menu for a row: a sheet from the foot of the screen with the file,
 * its size, owner and when it changed, and its actions as big buttons.
 */
export function ActionSheet({
  item,
  entries,
  facts,
  open,
  onOpenChange,
}: {
  item: Pick<DriveItem, 'kind' | 'name'>;
  entries: MenuEntry[];
  facts: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="bottom"
        title={
          <span className="flex min-w-0 items-center gap-3">
            <KindTile item={item} size="md" />
            <span className="min-w-0 truncate text-body">{item.name}</span>
          </span>
        }
        className="[&>div:last-child]:p-2"
      >
        {facts && (
          <p data-testid="sheet-facts" className="truncate px-2 pb-2 pl-[3.75rem] text-caption text-muted-foreground">
            {facts}
          </p>
        )}
        <div className="border-t border-border pt-1">
          {entries.map((m) => (
            <Button
              key={m.label}
              type="button"
              variant="ghost"
              data-testid="sheet-action"
              className={cn(
                'h-12 w-full justify-start gap-4 px-3 text-body font-normal [&_svg]:size-5',
                m.danger && 'text-destructive hover:text-destructive'
              )}
              onClick={() => {
                onOpenChange(false);
                m.run?.();
              }}
            >
              {m.icon}
              {m.label}
            </Button>
          ))}
        </div>
      </SheetContent>
    </Sheet>
  );
}

/**
 * One file or folder in a list. A folder's name is a link into it and a
 * file's a button that opens it; the row itself takes Enter, F2 and Delete
 * when it has the focus. On a laptop a row of the table; on a phone a card
 * whose tile chooses it and whose menu is a sheet.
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
  current = false,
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
  /** The one shown in the details panel. */
  current?: boolean;
}) {
  const phone = !useMediaQuery('(min-width: 640px)');
  const [sheetOpen, setSheetOpen] = useState(false);
  // A right click opens the row's menu where the ⋯ is (Drive board).
  const [menuOpen, setMenuOpen] = useState(false);
  const myName = useAuthStore((s) => s.user?.name);

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget || e.altKey || e.ctrlKey || e.metaKey) return;
    if ((e.key === 'Enter' || (e.key === ' ' && item.kind === 'file')) && !inTrash) {
      // Space previews a file, as Enter opens it (Drive board).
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

  const name = inTrash ? (
    <span className="block truncate text-body font-medium lg:text-small" title={item.name}>
      {item.name}
    </span>
  ) : item.kind === 'folder' ? (
    <Link
      to={`/drive/folder/${item.id}`}
      className="block truncate text-body font-medium lg:text-small hover:underline"
      title={item.name}
      tabIndex={-1}
      // The row is what is dragged, not the link's address.
      draggable={false}
    >
      {item.name}
    </Link>
  ) : (
    // A file's name in a line of text, opening it as a link would.
    <Button
      type="button"
      variant="link"
      onClick={actions.onOpen}
      className="block max-w-full truncate text-left text-body font-medium text-foreground lg:text-small"
      title={item.name}
      tabIndex={-1}
    >
      {item.name}
    </Button>
  );

  const count = item.kind === 'folder' && item.fileCount != null ? fileCountLabel(item.fileCount) : '';
  const size = cells ? cells.last : item.kind === 'file' ? formatBytes(item.sizeBytes) : count;
  const when = cells ? cells.when : whenLabel(item.updatedAt);
  const owner = cells ? cells.owner : ownerLabel(item.ownerName, myName);
  const second = cells
    ? cells.line
    : inTrash && item.deletesOn
      ? deletesOnLabel(item.deletesOn)
      : item.kind === 'folder'
        ? ['Folder', count, when].filter(Boolean).join(' · ')
        : [size, when].filter(Boolean).join(' · ');
  // The sheet's line: size, owner and when it changed, in full.
  const facts = [item.kind === 'file' ? formatBytes(item.sizeBytes) : ['Folder', count].filter(Boolean).join(', '), item.ownerName, whenLong(item.updatedAt)]
    .filter(Boolean)
    .join(' · ');

  const entries = menuOf(actions, inTrash, item.starred);
  const phoneEntries = entries.filter((m) => !m.laptopOnly);
  const more = `More actions for ${item.name}`;

  return (
    <div
      role="row"
      tabIndex={0}
      data-testid="drive-row"
      data-name={item.name}
      data-kind={item.kind}
      data-item-id={item.id}
      data-drop-target={dropTarget ? 'true' : undefined}
      data-current={current ? 'true' : undefined}
      draggable={onDragStart ? true : undefined}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      aria-selected={onSelect ? !!selected : undefined}
      onKeyDown={onKeyDown}
      onContextMenu={(e) => {
        if (phone || entries.length === 0 || (e.target as HTMLElement).closest('a[href], input') !== null) return;
        e.preventDefault();
        setMenuOpen(true);
      }}
      onDoubleClick={(e) => {
        if (!inTrash && (e.target as HTMLElement).closest('button, a, input') === null) actions.onOpen();
      }}
      {...dropProps}
      className={cn(
        ROW_GRID,
        // On a phone a trashed row has a column more, for Restore.
        inTrash && 'grid-cols-[2.75rem_minmax(0,1fr)_auto_2.75rem]',
        'min-h-16 px-2 py-2 text-small lg:border-b lg:border-border outline-none transition-colors duration-fast lg:min-h-12 lg:py-1.5',
        'hover:bg-accent/60 focus-visible:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
        current && !selected && 'bg-accent/70',
        selected && 'bg-primary-subtle hover:bg-primary-subtle',
        dragged && 'opacity-50',
        dropTarget && 'bg-primary-subtle ring-2 ring-inset ring-primary'
      )}
    >
      <div role="gridcell" className="flex items-center justify-center">
        {onSelect ? (
          <>
            {/* A phone's card: the tile chooses the row, and shows a tick once it is chosen. It is a checkbox drawn as the file's icon. */}
            <Button
              type="button"
              variant="ghost"
              size="icon"
              role="checkbox"
              aria-checked={!!selected}
              aria-label={`Select ${item.name}`}
              onClick={onSelect}
              className="size-11 rounded-lg p-0 hover:bg-transparent lg:hidden"
            >
              {selected ? (
                <span aria-hidden="true" className="flex size-10 items-center justify-center rounded-lg bg-primary text-primary-foreground">
                  <Check className="size-5" />
                </span>
              ) : (
                <KindTile item={item} size="md" />
              )}
            </Button>
            <input
              type="checkbox"
              aria-label={`Select ${item.name}`}
              checked={!!selected}
              onChange={() => undefined}
              onClick={onSelect}
              className="hidden size-4 cursor-pointer accent-primary lg:block"
            />
          </>
        ) : (
          <KindTile item={item} size="md" className="lg:hidden" />
        )}
      </div>
      <div role="gridcell" className="flex min-w-0 items-center gap-3">
        <KindTile item={item} className="hidden lg:flex" />
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <div className="min-w-0 text-body lg:text-small">{name}</div>
            {item.shared && !inTrash && <SharedMark />}
          </div>
          {path && (
            <p data-testid="drive-row-path" className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground" title={pathLabel(path)}>
              <Folder className="size-3 shrink-0" aria-hidden="true" />
              <span className="truncate">{pathLabel(path)}</span>
            </p>
          )}
          <p className={cn('truncate text-caption text-muted-foreground', !inTrash && 'lg:hidden')}>{second}</p>
        </div>
      </div>
      <div role="gridcell" className={cn('hidden truncate text-muted-foreground lg:block', OWNER_COLUMN)} title={owner}>
        {owner}
      </div>
      {/* In the trash, Restore stands in the date's column, so the name and when it goes keep their room. */}
      {inTrash ? (
        <div role="gridcell" className="flex items-center">
          {actions.onRestore && (
            <Button variant="outline" size="sm" onClick={actions.onRestore} aria-label={`Restore ${item.name}`} className="h-9 px-2.5 text-caption">
              <RotateCcw aria-hidden="true" />
              <span className="hidden sm:inline">Restore</span>
            </Button>
          )}
        </div>
      ) : (
        <div role="gridcell" className="hidden truncate tabular-nums text-muted-foreground lg:block">
          {when}
        </div>
      )}
      <div role="gridcell" className={cn('hidden truncate text-left text-muted-foreground lg:block', !cells && 'tabular-nums')}>
        {size}
      </div>
      <div role="gridcell" className="flex items-center justify-end">
        {entries.length > 0 &&
          (phone ? (
            <>
              <IconButton label={more} title="More actions" className="size-11 text-muted-foreground" onClick={() => setSheetOpen(true)}>
                <Ellipsis aria-hidden="true" />
              </IconButton>
              <ActionSheet item={item} entries={phoneEntries} facts={facts} open={sheetOpen} onOpenChange={setSheetOpen} />
            </>
          ) : (
            <DropdownMenu modal={false} open={menuOpen} onOpenChange={setMenuOpen}>
              <DropdownMenuTrigger asChild>
                <IconButton label={more} title="More actions" className="text-muted-foreground">
                  <Ellipsis aria-hidden="true" />
                </IconButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="min-w-48">
                {entries.map((m) => (
                  <MenuLine key={m.label} entry={m} />
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          ))}
      </div>
    </div>
  );
}

/** One line of a row's menu on a laptop; Move to trash stands apart, below a line. */
function MenuLine({ entry }: { entry: MenuEntry }) {
  return (
    <>
      {entry.label === 'Move to trash' && <DropdownMenuSeparator />}
      <DropdownMenuItem onSelect={() => entry.run?.()} className={cn(entry.danger && 'text-destructive focus:text-destructive')}>
        {entry.icon}
        {entry.label}
      </DropdownMenuItem>
    </>
  );
}

/** A column's name in the header, a button that sorts by it where the list can be sorted. */
function HeaderCell({
  label,
  column,
  sort,
  onSort,
  align = 'left',
  className,
}: {
  label: string;
  column?: SortColumn;
  sort?: DriveSort;
  onSort?: (sort: DriveSort) => void;
  align?: 'left' | 'right';
  className?: string;
}) {
  if (!label) return <span role="columnheader" className={className} />;
  const sortable = !!column && !!sort && !!onSort;
  const how = sortable ? columnSort(sort, column) : undefined;
  return (
    <div role="columnheader" aria-sort={how} className={cn('flex min-w-0', align === 'right' && 'justify-end', className)}>
      {sortable ? (
        // A column's name that sorts, drawn as the header's own words.
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => onSort(nextSort(sort, column))}
          className={cn('-mx-2 h-7 gap-1 px-2 text-caption font-medium [&_svg]:size-3.5', how === 'none' ? 'text-muted-foreground' : 'text-foreground')}
        >
          {label}
          {how === 'ascending' && <ArrowUp aria-hidden="true" />}
          {how === 'descending' && <ArrowDown aria-hidden="true" />}
        </Button>
      ) : (
        <span className="truncate">{label}</span>
      )}
    </div>
  );
}

/** The column names above a list, on a laptop; with a sort, Name, Modified and Size sort it. */
export function ListHeader({
  second = 'Owner',
  third = 'Modified',
  last = 'Size',
  lastAlign = 'left',
  sort,
  onSort,
  allSelected,
  someSelected = false,
  onSelectAll,
}: {
  second?: string;
  third?: string;
  last?: string;
  lastAlign?: 'left' | 'right';
  sort?: DriveSort;
  onSort?: (sort: DriveSort) => void;
  /** Whether every row is chosen, for the box that chooses them all. */
  allSelected?: boolean;
  /** Some rows chosen but not all: the box is drawn half-ticked. */
  someSelected?: boolean;
  onSelectAll?: () => void;
}) {
  const mixed = someSelected && !allSelected;
  return (
    <div role="row" className={cn(ROW_GRID, 'hidden min-h-10 border-b border-border px-2 text-caption font-medium text-muted-foreground lg:grid')}>
      <div role="columnheader" className="flex items-center justify-center">
        {onSelectAll && (
          <input
            type="checkbox"
            aria-label="Select all"
            ref={(el) => {
              if (el) el.indeterminate = mixed;
            }}
            aria-checked={mixed ? 'mixed' : undefined}
            checked={!!allSelected}
            onChange={() => undefined}
            onClick={onSelectAll}
            className="size-4 cursor-pointer accent-primary"
          />
        )}
      </div>
      <HeaderCell label="Name" column="name" sort={sort} onSort={onSort} />
      <HeaderCell label={second} className={OWNER_COLUMN} />
      <HeaderCell label={third} column={third === 'Modified' ? 'modified' : undefined} sort={sort} onSort={onSort} />
      <HeaderCell label={last} column={last === 'Size' ? 'size' : undefined} sort={sort} onSort={onSort} align={lastAlign} />
      <span role="columnheader" aria-label="Actions" />
    </div>
  );
}

/**
 * One file or folder in Drive's grid view (the board's grid button): a tile of
 * its kind, its name and facts. A click chooses it, a double click opens it,
 * and its menu is the row's.
 */
export function ItemCard({
  item,
  actions,
  selected,
  onSelect,
  current,
}: {
  item: DriveItem;
  actions: RowActions;
  selected?: boolean;
  onSelect?: (e: MouseEvent) => void;
  current?: boolean;
}) {
  const entries = menuOf(actions, false, item.starred);
  const size =
    item.kind === 'file' ? formatBytes(item.sizeBytes) : item.fileCount != null ? `Folder · ${fileCountLabel(item.fileCount)}` : 'Folder';
  const more = `More actions for ${item.name}`;
  return (
    <div
      role="listitem"
      data-testid="drive-card"
      data-name={item.name}
      data-item-id={item.id}
      onDoubleClick={(e) => {
        if ((e.target as HTMLElement).closest('[role="menu"], [aria-haspopup]') === null) actions.onOpen();
      }}
      className={cn(
        'group/card relative flex min-w-0 flex-col rounded-xl border border-border bg-card transition-colors duration-fast hover:bg-accent/60',
        current && !selected && 'bg-accent/70',
        selected && 'border-primary bg-primary-subtle hover:bg-primary-subtle'
      )}
    >
      <Button
        type="button"
        variant="ghost"
        aria-pressed={!!selected}
        aria-label={`Select ${item.name}`}
        onClick={(e) => onSelect?.(e)}
        className="flex h-28 w-full items-center justify-center rounded-b-none rounded-t-xl bg-muted/50 p-0 hover:bg-muted"
      >
        <KindTile item={item} size="lg" />
      </Button>
      <div className="flex min-w-0 items-start gap-1 p-3 pr-1">
        <div className="min-w-0 flex-1">
          <Button
            type="button"
            variant="link"
            onClick={actions.onOpen}
            className="block h-auto max-w-full truncate p-0 text-left text-small font-medium text-foreground"
            title={item.name}
          >
            {item.name}
          </Button>
          <p className="truncate text-caption text-muted-foreground">{[size, whenLabel(item.updatedAt)].filter(Boolean).join(' · ')}</p>
        </div>
        {entries.length > 0 && (
          <DropdownMenu modal={false}>
            <DropdownMenuTrigger asChild>
              <IconButton label={more} title="More actions" size="sm" className="shrink-0 text-muted-foreground">
                <Ellipsis aria-hidden="true" />
              </IconButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-48">
              {entries.map((m) => (
                <MenuLine key={m.label} entry={m} />
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    </div>
  );
}
