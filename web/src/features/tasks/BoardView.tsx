import { Fragment, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { Search, Funnel, EllipsisVertical, Calendar, Lock, UserRound, Eye } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, DropdownMenuSeparator } from '@/shared/components/ui/dropdown-menu';
import { Badge } from '@/shared/components/ui/badge';
import { LabelBadge } from './LabelBadge';
import { cn } from '@/shared/utils/cn';
import { useQuery, useMutation, useQueryClient, keepPreviousData } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { Tabs, TabsList, TabsTrigger } from '@/shared/components/ui/tabs';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { SearchSelect, usePersonOptions, useTeamOptions } from '@/shared/components/SearchSelect';
import { byName } from '@/shared/utils/peopleSearch';
import { tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { restrictionNote, type TaskAbilities } from './abilities';
import { DANGER_TEXT, dueLabel } from './dueDate';
import { UnreadTaskDot } from '@/features/notifications/UnreadTaskDot';
import { liveTaskQuery } from './liveQuery';
import { useAuth } from '@/features/auth/AuthProvider';
import {
  MINE_WORDS,
  matchesDue,
  matchesPriority,
  matchesSearch,
  ownFirst,
  ownKinds,
  rememberBoardScope,
  rememberMineAs,
  rememberedBoardScope,
  rememberedMineAs,
  resolveBoardScope,
  type BoardScope,
  type DueFilter,
  type Mine,
  type MineAs,
  type PriorityFilter,
} from './boardFilters';
import { ErrorState, LoadingState } from './dashboard/parts';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { BoardDnd, centreOnPointer, DraggableTask, DragOverlay, DropColumn, type DragData } from './boardDrag';
import { BlockedOnDialog, blockedOnWords } from './BlockedOnDialog';
import type { BlockedOn } from '@/shared/types/dashboard';
import { PresenceDot } from '@/features/presence/PresenceDot';
import { usePresence } from '@/features/presence/usePresence';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';

interface Task {
  id: string;
  key?: string;
  title: string;
  description: string;
  status: 'todo' | 'in_progress' | 'in_review' | 'done' | 'blocked';
  priority: 'low' | 'medium' | 'high' | 'urgent';
  taskType: 'task' | 'bug' | 'story' | 'epic' | 'subtask';
  assigneeId?: string;
  assigneeName?: string;
  assigneeAvatar?: string;
  dueDate?: string;
  labels: { id?: string; name: string; color: string }[];
  projectId?: string;
  projectName?: string;
  createdAt: string;
  updatedAt: string;
  /** What this caller may do to it, worked out by the server. */
  can?: TaskAbilities;
  /** How it is the caller's: assigned to them, created by them, followed. */
  mine?: Mine[];
  /** What it is blocked on, when it is blocked. */
  blockedOn?: BlockedOn;
}

const statusColors = {
  todo: 'bg-gray-100 text-gray-800 dark:bg-gray-800 dark:text-gray-200',
  in_progress: 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200',
  in_review: 'bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200',
  done: 'bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200',
  blocked: 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200',
};

const priorityColors = {
  low: 'bg-gray-100 text-gray-800 dark:bg-gray-800 dark:text-gray-200',
  medium: 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200',
  high: 'bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200',
  urgent: 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200',
};

// Spelled out in full, class by class: Tailwind only generates what it can read
// in the source, so building these by adding '/50' to a name produced nothing.
const columns = [
  { id: 'todo', title: 'To Do', head: 'bg-gray-100 dark:bg-gray-800', body: 'bg-gray-100/50 dark:bg-gray-800/30' },
  { id: 'in_progress', title: 'In Progress', head: 'bg-blue-100 dark:bg-blue-950', body: 'bg-blue-100/50 dark:bg-blue-950/30' },
  { id: 'in_review', title: 'In Review', head: 'bg-purple-100 dark:bg-purple-950', body: 'bg-purple-100/50 dark:bg-purple-950/30' },
  { id: 'blocked', title: 'Blocked', head: 'bg-red-100 dark:bg-red-950', body: 'bg-red-100/50 dark:bg-red-950/30' },
  { id: 'done', title: 'Done', head: 'bg-green-100 dark:bg-green-950', body: 'bg-green-100/50 dark:bg-green-950/30' },
];

/**
 * The board. `managesSomebody` comes from the scope the server gave the
 * dashboard, so the Team view appears for exactly the people the rest of the
 * page treats as managers, with no second opinion worked out from roles here.
 * It is undefined while that is not known yet.
 */
export function BoardView({ managesSomebody }: { managesSomebody: boolean | undefined }) {
  const queryClient = useQueryClient();
  // Read once for the whole board and handed to the cards, so a card asks for nothing.
  const presence = usePresence();
  const toast = useToast();
  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [viewMode, setViewMode] = useState<'list' | 'board'>('board');
  const [teamId, setTeamId] = useState('all');
  const [assigneeId, setAssigneeId] = useState('all');
  // Which of your own: all of them, each card saying how it is yours (the
  // owner's request of 17 November 2026), or only what is yours to do, what you
  // handed out, or what you were added to. The last choice is kept per person.
  const { user } = useAuth();
  // Which tasks: All tasks at first, with your own on top (the owner's request
  // of 13 December 2026). The address wins, so a link opens a given scope; then
  // what this person picked last on this device. Team tasks is on offer only
  // once it is known they manage somebody: until then a link to it is All tasks.
  const [params, setParams] = useSearchParams();
  const [rememberedScope, setRememberedScope] = useState(() => rememberedBoardScope(user?.id));
  const scope = resolveBoardScope({
    address: params.get('scope'),
    remembered: rememberedScope,
    managesSomebody: managesSomebody === true,
  });
  const setScope = (value: BoardScope) => {
    setRememberedScope(value);
    rememberBoardScope(user?.id, value);
    // Replace, so Back leaves the page rather than stepping through every scope tried.
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.set('scope', value);
        return next;
      },
      { replace: true },
    );
  };
  const [mineAs, setMineAsState] = useState<MineAs>(() => rememberedMineAs(user?.id));
  const setMineAs = (value: MineAs) => {
    setMineAsState(value);
    rememberMineAs(user?.id, value);
  };
  const [priorityFilter, setPriorityFilter] = useState<PriorityFilter>('any');
  const [dueFilter, setDueFilter] = useState<DueFilter>('any');
  // Which column a phone is showing. Separate from the status filter, which is
  // the wide screen's way of narrowing a board that shows every column at once.
  const [phoneColumn, setPhoneColumn] = useState('todo');
  const [searchOpen, setSearchOpen] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  // "/" searches the board rather than messages. On a phone the box is behind
  // an icon, and opening it focuses it.
  useShortcut('search', () => {
    if (searchRef.current?.offsetParent) searchRef.current.focus();
    else setSearchOpen(true);
  });
  // One label, by name, or all: labels sort tasks into kinds across projects.
  const [labelFilter, setLabelFilter] = useState('all');
  const { data: labelsData } = useQuery({ queryKey: ['labels'], queryFn: () => tasksApi.listLabels() });
  const allLabels = ((labelsData?.data ?? []) as { id: string; name: string; color: string }[])
    .slice()
    .sort((a, b) => a.name.localeCompare(b.name));

  const { data: managedData } = useQuery({
    queryKey: ['managed-teams'],
    queryFn: () => tasksApi.managedTeams(),
  });
  const managedTeams = useMemo(() => managedData?.data ?? [], [managedData]);

  // Narrowing to a team narrows who you can pick; "all teams" offers everyone
  // across every team they run, deduplicated.
  const peopleInScope = useMemo(() => {
    const teams = teamId === 'all' ? managedTeams : managedTeams.filter((t) => t.id === teamId);
    const byId = new Map<string, { id: string; name: string; email: string }>();
    teams.forEach((t) => t.members.forEach((m) => byId.set(m.userId, { id: m.userId, name: m.name, email: m.email })));
    return [...byId.values()].sort(byName);
  }, [managedTeams, teamId]);
  const personOptions = usePersonOptions(peopleInScope, { extra: [{ value: 'all', label: 'Everyone' }] });
  const teamOptions = useTeamOptions(managedTeams, [{ value: 'all', label: 'All teams' }]);

  // The search term is applied in the browser, so it must not be part of the
  // key: putting it there made every keystroke a brand-new query, which flipped
  // isLoading back to true, replaced the page with the spinner and tore the
  // search box out of the DOM, losing focus after each letter.
  const { data: tasksResponse, isLoading, isError, error, refetch } = useQuery({
    queryKey: ['tasks', { status: statusFilter, scope, teamId, assigneeId, mineAs }],
    queryFn: () =>
      tasksApi.list({
        status: statusFilter !== 'all' ? statusFilter : undefined,
        // 'all' is everything in the organization; the server takes no scope for it.
        scope: scope === 'all' ? undefined : scope,
        as: scope === 'mine' && mineAs !== 'assigned' ? mineAs : undefined,
        teamId: scope === 'team' && teamId !== 'all' ? teamId : undefined,
        assigneeId: scope === 'team' && assigneeId !== 'all' ? assigneeId : undefined,
      }),
    placeholderData: keepPreviousData,
    ...liveTaskQuery,
  });

  const tasks = tasksResponse?.data || [];
  // On All tasks and Team tasks your own come first and look like yours; on
  // "My tasks" every card is yours, so "All of mine" says how instead.
  const marks: CardMarks = scope !== 'mine' ? 'own' : mineAs === 'all' ? 'how' : 'none';
  const yoursFirst = (list: Task[]) => (marks === 'own' ? withEveryoneElse(ownFirst(list)) : list.map(card));

  // A status change shows at once, before the server has answered: a card
  // dropped on a column has to land there, not jump back and then reappear a
  // moment later. If the server refuses, every list goes back as it was.
  const updateTaskMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: any }) => tasksApi.update(id, data),
    onMutate: async ({ id, data }) => {
      if (!data?.status) return undefined;
      await queryClient.cancelQueries({ queryKey: ['tasks'] });
      const before = queryClient.getQueriesData({ queryKey: ['tasks'] });
      queryClient.setQueriesData({ queryKey: ['tasks'] }, (old: any) =>
        old && Array.isArray(old.data)
          ? { ...old, data: old.data.map((t: Task) => (t.id === id ? { ...t, status: data.status } : t)) }
          : old,
      );
      return { before };
    },
    onError: (err, _vars, context) => {
      context?.before.forEach(([key, value]) => queryClient.setQueryData(key, value));
      toast.error(apiErrorMessage(err, 'Could not update that task.'));
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['tasks'] }),
  });
  // Blocking a task asks what it is blocked on first, from the menu or a drop
  // on the Blocked column alike; until that is answered the card stays put.
  const [blocking, setBlocking] = useState<{ id: string; title: string } | null>(null);
  const changeTask = ({ id, data }: { id: string; data: any }) => {
    if (data?.status === 'blocked' && !data.blockedOn) {
      setBlocking({ id, title: tasks.find((t) => t.id === id)?.title ?? 'this task' });
      return;
    }
    updateTaskMutation.mutate({ id, data });
  };
  const [dragging, setDragging] = useState<DragData | null>(null);
  const draggedTask = dragging ? tasks.find((t) => t.id === dragging.taskId) : undefined;
  const titleOf = (status: string) => columns.find((c) => c.id === status)?.title ?? status;
  const dragData = (task: Task): DragData => ({ taskId: task.id, status: task.status, title: task.title });

  const filteredTasks = tasks.filter((task) => {
    if (searchQuery && !matchesSearch(task, searchQuery)) return false;
    if (statusFilter !== 'all' && task.status !== statusFilter) return false;
    if (labelFilter !== 'all' && !task.labels.some((l) => l.name === labelFilter)) return false;
    if (!matchesPriority(task, priorityFilter)) return false;
    if (!matchesDue(task, dueFilter)) return false;
    return true;
  });

  const countIn = (status: string) => filteredTasks.filter((t) => t.status === status).length;
  const onPhone = filteredTasks.filter((t) => t.status === phoneColumn);

  const teamFilters = (phone: boolean) => (
    <>
      {managedTeams.length > 1 && (
        <SearchSelect
          value={teamId}
          onChange={(v) => {
            setTeamId(v);
            setAssigneeId('all');
          }}
          options={teamOptions}
          aria-label="Filter by team"
          searchPlaceholder="Search teams"
          nobody="No team"
          className={phone ? 'h-9 min-w-0 flex-1' : 'h-9 w-40'}
        />
      )}
      <SearchSelect
        value={assigneeId}
        onChange={setAssigneeId}
        options={personOptions}
        aria-label="Filter by person"
        searchPlaceholder="Search people"
        className={phone ? 'h-9 min-w-0 flex-1' : 'h-9 w-44'}
      />
    </>
  );

  // Only once the organization has labels: an empty choice is a puzzle.
  const labelSelect = (phone: boolean) =>
    allLabels.length > 0 && (
      <Select value={labelFilter} onValueChange={setLabelFilter}>
        <SelectTrigger className={phone ? 'h-9 min-w-0 flex-1' : 'h-9 w-40'} aria-label="Filter by label"><SelectValue /></SelectTrigger>
        <SelectContent>
          <SelectItem value="all">All labels</SelectItem>
          {allLabels.map((l) => (
            <SelectItem key={l.id} value={l.name}>
              <span className="flex items-center gap-2">
                <span className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: l.color }} aria-hidden="true" />
                {l.name}
              </span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );

  const priorityFilterSelect = (phone: boolean) => (
    <Select value={priorityFilter} onValueChange={(v) => setPriorityFilter(v as PriorityFilter)}>
      <SelectTrigger className={phone ? 'h-9 min-w-0 flex-1' : 'h-9 w-36'} aria-label="Filter by priority"><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value="any">Any priority</SelectItem>
        <SelectItem value="urgent">Urgent</SelectItem>
        <SelectItem value="high">High</SelectItem>
        <SelectItem value="medium">Medium</SelectItem>
        <SelectItem value="low">Low</SelectItem>
      </SelectContent>
    </Select>
  );

  const dueFilterSelect = (phone: boolean) => (
    <Select value={dueFilter} onValueChange={(v) => setDueFilter(v as DueFilter)}>
      <SelectTrigger className={phone ? 'h-9 min-w-0 flex-1' : 'h-9 w-36'} aria-label="Filter by due date"><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value="any">Any due date</SelectItem>
        <SelectItem value="overdue">Overdue</SelectItem>
        <SelectItem value="week">Due this week</SelectItem>
        <SelectItem value="none">No due date</SelectItem>
      </SelectContent>
    </Select>
  );

  const mineFilter = (phone: boolean) => (
    <Select value={mineAs} onValueChange={(v) => setMineAs(v as MineAs)}>
      <SelectTrigger className={phone ? 'h-9 min-w-0 flex-1' : 'h-9 w-40'} aria-label="Which of my tasks"><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value="all">All of mine</SelectItem>
        <SelectItem value="assigned">Assigned to me</SelectItem>
        <SelectItem value="created">Created by me</SelectItem>
        <SelectItem value="added">Following</SelectItem>
      </SelectContent>
    </Select>
  );

  return (
    // min-h-0 all the way down, or the scrolling region grows to fit its
    // contents instead of the screen and the whole page scrolls behind the
    // header. On a phone that is the difference between one screen and four.
    <div className="flex h-full min-h-0 flex-col">
      {/* Toolbar */}
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2 md:px-6">
        <Tabs value={scope} onValueChange={(v) => setScope(v as BoardScope)} className="min-w-0 flex-1 md:flex-none">
          <TabsList className="h-9 w-full justify-start overflow-x-auto scrollbar-hide md:w-auto">
            <TabsTrigger value="mine" className="py-1 text-xs sm:text-sm">My tasks</TabsTrigger>
            {managesSomebody === true && <TabsTrigger value="team" className="py-1 text-xs sm:text-sm">Team tasks</TabsTrigger>}
            <TabsTrigger value="all" className="py-1 text-xs sm:text-sm">All tasks</TabsTrigger>
          </TabsList>
        </Tabs>

        {/* Phone: searching is an icon, so it costs no row. */}
        <Button
          variant="ghost"
          size="icon"
          className="shrink-0 md:hidden"
          aria-label="Search"
          aria-pressed={searchOpen}
          onClick={() => {
            setSearchOpen((open) => {
              if (open) setSearchQuery('');
              return !open;
            });
          }}
        >
          <Search className="h-5 w-5" />
        </Button>

        <div role="group" aria-label="Layout" className="hidden items-center rounded-md border border-border p-0.5 md:inline-flex">
          {(['list', 'board'] as const).map((mode) => (
            <Button
              key={mode}
              variant={viewMode === mode ? 'secondary' : 'ghost'}
              size="sm"
              className="h-7 px-2.5 capitalize"
              aria-pressed={viewMode === mode}
              onClick={() => setViewMode(mode)}
            >
              {mode}
            </Button>
          ))}
        </div>

        <div className="hidden flex-wrap items-center gap-2 md:ml-auto md:flex">
          <div className="relative">
            <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              ref={searchRef}
              placeholder="Search tasks..."
              aria-label="Search tasks"
              {...shortcutHint('search', 'Search tasks')}
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              className="h-9 w-56 pl-10"
            />
          </div>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="outline" size="sm">
                <Funnel className="mr-2 h-4 w-4" />
                {columns.find((c) => c.id === statusFilter)?.title ?? 'All Status'}
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent>
              <DropdownMenuItem onSelect={() => setStatusFilter('all')}>All Status</DropdownMenuItem>
              <DropdownMenuSeparator />
              {columns.map((col) => (
                <DropdownMenuItem key={col.id} onSelect={() => setStatusFilter(col.id)}>
                  {col.title}
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
          {labelSelect(false)}
          {priorityFilterSelect(false)}
          {dueFilterSelect(false)}
          {scope === 'team' && teamFilters(false)}
          {scope === 'mine' && mineFilter(false)}
        </div>
      </div>

      {/* Phone: search appears only when asked for, and the team filters only
          when the chosen scope has any. Neither costs a row otherwise. */}
      {searchOpen && (
        <div className="flex shrink-0 flex-col gap-2 border-b border-border px-3 py-2 md:hidden">
          {labelSelect(true)}
          <div className="flex gap-2">
            {priorityFilterSelect(true)}
            {dueFilterSelect(true)}
          </div>
          <Input
            autoFocus
            placeholder="Search tasks..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            aria-label="Search tasks"
          />
        </div>
      )}
      {scope === 'team' && (
        <div className="flex shrink-0 gap-2 border-b border-border px-3 py-2 md:hidden">{teamFilters(true)}</div>
      )}
      {scope === 'mine' && (
        <div className="flex shrink-0 gap-2 border-b border-border px-3 py-2 md:hidden">{mineFilter(true)}</div>
      )}

      {blocking && (
        <BlockedOnDialog
          open
          onOpenChange={(open) => !open && setBlocking(null)}
          taskId={blocking.id}
          taskTitle={blocking.title}
          onSave={async (blockedOn) => {
            await tasksApi.update(blocking.id, { status: 'blocked', blockedOn });
            await queryClient.invalidateQueries({ queryKey: ['tasks'] });
            toast.success('Moved to Blocked.');
          }}
        />
      )}

      <BoardDnd
        titleOf={titleOf}
        onDragStart={setDragging}
        onDragEnd={() => setDragging(null)}
        onMove={({ taskId, to }) => {
          changeTask({ id: taskId, data: { status: to } });
          if (to !== 'blocked') toast.success(`Moved to ${titleOf(to)}.`);
        }}
      >
      {/* Phone: one column at a time, picked here. Columns side by side on a
          phone meant scrolling sideways to find a column and downwards to read
          it, with the counts of the others out of sight. */}
      <div
        data-no-autoscroll="true"
        className={cn(
          'flex shrink-0 gap-1 border-b border-border px-3 py-2 md:hidden',
          // While a card is held every column has to be in reach at once, so
          // the chips wrap instead of scrolling out of sight.
          dragging ? 'flex-wrap' : 'overflow-x-auto scrollbar-hide'
        )}
      >
        {/* They are also where a card held down in the list is dropped, so
            while one is held they grow into proper targets. */}
        {columns.map((column) => (
          <DropColumn
            as="button"
            surface="phone"
            status={column.id}
            key={column.id}
            onClick={() => setPhoneColumn(column.id)}
            aria-pressed={phoneColumn === column.id}
            overClassName="ring-2 ring-primary ring-offset-1 ring-offset-background scale-105"
            className={cn(
              'flex shrink-0 items-center gap-1.5 rounded-full px-3 text-xs font-medium transition-all',
              dragging ? 'min-h-[2.75rem]' : 'min-h-[2.25rem]',
              phoneColumn === column.id
                ? 'bg-primary text-primary-foreground'
                : 'bg-muted text-muted-foreground',
              dragging && dragging.status !== column.id && phoneColumn !== column.id && 'border border-dashed border-primary/60 bg-primary/5 text-foreground'
            )}
          >
            {column.title}
            <span
              className={cn(
                'rounded-full px-1.5 text-[11px] tabular-nums',
                phoneColumn === column.id ? 'bg-primary-foreground/20' : 'bg-background/70'
              )}
            >
              {countIn(column.id)}
            </span>
          </DropColumn>
        ))}
      </div>
      <p
        className={cn('shrink-0 px-3 pt-2 text-xs text-muted-foreground md:hidden', !dragging && 'hidden')}
        aria-hidden="true"
      >
        Drop it on a column above to move it.
      </p>

      {/* Task Board */}
      <div className="min-h-0 flex-1 overflow-y-auto p-3 md:overflow-auto md:p-6">
        {isLoading ? (
          <LoadingState label="Loading tasks" />
        ) : isError && !tasksResponse ? (
          <ErrorState error={error} fallback="Could not load tasks." onRetry={() => refetch()} />
        ) : (
          <>
            {/* Phone */}
            <div className="space-y-2 md:hidden">
              {onPhone.length === 0 ? (
                <p className="py-12 text-center text-sm text-muted-foreground">
                  Nothing in {columns.find((c) => c.id === phoneColumn)?.title.toLowerCase()}.
                </p>
              ) : (
                yoursFirst(onPhone).map(({ task, after }) => (
                  <Fragment key={task.id}>
                    {after && <EveryoneElse />}
                    <DraggableTask surface="phone" data={dragData(task)} disabled={task.can?.edit === false}>
                      <TaskCard task={task} onUpdate={changeTask} marks={marks} presence={presence} />
                    </DraggableTask>
                  </Fragment>
                ))
              )}
            </div>

            {/* Anything wider */}
            {viewMode === 'board' ? (
              <div className="hidden h-full gap-4 overflow-x-auto pb-2 md:flex">
                {columns.map((column) => (
                  <DropColumn
                    key={column.id}
                    surface="wide"
                    status={column.id}
                    aria-label={column.title}
                    role="region"
                    className="flex w-72 min-h-0 flex-shrink-0 flex-col rounded-lg transition-shadow"
                  >
                    <div className={cn('rounded-t-lg px-3 py-2 text-sm font-medium', column.head)}>
                      {column.title}
                      <span className="ml-2 text-xs tabular-nums opacity-70">{countIn(column.id)}</span>
                    </div>
                    <div className={cn('min-h-[6rem] flex-1 overflow-y-auto rounded-b-lg p-2 space-y-2', column.body)}>
                      {yoursFirst(filteredTasks.filter((t) => t.status === column.id)).map(({ task, after }) => (
                        <Fragment key={task.id}>
                          {after && <EveryoneElse />}
                          <DraggableTask surface="wide" data={dragData(task)} disabled={task.can?.edit === false}>
                            <TaskCard task={task} onUpdate={changeTask} marks={marks} presence={presence} />
                          </DraggableTask>
                        </Fragment>
                      ))}
                      {countIn(column.id) === 0 && (
                        <p className="py-6 text-center text-xs text-muted-foreground">
                          {dragging ? 'Drop here' : 'Nothing here'}
                        </p>
                      )}
                    </div>
                  </DropColumn>
                ))}
              </div>
            ) : filteredTasks.length === 0 ? (
              <p className="hidden py-12 text-center text-sm text-muted-foreground md:block">No tasks to show.</p>
            ) : (
              <div className="hidden space-y-4 md:block">
                {yoursFirst(filteredTasks).map(({ task, after }) => (
                  <Fragment key={task.id}>
                    {after && <EveryoneElse />}
                    <TaskCard task={task} onUpdate={changeTask} marks={marks} presence={presence} />
                  </Fragment>
                ))}
              </div>
            )}
          </>
        )}
      </div>
      {/* The card under the pointer, drawn above everything so a column's
          scrolling never clips it. */}
      <DragOverlay dropAnimation={null} modifiers={[centreOnPointer]}>
        {draggedTask ? (
          <div className="w-64 max-w-[75vw] rotate-1 cursor-grabbing opacity-95 shadow-xl md:w-72">
            <TaskCard task={draggedTask} onUpdate={() => {}} marks={marks} presence={presence} />
          </div>
        ) : null}
      </DragOverlay>
      </BoardDnd>
    </div>
  );
}

/**
 * What a card says about being yours. 'own': on a board of everybody's work,
 * yours is striped, tinted and says why ("Assigned to you", "Following").
 * 'how': on "All of mine", where every card is yours, each says how, unpainted.
 */
type CardMarks = 'own' | 'how' | 'none';

const card = (task: Task) => ({ task, after: false });

/**
 * Cards already ordered yours first, each saying whether the "Everyone else"
 * divider goes above it: once, between your last and the first of everybody
 * else's, and only when there are both.
 */
function withEveryoneElse(tasks: Task[]): { task: Task; after: boolean }[] {
  const own = (t: Task) => ownKinds(t.mine).length > 0;
  return tasks.map((task, i) => ({ task, after: i > 0 && own(tasks[i - 1]) && !own(task) }));
}

function EveryoneElse() {
  return (
    <div
      role="separator"
      aria-label="Everyone else"
      className="flex items-center gap-2 text-xs font-medium text-muted-foreground"
    >
      <span className="h-px flex-1 bg-border" aria-hidden />
      Everyone else
      <span className="h-px flex-1 bg-border" aria-hidden />
    </div>
  );
}

const MINE_ICONS = { assigned: UserRound, added: Eye } as const;

// Yours, on a board of everybody's: a 4px primary stripe inside the left edge,
// drawn over the padding so nothing on the card moves, and a primary tint laid
// over the opaque card colour so the column never shows through. 4% in light
// mode keeps the muted text above 4.5:1; dark mode needs 12% to be seen.
const OWN_CARD = cn(
  'relative overflow-hidden',
  "before:absolute before:inset-y-0 before:left-0 before:w-1 before:bg-primary before:content-['']",
  'bg-[linear-gradient(hsl(var(--primary)/0.04),hsl(var(--primary)/0.04))]',
  'dark:bg-[linear-gradient(hsl(var(--primary)/0.12),hsl(var(--primary)/0.12))]'
);

function TaskCard({
  task,
  onUpdate,
  marks = 'none',
  presence,
}: {
  task: Task;
  onUpdate: (data: { id: string; data: any }) => void;
  marks?: CardMarks;
  /** The one roster the board reads, so no card asks for it again. */
  presence?: ReturnType<typeof usePresence>;
}) {
  const assignee = presence?.personOf(task.assigneeId);
  const chipsId = useId();
  const own = marks === 'own' ? ownKinds(task.mine) : [];
  const chips: Mine[] = marks === 'own' ? own : marks === 'how' ? (task.mine ?? []) : [];
  const chipId = (m: Mine) => `${chipsId}-${m}`;
  let mineChips: ReactNode = null;
  if (chips.length > 0) {
    mineChips = chips.map((m) => {
      const Icon = m === 'created' ? null : MINE_ICONS[m];
      return (
        <Badge
          key={m}
          id={chipId(m)}
          variant="outline"
          className={cn('gap-1 text-xs font-normal', marks === 'own' && 'border-primary/40 bg-primary/10 text-foreground')}
          data-testid="task-mine"
        >
          {marks === 'own' && Icon && <Icon className="h-3 w-3 text-primary" aria-hidden />}
          {MINE_WORDS[m]}
        </Badge>
      );
    });
  }

  // The footer used to be drawn whether or not it held anything, so a task with
  // nobody on it and no date ended in an empty bordered strip; on a phone that
  // is a row of the screen spent on nothing.
  const hasFooter = !!(task.assigneeName || task.dueDate || task.projectName);

  // A manager's team board deliberately shows work they cannot act on: an
  // organisation admin sitting on their team as an ordinary engineer, most
  // often. The card has to say so, or the first they learn of it is a 403.
  const restriction = restrictionNote(task.can);
  const due = dueLabel(task);

  return (
    <div
      data-testid="task-card"
      className={cn(
        'rounded-lg border border-border bg-card p-3 shadow-sm transition-shadow hover:shadow-md md:p-4',
        restriction && 'border-dashed',
        // Yours keeps its tint instead of the restricted grey.
        restriction && own.length === 0 && 'bg-muted/40',
        own.length > 0 && OWN_CARD
      )}
    >
      <div className="mb-2 flex items-start justify-between gap-2">
        {/* The card had no way into the task at all, so the detail page
            (comments, history, members) was unreachable from the board. */}
        <UnreadTaskDot taskId={task.id} className="mt-1.5 shrink-0" />
        <Link
          to={`/tasks/${task.id}`}
          className="min-w-0 flex-1 break-anywhere text-sm font-medium hover:underline"
          // A screen reader hears how it is yours after the title.
          aria-describedby={chips.length > 0 ? chips.map(chipId).join(' ') : undefined}
          // Enter on the link opens the task; it must not reach the card,
          // where Enter picks the card up to move it.
          onKeyDown={(e) => e.stopPropagation()}
        >
          {task.key && <span className="mr-1.5 font-mono text-xs font-normal text-muted-foreground">{task.key}</span>}
          {task.title}
        </Link>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon"
              className="-mr-1 -mt-1 h-8 w-8 shrink-0"
              aria-label="Task actions"
              // Pressing the menu must open the menu, not pick the card up.
              onPointerDown={(e) => e.stopPropagation()}
              onKeyDown={(e) => e.stopPropagation()}
            >
              <EllipsisVertical className="h-4 w-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {/* Every column but the one it is in. In Review was missing, so
                a task could reach it only from the detail page. */}
            {columns.filter((c) => c.id !== task.status).map((c) => (
              <DropdownMenuItem key={c.id} onSelect={() => onUpdate({ id: task.id, data: { status: c.id } })}>
                {c.id === 'blocked' ? 'Mark Blocked' : c.id === 'done' ? 'Mark Done' : `Move to ${c.title}`}
              </DropdownMenuItem>
            ))}
            <DropdownMenuSeparator />
            <DropdownMenuItem asChild>
              <Link to={`/tasks/${task.id}`}>Open</Link>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {restriction && (
        <p className="mb-2 flex items-start gap-1.5 text-xs text-muted-foreground">
          <Lock className="mt-0.5 h-3 w-3 shrink-0" aria-hidden />
          <span className="break-anywhere">{restriction}</span>
        </p>
      )}

      {task.status === 'blocked' && (
        <p className={cn('mb-2 line-clamp-2 break-anywhere text-xs', DANGER_TEXT)} data-testid="task-blocked-on">
          Blocked on:{' '}
          {blockedOnWords({ note: task.blockedOn?.note, who: task.blockedOn?.user?.name, task: task.blockedOn?.task?.title })}
        </p>
      )}

      {task.description && <p className="mb-2 line-clamp-2 break-anywhere text-sm text-muted-foreground md:mb-3">{task.description}</p>}

      <div className={cn('flex flex-wrap items-center gap-2', hasFooter ? 'mb-2 md:mb-3' : '')}>
        {/* Why it is yours comes first, before anything about the task itself. */}
        {mineChips}
        {/* The status is the column you are looking at, so on a phone repeating
            it on every card says nothing. */}
        <Badge variant="secondary" className={cn('hidden text-xs md:inline-flex', statusColors[task.status])}>
          {task.status.replace('_', ' ')}
        </Badge>
        <Badge variant="secondary" className={cn('text-xs', priorityColors[task.priority])}>
          {task.priority}
        </Badge>
        {task.taskType !== 'task' && (
          <Badge variant="outline" className="text-xs">{task.taskType}</Badge>
        )}
        {task.labels.map((label) => (
          <LabelBadge key={label.name} name={label.name} color={label.color} className="max-w-[10rem]" />
        ))}
      </div>

      {hasFooter && (
      <div className="flex items-center justify-between border-t border-border pt-2">
        <div className="flex items-center gap-2">
          {task.assigneeName && (
            <div className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
              <span className="relative inline-flex shrink-0">
                <PersonAvatar userId={task.assigneeId} name={task.assigneeName} className="h-5 w-5" fallbackClassName={cn('text-[9px]', own.length > 0 && 'text-foreground')} decorative />
                {/* The avatar is decorative, so the dot carries the label. */}
                {assignee && (
                  <PresenceDot
                    status={assignee.status}
                    note={assignee.note}
                    className="absolute -bottom-0.5 -right-0.5 h-2 w-2 ring-card"
                  />
                )}
              </span>
              <span className="truncate">{task.assigneeName}</span>
            </div>
          )}
          {due && (
            <div className={cn('flex items-center gap-1 text-xs text-muted-foreground', due.overdue && DANGER_TEXT)}>
              <Calendar className="h-3 w-3" aria-hidden />
              <span className="tabular-nums">{due.text}</span>
            </div>
          )}
        </div>
        {task.projectName && (
          <span className="text-xs text-muted-foreground">{task.projectName}</span>
        )}
      </div>
      )}
    </div>
  );
}
