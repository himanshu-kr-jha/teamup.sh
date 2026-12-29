// What the board shows and how: a view (ready-made or saved), the filters on
// top of it and the display options. All of it is plain data, so it can live
// in the page address, on this device and in a saved view alike.
//
// The address holds the view and only what differs from it, so a link reads
// well and a ready-made view with nothing added is just `?view=mine`.

import type { DueFilter, MineAs, PriorityFilter } from './boardFilters';

export type Scope = 'mine' | 'team' | 'all';

/** The board's columns, in order, with the names the whole page uses for them. */
export const STATUSES = [
  { id: 'todo', title: 'To Do' },
  { id: 'in_progress', title: 'In Progress' },
  { id: 'in_review', title: 'In Review' },
  { id: 'blocked', title: 'Blocked' },
  { id: 'done', title: 'Done' },
] as const;
export type Status = (typeof STATUSES)[number]['id'];

export const statusTitle = (id: string) => STATUSES.find((s) => s.id === id)?.title ?? id;

export const PRIORITIES = ['urgent', 'high', 'medium', 'low'] as const;
export type Priority = (typeof PRIORITIES)[number];
export const PRIORITY_WORDS: Record<Priority, string> = { urgent: 'Urgent', high: 'High', medium: 'Medium', low: 'Low' };

export const DUE_WORDS: Record<Exclude<DueFilter, 'any'>, string> = {
  overdue: 'Overdue',
  week: 'Due this week',
  none: 'No due date',
};

export const MINE_AS_WORDS: Record<MineAs, string> = {
  all: 'All of mine',
  assigned: 'Assigned to me',
  created: 'Created by me',
  added: 'Following',
};

/** Tasks in no project, in the project filter. */
export const NO_PROJECT = 'none';

/** At most this many projects in one filter, as the server allows. */
export const MAX_PROJECTS = 50;

export interface BoardFilter {
  /** On My tasks: which of your own. */
  mineAs: MineAs;
  /** Project keys, and NO_PROJECT for tasks in none. Empty is every project. */
  projects: string[];
  /** One status, or 'all'. */
  status: string;
  /** One label's id, or 'all'. */
  labelId: string;
  priority: PriorityFilter;
  due: DueFilter;
  /** Whose tasks: one person's id, or 'all'. */
  personId: string;
  /** On My team: one of the teams you run, or 'all'. */
  teamId: string;
}

export const NO_FILTER: BoardFilter = {
  mineAs: 'all',
  projects: [],
  status: 'all',
  labelId: 'all',
  priority: 'any',
  due: 'any',
  personId: 'all',
  teamId: 'all',
};

export type GroupBy = 'status' | 'assignee' | 'priority' | 'project';
export type SortBy = 'manual' | 'priority' | 'due' | 'updated' | 'created';
export type CardSize = 'comfortable' | 'compact';
export type CardField = 'priority' | 'due' | 'assignee' | 'labels' | 'project' | 'description' | 'type';

export const CARD_FIELDS: { id: CardField; label: string }[] = [
  { id: 'assignee', label: 'Assignee' },
  { id: 'due', label: 'Due date' },
  { id: 'priority', label: 'Priority' },
  { id: 'labels', label: 'Labels' },
  { id: 'project', label: 'Project' },
  { id: 'type', label: 'Task type' },
  { id: 'description', label: 'Description' },
];

export const GROUP_WORDS: Record<GroupBy, string> = {
  status: 'Status',
  assignee: 'Assignee',
  priority: 'Priority',
  project: 'Project',
};

export const SORT_WORDS: Record<SortBy, string> = {
  manual: 'Board order',
  priority: 'Priority',
  due: 'Due date',
  updated: 'Last updated',
  created: 'Newest',
};

export interface BoardDisplay {
  layout: 'board' | 'list';
  groupBy: GroupBy;
  sort: SortBy;
  size: CardSize;
  /** Which of the optional facts a card shows. */
  fields: CardField[];
}

export const DEFAULT_FIELDS: CardField[] = ['assignee', 'due', 'priority', 'labels'];

export const DEFAULT_DISPLAY: BoardDisplay = {
  layout: 'board',
  groupBy: 'status',
  sort: 'manual',
  size: 'comfortable',
  fields: DEFAULT_FIELDS,
};

export type BuiltInId = 'mine' | 'team' | 'overdue' | 'blocked' | 'all';

export interface ViewDef {
  id: string;
  name: string;
  scope: Scope;
  filter: BoardFilter;
  display: BoardDisplay;
  builtIn: boolean;
}

/**
 * The ready-made views, in the order they are offered. My team is only for
 * somebody who manages somebody, and opens grouped by person.
 */
export const BUILT_IN: Record<BuiltInId, ViewDef> = {
  mine: { id: 'mine', name: 'My tasks', scope: 'mine', filter: NO_FILTER, display: DEFAULT_DISPLAY, builtIn: true },
  team: {
    id: 'team',
    name: 'My team',
    scope: 'team',
    filter: NO_FILTER,
    display: { ...DEFAULT_DISPLAY, groupBy: 'assignee' },
    builtIn: true,
  },
  overdue: { id: 'overdue', name: 'Overdue', scope: 'all', filter: { ...NO_FILTER, due: 'overdue' }, display: DEFAULT_DISPLAY, builtIn: true },
  blocked: { id: 'blocked', name: 'Blocked', scope: 'all', filter: { ...NO_FILTER, status: 'blocked' }, display: DEFAULT_DISPLAY, builtIn: true },
  all: { id: 'all', name: 'Everything', scope: 'all', filter: NO_FILTER, display: DEFAULT_DISPLAY, builtIn: true },
};

export const BUILT_IN_ORDER: BuiltInId[] = ['mine', 'team', 'overdue', 'blocked', 'all'];

export const isBuiltIn = (id: string | null | undefined): id is BuiltInId => !!id && id in BUILT_IN;

/** The ready-made views somebody is offered. */
export function builtInViews(managesSomebody: boolean): ViewDef[] {
  return BUILT_IN_ORDER.filter((id) => id !== 'team' || managesSomebody).map((id) => BUILT_IN[id]);
}

/** A saved view as the server keeps it. */
export interface SavedView {
  id: string;
  name: string;
  config: unknown;
  position: number;
  createdAt: string;
  updatedAt: string;
}

/** What a saved view holds, version 1. */
export interface ViewConfig {
  v: 1;
  scope: Scope;
  filter: BoardFilter;
  display: BoardDisplay;
}

const SCOPES: Scope[] = ['mine', 'team', 'all'];
const oneOf = <T extends string>(allowed: readonly T[], value: unknown, fallback: T): T =>
  typeof value === 'string' && (allowed as readonly string[]).includes(value) ? (value as T) : fallback;

/** Reads whatever a saved view holds, keeping what makes sense and defaulting the rest. */
export function readConfig(raw: unknown): ViewConfig {
  const c = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const f = (c.filter && typeof c.filter === 'object' ? c.filter : {}) as Record<string, unknown>;
  const d = (c.display && typeof c.display === 'object' ? c.display : {}) as Record<string, unknown>;
  const str = (v: unknown, fallback: string) => (typeof v === 'string' && v ? v : fallback);
  return {
    v: 1,
    scope: oneOf(SCOPES, c.scope, 'all'),
    filter: {
      mineAs: oneOf(['all', 'assigned', 'created', 'added'] as const, f.mineAs, 'all'),
      projects: Array.isArray(f.projects) ? f.projects.filter((p): p is string => typeof p === 'string').slice(0, MAX_PROJECTS) : [],
      status: f.status === 'all' ? 'all' : oneOf(STATUSES.map((s) => s.id), f.status, 'all' as Status),
      labelId: str(f.labelId, 'all'),
      priority: oneOf(['any', ...PRIORITIES] as const, f.priority, 'any'),
      due: oneOf(['any', 'overdue', 'week', 'none'] as const, f.due, 'any'),
      personId: str(f.personId, 'all'),
      teamId: str(f.teamId, 'all'),
    },
    display: readDisplay(d),
  };
}

export function readDisplay(raw: unknown, base: BoardDisplay = DEFAULT_DISPLAY): BoardDisplay {
  const d = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const fields = Array.isArray(d.fields)
    ? CARD_FIELDS.map((f) => f.id).filter((id) => (d.fields as unknown[]).includes(id))
    : base.fields;
  return {
    layout: oneOf(['board', 'list'] as const, d.layout, base.layout),
    groupBy: oneOf(['status', 'assignee', 'priority', 'project'] as const, d.groupBy, base.groupBy),
    sort: oneOf(['manual', 'priority', 'due', 'updated', 'created'] as const, d.sort, base.sort),
    size: oneOf(['comfortable', 'compact'] as const, d.size, base.size),
    fields,
  };
}

export function savedViewDef(view: SavedView): ViewDef {
  const config = readConfig(view.config);
  return { id: view.id, name: view.name, scope: config.scope, filter: config.filter, display: config.display, builtIn: false };
}

// ---- The address ---------------------------------------------------------

/** The address's names for each filter. */
const PARAM = {
  mineAs: 'mine',
  projects: 'projects',
  status: 'status',
  labelId: 'label',
  priority: 'priority',
  due: 'due',
  personId: 'person',
  teamId: 'team',
} as const satisfies Record<keyof BoardFilter, string>;

export const FILTER_PARAMS: string[] = Object.values(PARAM);

/** Whether an address says anything about the board, so it wins over what this device remembers. */
export function addressSaysBoard(params: URLSearchParams): boolean {
  return params.has('view') || params.has('scope') || FILTER_PARAMS.some((p) => params.has(p));
}

/**
 * The view an address asks for. The old `scope` parameter still works, so
 * bookmarks and the What's new links from before keep opening the same board.
 */
export function viewInAddress(params: URLSearchParams): string | null {
  const view = params.get('view');
  if (view) return view;
  const scope = params.get('scope');
  if (scope === 'mine' || scope === 'team' || scope === 'all') return scope;
  return null;
}

const splitList = (raw: string) =>
  raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);

/** The filters an address asks for: the view's own, with each one the address names in their place. */
export function filterInAddress(params: URLSearchParams, base: BoardFilter): BoardFilter {
  const f: BoardFilter = { ...base, projects: [...base.projects] };
  const get = (k: keyof BoardFilter) => params.get(PARAM[k]);
  const mine = get('mineAs');
  if (mine !== null) f.mineAs = oneOf(['all', 'assigned', 'created', 'added'] as const, mine, 'all');
  const projects = get('projects');
  if (projects !== null) f.projects = [...new Set(splitList(projects).map((k) => (k.toLowerCase() === NO_PROJECT ? NO_PROJECT : k.toUpperCase())))].slice(0, MAX_PROJECTS);
  const status = get('status');
  if (status !== null) f.status = status === 'all' ? 'all' : oneOf(STATUSES.map((s) => s.id), status, 'all' as Status);
  const label = get('labelId');
  if (label !== null) f.labelId = label || 'all';
  const priority = get('priority');
  if (priority !== null) f.priority = oneOf(['any', ...PRIORITIES] as const, priority, 'any');
  const due = get('due');
  if (due !== null) f.due = oneOf(['any', 'overdue', 'week', 'none'] as const, due, 'any');
  const person = get('personId');
  if (person !== null) f.personId = person || 'all';
  const team = get('teamId');
  if (team !== null) f.teamId = team || 'all';
  return f;
}

const sameList = (a: string[], b: string[]) => a.length === b.length && a.every((x, i) => x === b[i]);

/**
 * The address for a view and its filters: the view, and each filter that is
 * not what the view itself says. A filter taken off a view that has it is
 * written as 'any' (or an empty list), so the view's own does not come back.
 */
export function boardAddress(viewId: string, filter: BoardFilter, base: BoardFilter, keep?: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams();
  // Anything else on the address that is not the board's, such as a quick look.
  keep?.forEach((value, key) => {
    if (key !== 'view' && key !== 'scope' && key !== 'tab' && !FILTER_PARAMS.includes(key)) next.set(key, value);
  });
  next.set('view', viewId);
  (Object.keys(PARAM) as (keyof BoardFilter)[]).forEach((k) => {
    if (k === 'projects') {
      if (!sameList(filter.projects, base.projects)) next.set(PARAM.projects, filter.projects.join(','));
      return;
    }
    if (filter[k] !== base[k]) next.set(PARAM[k], String(filter[k]));
  });
  return next;
}

/** Whether two filters narrow the board the same way. */
export function sameFilter(a: BoardFilter, b: BoardFilter): boolean {
  return (Object.keys(PARAM) as (keyof BoardFilter)[]).every((k) =>
    k === 'projects' ? sameList([...a.projects].sort(), [...b.projects].sort()) : a[k] === b[k]
  );
}

export function sameDisplay(a: BoardDisplay, b: BoardDisplay): boolean {
  return (
    a.layout === b.layout &&
    a.groupBy === b.groupBy &&
    a.sort === b.sort &&
    a.size === b.size &&
    sameList([...a.fields].sort(), [...b.fields].sort())
  );
}

/**
 * Filters that only mean something in some views: which of mine on My tasks,
 * a team on My team. Moved to another view they are dropped, not kept hidden.
 */
export function fitToScope(filter: BoardFilter, scope: Scope): BoardFilter {
  return {
    ...filter,
    mineAs: scope === 'mine' ? filter.mineAs : 'all',
    teamId: scope === 'team' ? filter.teamId : 'all',
  };
}

/**
 * Picking another view: its own filters, keeping the project filter from a
 * ready-made view to the next, since a project is where somebody is working
 * rather than a way of looking. A saved view brings its own projects.
 */
export function filterOnSwitch(current: BoardFilter, to: ViewDef): BoardFilter {
  if (!to.builtIn) return { ...to.filter };
  return { ...to.filter, projects: [...current.projects] };
}

// ---- Chips ---------------------------------------------------------------

export interface Chip {
  key: keyof BoardFilter;
  /** "Project", "Priority": what is filtered. */
  label: string;
  /** "PHO, MOB", "High": what it is filtered to. */
  value: string;
}

export interface ChipNames {
  projectName?: (key: string) => string | undefined;
  labelName?: (id: string) => string | undefined;
  personName?: (id: string) => string | undefined;
  teamName?: (id: string) => string | undefined;
}

/**
 * Every filter narrowing the board, each to show as a chip with a way to take
 * it off. A ready-made view's own filter (Overdue's due date, Blocked's status)
 * is the tab that is lit, so it is not said twice; a saved view's filters all
 * show, since its name alone does not say what it holds.
 */
export function chipsFor(filter: BoardFilter, view: ViewDef, names: ChipNames = {}): Chip[] {
  const base = view.builtIn ? view.filter : NO_FILTER;
  const chips: Chip[] = [];
  if (filter.projects.length > 0 && !sameList(filter.projects, base.projects)) {
    const words = filter.projects.map((k) => (k === NO_PROJECT ? 'No project' : k));
    chips.push({ key: 'projects', label: 'Project', value: words.length > 3 ? `${words.length} projects` : words.join(', ') });
  }
  if (filter.mineAs !== 'all' && filter.mineAs !== base.mineAs) chips.push({ key: 'mineAs', label: 'Mine', value: MINE_AS_WORDS[filter.mineAs] });
  if (filter.status !== 'all' && filter.status !== base.status) chips.push({ key: 'status', label: 'Status', value: statusTitle(filter.status) });
  if (filter.personId !== 'all' && filter.personId !== base.personId)
    chips.push({ key: 'personId', label: 'Assignee', value: names.personName?.(filter.personId) ?? 'One person' });
  if (filter.teamId !== 'all' && filter.teamId !== base.teamId) chips.push({ key: 'teamId', label: 'Team', value: names.teamName?.(filter.teamId) ?? 'One team' });
  if (filter.labelId !== 'all' && filter.labelId !== base.labelId) chips.push({ key: 'labelId', label: 'Label', value: names.labelName?.(filter.labelId) ?? 'One label' });
  if (filter.priority !== 'any' && filter.priority !== base.priority) chips.push({ key: 'priority', label: 'Priority', value: PRIORITY_WORDS[filter.priority] });
  if (filter.due !== 'any' && filter.due !== base.due) chips.push({ key: 'due', label: 'Due', value: DUE_WORDS[filter.due] });
  return chips;
}

/** The filter with one chip taken off: back to the view's own, or to nothing. */
export function withoutChip(filter: BoardFilter, key: keyof BoardFilter, view: ViewDef): BoardFilter {
  const base = view.builtIn ? view.filter : NO_FILTER;
  const fallback = base[key];
  return { ...filter, [key]: Array.isArray(fallback) ? [...fallback] : fallback };
}

/** Every chip taken off. */
export function clearedFilter(view: ViewDef): BoardFilter {
  return view.builtIn ? { ...view.filter, projects: [] } : { ...NO_FILTER };
}

// ---- This device ---------------------------------------------------------

const boardKey = (userId: string | undefined) => `teamup.tasks.board.${userId ?? ''}`;
const projectsKey = (userId: string | undefined) => `teamup.tasks.projects.${userId ?? ''}`;
const displayKey = (userId: string | undefined) => `teamup.tasks.display.${userId ?? ''}`;

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    // Storage may be off; then it is not remembered.
  }
}

/**
 * The board somebody last looked at on this device, as an address, or null
 * when they never chose one. A choice made before views (the scope and which
 * of mine) counts as one.
 */
export function rememberedBoard(userId: string | undefined): URLSearchParams | null {
  const saved = read(boardKey(userId));
  const params = saved !== null ? new URLSearchParams(saved) : new URLSearchParams();
  if (saved === null) {
    const scope = read(`teamup.tasks.scope.${userId ?? ''}`);
    if (scope !== 'mine' && scope !== 'team' && scope !== 'all') return null;
    params.set('view', scope);
    const mine = read(`teamup.tasks.mineAs.${userId ?? ''}`);
    if (scope === 'mine' && (mine === 'assigned' || mine === 'created' || mine === 'added')) params.set('mine', mine);
  }
  // The project filter is shared with the reports, so it is kept apart.
  params.delete('projects');
  const projects = rememberedProjects(userId);
  if (projects.length > 0) params.set('projects', projects.join(','));
  return params;
}

export function rememberBoard(userId: string | undefined, address: URLSearchParams) {
  const board = new URLSearchParams();
  address.forEach((value, key) => {
    if (key === 'view' || (FILTER_PARAMS.includes(key) && key !== 'projects')) board.set(key, value);
  });
  write(boardKey(userId), board.toString());
}

/** The project filter last used here, on the board or the reports. */
export function rememberedProjects(userId: string | undefined): string[] {
  const saved = read(projectsKey(userId));
  return saved ? splitList(saved).slice(0, MAX_PROJECTS) : [];
}

export function rememberProjects(userId: string | undefined, projects: string[]) {
  write(projectsKey(userId), projects.length > 0 ? projects.join(',') : null);
}

/** Display options last used on this device, for each view. */
export function rememberedDisplay(userId: string | undefined, view: ViewDef): BoardDisplay {
  try {
    const all = JSON.parse(read(displayKey(userId)) ?? '{}') as Record<string, unknown>;
    return all[view.id] ? readDisplay(all[view.id], view.display) : view.display;
  } catch {
    return view.display;
  }
}

export function rememberDisplay(userId: string | undefined, viewId: string, display: BoardDisplay | null) {
  let all: Record<string, unknown>;
  try {
    all = JSON.parse(read(displayKey(userId)) ?? '{}') as Record<string, unknown>;
  } catch {
    all = {};
  }
  if (display) all[viewId] = display;
  else delete all[viewId];
  write(displayKey(userId), JSON.stringify(all));
}

/**
 * Where somebody starts when nothing says otherwise: a member on their own
 * tasks, somebody who manages people on their team's.
 */
export function firstView(managesSomebody: boolean): BuiltInId {
  return managesSomebody ? 'team' : 'mine';
}

// ---- Asking the server ---------------------------------------------------

/** The project filter as the server takes it: ids, and 'none'. Keys it does not know are dropped. */
export function projectIds(keys: string[], projects: { id: string; key: string }[]): string[] {
  const byKey = new Map(projects.map((p) => [p.key.toUpperCase(), p.id]));
  return keys.flatMap((k) => (k === NO_PROJECT ? [NO_PROJECT] : byKey.has(k) ? [byKey.get(k)!] : []));
}

/** The keys that still name a project, in the order given. */
export function knownProjects(keys: string[], projects: { key: string }[]): string[] {
  const known = new Set(projects.map((p) => p.key.toUpperCase()));
  return keys.filter((k) => k === NO_PROJECT || known.has(k));
}
