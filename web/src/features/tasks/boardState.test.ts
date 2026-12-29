// @vitest-environment happy-dom
import { beforeEach, describe, expect, it } from 'vitest';
import {
  BUILT_IN,
  DEFAULT_DISPLAY,
  NO_FILTER,
  addressSaysBoard,
  boardAddress,
  builtInViews,
  chipsFor,
  clearedFilter,
  filterInAddress,
  filterOnSwitch,
  firstView,
  knownProjects,
  projectIds,
  readConfig,
  rememberBoard,
  rememberDisplay,
  rememberProjects,
  rememberedBoard,
  rememberedDisplay,
  rememberedProjects,
  sameFilter,
  viewInAddress,
  withoutChip,
} from './boardState';

const q = (s: string) => new URLSearchParams(s);

describe('the board in the address', () => {
  it('reads the project keys, upper-cased, with none for no project', () => {
    const f = filterInAddress(q('projects=pho,TEA,None'), NO_FILTER);
    expect(f.projects).toEqual(['PHO', 'TEA', 'none']);
  });

  it('keeps a view its own filters unless the address names them', () => {
    expect(filterInAddress(q('view=overdue'), BUILT_IN.overdue.filter).due).toBe('overdue');
    expect(filterInAddress(q('view=overdue&due=any'), BUILT_IN.overdue.filter).due).toBe('any');
  });

  it('writes only what differs from the view, so a plain view is just its name', () => {
    expect(boardAddress('mine', NO_FILTER, NO_FILTER).toString()).toBe('view=mine');
    const f = { ...BUILT_IN.overdue.filter, projects: ['PHO', 'none'], priority: 'high' as const };
    const address = boardAddress('overdue', f, BUILT_IN.overdue.filter);
    expect(address.get('projects')).toBe('PHO,none');
    expect(address.get('priority')).toBe('high');
    expect(address.has('due')).toBe(false);
    // Taken off the view that has it, it says so rather than coming back.
    expect(boardAddress('overdue', NO_FILTER, BUILT_IN.overdue.filter).get('due')).toBe('any');
  });

  it('round-trips', () => {
    const f = { ...NO_FILTER, projects: ['MOB'], labelId: 'l1', personId: 'p1', status: 'in_review' };
    const back = filterInAddress(boardAddress('all', f, NO_FILTER), NO_FILTER);
    expect(sameFilter(back, f)).toBe(true);
  });

  it('keeps what is not the board, and drops the old tab', () => {
    const address = boardAddress('all', NO_FILTER, NO_FILTER, q('tab=board&scope=mine&peek=PHO-1'));
    expect(address.get('peek')).toBe('PHO-1');
    expect(address.has('tab')).toBe(false);
    expect(address.has('scope')).toBe(false);
  });

  it('still opens the old scope links', () => {
    expect(viewInAddress(q('scope=team'))).toBe('team');
    expect(viewInAddress(q('view=blocked&scope=team'))).toBe('blocked');
    expect(viewInAddress(q('tab=board'))).toBeNull();
    expect(addressSaysBoard(q('tab=board'))).toBe(false);
    expect(addressSaysBoard(q('projects=PHO'))).toBe(true);
  });
});

describe('views', () => {
  it('offers My team only to somebody who manages somebody', () => {
    expect(builtInViews(false).map((v) => v.name)).toEqual(['My tasks', 'Overdue', 'Blocked', 'Everything']);
    expect(builtInViews(true).map((v) => v.name)).toEqual(['My tasks', 'My team', 'Overdue', 'Blocked', 'Everything']);
  });

  it('starts members on their own tasks and managers on their team', () => {
    expect(firstView(false)).toBe('mine');
    expect(firstView(true)).toBe('team');
    expect(BUILT_IN.team.display.groupBy).toBe('assignee');
  });

  it('keeps the project filter from one ready-made view to the next', () => {
    const now = { ...NO_FILTER, projects: ['PHO'], priority: 'high' as const };
    expect(filterOnSwitch(now, BUILT_IN.blocked)).toEqual({ ...BUILT_IN.blocked.filter, projects: ['PHO'] });
  });

  it('reads a saved view, defaulting anything it cannot', () => {
    const c = readConfig({ scope: 'mine', filter: { priority: 'urgent', projects: ['PHO', 3], status: 'nope' }, display: { groupBy: 'project', fields: ['due', 'x'] } });
    expect(c.scope).toBe('mine');
    expect(c.filter.priority).toBe('urgent');
    expect(c.filter.projects).toEqual(['PHO']);
    expect(c.filter.status).toBe('all');
    expect(c.display.groupBy).toBe('project');
    expect(c.display.fields).toEqual(['due']);
    expect(readConfig(null).display).toEqual(DEFAULT_DISPLAY);
  });
});

describe('chips', () => {
  const saved = { ...BUILT_IN.all, id: 'v1', name: 'Mine high', builtIn: false };

  it('shows every filter, but not the ready-made view’s own', () => {
    const f = { ...BUILT_IN.overdue.filter, projects: ['PHO', 'MOB'], priority: 'high' as const };
    expect(chipsFor(f, BUILT_IN.overdue).map((c) => `${c.label}: ${c.value}`)).toEqual(['Project: PHO, MOB', 'Priority: High']);
    expect(chipsFor({ ...NO_FILTER, due: 'overdue' }, saved).map((c) => c.label)).toEqual(['Due']);
  });

  it('names labels and people, and counts many projects', () => {
    const f = { ...NO_FILTER, projects: ['A', 'B', 'C', 'none'], labelId: 'l1', personId: 'p1' };
    const chips = chipsFor(f, BUILT_IN.all, { labelName: () => 'bug', personName: () => 'Alice Archer' });
    expect(chips.map((c) => c.value)).toEqual(['4 projects', 'Alice Archer', 'bug']);
    expect(chipsFor({ ...NO_FILTER, projects: ['none'] }, BUILT_IN.all)[0].value).toBe('No project');
  });

  it('takes one off, back to the view’s own', () => {
    const f = { ...NO_FILTER, due: 'week' as const, priority: 'low' as const };
    expect(withoutChip(f, 'due', BUILT_IN.overdue).due).toBe('overdue');
    expect(withoutChip(f, 'priority', BUILT_IN.overdue).priority).toBe('any');
    expect(clearedFilter(BUILT_IN.blocked)).toEqual(BUILT_IN.blocked.filter);
    expect(clearedFilter(saved)).toEqual(NO_FILTER);
  });
});

describe('remembered on this device', () => {
  beforeEach(() => localStorage.clear());

  it('is nothing at first, then the last board, per person', () => {
    expect(rememberedBoard('u1')).toBeNull();
    rememberBoard('u1', q('view=blocked&priority=high&peek=X'));
    expect(rememberedBoard('u1')?.toString()).toBe('view=blocked&priority=high');
    expect(rememberedBoard('u2')).toBeNull();
  });

  it('counts the scope chosen before views as a choice', () => {
    localStorage.setItem('teamup.tasks.scope.u1', 'mine');
    localStorage.setItem('teamup.tasks.mineAs.u1', 'added');
    expect(rememberedBoard('u1')?.toString()).toBe('view=mine&mine=added');
  });

  it('keeps the project filter apart, shared with the reports', () => {
    rememberBoard('u1', q('view=all&projects=PHO'));
    expect(rememberedBoard('u1')?.has('projects')).toBe(false);
    rememberProjects('u1', ['PHO', 'none']);
    expect(rememberedProjects('u1')).toEqual(['PHO', 'none']);
    expect(rememberedBoard('u1')?.get('projects')).toBe('PHO,none');
    rememberProjects('u1', []);
    expect(rememberedProjects('u1')).toEqual([]);
  });

  it('remembers display options per view', () => {
    expect(rememberedDisplay('u1', BUILT_IN.team).groupBy).toBe('assignee');
    rememberDisplay('u1', 'team', { ...DEFAULT_DISPLAY, size: 'compact' });
    expect(rememberedDisplay('u1', BUILT_IN.team)).toMatchObject({ size: 'compact', groupBy: 'status' });
    expect(rememberedDisplay('u1', BUILT_IN.mine).size).toBe('comfortable');
  });
});

describe('projects to the server', () => {
  const projects = [
    { id: 'p1', key: 'PHO' },
    { id: 'p2', key: 'MOB' },
  ];
  it('turns keys into ids and drops the unknown', () => {
    expect(projectIds(['PHO', 'none', 'GONE'], projects)).toEqual(['p1', 'none']);
    expect(knownProjects(['GONE', 'MOB', 'none'], projects)).toEqual(['MOB', 'none']);
  });
});
