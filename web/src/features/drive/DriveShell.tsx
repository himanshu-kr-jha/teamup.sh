import { useEffect, useRef, useState } from 'react';
import { Link, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { BuildingComplex, Clock, HardDrive, MessagesSquare, Search, Star, Trash, Users, UsersRound, X } from 'lucide-react';
import { create } from 'zustand';
import { Button, IconButton } from '@teamup/ui/button';
import { Input } from '@teamup/ui/input';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { useStorageMe } from '@/features/storage/api';
import { stateOf, usageLine, usedPercent } from '@/features/storage/storage';
import { apiErrorMessage } from '@/shared/api/errors';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';
import { driveApi, driveLink, refreshDrive, useSpaces } from './api';
import { UNDO_MS } from './drive';
import { searchHref } from './find';
import { NewMenu, useDriveNew } from './NewMenu';
import { UploadPanel } from './UploadPanel';
import { bindUploads } from './uploads';

// Drive's files are opened through Drive, by item id, never by storage key.
const driveFileLinks: FileLinks = (file, inline) => driveLink(file.objectKey, inline);

interface UndoState {
  ids: string[];
  serial: number;
  show: (ids: string[]) => void;
  clear: () => void;
}

/** What was last moved to the trash, while it can still be taken back. */
export const useUndoTrash = create<UndoState>((set) => ({
  ids: [],
  serial: 0,
  show: (ids) => set((s) => ({ ids, serial: s.serial + 1 })),
  clear: () => set({ ids: [] }),
}));

/** "Moved to trash." with Undo, for ten seconds. */
function UndoToast() {
  const { ids, serial, clear } = useUndoTrash();
  const client = useQueryClient();
  const toast = useToast();

  useEffect(() => {
    if (ids.length === 0) return;
    const timer = setTimeout(clear, UNDO_MS);
    return () => clearTimeout(timer);
  }, [ids, serial, clear]);

  if (ids.length === 0) return null;
  const undo = async () => {
    clear();
    try {
      await driveApi.restore(ids);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not take that back. It is in the trash.'));
    }
    void refreshDrive(client);
  };
  return (
    <div
      role="status"
      className="absolute bottom-24 left-1/2 z-30 flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-popover py-2 pl-4 pr-2 text-small text-popover-foreground shadow-menu lg:bottom-6"
    >
      <Trash className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span>Moved to trash.</span>
      <Button variant="ghost" size="sm" className="font-semibold text-primary hover:text-primary" onClick={() => void undo()}>
        Undo
      </Button>
    </div>
  );
}

/** How long typing rests before the results follow it. */
const SEARCH_PAUSE_MS = 300;

/**
 * The search box at the top of Drive. Typing shows the results at
 * /drive/search?q= after a short pause, without pressing Enter; opening that
 * address fills the box. On a phone it opens from the Search button and can
 * be closed again.
 */
function DriveSearch({ phone, autoFocus, onClose }: { phone: boolean; autoFocus: boolean; onClose: () => void }) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const [params] = useSearchParams();
  const onResults = pathname === '/drive/search';
  const shownQ = onResults ? (params.get('q') ?? '') : '';
  const [text, setText] = useState(shownQ);
  const sent = useRef(shownQ);
  const timer = useRef<ReturnType<typeof setTimeout>>();

  // The address is the truth: a search opened by its link, Back, or leaving
  // the results puts its words in the box, unless they are what was just typed.
  useEffect(() => {
    if (shownQ !== sent.current) {
      sent.current = shownQ;
      setText(shownQ);
    }
  }, [shownQ]);
  useEffect(() => () => clearTimeout(timer.current), []);

  const go = (q: string) => {
    clearTimeout(timer.current);
    if (q === sent.current && (onResults || q.trim() === '')) return;
    sent.current = q;
    if (q.trim() === '') {
      if (onResults) void navigate('/drive', { replace: true });
      return;
    }
    void navigate(searchHref(q), { replace: onResults });
  };

  return (
    <div role="search" className="flex shrink-0 items-center gap-2 border-b border-border px-4 py-2 lg:px-6 lg:py-3">
      <div className="relative min-w-0 max-w-xl flex-1">
        <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <Input
          type="search"
          enterKeyHint="search"
          aria-label="Search Drive"
          placeholder="Search Drive"
          autoFocus={autoFocus}
          value={text}
          onChange={(e) => {
            const q = e.target.value;
            setText(q);
            clearTimeout(timer.current);
            timer.current = setTimeout(() => go(q), SEARCH_PAUSE_MS);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') go(text);
            if (e.key === 'Escape' && phone) onClose();
          }}
          className="h-10 pl-9 text-body lg:h-9 lg:text-small"
        />
      </div>
      {phone && (
        <IconButton label="Close search" className="size-11 shrink-0" onClick={onClose}>
          <X aria-hidden="true" />
        </IconButton>
      )}
    </div>
  );
}

/**
 * A section of Drive: My files, Shared with me, Shared in conversations, the
 * trash, or a team's or the organization's folder, named by its root's id.
 */
type Section = 'mine' | 'recent' | 'starred' | 'shared' | 'conversations' | 'trash' | (string & {});

/** Which section a folder or file belongs to: anything but the trash and the conversations' files, which are not folders. */
export type FolderSection = Exclude<Section, 'trash' | 'conversations'>;

interface SectionState {
  /** Your own, somebody else's shared with you, or a team or organization folder's root id. */
  section: FolderSection;
  set: (section: FolderSection) => void;
}

/** Set by the folder page, so a folder is shown under the section it is in. */
export const useDriveSection = create<SectionState>((set) => ({
  section: 'mine',
  set: (section) => set({ section }),
}));

/** A place in Drive's column: a section, a team's folder or the organization's. A chip on a phone, a line on a laptop. */
function PlaceLink({ to, label, current, icon: Icon }: { to: string; label: string; current: boolean; icon: typeof HardDrive }) {
  const ref = useRef<HTMLAnchorElement>(null);
  // In the phone's row of chips the open one is brought into sight, so it is never scrolled off the edge.
  useEffect(() => {
    if (current && !window.matchMedia('(min-width: 1024px)').matches) ref.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [current]);
  return (
    <Link
      ref={ref}
      to={to}
      aria-current={current ? 'page' : undefined}
      title={label}
      className={cn(
        'flex min-h-11 min-w-0 shrink-0 items-center gap-2 rounded-full border px-3.5 text-small font-medium leading-tight transition-colors duration-fast',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
        'lg:min-h-9 lg:w-full lg:rounded-md lg:border-0 lg:px-3',
        current
          ? 'border-primary bg-primary text-primary-foreground lg:bg-primary-subtle lg:font-semibold lg:text-primary-subtle-foreground'
          : 'border-border text-foreground hover:bg-accent lg:text-muted-foreground lg:hover:text-foreground'
      )}
    >
      <Icon className="size-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 whitespace-nowrap lg:truncate">{label}</span>
    </Link>
  );
}

const SECTIONS: { key: Section; to: string; label: string; icon: typeof HardDrive }[] = [
  { key: 'mine', to: '/drive', label: 'My files', icon: HardDrive },
  { key: 'recent', to: '/drive/recent', label: 'Recent', icon: Clock },
  { key: 'starred', to: '/drive/starred', label: 'Starred', icon: Star },
  { key: 'shared', to: '/drive/shared', label: 'Shared with me', icon: Users },
  { key: 'conversations', to: '/drive/conversations', label: 'Shared in conversations', icon: MessagesSquare },
  { key: 'trash', to: '/drive/trash', label: 'Trash', icon: Trash },
];

/** How much of the person's storage is used: the words, and a bar when there is a limit. */
function StorageMeter() {
  const { data: me } = useStorageMe();
  const percent = me ? usedPercent(me.usedBytes, me.quotaBytes) : 0;
  const state = me ? stateOf(me.usedBytes, me.quotaBytes) : 'ok';
  return (
    <div className="mt-auto shrink-0 space-y-2 border-t border-border px-5 py-4">
      <p data-testid="drive-storage" className="text-caption text-muted-foreground">
        {me ? usageLine(me.usedBytes, me.quotaBytes) : '\u00a0'}
      </p>
      {/* Its room is kept while the figures load, so nothing moves. */}
      <div
        role={me?.quotaBytes != null ? 'progressbar' : undefined}
        aria-label={me?.quotaBytes != null ? 'Storage used' : undefined}
        aria-valuemin={me?.quotaBytes != null ? 0 : undefined}
        aria-valuemax={me?.quotaBytes != null ? 100 : undefined}
        aria-valuenow={me?.quotaBytes != null ? percent : undefined}
        className={cn('h-1.5 overflow-hidden rounded-full bg-muted', me?.quotaBytes == null && 'invisible')}
      >
        <div
          className={cn('h-full rounded-full', state === 'full' ? 'bg-destructive' : state === 'warning' ? 'bg-warning' : 'bg-primary')}
          style={{ width: `${percent}%` }}
        />
      </div>
    </div>
  );
}

/**
 * Drive: New, the sections, the team folders and the storage meter down the
 * left on a laptop, as one row of chips that scrolls sideways on a phone; the
 * open place beside them; and the upload panel, which stays while somebody
 * moves between folders.
 */
export function DriveShell() {
  const client = useQueryClient();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  useEffect(() => bindUploads(client), [client]);
  const laptop = useMediaQuery('(min-width: 1024px)');
  const newActions = useDriveNew((s) => s.actions);
  // On a phone the search box takes room only once asked for, or while its results are open.
  const [searching, setSearching] = useState(false);

  const inSearch = pathname === '/drive/search';
  const showSearch = laptop || searching || inSearch;
  const closeSearch = () => {
    setSearching(false);
    if (inSearch) void navigate('/drive');
  };
  const folderSection = useDriveSection((s) => s.section);
  const spaces = useSpaces();
  const teams = spaces.data?.teams ?? [];
  // Search results span every section, so none of them is current there.
  const here: Section | null = inSearch
    ? null
    : pathname.startsWith('/drive/trash')
      ? 'trash'
      : pathname.startsWith('/drive/shared')
        ? 'shared'
        : pathname.startsWith('/drive/recent')
          ? 'recent'
          : pathname.startsWith('/drive/starred')
            ? 'starred'
        : pathname.startsWith('/drive/conversations')
          ? 'conversations'
          : folderSection;

  return (
    <FileLinksContext.Provider value={driveFileLinks}>
      <div className="relative flex h-full min-w-0 flex-col lg:flex-row">
        <aside className="shrink-0 border-b border-border bg-background lg:flex lg:w-60 lg:flex-col lg:border-b-0 lg:border-r">
          {laptop && (
            // The room for New is kept where nothing can be added, so the sections never move.
            <div className="shrink-0 px-3 pb-2 pt-4">
              {newActions ? <NewMenu actions={newActions} className="shadow-raised" /> : <div className="h-10" aria-hidden="true" />}
            </div>
          )}
          <div className="flex min-w-0 items-center lg:min-h-0 lg:flex-1 lg:flex-col lg:items-stretch">
            <nav aria-label="Drive sections" className="flex min-w-0 flex-1 lg:min-h-0 lg:flex-col">
              <div
                data-scroll-x
                className="flex min-w-0 flex-1 items-center gap-2 overflow-x-auto px-3 py-2 lg:flex-col lg:items-stretch lg:gap-0.5 lg:overflow-y-auto lg:overflow-x-visible lg:py-1"
              >
              {SECTIONS.map((s) => (
                <PlaceLink key={s.to} to={s.to} label={s.label} icon={s.icon} current={s.key === here} />
              ))}
              {teams.length > 0 && (
                <h2 className="sr-only lg:not-sr-only lg:px-3 lg:pb-1 lg:pt-5 lg:text-caption lg:font-semibold lg:text-muted-foreground">Team folders</h2>
              )}
              {teams.map((t) => (
                <PlaceLink key={t.teamId} to={`/drive/folder/${t.rootId}`} label={t.name} current={here === t.rootId} icon={UsersRound} />
              ))}
              {spaces.data && (
                <div className={cn('flex shrink-0 lg:block', 'lg:mt-3 lg:border-t lg:border-border lg:pt-3')}>
                  <PlaceLink
                    to={`/drive/folder/${spaces.data.organization}`}
                    label="Organization"
                    current={here === spaces.data.organization}
                    icon={BuildingComplex}
                  />
                </div>
              )}
              </div>
            </nav>
            {!laptop && (
              <div className="flex shrink-0 items-center border-l border-border px-1">
                <IconButton
                  variant={showSearch ? 'secondary' : 'ghost'}
                  label="Search"
                  title="Search Drive"
                  aria-expanded={showSearch}
                  className="size-11"
                  onClick={() => (showSearch ? closeSearch() : setSearching(true))}
                >
                  <Search aria-hidden="true" />
                </IconButton>
              </div>
            )}
          </div>
          {laptop && <StorageMeter />}
        </aside>
        <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
          {showSearch && <DriveSearch phone={!laptop} autoFocus={!laptop && searching && !inSearch} onClose={closeSearch} />}
          <Outlet />
        </div>
        <UndoToast />
        <UploadPanel />
      </div>
    </FileLinksContext.Provider>
  );
}
