import { createPortal } from 'react-dom';
import { Fragment, useId, useState } from 'react';
import { Link, NavLink, useNavigate } from 'react-router-dom';
import { Archive, Check, ChevronDown, Eye, FileText, Folder, Inbox, OctagonAlert, PenLine, Send, Settings, Trash, UserRoundX, UsersRound, type LucideIcon } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { Kbd } from '@teamup/ui/kbd';
import { Popover, PopoverContent, PopoverTrigger } from '@teamup/ui/popover';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { cn } from '@/shared/utils/cn';
import { useStorageMe } from '@/features/storage/api';
import { stateOf, usedPercent } from '@/features/storage/storage';
import { badgeText } from '@/features/chat/useUnreadChats';
import { FOLDER_LABEL, FOLDER_ROLES, folderLabel, mailHref, mailStorageLine, otherFolderKey, type FolderKey, type FolderRole } from './list';
import type { MailBox, MailFolder } from './readApi';
import { accessTitle, bareName, untilWords } from './access';
import { canWrite, isAccess, isOwn, isShared } from './shared';
import { ScheduledLink } from './Scheduled';

const ICONS: Record<FolderRole, LucideIcon> = {
  inbox: Inbox,
  sent: Send,
  drafts: FileText,
  archive: Archive,
  junk: OctagonAlert,
  trash: Trash,
};

/** The look of a row in the folder column and the phone's picker. */
const ROW = 'flex w-full min-w-0 items-center gap-3 rounded-lg px-3 py-2 text-small font-medium transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring coarse:min-h-11';

/** One of the six folders. Nested under a shared inbox, a screen reader hears whose. */
function FolderLink({
  box,
  role,
  folder,
  q,
  of,
  nested,
  roomy,
}: {
  box: string;
  role: FolderRole;
  folder?: MailFolder;
  q: string;
  /** The shared inbox it belongs to, said in words so two Inboxes are never one name. */
  of?: string;
  nested?: boolean;
  /** The phone's picker: taller rows, a bigger icon. */
  roomy?: boolean;
}) {
  const Icon = ICONS[role];
  const id = useId();
  // Spam never counts as unread; Drafts and the rest show no number either.
  const unread = role === 'inbox' ? (folder?.unread ?? 0) : 0;
  return (
    <NavLink
      to={mailHref(box, role, undefined, q)}
      aria-label={of ? `${FOLDER_LABEL[role]} of ${of}` : FOLDER_LABEL[role]}
      aria-describedby={unread > 0 ? id : undefined}
      className={({ isActive }) =>
        cn(
          ROW,
          nested && 'pl-9',
          roomy && 'min-h-12 text-body',
          isActive ? 'bg-primary-subtle font-semibold text-primary-subtle-foreground' : 'text-foreground hover:bg-accent'
        )
      }
    >
      <Icon className={cn('h-4 w-4 shrink-0', roomy && 'h-5 w-5')} aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{FOLDER_LABEL[role]}</span>
      {unread > 0 && (
        <>
          <span className="text-caption font-semibold tabular-nums" aria-hidden="true">
            {badgeText(unread)}
          </span>
          <span id={id} className="sr-only">
            {unread} unread
          </span>
        </>
      )}
    </NavLink>
  );
}

function folders(box: MailBox | undefined, q: string, of?: string, nested?: boolean, roomy?: boolean) {
  // An opened mailbox shows no Junk: spam is not shown there.
  return FOLDER_ROLES.filter((role) => !(role === 'junk' && isAccess(box))).map((role) => (
    <FolderLink key={role} box={box?.id ?? ''} role={role} folder={box?.folders.find((f) => f.role === role)} q={q} of={of} nested={nested} roomy={roomy} />
  ));
}

/**
 * The mailbox's folders besides the six (an import's, a mail app's), by path,
 * under "Other folders" with how many there are. Closed at first: the six come
 * first.
 */
function OtherFolders({ box, q }: { box: MailBox | undefined; q: string }) {
  const [open, setOpen] = useState(false);
  const listId = useId();
  const others = box?.otherFolders ?? [];
  if (!box || others.length === 0) return null;
  return (
    <div role="group" aria-label="Other folders" data-testid="other-folders" className="mt-1 space-y-0.5">
      <Button
        variant="ghost"
        aria-expanded={open}
        aria-controls={listId}
        onClick={(e) => {
          // Inside the phone's picker a tap here opens the list, not closes the picker.
          e.stopPropagation();
          setOpen((v) => !v);
        }}
        className={cn(ROW, 'h-auto justify-start text-muted-foreground')}
      >
        <ChevronDown className={cn('h-4 w-4 shrink-0 transition-transform', !open && '-rotate-90')} aria-hidden="true" />
        <span className="flex-1 text-left">
          Other folders <span className="text-muted-foreground">· {others.length}</span>
        </span>
      </Button>
      {open && (
        <ul id={listId} className="space-y-0.5">
          {others.map((f) => (
            <li key={f.id}>
              <NavLink
                to={mailHref(box.id, otherFolderKey(f.id), undefined, q)}
                title={f.name}
                className={({ isActive }) =>
                  cn(ROW, 'items-start', isActive ? 'bg-primary-subtle font-semibold text-primary-subtle-foreground' : 'text-foreground hover:bg-accent')
                }
              >
                <Folder className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                <span className="min-w-0 flex-1 break-words line-clamp-3">
                  <PathName name={f.name} />
                </span>
                {f.unread > 0 && (
                  <span className="text-caption font-semibold tabular-nums">
                    <span aria-hidden="true">{badgeText(f.unread)}</span>
                    <span className="sr-only">{f.unread} unread</span>
                  </span>
                )}
              </NavLink>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** Somebody else's mailbox the person may read: opened with a reason, or left behind. */
const readOnlyOthers = (b: MailBox) => b.kind === 'access' || b.kind === 'left';

const inboxUnread = (b: MailBox) => b.folders.find((f) => f.role === 'inbox')?.unread ?? 0;

/** What a box is called in the list: a shared inbox by its name, somebody's mailbox with whether it is read-only or left. */
function boxName(b: MailBox): string {
  if (b.kind === 'access' || b.kind === 'left') return accessTitle(b.kind, b.name || b.address || 'Mailbox');
  return b.name || b.address || 'Shared inbox';
}

/** A shared inbox, or a mailbox left behind or opened, in the column: its name, its unread count, and its folders under it while it is the one open. */
function SharedEntry({ box, open, q }: { box: MailBox; open: boolean; q: string }) {
  const id = useId();
  const unread = inboxUnread(box);
  const name = boxName(box);
  const Icon = box.kind === 'access' ? Eye : box.kind === 'left' ? UserRoundX : UsersRound;
  const until = box.kind === 'access' ? untilWords(box.until) : '';
  return (
    <li className="space-y-0.5">
      <NavLink
        to={mailHref(box.id, 'inbox', undefined, q)}
        aria-current={open ? 'true' : undefined}
        aria-describedby={unread > 0 ? id : undefined}
        data-testid={box.kind === 'access' ? 'access-box' : box.kind === 'left' ? 'left-box' : 'shared-box'}
        className={cn(ROW, open ? 'bg-accent font-semibold text-foreground' : 'text-foreground hover:bg-accent')}
      >
        <Icon className={cn('h-4 w-4 shrink-0 text-muted-foreground', box.kind === 'access' && 'text-destructive')} aria-hidden="true" />
        <span className="min-w-0 flex-1">
          {box.kind === 'access' || box.kind === 'left' ? (
            // The person's name takes at most two lines, broken between words (the whole name on hover);
            // "(read-only)" or "(left)" has a line of its own.
            <>
              <span className="line-clamp-2 break-normal leading-snug" title={bareName(name)}>
                {bareName(name)}{' '}
              </span>
              <span className="block text-caption font-normal leading-snug text-muted-foreground">({box.kind === 'access' ? 'read-only' : 'left'})</span>
            </>
          ) : (
            <span className="block truncate">{name}</span>
          )}
          {until && <span className="block text-caption font-normal leading-snug text-muted-foreground">{until}</span>}
        </span>
        {unread > 0 && (
          <>
            <span className="text-caption font-semibold tabular-nums text-muted-foreground" aria-hidden="true">
              {badgeText(unread)}
            </span>
            <span id={id} className="sr-only">
              {unread} unread
            </span>
          </>
        )}
      </NavLink>
      {open && <div className="space-y-0.5">{folders(box, q, name, true)}</div>}
    </li>
  );
}

/** Two letters for a mailbox in the switcher. */
function initialsOf(name: string): string {
  const words = bareName(name).split(/[\s@._-]+/).filter(Boolean);
  return ((words[0]?.[0] ?? '') + (words[1]?.[0] ?? '')).toUpperCase() || '?';
}

/**
 * Over somebody else's mailbox: whose it is, that it is read-only, and the way
 * back to the person's own mail or to another mailbox. The mailbox is a view of
 * its own, never mixed in with the person's own folders.
 */
function BoxSwitcher({ boxes, current, q }: { boxes: MailBox[]; current: MailBox; q: string }) {
  const navigate = useNavigate();
  const own = boxes.find(isOwn);
  const shared = boxes.filter(isShared);
  const others = boxes.filter(readOnlyOthers);
  const name = bareName(current.name || current.address || 'Mailbox');
  const go = (b: MailBox) => void navigate(mailHref(b.id, 'inbox', undefined, q));
  const item = (b: MailBox, title: string) => (
    <DropdownMenuItem key={b.id} onSelect={() => go(b)} className="flex items-start gap-2 py-2">
      <Check className={cn('mt-0.5 h-4 w-4 shrink-0', b.id !== current.id && 'invisible')} aria-hidden="true" />
      <span className="min-w-0 flex-1">
        <span className="block truncate font-medium">{title}</span>
        {b.address && <span className="block truncate text-caption text-muted-foreground">{b.address}</span>}
      </span>
      {inboxUnread(b) > 0 && <span className="text-caption tabular-nums text-muted-foreground">{badgeText(inboxUnread(b))}</span>}
    </DropdownMenuItem>
  );
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          data-testid="box-switcher"
          aria-label={`${name}, ${current.kind === 'left' ? 'left' : 'read-only'}. Switch mailbox`}
          className="mb-2 h-auto w-full justify-start gap-2 border-destructive/40 bg-destructive-subtle px-2 py-2 text-left text-destructive-subtle-foreground hover:bg-destructive-subtle hover:text-destructive-subtle-foreground"
        >
          <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-background text-tiny font-semibold text-foreground" aria-hidden="true">
            {initialsOf(name)}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-small font-semibold text-foreground">{name}</span>
            <span className="block text-caption">{current.kind === 'left' ? 'Left' : 'Read-only'}</span>
          </span>
          <ChevronDown aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-64">
        {own && (
          <>
            <DropdownMenuLabel>Your mail</DropdownMenuLabel>
            {item(own, 'My mail')}
          </>
        )}
        {shared.length > 0 && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuLabel>Shared</DropdownMenuLabel>
            {shared.map((b) => item(b, boxName(b)))}
          </>
        )}
        {others.length > 0 && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuLabel>Read-only</DropdownMenuLabel>
            {others.map((b) => item(b, bareName(b.name || b.address || 'Mailbox')))}
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The column's foot: how much space mail and Drive use, and the way to the person's own mail settings. */
function SettingsLink() {
  const { data: me } = useStorageMe();
  const limited = me?.quotaBytes != null;
  const percent = me ? usedPercent(me.usedBytes, me.quotaBytes) : 0;
  const state = me ? stateOf(me.usedBytes, me.quotaBytes) : 'ok';
  return (
    <div className="mt-auto space-y-1 pt-2">
      <div data-testid="mail-storage" className="px-2.5 py-2 text-caption text-muted-foreground">
        {/* Its room is kept while the figures load, so nothing moves. */}
        <p className="truncate">{me ? mailStorageLine(me.usedBytes, me.quotaBytes) : '\u00a0'}</p>
        <div
          role={limited ? 'progressbar' : undefined}
          aria-label={limited ? 'Storage used' : undefined}
          aria-valuemin={limited ? 0 : undefined}
          aria-valuemax={limited ? 100 : undefined}
          aria-valuenow={limited ? percent : undefined}
          className={cn('mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted', !limited && 'invisible')}
        >
          <div
            className={cn('h-full rounded-full', state === 'full' ? 'bg-destructive' : state === 'warning' ? 'bg-warning' : 'bg-primary')}
            style={{ width: `${percent}%` }}
          />
        </div>
      </div>
      <Link to="/settings?tab=mail" className={cn(ROW, 'text-muted-foreground hover:bg-accent hover:text-foreground')}>
        <Settings className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="flex-1">Mail settings</span>
      </Link>
    </div>
  );
}

/**
 * The folder column on a laptop: New email, the address, the six folders, the
 * shared inboxes under "Shared with you", and Mail settings at its foot. One
 * nav for the person's own mail and shared inboxes; somebody else's mailbox is
 * a view of its own, under a switcher that says whose it is.
 */
export function FolderNav({
  box,
  boxes,
  q,
  onCompose,
}: {
  box: string;
  boxes: MailBox[];
  q: string;
  onCompose: () => void;
}) {
  const current = boxes.find((b) => b.id === box) ?? boxes[0];
  // Only a mailbox of the person's own: somebody with shared inboxes alone has none.
  const own = boxes.find(isOwn);
  const shared = boxes.filter(isShared);
  const readOnly = boxes.filter(readOnlyOthers);
  const another = !!current && readOnlyOthers(current);

  return (
    <nav
      aria-label="Mail folders"
      className="hidden min-h-0 w-56 shrink-0 flex-col gap-0.5 overflow-y-auto border-r border-border bg-muted/40 p-3 lg:flex 2xl:w-60"
    >
      {another ? (
        <>
          <BoxSwitcher boxes={boxes} current={current} q={q} />
          {current.address && <p className="truncate px-3 pb-1 pt-2 text-caption font-medium text-muted-foreground">{current.address}</p>}
          {folders(current, q, boxName(current))}
          <OtherFolders box={current} q={q} />
        </>
      ) : (
        <>
          {/* Nobody who may only read gets New email. */}
          {canWrite(boxes) && (
            <Button
              type="button"
              className="mb-3 h-11 w-full justify-start gap-2 rounded-xl bg-primary-subtle text-body font-semibold text-primary-subtle-foreground shadow-raised hover:bg-primary-subtle/80"
              onClick={onCompose}
              {...shortcutHint('mail.compose', 'New email')}
            >
              <PenLine aria-hidden="true" />
              <span className="flex-1 text-left">New email</span>
              <Kbd className="hidden xl:inline-flex" aria-hidden="true">c</Kbd>
            </Button>
          )}
          {own && (
            <>
              {own.address && <p className="truncate px-3 pb-1 text-caption font-medium text-muted-foreground">{own.address}</p>}
              {folders(own, q)}
              <ScheduledLink box={own.id} />
              <OtherFolders box={own} q={q} />
            </>
          )}
          {shared.length > 0 && (
            <>
              <h2 className={cn('px-3 pb-1 text-caption font-semibold text-muted-foreground', own && 'mt-4')}>Shared with you</h2>
              <ul className="space-y-0.5">
                {shared.map((b) => (
                  <SharedEntry key={b.id} box={b} open={b.id === box} q={q} />
                ))}
              </ul>
            </>
          )}
          {readOnly.length > 0 && (
            <>
              <h2 className={cn('px-3 pb-1 text-caption font-semibold text-muted-foreground', (own || shared.length > 0) && 'mt-4')}>Read-only</h2>
              <ul className="space-y-0.5">
                {readOnly.map((b) => (
                  <SharedEntry key={b.id} box={b} open={false} q={q} />
                ))}
              </ul>
            </>
          )}
        </>
      )}
      <div className="flex-1" />
      <SettingsLink />
    </nav>
  );
}

/** A mailbox as a chip at the top of the phone's folder picker. */
function BoxChip({ b, current, q, onPick }: { b: MailBox; current: boolean; q: string; onPick: () => void }) {
  const unread = inboxUnread(b);
  const name = isOwn(b) ? 'My mail' : readOnlyOthers(b) ? bareName(b.name || b.address || 'Mailbox') : boxName(b);
  return (
    <Link
      to={mailHref(b.id, 'inbox', undefined, q)}
      onClick={onPick}
      aria-current={current ? 'true' : undefined}
      className={cn(
        'inline-flex h-11 shrink-0 items-center gap-1.5 rounded-full border px-4 text-small font-semibold',
        current ? 'border-primary/40 bg-primary-subtle text-primary-subtle-foreground' : 'border-border text-foreground hover:bg-accent'
      )}
    >
      {readOnlyOthers(b) && <Eye className="h-4 w-4 text-destructive" aria-hidden="true" />}
      {name}
      {unread > 0 && (
        <>
          <span aria-hidden="true">{badgeText(unread)}</span>
          <span className="sr-only">, {unread} unread</span>
        </>
      )}
    </Link>
  );
}

/**
 * On a phone: the open folder's name is the page's title, and tapping it opens
 * the mailboxes and folders right under it (PhoneMailFolders board). Picking
 * one closes it.
 */
export function PhoneFolderPicker({ box, boxes, folder, q }: { box: string; boxes: MailBox[]; folder: FolderKey; q: string }) {
  const [open, setOpen] = useState(false);
  const current = boxes.find((b) => b.id === box) ?? boxes[0];
  const picked = () => setOpen(false);
  const many = boxes.length > 1;
  const ordered = [...boxes.filter(isOwn), ...boxes.filter(isShared), ...boxes.filter(readOnlyOthers)];
  const title = folderLabel(folder, current?.otherFolders?.map((f) => ({ id: f.id, name: f.name })));
  return (
    <Popover open={open} onOpenChange={setOpen}>
      {/* The list behind the open picker is dimmed (PhoneMailFolders board). */}
      {open &&
        createPortal(
          <div data-testid="phone-folders-dim" aria-hidden="true" className="fixed inset-0 z-40 bg-black/30 animate-in fade-in-0 lg:hidden" />,
          document.body
        )}
      <PopoverTrigger asChild>
        <Button
          variant="ghost"
          data-testid="phone-folders"
          aria-label={`${title}. Choose a folder${many ? ' or mailbox' : ''}`}
          className="-ml-2 h-11 min-w-0 max-w-full gap-1 px-2 text-title font-bold"
        >
          <span className="truncate">{title}</span>
          <ChevronDown className={cn('transition-transform', open && 'rotate-180')} aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" sideOffset={2} collisionPadding={8} className="w-[calc(100vw-1rem)] max-w-sm p-2">
        <nav aria-label="Mail folders" className="flex max-h-[70vh] flex-col gap-0.5 overflow-y-auto">
          {many && (
            <div className="flex gap-2 overflow-x-auto px-1 pb-2 [scrollbar-width:none]" role="group" aria-label="Mailboxes">
              {ordered.map((b) => (
                <BoxChip key={b.id} b={b} current={b.id === current?.id} q={q} onPick={picked} />
              ))}
            </div>
          )}
          {current?.address && <p className="truncate px-3 pb-1 text-caption text-muted-foreground">{current.address}</p>}
          <div className="contents" onClick={picked}>
            {folders(current, q, current && !isOwn(current) ? boxName(current) : undefined, false, true)}
            {current && isOwn(current) && <ScheduledLink box={current.id} roomy />}
            <OtherFolders box={current} q={q} />
          </div>
        </nav>
      </PopoverContent>
    </Popover>
  );
}

/** A folder's path that wraps after a "/" before it breaks inside a name: "Imported from Gmail/Work/" then "2024". */
function PathName({ name }: { name: string }) {
  const parts = name.split('/');
  return (
    <>
      {parts.map((p, i) => (
        <Fragment key={i}>
          {p}
          {i < parts.length - 1 && (
            <>
              /<wbr />
            </>
          )}
        </Fragment>
      ))}
    </>
  );
}
