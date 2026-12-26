import { useEffect, useRef, useState } from 'react';
import { Link, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { BuildingComplex, HardDrive, MessagesSquare, Search, Trash, Users, UsersRound, X } from 'lucide-react';
import { create } from 'zustand';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { FileLinksContext, type FileLinks } from '@/features/files/fileLinks';
import { useStorageMe } from '@/features/storage/api';
import { usageLine } from '@/features/storage/storage';
import { apiErrorMessage } from '@/shared/api/errors';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { driveApi, driveLink, refreshDrive, useSpaces } from './api';
import { UNDO_MS } from './drive';
import { searchHref } from './find';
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
      className="absolute bottom-20 left-1/2 z-30 flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-card px-4 py-2 text-sm shadow-lg lg:bottom-6"
    >
      <Trash className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span>Moved to trash.</span>
      <Button variant="ghost" size="sm" className="h-8" onClick={() => void undo()}>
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
    <div role="search" className="flex shrink-0 items-center gap-2 border-b border-border px-4 py-2 lg:px-6">
      <div className="relative min-w-0 max-w-xl flex-1">
        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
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
          className="h-9 pl-9"
        />
      </div>
      {phone && (
        <Button variant="ghost" size="icon" className="h-9 w-9 shrink-0" aria-label="Close search" onClick={onClose}>
          <X className="h-4 w-4" aria-hidden="true" />
        </Button>
      )}
    </div>
  );
}

/**
 * A section of Drive: My files, Shared with me, Shared in conversations, the
 * trash, or a team's or the organization's folder, named by its root's id.
 */
type Section = 'mine' | 'shared' | 'conversations' | 'trash' | (string & {});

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

/** One team's folder, or the organization's, in the sections. */
function SpaceLink({ to, label, current, icon: Icon }: { to: string; label: string; current: boolean; icon: typeof HardDrive }) {
  return (
    <Link
      to={to}
      aria-current={current ? 'page' : undefined}
      title={label}
      className={cn(
        'flex min-h-10 min-w-0 max-w-[14rem] shrink-0 items-center gap-2 rounded-md px-3 py-2 text-sm font-medium leading-tight transition-colors lg:max-w-none',
        current ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
      )}
    >
      <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 truncate">{label}</span>
    </Link>
  );
}

const SECTIONS: { key: Section; to: string; label: string; icon: typeof HardDrive }[] = [
  { key: 'mine', to: '/drive', label: 'My files', icon: HardDrive },
  { key: 'shared', to: '/drive/shared', label: 'Shared with me', icon: Users },
  { key: 'conversations', to: '/drive/conversations', label: 'Shared in conversations', icon: MessagesSquare },
  { key: 'trash', to: '/drive/trash', label: 'Trash', icon: Trash },
];

/**
 * Drive: the sections down the left on a laptop, as a picker along the top on
 * a phone, with the storage line at the foot; the open place beside them; and
 * the upload panel, which stays while somebody moves between folders.
 */
export function DriveShell() {
  const client = useQueryClient();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const { data: me } = useStorageMe();
  useEffect(() => bindUploads(client), [client]);
  const laptop = useMediaQuery('(min-width: 1024px)');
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
        : pathname.startsWith('/drive/conversations')
          ? 'conversations'
          : folderSection;

  return (
    <FileLinksContext.Provider value={driveFileLinks}>
      <div className="relative flex h-full min-w-0 flex-col lg:flex-row">
        <aside className="shrink-0 border-b border-border bg-card lg:flex lg:w-56 lg:flex-col lg:border-b-0 lg:border-r">
          <nav aria-label="Drive sections" className="flex flex-col gap-1 p-2 lg:min-h-0 lg:flex-1 lg:overflow-y-auto">
            {/* Two by two on a phone, as equal tiles with their icons; one row on a tablet; down the side on a laptop. */}
            <div className="grid min-w-0 auto-rows-fr grid-cols-2 gap-1.5 sm:flex sm:gap-1 lg:flex-col">
              {SECTIONS.map((s) => {
                const current = s.key === here;
                return (
                  <Link
                    key={s.to}
                    to={s.to}
                    aria-current={current ? 'page' : undefined}
                    className={cn(
                      'flex min-h-11 min-w-0 items-center gap-2 rounded-md border px-3 py-1.5 text-left text-[13px] font-medium leading-tight transition-colors',
                      'sm:min-h-10 sm:flex-1 sm:justify-center sm:border-0 sm:text-center sm:text-sm lg:flex-none lg:justify-start lg:py-2 lg:text-left',
                      current
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border text-muted-foreground hover:bg-accent hover:text-accent-foreground'
                    )}
                  >
                    <s.icon className="h-4 w-4 shrink-0" aria-hidden="true" />
                    <span className="min-w-0">{s.label}</span>
                  </Link>
                );
              })}
            </div>
            {/* The team folders and the organization folder: a list on a laptop, a row that scrolls sideways on a phone,
                with Search at its end, where it stays while the row scrolls. */}
            <div className="flex min-w-0 items-center gap-1 lg:block">
              <div
                data-scroll-x
                className="-ml-2 flex min-w-0 flex-1 items-center gap-1 overflow-x-auto pl-2 pr-2 lg:ml-0 lg:mt-4 lg:flex-col lg:items-stretch lg:overflow-visible lg:pl-0 lg:pr-0"
              >
                {teams.length > 0 && (
                  <h2 className="sr-only lg:not-sr-only lg:px-3 lg:pb-1 lg:text-xs lg:font-medium lg:uppercase lg:tracking-wide lg:text-muted-foreground">
                    Team folders
                  </h2>
                )}
                {teams.map((t) => (
                  <SpaceLink key={t.teamId} to={`/drive/folder/${t.rootId}`} label={t.name} current={here === t.rootId} icon={UsersRound} />
                ))}
                {spaces.data && (
                  <div className={cn('flex shrink-0 lg:block', teams.length > 0 && 'lg:mt-3 lg:border-t lg:border-border lg:pt-3')}>
                    <SpaceLink
                      to={`/drive/folder/${spaces.data.organization}`}
                      label="Organization"
                      current={here === spaces.data.organization}
                      icon={BuildingComplex}
                    />
                  </div>
                )}
              </div>
              {!laptop && (
                <div className="flex shrink-0 items-center border-l border-border pl-1">
                  <Button
                    variant={showSearch ? 'secondary' : 'ghost'}
                    size="icon"
                    aria-label="Search"
                    aria-expanded={showSearch}
                    title="Search Drive"
                    className="h-10 w-10"
                    onClick={() => (showSearch ? closeSearch() : setSearching(true))}
                  >
                    <Search className="h-4 w-4" aria-hidden="true" />
                  </Button>
                </div>
              )}
            </div>
          </nav>
          <p data-testid="drive-storage" className="mt-auto hidden border-t border-border p-4 text-xs text-muted-foreground lg:block">
            {me ? usageLine(me.usedBytes, me.quotaBytes) : ' '}
          </p>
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
