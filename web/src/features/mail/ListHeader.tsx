import { Check, MailCheck } from 'lucide-react';
import { IconButton } from '@teamup/ui/button';
import { folderLabel, type FolderKey } from './list';
import type { MailBox } from './readApi';
import { bareName, firstName } from './access';
import { PhoneFolderPicker } from './FolderNav';
import { isAccess, isOwn } from './shared';

/** What the search box says it searches: the person's own mail, a shared inbox, or somebody's mailbox opened for reading. */
export function searchWords(box: MailBox | undefined): string {
  if (!box || isOwn(box)) return 'Search mail';
  if (isAccess(box) || box.kind === 'left') return `Search ${firstName(bareName(box.name || box.address || ''))}'s mail`;
  return `Search ${box.name || box.address || 'this inbox'}`;
}

/** The line under or beside the folder's name: whose mail, when it is not the person's own, and how much is unread in the Inbox. */
function subline(box: MailBox | undefined, folder: FolderKey, phone: boolean): string {
  const unread = folder === 'inbox' ? (box?.folders.find((f) => f.role === 'inbox')?.unread ?? 0) : 0;
  const count = unread > 0 ? `${unread} unread` : '';
  const whose = phone || !isOwn(box) ? (box?.address ?? '') : '';
  return [whose, count].filter(Boolean).join(' · ');
}

/**
 * Over the list: the folder's name as the page's heading. On a laptop it sits
 * beside how much is unread; on a phone the name is the folder picker, with the
 * address and the unread count under it (PhoneMail board).
 */
export function ListHeader({
  box,
  boxes,
  folder,
  q,
  onMarkAllRead,
  onSelectAll,
  allSelected,
}: {
  /** Chooses every listed conversation, or none again. */
  onSelectAll?: () => void;
  allSelected?: boolean;
  box: MailBox | undefined;
  boxes: MailBox[];
  folder: FolderKey;
  q: string;
  /** Marks every listed conversation read; absent where nothing may be changed. */
  onMarkAllRead?: () => void;
}) {
  const title = folderLabel(folder, box?.otherFolders);
  const laptop = subline(box, folder, false);
  const phone = subline(box, folder, true);
  return (
    <div className="shrink-0 px-3 pt-3 lg:px-4">
      <div data-testid="list-title" className="hidden min-w-0 items-baseline gap-2 lg:flex">
        {/* The folder's name keeps its room; the address beside it gives way first. */}
        <h1 className="min-w-0 truncate text-section font-bold" title={title}>
          {title}
        </h1>
        <span className="min-w-0 flex-1 basis-0 truncate text-small text-muted-foreground">{laptop}</span>
        {onSelectAll && (
          <IconButton
            label={allSelected ? 'Clear the choice' : 'Select all'}
            variant={allSelected ? 'secondary' : 'ghost'}
            size="sm"
            className="shrink-0 self-center text-muted-foreground"
            onClick={onSelectAll}
          >
            <Check aria-hidden="true" />
          </IconButton>
        )}
        {onMarkAllRead && (
          <IconButton label="Mark all read" size="sm" className="shrink-0 self-center text-muted-foreground" onClick={onMarkAllRead}>
            <MailCheck aria-hidden="true" />
          </IconButton>
        )}
      </div>
      <div data-testid="phone-list-title" className="min-w-0 lg:hidden">
        <h1 className="flex min-w-0">{box && <PhoneFolderPicker box={box.id} boxes={boxes} folder={folder} q={q} />}</h1>
        {phone && <p className="truncate text-small text-muted-foreground">{phone}</p>}
      </div>
    </div>
  );
}
