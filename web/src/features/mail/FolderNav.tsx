import { Fragment, useEffect, useId, useRef, useState, type RefObject } from 'react';
import { NavLink, useNavigate } from 'react-router-dom';
import { Archive, ChevronDown, Eye, FileText, Folder, Inbox, MailX, PenLine, Send, Trash, UserRoundX, UsersRound, type LucideIcon } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { cn } from '@/shared/utils/cn';
import { badgeText } from '@/features/chat/useUnreadChats';
import { FOLDER_LABEL, FOLDER_ROLES, mailHref, otherFolderKey, type FolderRole } from './list';
import type { MailBox, MailFolder } from './readApi';
import { accessTitle, bareName, untilWords } from './access';
import { canWrite, isAccess, isOwn, isShared } from './shared';

const ICONS: Record<FolderRole, LucideIcon> = {
  inbox: Inbox,
  sent: Send,
  drafts: FileText,
  archive: Archive,
  junk: MailX,
  trash: Trash,
};

/** What a screen reader hears for a folder: nested under a shared inbox, it says whose. */
function FolderLink({
  box,
  role,
  folder,
  q,
  of,
  nested,
}: {
  box: string;
  role: FolderRole;
  folder?: MailFolder;
  q: string;
  /** The shared inbox it belongs to, said in words so two Inboxes are never one name. */
  of?: string;
  nested?: boolean;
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
          'flex shrink-0 items-center gap-2 rounded-full border px-3 py-1.5 text-sm font-medium transition-colors lg:w-full lg:rounded-lg lg:border-transparent lg:py-2',
          nested && 'lg:py-1.5 lg:pl-8',
          isActive
            ? 'border-primary/30 bg-primary/10 text-primary lg:bg-primary lg:text-primary-foreground'
            : 'border-border text-muted-foreground hover:bg-accent hover:text-accent-foreground lg:border-transparent'
        )
      }
    >
      <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="lg:flex-1">{FOLDER_LABEL[role]}</span>
      {unread > 0 && (
        <>
          <span className="rounded-full bg-primary/15 px-1.5 text-xs font-semibold tabular-nums lg:bg-transparent" aria-hidden="true">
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

function folders(box: MailBox | undefined, q: string, of?: string, nested?: boolean) {
  // An opened mailbox shows no Junk: spam is not shown there.
  return FOLDER_ROLES.filter((role) => !(role === 'junk' && isAccess(box))).map((role) => (
    <FolderLink key={role} box={box?.id ?? ''} role={role} folder={box?.folders.find((f) => f.role === role)} q={q} of={of} nested={nested} />
  ));
}

/** Whether the screen is a laptop's, where the column has room to show the other folders open. */
function wideScreen(): boolean {
  return typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia('(min-width: 1024px)').matches;
}

const ROW_FADE = 'linear-gradient(to right, #000 calc(100% - 2.5rem), transparent)';

/** Whether the row of chips goes on past its right edge (a phone's; the laptop's column never scrolls sideways). */
function useHiddenToTheRight(ref: RefObject<HTMLElement | null>): boolean {
  const [hidden, setHidden] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setHidden(el.scrollLeft + el.clientWidth < el.scrollWidth - 2);
    measure();
    el.addEventListener('scroll', measure, { passive: true });
    const resize = typeof ResizeObserver === 'function' ? new ResizeObserver(measure) : null;
    resize?.observe(el);
    // Chips come and go (Other folders opening) without the row itself changing size.
    const mutations = typeof MutationObserver === 'function' ? new MutationObserver(measure) : null;
    mutations?.observe(el, { childList: true, subtree: true });
    return () => {
      el.removeEventListener('scroll', measure);
      resize?.disconnect();
      mutations?.disconnect();
    };
  }, [ref]);
  return hidden;
}

/**
 * The mailbox's folders besides the six (an import's, a mail app's), by path: open on a laptop, collapsed on a
 * phone, where they would crowd the row of chips.
 */
function OtherFolders({ box, q }: { box: MailBox | undefined; q: string }) {
  const [open, setOpen] = useState(wideScreen);
  const listId = useId();
  const toggle = useRef<HTMLButtonElement>(null);
  const others = box?.otherFolders ?? [];
  if (!box || others.length === 0) return null;
  return (
    <div role="group" aria-label="Other folders" data-testid="other-folders" className="contents lg:mt-3 lg:block lg:space-y-1">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        ref={toggle}
        onClick={() => {
          // On a phone the folders open to the right of this chip, out of sight: bring the chip to the
          // row's start so the first of them shows at its edge and the row is seen to scroll.
          if (!open && !wideScreen()) window.setTimeout(() => toggle.current?.scrollIntoView({ inline: 'start', block: 'nearest', behavior: 'smooth' }), 0);
          setOpen((v) => !v);
        }}
        className="flex shrink-0 items-center gap-1 rounded-full border border-border px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-accent hover:text-accent-foreground lg:w-full lg:rounded-lg lg:border-transparent lg:px-3 lg:py-1 lg:text-xs lg:font-semibold"
      >
        <span className="lg:flex-1 lg:text-left">Other folders</span>
        <ChevronDown className={cn('h-4 w-4 shrink-0 transition-transform', open && 'rotate-180')} aria-hidden="true" />
      </button>
      {open && (
      <ul id={listId} className="contents lg:block lg:space-y-1">
        {others.map((f) => (
          <li key={f.id} className="contents lg:block">
            <NavLink
              to={mailHref(box.id, otherFolderKey(f.id), undefined, q)}
              title={f.name}
              className={({ isActive }) =>
                cn(
                  'flex shrink-0 items-center gap-2 rounded-full border px-3 py-1.5 text-sm font-medium transition-colors lg:w-full lg:rounded-lg lg:border-transparent lg:py-2',
                  isActive
                    ? 'border-primary/30 bg-primary/10 text-primary lg:bg-primary lg:text-primary-foreground'
                    : 'border-border text-muted-foreground hover:bg-accent hover:text-accent-foreground lg:border-transparent'
                )
              }
            >
              <Folder className="h-4 w-4 shrink-0" aria-hidden="true" />
              <span className="max-w-[12rem] truncate lg:max-w-none lg:flex-1 lg:line-clamp-3 lg:whitespace-normal lg:break-words">
                <PathName name={f.name} />
              </span>
              {f.unread > 0 && (
                <span className="rounded-full bg-primary/15 px-1.5 text-xs font-semibold tabular-nums lg:bg-transparent">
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

/** A shared inbox, or a mailbox opened or left behind, in the column: its name, its unread count, and its folders under it while it is the one open. */
function SharedEntry({ box, open, q }: { box: MailBox; open: boolean; q: string }) {
  const id = useId();
  const unread = inboxUnread(box);
  const name = boxName(box);
  const Icon = box.kind === 'access' ? Eye : box.kind === 'left' ? UserRoundX : UsersRound;
  const until = box.kind === 'access' ? untilWords(box.until) : '';
  return (
    <li className="space-y-1">
      <NavLink
        to={mailHref(box.id, 'inbox', undefined, q)}
        aria-current={open ? 'true' : undefined}
        aria-describedby={unread > 0 ? id : undefined}
        data-testid={box.kind === 'access' ? 'access-box' : box.kind === 'left' ? 'left-box' : 'shared-box'}
        className={cn(
          'flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-colors',
          open ? 'bg-accent text-foreground' : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
        )}
      >
        <Icon className={cn('h-4 w-4 shrink-0', box.kind === 'access' && 'text-destructive')} aria-hidden="true" />
        <span className="min-w-0 flex-1">
          {box.kind === 'access' || box.kind === 'left' ? (
            // The person's name takes at most two lines, broken between words (the whole name on hover);
            // "(read-only)" or "(left)" has a line of its own.
            <>
              <span className="line-clamp-2 break-normal leading-snug" title={bareName(name)}>
                {bareName(name)}{' '}
              </span>
              <span className="block text-xs font-normal leading-snug">({box.kind === 'access' ? 'read-only' : 'left'})</span>
            </>
          ) : (
            <span className="block truncate">{name}</span>
          )}
          {until && <span className="block text-xs font-normal leading-snug text-muted-foreground">{until}</span>}
        </span>
        {unread > 0 && (
          <>
            <span className="rounded-full bg-primary/15 px-1.5 text-xs font-semibold tabular-nums text-primary" aria-hidden="true">
              {badgeText(unread)}
            </span>
            <span id={id} className="sr-only">
              {unread} unread
            </span>
          </>
        )}
      </NavLink>
      {open && <div className="space-y-1">{folders(box, q, name, true)}</div>}
    </li>
  );
}

/** On a phone: which mailbox is open, and the way to another. A native select, so the phone's own picker opens. */
function BoxPicker({ boxes, current, q }: { boxes: MailBox[]; current: MailBox; q: string }) {
  const navigate = useNavigate();
  const own = boxes.find(isOwn);
  const text = (b: MailBox) => {
    const unread = inboxUnread(b);
    const name = isOwn(b) ? 'My mail' : boxName(b);
    return unread > 0 ? `${name} (${unread})` : name;
  };
  return (
    <div className="relative shrink-0">
      <select
        aria-label="Mailbox"
        data-testid="box-picker"
        value={current.id}
        onChange={(e) => void navigate(mailHref(e.target.value, 'inbox', undefined, q))}
        className="h-9 max-w-[15rem] appearance-none truncate rounded-full border border-primary/30 bg-card py-1.5 pl-3 pr-8 text-sm font-semibold text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {own && <option value={own.id}>{text(own)}</option>}
        {boxes.some(isShared) && (
          <optgroup label="Shared">
            {boxes.filter(isShared).map((b) => (
              <option key={b.id} value={b.id}>
                {text(b)}
              </option>
            ))}
          </optgroup>
        )}
        {boxes.some(readOnlyOthers) && (
          <optgroup label="Read-only">
            {boxes.filter(readOnlyOthers).map((b) => (
              <option key={b.id} value={b.id}>
                {text(b)}
              </option>
            ))}
          </optgroup>
        )}
      </select>
      <ChevronDown className="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
    </div>
  );
}

/**
 * The six folders: a row of chips under the header on a phone, a column on
 * the left of a laptop. One element for both, so there is never a second
 * "Inbox" for a screen reader to find. Shared inboxes come under the person's
 * own folders on a laptop, and in a picker before the chips on a phone.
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
  const nav = useRef<HTMLElement>(null);
  const hidden = useHiddenToTheRight(nav);

  return (
    <nav
      ref={nav}
      aria-label="Mail folders"
      // A row that goes on past the edge fades there, so it shows it scrolls.
      style={hidden ? { maskImage: ROW_FADE, WebkitMaskImage: ROW_FADE } : undefined}
      className="flex shrink-0 items-center gap-2 overflow-x-auto border-b border-border px-3 py-2 [scrollbar-width:none] lg:w-44 lg:flex-col lg:items-stretch 2xl:w-56 lg:gap-1 lg:overflow-y-auto lg:border-b-0 lg:border-r lg:p-3"
    >
      {/* On a laptop Compose tops the column; on a phone it floats over the list (MailPage). Nobody
          who may only read gets it. */}
      {canWrite(boxes) && !isAccess(current) && (
        <Button type="button" className="mb-2 hidden w-full justify-start gap-2 lg:flex" onClick={onCompose} {...shortcutHint('mail.compose', 'Compose')}>
          <PenLine className="h-4 w-4" aria-hidden="true" />
          Compose
        </Button>
      )}
      {shared.length === 0 && readOnly.length === 0 ? (
        <>
          {folders(current, q)}
          <OtherFolders box={current} q={q} />
        </>
      ) : (
        <>
          {/* A phone: the picker, then the open mailbox's folders. */}
          <div className="contents lg:hidden">
            {current && <BoxPicker boxes={boxes} current={current} q={q} />}
            {folders(current, q, current && !isOwn(current) ? boxName(current) : undefined)}
            <OtherFolders box={current} q={q} />
          </div>
          {/* A laptop: the person's own folders, then the shared inboxes. */}
          <div className="hidden lg:contents">
            {own && folders(own, q)}
            {own && <OtherFolders box={own} q={q} />}
            {shared.length > 0 && (
              <>
                <h2 className={cn('px-3 pb-1 text-xs font-semibold text-muted-foreground', own && 'mt-4')}>Shared</h2>
                <ul className="space-y-1">
                  {shared.map((b) => (
                    <SharedEntry key={b.id} box={b} open={b.id === box} q={q} />
                  ))}
                </ul>
              </>
            )}
            {readOnly.length > 0 && (
              <>
                <h2 className={cn('px-3 pb-1 text-xs font-semibold text-muted-foreground', (own || shared.length > 0) && 'mt-4')}>Read-only</h2>
                <ul className="space-y-1">
                  {readOnly.map((b) => (
                    <SharedEntry key={b.id} box={b} open={b.id === box} q={q} />
                  ))}
                </ul>
              </>
            )}
          </div>
        </>
      )}
    </nav>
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
