import { Fragment, useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { BarChart3, FolderGit2, Loader2, Plus, Search, X } from 'lucide-react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { cn } from '@/shared/utils/cn';
import { byName } from '@/shared/utils/peopleSearch';
import { orgApi, projectsApi, tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { useDebounced } from '@/shared/hooks/useDebounced';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { keepShowing, tabScrollLeft } from '@/shared/components/ui/scroll-tabs-list';
import { useAuth } from '@/features/auth/AuthProvider';
import { usePresence } from '@/features/presence/usePresence';
import { useTaskNews } from '@/features/notifications/unreadTasks';
import { hiddenNews, newsFirst } from '@/features/notifications/taskNews';
import { useShortcut, overlayOpen } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { isTypingTarget } from '@/shared/shortcuts/keys';
import { singleKeysOn } from '@/shared/shortcuts/preference';
import { ErrorState, LoadingState } from './dashboard/parts';
import { BoardDnd, centreOnPointer, DraggableTask, DragOverlay, DropColumn, type DragData } from './boardDrag';
import { BlockedOnDialog } from './BlockedOnDialog';
import { liveTaskQuery } from './liveQuery';
import { ownFirst, ownKinds } from './boardFilters';
import { BOARD_PAGE, boardOrder, boardParams, columnOf, moveOnBoard, remainingIn, showMore, withMoved, type BoardPage } from './boardPage';
import {
  BUILT_IN,
  DUE_WORDS,
  MINE_AS_WORDS,
  NO_PROJECT,
  PRIORITIES,
  PRIORITY_WORDS,
  STATUSES,
  addressSaysBoard,
  boardAddress,
  builtInViews,
  chipsFor,
  clearedFilter,
  filterInAddress,
  filterOnSwitch,
  firstView,
  fitToScope,
  isBuiltIn,
  knownProjects,
  projectIds,
  rememberBoard,
  rememberDisplay,
  rememberProjects,
  rememberedBoard,
  rememberedDisplay,
  sameDisplay,
  sameFilter,
  savedViewDef,
  statusTitle,
  viewInAddress,
  withoutChip,
  type BoardDisplay,
  type BoardFilter,
  type GroupBy,
  type Priority,
  type ViewConfig,
  type ViewDef,
} from './boardState';
import { BoardColumns, type BoardGroup } from './BoardColumns';
import { CreateTaskDialog } from './CreateTaskDialog';
import { DisplayMenu } from './DisplayMenu';
import { FilterChips, FilterMenu, type FilterField } from './FilterMenu';
import { TaskCard, type BoardTask, type CardMarks } from './TaskCard';
import { TaskList } from './TaskList';
import { ViewsBar } from './ViewsBar';
import { useSavedViewChanges, useSavedViews } from './useSavedViews';

// Spelled out in full, class by class: Tailwind only generates what it can read
// in the source, so building these by adding '/50' to a name produced nothing.
// Light mode tints the whole column faintly. Dark mode keeps the body neutral
// and gives the header only a soft wash of the status colour: solid -950
// fills were the loudest thing on a dark board.
const STATUS_TINT: Record<string, { head: string; body: string }> = {
  todo: { head: 'bg-gray-100 dark:bg-white/5', body: 'bg-gray-100/50 dark:bg-muted/40' },
  in_progress: { head: 'bg-blue-100 dark:bg-blue-500/15', body: 'bg-blue-100/50 dark:bg-muted/40' },
  in_review: { head: 'bg-purple-100 dark:bg-purple-500/15', body: 'bg-purple-100/50 dark:bg-muted/40' },
  blocked: { head: 'bg-red-100 dark:bg-red-500/15', body: 'bg-red-100/50 dark:bg-muted/40' },
  done: { head: 'bg-green-100 dark:bg-green-500/15', body: 'bg-green-100/50 dark:bg-muted/40' },
};

/** Cards per column when the board is grouped by something other than status, and has to hold them all to group. */
const GROUPED_PAGE = 200;

interface Props {
  /**
   * From the scope the server gave the dashboard, so My team appears for
   * exactly the people the rest of the page treats as managers. Undefined
   * while that is not known yet.
   */
  managesSomebody: boolean | undefined;
  /**
   * Space on a focused card: the quick look, which /tasks mounts beside the
   * board (the card's menu links to it itself). Without one the task opens.
   */
  onPeek?: (task: { id: string; key?: string }) => void;
}

/**
 * The task board: views across the top, one Filter and one Display button,
 * chips for every filter that is on, and the columns.
 */
export function BoardView({ managesSomebody, onPeek }: Props) {
  const { user } = useAuth();
  const userId = user?.id;
  const navigate = useNavigate();
  const toast = useToast();
  const queryClient = useQueryClient();
  const presence = usePresence();
  const [params, setParams] = useSearchParams();
  const managed = managesSomebody === true;
  const known = managesSomebody !== undefined;

  // ---- Which view, and which filters -------------------------------------

  const savedQuery = useSavedViews();
  const savedViews = useMemo(() => (savedQuery.data ?? []).map(savedViewDef), [savedQuery.data]);
  const views = useMemo(() => builtInViews(managed), [managed]);

  // An address that says nothing about the board opens where this person was
  // last, or where people like them start: the address always wins.
  const addressed = addressSaysBoard(params);
  useEffect(() => {
    if (addressed) return;
    const remembered = rememberedBoard(userId);
    if (!remembered && !known) return;
    const next = remembered ?? new URLSearchParams({ view: firstView(managed) });
    params.forEach((value, key) => key !== 'tab' && next.set(key, value));
    setParams(next, { replace: true });
  }, [addressed, known, managed, userId, params, setParams]);

  const asked = viewInAddress(params);
  const savedAsked = asked && !isBuiltIn(asked) ? savedViews.find((v) => v.id === asked) : undefined;
  const waitingForSaved = !!asked && !isBuiltIn(asked) && !savedAsked && savedQuery.isPending;
  const view: ViewDef = (() => {
    if (savedAsked) return savedAsked;
    if (isBuiltIn(asked)) {
      // My team asked for by somebody who manages nobody is everybody's.
      if (asked === 'team' && known && !managed) return BUILT_IN.all;
      return BUILT_IN[asked];
    }
    return BUILT_IN[firstView(managed)];
  })();

  // A saved view that has gone (deleted on another device) falls back quietly.
  useEffect(() => {
    if (asked && !isBuiltIn(asked) && !savedQuery.isPending && !savedAsked) {
      const start = BUILT_IN[firstView(managed)];
      // Keeping what is not the board's, such as a quick look.
      setParams(boardAddress(start.id, start.filter, start.filter, params), { replace: true });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asked, savedAsked, savedQuery.isPending, managed, setParams]);

  const { data: projectsData, isPending: projectsPending } = useQuery({ queryKey: ['projects'], queryFn: () => projectsApi.list() });
  const projects = useMemo(() => projectsData?.data ?? [], [projectsData]);
  const addressFilter = fitToScope(filterInAddress(params, view.filter), view.scope);
  const filter: BoardFilter = projectsPending ? addressFilter : { ...addressFilter, projects: knownProjects(addressFilter.projects, projects) };

  const setFilter = (next: BoardFilter, opts: { view?: ViewDef } = {}) => {
    const to = opts.view ?? view;
    const fitted = fitToScope(next, to.scope);
    // Replace, so Back leaves the page rather than stepping through every filter tried.
    const address = boardAddress(to.id, fitted, to.filter, params);
    // Choosing a view or a filter is asking to see it, so Updated steps aside.
    address.delete('updated');
    setParams(address, { replace: true });
  };

  // ---- Updated: only the tasks with news for you ---------------------------

  // Every task you have unread news about, wherever it is: the number on
  // Tasks, which the board used to give no way to find.
  const news = useTaskNews();
  const newsCount = news.size;
  const [dragging, setDragging] = useState<DragData | null>(null);
  // News lifts a card to the top of its column, but never while a card is in
  // somebody's hand: the order they are dropping into holds still until then.
  const [inOrder, setInOrder] = useState(news);
  if (!dragging && inOrder !== news) setInOrder(news);
  const updatedOnly = params.get('updated') === '1';
  const setUpdated = (on: boolean) => {
    const next = new URLSearchParams(params);
    if (on) next.set('updated', '1');
    else next.delete('updated');
    setParams(next);
  };
  const pickView = (id: string) => {
    const to = savedViews.find((v) => v.id === id) ?? (isBuiltIn(id) ? BUILT_IN[id] : view);
    setFilter(filterOnSwitch(filter, to), { view: to });
  };

  // Remembered on this device as it changes, the projects apart so the
  // reports share them.
  // My team is only asked of the server once it has said this person manages somebody.
  const waitingForManager = asked === 'team' && !known;
  const resolved = addressed && !waitingForSaved && !waitingForManager;
  const addressKey = params.toString();
  useEffect(() => {
    if (!resolved) return;
    rememberBoard(userId, new URLSearchParams(addressKey));
    if (!projectsPending) rememberProjects(userId, filter.projects);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [resolved, addressKey, userId, projectsPending]);

  // Opened from a project's View tasks: Everything, so nothing is hidden by a
  // remembered My tasks, and it says so when that changed the view.
  const viewBefore = useRef(rememberedBoard(userId)?.get('view') ?? null);
  useEffect(() => {
    const from = params.get('from');
    if (from !== 'project') return;
    const before = viewBefore.current;
    if (before && before !== 'all') toast.success(`Showing Everything, so no task in ${filter.projects.join(', ')} is left out.`);
    const next = new URLSearchParams(params);
    next.delete('from');
    setParams(next, { replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // ---- Display ------------------------------------------------------------

  const [displays, setDisplays] = useState<Record<string, BoardDisplay>>({});
  const display = displays[view.id] ?? rememberedDisplay(userId, view);
  const setDisplay = (next: BoardDisplay) => {
    setDisplays((all) => ({ ...all, [view.id]: next }));
    rememberDisplay(userId, view.id, sameDisplay(next, view.display) ? null : next);
  };
  const groupBy: GroupBy = display.groupBy;

  // ---- What there is to filter by -----------------------------------------

  const { data: labelsData } = useQuery({ queryKey: ['labels'], queryFn: () => tasksApi.listLabels() });
  const labels = useMemo(
    () => ((labelsData?.data ?? []) as { id: string; name: string; color: string }[]).slice().sort((a, b) => a.name.localeCompare(b.name)),
    [labelsData]
  );
  const { data: managedData } = useQuery({ queryKey: ['managed-teams'], queryFn: () => tasksApi.managedTeams(), enabled: managed });
  const managedTeams = useMemo(() => managedData?.data ?? [], [managedData]);
  const { data: usersData } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const people = useMemo(() => {
    if (view.scope === 'team') {
      const teams = filter.teamId === 'all' ? managedTeams : managedTeams.filter((t) => t.id === filter.teamId);
      const byId = new Map<string, { id: string; name: string; email?: string }>();
      teams.forEach((t) => t.members.forEach((m) => byId.set(m.userId, { id: m.userId, name: m.name, email: m.email })));
      return [...byId.values()].sort(byName);
    }
    return ((usersData?.data ?? []) as { id: string; name?: string; email?: string }[])
      .map((u) => ({ id: u.id, name: u.name ?? '', email: u.email }))
      .filter((u) => u.name)
      .sort(byName);
  }, [view.scope, filter.teamId, managedTeams, usersData]);

  const fields: FilterField[] = [
    {
      key: 'projects',
      label: 'Project',
      multi: true,
      searchable: true,
      options: [
        { value: NO_PROJECT, label: 'No project' },
        ...projects
          .slice()
          .sort((a, b) => a.key.localeCompare(b.key))
          .map((p, i) => ({ value: p.key.toUpperCase(), label: p.key, hint: p.name, apart: i === 0 })),
      ],
    },
    ...(view.scope === 'mine'
      ? [{ key: 'mineAs' as const, label: 'Mine as', any: 'all', options: (['all', 'assigned', 'created', 'added'] as const).map((v) => ({ value: v, label: MINE_AS_WORDS[v] })) }]
      : [
          {
            key: 'personId' as const,
            label: 'Assignee',
            searchable: true,
            any: 'all',
            options: people.map((p) => ({ value: p.id, label: p.name, hint: p.email })),
          },
        ]),
    ...(view.scope === 'team' && managedTeams.length > 1
      ? [{ key: 'teamId' as const, label: 'Team', searchable: true, any: 'all', options: managedTeams.map((t) => ({ value: t.id, label: t.name })) }]
      : []),
    ...(labels.length > 0
      ? [{ key: 'labelId' as const, label: 'Label', searchable: labels.length > 8, any: 'all', options: labels.map((l) => ({ value: l.id, label: l.name, dot: l.color })) }]
      : []),
    { key: 'priority', label: 'Priority', any: 'any', options: PRIORITIES.map((p) => ({ value: p, label: PRIORITY_WORDS[p] })) },
    { key: 'due', label: 'Due date', any: 'any', options: (['overdue', 'week', 'none'] as const).map((d) => ({ value: d, label: DUE_WORDS[d] })) },
    { key: 'status', label: 'Status', any: 'all', options: STATUSES.map((s) => ({ value: s.id, label: s.title })) },
  ];

  const chips = chipsFor(filter, view, {
    labelName: (id) => labels.find((l) => l.id === id)?.name,
    personName: (id) => people.find((p) => p.id === id)?.name ?? ((usersData?.data ?? []) as { id: string; name?: string }[]).find((u) => u.id === id)?.name,
    teamName: (id) => managedTeams.find((t) => t.id === id)?.name,
  });

  const modified = view.builtIn ? false : !sameFilter(filter, view.filter) || !sameDisplay(display, view.display);

  // ---- Asking the server --------------------------------------------------

  const [searchQuery, setSearchQuery] = useState('');
  const search = useDebounced(searchQuery.trim(), 250);
  const ids = projectIds(filter.projects, projects);
  // Projects asked for by key wait for the list of projects to say which ids they are.
  const projectsReady = filter.projects.length === 0 || !projectsPending;
  // Updated sets the view's scope and filters aside: news is found wherever
  // it is. The search still narrows it, and the display still lays it out.
  const serverAsk = updatedOnly
    ? { scope: undefined, as: undefined, teamId: undefined }
    : {
        scope: view.scope === 'all' ? undefined : view.scope,
        as: view.scope === 'mine' && filter.mineAs !== 'assigned' ? filter.mineAs : undefined,
        teamId: view.scope === 'team' && filter.teamId !== 'all' ? filter.teamId : undefined,
      };
  const ask = {
    status: updatedOnly ? 'all' : filter.status,
    search,
    labelId: updatedOnly ? 'all' : filter.labelId,
    priority: updatedOnly ? ('any' as const) : filter.priority,
    due: updatedOnly ? ('any' as const) : filter.due,
    projects: updatedOnly ? [] : ids,
    personId: updatedOnly ? undefined : filter.personId,
    sort: display.sort,
    pageSize: groupBy === 'status' ? BOARD_PAGE : GROUPED_PAGE,
    updated: updatedOnly,
  };
  // Showing more of a column, and keeping moved cards in view, last only as
  // long as the board shows the same tasks.
  const showing = JSON.stringify({ ...serverAsk, ...ask });
  const [shownFor, setShownFor] = useState<{ showing: string; shown: Record<string, number> }>({ showing, shown: {} });
  const shown = shownFor.showing === showing ? shownFor.shown : {};
  const [moreOf, setMoreOf] = useState<{ status: string; asked: string } | null>(null);
  const showMoreTo = (status: string, next: Record<string, number>) => {
    setMoreOf({ status, asked: JSON.stringify([showing, next]) });
    setShownFor({ showing, shown: next });
  };
  const more = (status: string) => showMoreTo(status, showMore(shown, status));
  const moved = useRef<{ showing: string; ids: string[] }>({ showing, ids: [] });
  const rememberMoved = (id: string) => {
    const list = moved.current.showing === showing ? moved.current.ids : [];
    moved.current = { showing, ids: withMoved(list, id) };
  };

  const { data: tasksResponse, isLoading, isError, error, refetch, isPlaceholderData: waiting } = useQuery({
    queryKey: ['tasks', 'board', { ...serverAsk, ...ask, shown }],
    queryFn: () =>
      tasksApi.board<BoardTask>({
        ...serverAsk,
        ...boardParams({ ...ask, shown, include: moved.current.showing === showing ? moved.current.ids : [] }),
      }),
    placeholderData: keepPreviousData,
    enabled: resolved && projectsReady,
    ...liveTaskQuery,
  });

  // Live counts on the views that are about trouble, cheap as one card each.
  const countAsk = { projectId: ids.length > 0 ? ids : undefined, limit: 1 };
  const { data: overdueCount } = useQuery({
    queryKey: ['tasks', 'board', 'count', 'overdue', ids],
    queryFn: () => tasksApi.board({ ...countAsk, due: 'overdue' }).then((r) => Object.values(r.data.totals).reduce((a, b) => a + b, 0)),
    enabled: resolved && projectsReady,
    ...liveTaskQuery,
  });
  const { data: blockedCount } = useQuery({
    queryKey: ['tasks', 'board', 'count', 'blocked', ids],
    queryFn: () => tasksApi.board({ ...countAsk, status: 'blocked' }).then((r) => r.data.totals.blocked ?? 0),
    enabled: resolved && projectsReady,
    ...liveTaskQuery,
  });

  const board: BoardPage<BoardTask> | undefined = tasksResponse?.data;
  const loadingMore = waiting && moreOf?.asked === JSON.stringify([showing, shown]) ? moreOf.status : null;
  const tasks = useMemo(() => board?.tasks ?? [], [board]);
  const marks: CardMarks = updatedOnly || view.scope !== 'mine' ? 'own' : filter.mineAs === 'all' ? 'how' : 'none';
  const order = boardOrder(marks === 'own', display.sort, inOrder);
  // News first, as the server pages it, then yours and everybody else's.
  const ordered = (list: BoardTask[]) => {
    const fresh = list.filter((t) => inOrder.has(t.id));
    const rest = list.filter((t) => !inOrder.has(t.id));
    const top = (marks === 'own' ? ownFirst(fresh) : fresh).map((task) => ({ task, after: false }));
    return [...top, ...(marks === 'own' ? withEveryoneElse(ownFirst(rest)) : rest.map((task) => ({ task, after: false })))];
  };

  // ---- Changing tasks -----------------------------------------------------

  const updateTaskMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: Record<string, unknown> }) => tasksApi.update(id, data),
    onMutate: async ({ id, data }) => {
      if (!data?.status) return undefined;
      await queryClient.cancelQueries({ queryKey: ['tasks'] });
      const before = queryClient.getQueriesData({ queryKey: ['tasks'] });
      queryClient.setQueriesData({ queryKey: ['tasks', 'board'] }, (old: { data?: { tasks?: BoardTask[] } } | undefined) => {
        if (!old || !Array.isArray(old.data?.tasks)) return old;
        return { ...old, data: moveOnBoard<BoardTask>(old.data as BoardPage<BoardTask>, id, data.status as string, order) };
      });
      return { before };
    },
    onSuccess: (_task, { id, data }) => {
      if (data?.status) rememberMoved(id);
    },
    onError: (err, _vars, context) => {
      context?.before.forEach(([key, value]) => queryClient.setQueryData(key, value));
      toast.error(apiErrorMessage(err, 'Could not update that task.'));
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['tasks'] }),
  });
  const [blocking, setBlocking] = useState<{ id: string; title: string } | null>(null);
  const changeTask = ({ id, data }: { id: string; data: { status: string } }) => {
    if (data.status === 'blocked') {
      setBlocking({ id, title: tasks.find((t) => t.id === id)?.title ?? 'this task' });
      return;
    }
    updateTaskMutation.mutate({ id, data });
  };
  const draggedTask = dragging ? tasks.find((t) => t.id === dragging.taskId) : undefined;
  const dragData = (task: BoardTask): DragData => ({ taskId: task.id, status: task.status, title: task.title });
  // Dragging changes the status, so it is only for a board in status columns.
  const canDrag = (task: BoardTask) => groupBy === 'status' && task.can?.edit !== false;

  // ---- Groups -------------------------------------------------------------

  const countIn = (status: string) => board?.totals[status] ?? 0;
  const groups: BoardGroup<BoardTask>[] = useMemo(() => {
    if (groupBy === 'status') {
      return STATUSES.map((s) => {
        const items = ordered(columnOf(board, s.id));
        return {
          id: s.id,
          title: s.title,
          items,
          total: countIn(s.id),
          updated: board?.updated?.[s.id] ?? items.filter((i) => news.has(i.task.id)).length,
          dropStatus: s.id,
          ...STATUS_TINT[s.id],
        };
      });
    }
    const by = new Map<string, BoardGroup<BoardTask>>();
    const put = (id: string, make: () => Omit<BoardGroup<BoardTask>, 'items' | 'total'>, task: BoardTask) => {
      if (!by.has(id)) by.set(id, { ...make(), items: [], total: 0 });
      const g = by.get(id)!;
      g.items.push({ task, after: false });
      g.total += 1;
      if (news.has(task.id)) g.updated = (g.updated ?? 0) + 1;
    };
    if (groupBy === 'priority') {
      PRIORITIES.forEach((p) => by.set(p, { id: p, title: PRIORITY_WORDS[p], priority: p, items: [], total: 0 }));
    }
    for (const task of newsFirst(tasks, inOrder)) {
      if (groupBy === 'assignee') {
        put(task.assigneeId ?? 'nobody', () => (task.assigneeId ? { id: task.assigneeId, title: task.assigneeName ?? 'Somebody', person: { id: task.assigneeId, name: task.assigneeName ?? '' } } : { id: 'nobody', title: 'No assignee' }), task);
      } else if (groupBy === 'project') {
        put(task.projectId ?? NO_PROJECT, () => ({ id: task.projectId ?? NO_PROJECT, title: task.projectName || 'No project' }), task);
      } else {
        put(task.priority, () => ({ id: task.priority, title: PRIORITY_WORDS[task.priority as Priority], priority: task.priority as Priority }), task);
      }
    }
    const list = [...by.values()];
    if (groupBy !== 'priority') {
      const last = groupBy === 'assignee' ? 'nobody' : NO_PROJECT;
      list.sort((a, b) => Number(a.id === last) - Number(b.id === last) || a.title.localeCompare(b.title));
    }
    return list;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [board, tasks, groupBy, marks, news, inOrder]);
  const loadedAll = STATUSES.every((s) => remainingIn(board, s.id) === 0);
  const total = STATUSES.reduce((n, s) => n + countIn(s.id), 0);

  const showMoreIn = (group: BoardGroup<BoardTask>) => {
    if (groupBy !== 'status') return null;
    const left = remainingIn(board, group.id);
    if (left === 0) return null;
    return <ShowMore left={left} busy={loadingMore === group.id} onClick={() => more(group.id)} label={group.title} />;
  };

  // ---- Phone: one column at a time ---------------------------------------

  // One layout in the page at a time, so every card is there once: for the
  // keys, for screen readers, and for the work of drawing them.
  const wide = useMediaQuery('(min-width: 768px)');
  const [phoneColumn, setPhoneColumn] = useState<string>('todo');
  const phoneStatus = filter.status !== 'all' ? filter.status : phoneColumn;
  const onPhone = columnOf(board, phoneStatus);
  // The chosen status pill is always wholly in view, as the chosen view is.
  const pillRow = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const row = pillRow.current;
    if (!row) return;
    const show = () => {
      const active = row.querySelector<HTMLElement>('[aria-pressed="true"]');
      if (active) row.scrollTo({ left: tabScrollLeft(row, active) });
    };
    show();
    return keepShowing(row, show);
  }, [phoneStatus, wide, resolved]);

  // ---- Keyboard -----------------------------------------------------------

  const boardRef = useRef<HTMLDivElement>(null);
  const [filterOpen, setFilterOpen] = useState(false);
  const [displayOpen, setDisplayOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  useShortcut('task.new', () => setCreateOpen(true));
  useShortcut('search', () => {
    const box = searchRef.current;
    if (!box?.offsetParent) return false;
    box.focus();
  });
  // The quick look has keys of its own (P, A, D...): while somebody is in it,
  // the board's keys leave the focus where it is.
  const inQuickLook = () => !!(document.activeElement as HTMLElement | null)?.closest?.('[data-testid="quick-look"]');
  useShortcut('board.filter', () => {
    if (inQuickLook()) return false;
    setFilterOpen(true);
  });
  // A chord works while typing, so Shift+V says no to a box or an open dialog itself.
  useShortcut('board.display', (e) => {
    if (isTypingTarget(e.target) || overlayOpen() || !singleKeysOn() || inQuickLook()) return false;
    setDisplayOpen(true);
  });
  const items = () => Array.from(boardRef.current?.querySelectorAll<HTMLElement>('[data-board-item]') ?? []).filter((el) => el.offsetParent);
  const focusedItem = () => (document.activeElement as HTMLElement | null)?.closest<HTMLElement>('[data-board-item]') ?? null;
  // J or K with no card in hand picks up the first; arrows are the page's until then.
  const startKeys = (e: { key: string }) => {
    if (focusedItem() || e.key.startsWith('Arrow') || inQuickLook()) return false;
    items()[0]?.focus();
  };
  useShortcut('board.next', startKeys);
  useShortcut('board.previous', startKeys);
  const peek = (task: { id: string; key?: string }) => (onPeek ? onPeek(task) : navigate(`/tasks/${task.id}`));

  const moveFocus = (from: HTMLElement, key: string) => {
    const all = items();
    const group = from.dataset.group;
    const inGroup = all.filter((el) => el.dataset.group === group);
    const at = inGroup.indexOf(from);
    if (key === 'next' || key === 'previous') {
      const list = display.layout === 'list' ? all : inGroup;
      const i = list.indexOf(from);
      list[key === 'next' ? Math.min(i + 1, list.length - 1) : Math.max(i - 1, 0)]?.focus();
      return;
    }
    const groupsInOrder = [...new Set(all.map((el) => el.dataset.group))];
    const g = groupsInOrder.indexOf(group);
    const target = groupsInOrder[key === 'right' ? g + 1 : g - 1];
    if (target === undefined) return;
    const there = all.filter((el) => el.dataset.group === target);
    there[Math.min(at, there.length - 1)]?.focus();
  };

  const itemKeys = (task: BoardTask) => (e: KeyboardEvent<HTMLElement>) => {
    // Only the card itself, and never while one is being carried.
    if (e.target !== e.currentTarget || dragging || e.altKey || e.ctrlKey || e.metaKey) return;
    const single = singleKeysOn();
    const steps: Record<string, string | undefined> = {
      ArrowDown: 'next',
      ArrowUp: 'previous',
      ArrowLeft: display.layout === 'board' ? 'left' : undefined,
      ArrowRight: display.layout === 'board' ? 'right' : undefined,
      j: single ? 'next' : undefined,
      k: single ? 'previous' : undefined,
    };
    const step = steps[e.key];
    if (step) {
      e.preventDefault();
      moveFocus(e.currentTarget, step);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      navigate(`/tasks/${task.id}`);
    } else if (e.key === ' ' && single) {
      e.preventDefault();
      peek(task);
    }
  };
  const itemProps = (task: BoardTask, group: string) => ({
    'data-board-item': '',
    'data-group': group,
    tabIndex: 0,
    'aria-label': `${task.key ? `${task.key} ` : ''}${task.title}`,
    onKeyDown: itemKeys(task),
  });

  // ---- Saved views --------------------------------------------------------

  const { create, update, remove } = useSavedViewChanges();
  const config = (): ViewConfig => ({ v: 1, scope: view.scope, filter, display });
  const forget = (id: string) => {
    rememberDisplay(userId, id, null);
    setDisplays((all) => {
      const next = { ...all };
      delete next[id];
      return next;
    });
  };

  // ---- Drawing ------------------------------------------------------------

  const card = (task: BoardTask, group: string, surface: 'wide' | 'phone') => (
    <DraggableTask surface={surface} data={dragData(task)} disabled={!canDrag(task)} itemProps={itemProps(task, group)}>
      <TaskCard task={task} onUpdate={changeTask} marks={marks} presence={presence} display={display} />
    </DraggableTask>
  );

  // News the view in front of you does not show: under another view, another
  // project, or a filter. Said once, quietly, with the way to it.
  const hidden = updatedOnly || waiting ? 0 : hiddenNews(newsCount, board?.updated);
  const caughtUp = updatedOnly && !!board && total === 0 && !search;

  const onlyProject = filter.projects.length === 1 && filter.projects[0] !== NO_PROJECT ? projects.find((p) => p.key.toUpperCase() === filter.projects[0]) : undefined;
  const emptyBecauseFiltered = !updatedOnly && !!board && total === 0 && (chips.length > 0 || !!search);

  const viewsBar = (
      <ViewsBar
        views={views}
        saved={savedViews}
        active={view.id}
        counts={{ overdue: overdueCount, blocked: blockedCount }}
        modified={modified}
        onPick={pickView}
        onSaveNew={async (name) => {
          const made = await create.mutateAsync({ name, config: config() });
          const def = savedViewDef(made);
          setParams(boardAddress(def.id, def.filter, def.filter, params), { replace: true });
          toast.success(`Saved “${name}”.`);
        }}
        onSaveChanges={() => {
          update.mutate(
            { id: view.id, config: config() },
            {
              onSuccess: (saved) => {
                forget(saved.id);
                setParams(boardAddress(saved.id, filter, filter, params), { replace: true });
                toast.success(`Saved the changes to “${saved.name}”.`);
              },
              onError: (err) => toast.error(apiErrorMessage(err, 'Could not save the view.')),
            }
          );
        }}
        onRevert={() => {
          forget(view.id);
          setParams(boardAddress(view.id, view.filter, view.filter, params), { replace: true });
        }}
        onRename={async (id, name) => {
          await update.mutateAsync({ id, name });
        }}
        onDelete={(id) => {
          remove.mutate(id, {
            onSuccess: () => {
              forget(id);
              if (id === view.id) pickView(firstView(managed));
              toast.success('View deleted.');
            },
            onError: (err) => toast.error(apiErrorMessage(err, 'Could not delete the view.')),
          });
        }}
      />
  );

  if (!resolved) {
    return <LoadingState label="Loading tasks" />;
  }

  return (
    <div className="flex h-full min-h-0 flex-col bg-background">
      {/* The page's one header: where you are, how it is laid out, and the way to the reports. */}
      <div className="flex shrink-0 items-center gap-2 border-b border-border px-3 py-2 md:gap-3 md:px-6">
        <h1 className="text-xl font-bold">Tasks</h1>
        <div role="radiogroup" aria-label="Layout" className="hidden items-center rounded-md border border-border p-0.5 md:inline-flex">
          {(['board', 'list'] as const).map((mode) => (
            <Button
              key={mode}
              role="radio"
              aria-checked={display.layout === mode}
              variant={display.layout === mode ? 'secondary' : 'ghost'}
              size="sm"
              className="h-7 px-2.5 capitalize"
              onClick={() => setDisplay({ ...display, layout: mode })}
            >
              {mode}
            </Button>
          ))}
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          <Button asChild variant="outline" size="icon" className="shrink-0 lg:hidden" aria-label="Projects">
            <Link to="/projects">
              <FolderGit2 className="h-5 w-5" aria-hidden="true" />
            </Link>
          </Button>
          <Button asChild variant="outline" size="sm" className="hidden h-9 gap-1.5 md:inline-flex">
            <Link to="/tasks/reports">
              <BarChart3 className="h-4 w-4" aria-hidden />
              Reports
            </Link>
          </Button>
          <Button asChild variant="outline" size="icon" className="shrink-0 md:hidden" aria-label="Reports">
            <Link to="/tasks/reports">
              <BarChart3 className="h-5 w-5" aria-hidden />
            </Link>
          </Button>
          <Button className="hidden h-9 md:inline-flex" size="sm" onClick={() => setCreateOpen(true)} {...shortcutHint('task.new', 'New task')}>
            New task
          </Button>
          <Button size="icon" className="shrink-0 md:hidden" aria-label="New task" onClick={() => setCreateOpen(true)}>
            <Plus className="h-5 w-5" />
          </Button>
        </div>
      </div>

      {/* Views, search, Filter and Display; then what is filtered, as chips. */}
      <div className="shrink-0 space-y-2 border-b border-border px-3 py-2 md:px-6">
        {/* A phone has no room for the views beside search, so they have the full width above it. */}
        {!wide && viewsBar}
        <div className="flex items-center gap-2">
          {wide && <div className="min-w-0 flex-1">{viewsBar}</div>}
          <div className="relative min-w-0 flex-1 md:w-44 md:flex-none xl:w-60">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
            <Input
              ref={searchRef}
              placeholder="Search tasks"
              aria-label="Search tasks"
              {...shortcutHint('search', 'Search tasks')}
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape' && searchQuery) {
                  e.preventDefault();
                  setSearchQuery('');
                }
              }}
              className="h-9 pl-9"
            />
          </div>
          {(newsCount > 0 || updatedOnly) && (
            <UpdatedChip count={newsCount} on={updatedOnly} onToggle={() => setUpdated(!updatedOnly)} />
          )}
          {/* On a phone the updated button takes the room, so Filter and Display become icons. */}
          <FilterMenu
            filter={filter}
            fields={fields}
            onChange={(next) => setFilter(next)}
            open={filterOpen}
            onOpenChange={setFilterOpen}
            count={updatedOnly ? 0 : chips.length}
            compact={!wide && (newsCount > 0 || updatedOnly)}
          />
          <DisplayMenu
            compact={!wide && (newsCount > 0 || updatedOnly)}
            display={display}
            base={view.display}
            onChange={setDisplay}
            open={displayOpen}
            onOpenChange={setDisplayOpen}
            groupings={view.scope === 'mine' ? ['status', 'priority', 'project'] : ['status', 'assignee', 'priority', 'project']}
          />
        </div>
        {updatedOnly ? (
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground" role="status" data-testid="updated-notice">
            <span>Only tasks with news for you, from every view and project{search ? ', matching the search' : ''}.</span>
            <button type="button" className="font-medium text-foreground underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded-sm" onClick={() => setUpdated(false)}>
              Show all tasks
            </button>
          </p>
        ) : (
          <FilterChips
            chips={chips}
            onRemove={(chip) => setFilter(withoutChip(filter, chip.key, view))}
            onClear={() => setFilter(clearedFilter(view))}
          />
        )}
        {hidden > 0 && (
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground" role="status" data-testid="hidden-news">
            <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500 dark:bg-amber-400" aria-hidden="true" />
            <span>
              {hidden === 1 ? '1 updated task isn’t in this view' : `${hidden} updated tasks aren’t in this view`} -
            </span>
            <button type="button" className="rounded-sm font-medium text-foreground underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => setUpdated(true)}>
              {hidden === 1 ? 'Show it' : 'Show them'}
            </button>
          </p>
        )}
      </div>

      {blocking && (
        <BlockedOnDialog
          open
          onOpenChange={(open) => !open && setBlocking(null)}
          taskId={blocking.id}
          taskTitle={blocking.title}
          onSave={async (blockedOn) => {
            await tasksApi.update(blocking.id, { status: 'blocked', blockedOn });
            rememberMoved(blocking.id);
            await queryClient.invalidateQueries({ queryKey: ['tasks'] });
            toast.success('Moved to Blocked.');
          }}
        />
      )}

      <BoardDnd
        titleOf={statusTitle}
        onDragStart={setDragging}
        onDragEnd={() => setDragging(null)}
        onMove={({ taskId, to }) => {
          changeTask({ id: taskId, data: { status: to } });
          if (to !== 'blocked') toast.success(`Moved to ${statusTitle(to)}.`);
        }}
      >
        {/* Phone: one column at a time, picked here. */}
        {!wide && (
          <div
            data-no-autoscroll="true"
            data-testid="status-pills"
            ref={pillRow}
            className={cn('flex shrink-0 gap-1 border-b border-border px-3 py-2', dragging ? 'flex-wrap' : 'overflow-x-auto scrollbar-hide')}
          >
            {STATUSES.map((column) => (
              <DropColumn
                as="button"
                surface="phone"
                status={column.id}
                key={column.id}
                onClick={() => {
                  setPhoneColumn(column.id);
                  if (filter.status !== 'all' && filter.status !== column.id) setFilter({ ...filter, status: 'all' });
                }}
                aria-pressed={phoneStatus === column.id}
                overClassName="ring-2 ring-primary ring-offset-1 ring-offset-background scale-105"
                className={cn(
                  'flex shrink-0 items-center gap-1.5 rounded-full px-3 text-xs font-medium transition-all',
                  dragging ? 'min-h-[2.75rem]' : 'min-h-[2.25rem]',
                  phoneStatus === column.id ? 'bg-primary text-primary-foreground' : 'bg-muted text-muted-foreground',
                  dragging && dragging.status !== column.id && phoneStatus !== column.id && 'border border-dashed border-primary/60 bg-primary/5 text-foreground'
                )}
              >
                {column.title}
                <span className={cn('rounded-full px-1.5 text-[11px] tabular-nums', phoneStatus === column.id ? 'bg-primary-foreground/20' : 'bg-background/70')}>
                  {countIn(column.id)}
                </span>
                {(board?.updated?.[column.id] ?? 0) > 0 && (
                  <span className="relative -ml-0.5 h-2 w-2 shrink-0 rounded-full bg-amber-500 ring-2 ring-background dark:bg-amber-400" data-testid="pill-news">
                    <span className="sr-only">, {board?.updated?.[column.id]} updated</span>
                  </span>
                )}
              </DropColumn>
            ))}
          </div>
        )}
        {!wide && dragging && (
          <p className="shrink-0 px-3 pt-2 text-xs text-muted-foreground" aria-hidden="true">
            Drop it on a column above to move it.
          </p>
        )}

        <div
          ref={boardRef}
          className={cn('min-h-0 flex-1 overflow-y-auto p-3 transition-opacity md:overflow-hidden md:p-4 md:px-6', display.layout === 'list' && 'md:overflow-y-auto', waiting && !loadingMore && 'opacity-60')}
          aria-busy={waiting}
          data-testid="board"
        >
          {isLoading || !projectsReady ? (
            <LoadingState label="Loading tasks" />
          ) : isError && !tasksResponse ? (
            <ErrorState error={error} fallback="Could not load tasks." onRetry={() => refetch()} />
          ) : (
            <>
              {caughtUp && (
                <div className="mb-3 flex flex-wrap items-center justify-center gap-2 rounded-lg border border-dashed border-border px-4 py-3 text-sm text-muted-foreground" role="status">
                  You are all caught up: nothing you were told about is waiting.
                  <Button variant="outline" size="sm" className="h-7" onClick={() => setUpdated(false)}>
                    Show all tasks
                  </Button>
                </div>
              )}
              {emptyBecauseFiltered && (
                <div className="mb-3 flex flex-wrap items-center justify-center gap-2 rounded-lg border border-dashed border-border px-4 py-3 text-sm text-muted-foreground" role="status">
                  {filter.projects.length > 0 ? 'No task in these projects matches.' : 'Nothing matches these filters.'}
                  {filter.projects.length > 0 && (
                    <Button variant="outline" size="sm" className="h-7" onClick={() => setFilter({ ...filter, projects: [] })}>
                      Clear project filter
                    </Button>
                  )}
                  {chips.length > (filter.projects.length > 0 ? 1 : 0) && (
                    <Button variant="ghost" size="sm" className="h-7" onClick={() => setFilter(clearedFilter(view))}>
                      Clear all filters
                    </Button>
                  )}
                </div>
              )}
              {groupBy !== 'status' && !loadedAll && (
                <p className="mb-2 hidden text-xs text-muted-foreground md:block">
                  Showing the first {tasks.length} of {total} tasks. Filter the board to see the rest grouped.
                </p>
              )}

              {!wide ? (
                <div className="space-y-2">
                  {onPhone.length === 0 ? (
                    <p className="py-12 text-center text-sm text-muted-foreground">Nothing in {statusTitle(phoneStatus).toLowerCase()}.</p>
                  ) : (
                    ordered(onPhone).map(({ task, after }) => (
                      <Fragment key={task.id}>
                        {after && <EveryoneElse />}
                        {card(task, phoneStatus, 'phone')}
                      </Fragment>
                    ))
                  )}
                  {remainingIn(board, phoneStatus) > 0 && (
                    <ShowMore left={remainingIn(board, phoneStatus)} busy={loadingMore === phoneStatus} onClick={() => more(phoneStatus)} label={statusTitle(phoneStatus)} />
                  )}
                </div>
              ) : display.layout === 'board' ? (
                <BoardColumns
                  groups={groups}
                  dragging={!!dragging}
                  separator={<EveryoneElse />}
                  renderItem={(task, group) => card(task, group.id, 'wide')}
                  footer={showMoreIn}
                />
              ) : (
                <TaskList
                  groups={groups}
                  display={display}
                  marks={marks}
                  onUpdate={changeTask}
                 
                  itemProps={(task, group) => itemProps(task, group)}
                  separator={<EveryoneElse />}
                  footer={(group) => {
                    const button = showMoreIn(group);
                    return button ? <div className="mt-1">{button}</div> : null;
                  }}
                />
              )}
            </>
          )}
        </div>
        <DragOverlay dropAnimation={null} modifiers={[centreOnPointer]}>
          {draggedTask ? (
            <div className="w-64 max-w-[75vw] rotate-1 cursor-grabbing opacity-95 shadow-xl md:w-72">
              <TaskCard task={draggedTask} onUpdate={() => {}} marks={marks} presence={presence} display={display} />
            </div>
          ) : null}
        </DragOverlay>
      </BoardDnd>

      <CreateTaskDialog open={createOpen} onOpenChange={setCreateOpen} initialProjectId={onlyProject?.id} />
    </div>
  );

}

/**
 * "3 updated": the tasks you have news about, wherever they are, one press
 * away; pressed, the board shows only them until it is pressed again.
 */
function UpdatedChip({ count, on, onToggle }: { count: number; on: boolean; onToggle: () => void }) {
  return (
    <Button
      variant="outline"
      size="sm"
      aria-pressed={on}
      onClick={onToggle}
      data-testid="updated-chip"
      title={on ? 'Show all tasks again' : 'Show only the tasks with news since you last opened them'}
      className={cn(
        'h-9 shrink-0 gap-1.5 px-2.5 tabular-nums',
        on && 'border-amber-400 bg-amber-100 text-amber-950 hover:bg-amber-200 hover:text-amber-950 dark:border-amber-400/60 dark:bg-amber-400/15 dark:text-amber-100 dark:hover:bg-amber-400/25'
      )}
    >
      <span className="h-2 w-2 shrink-0 rounded-full bg-amber-500 dark:bg-amber-400" aria-hidden="true" />
      {count} updated
      {on && <X className="-mr-0.5 h-3.5 w-3.5" aria-hidden="true" />}
    </Button>
  );
}

/** Loads the next page of a column: how many are left, so a count and what shows never disagree. */
function ShowMore({ left, busy, onClick, label }: { left: number; busy: boolean; onClick: () => void; label?: string }) {
  const next = Math.min(left, BOARD_PAGE);
  return (
    <Button
      variant="ghost"
      size="sm"
      className="h-8 w-full text-xs font-medium text-muted-foreground hover:bg-background/70 hover:text-foreground"
      onClick={onClick}
      disabled={busy}
      aria-label={label ? `Show ${next} more in ${label}` : `Show ${next} more`}
      data-testid="show-more"
    >
      {busy && <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" aria-hidden />}
      {busy ? 'Loading…' : `Show ${next} more`}
      {!busy && left > next && <span className="ml-1 font-normal opacity-70">of {left}</span>}
    </Button>
  );
}

/**
 * Cards already ordered yours first, each saying whether the "Everyone else"
 * divider goes above it: once, between your last and the first of everybody
 * else's, and only when there are both.
 */
function withEveryoneElse(tasks: BoardTask[]): { task: BoardTask; after: boolean }[] {
  const own = (t: BoardTask) => ownKinds(t.mine).length > 0;
  return tasks.map((task, i) => ({ task, after: i > 0 && own(tasks[i - 1]) && !own(task) }));
}

function EveryoneElse(): ReactNode {
  return (
    <div role="separator" aria-label="Everyone else" className="flex items-center gap-2 text-xs font-medium text-muted-foreground">
      <span className="h-px flex-1 bg-border" aria-hidden />
      Everyone else
      <span className="h-px flex-1 bg-border" aria-hidden />
    </div>
  );
}
