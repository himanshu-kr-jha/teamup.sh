// @vitest-environment happy-dom
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';

// Round one of the new look (ticket 10): a task's status is a shape as well
// as a colour, on the rows, the section headers and the board's columns, and
// a priority is a shape too, so neither is told by colour alone.

vi.mock('@/features/notifications/unreadTasks', () => ({ useTaskNews: () => new Map() }));
vi.mock('@/features/notifications/TaskNewsMark', () => ({ TaskNewsMark: () => null, useHasNews: () => false, NEWS_EDGE: '' }));
vi.mock('@/shared/components/UserAvatar', () => ({
  PersonAvatar: ({ name }: { name: string }) => <span data-avatar={name} />,
}));
vi.mock('./boardDrag', () => ({
  DropColumn: ({ children, surface: _s, status: _t, overClassName: _o, ...rest }: Record<string, unknown> & { children: React.ReactNode }) => (
    <div {...rest}>{children}</div>
  ),
}));

import { PhoneTaskRow, PriorityMark, type BoardTask } from './TaskCard';
import { TaskList } from './TaskList';
import { PhoneList } from './PhoneList';
import { BoardColumns, type BoardGroup } from './BoardColumns';
import { BoardHeader } from './BoardHeader';
import { ViewsBar } from './ViewsBar';
import { boardEmpty, clearViewWords } from './boardPage';
import { BUILT_IN } from './boardState';
import { BoardSkeleton, TaskPageSkeleton } from './TasksSkeleton';
import { PR_STATE } from './development';
import { PriorityMark as PagePriority, PropertyRow, StatusMark, TaskCrumb } from './detail/parts';

const RAW_COLOUR = /\b(?:bg|text|border|ring)-(?:red|orange|amber|blue|gray|green|purple|emerald|violet|slate)-\d{2,3}\b/;

function task(over: Partial<BoardTask> = {}): BoardTask {
  return {
    id: 't1',
    key: 'PHO-212',
    title: 'Reconnect loops on 2G networks',
    description: '',
    status: 'in_progress',
    priority: 'urgent',
    taskType: 'task',
    labels: [{ name: 'calls', color: '#0b7665' }],
    assigneeId: 'u1',
    assigneeName: 'Alice Adams',
    createdAt: '2027-01-01T00:00:00Z',
    updatedAt: '2027-01-01T00:00:00Z',
    ...over,
  };
}

const html = (node: React.ReactNode) => renderToStaticMarkup(<MemoryRouter>{node}</MemoryRouter>);

describe('a priority', () => {
  it('is a number of bars, lowest one, highest three', () => {
    expect(html(<PriorityMark priority="low" word={false} />)).toContain('data-bars="1"');
    expect(html(<PriorityMark priority="medium" word={false} />)).toContain('data-bars="2"');
    expect(html(<PriorityMark priority="high" word={false} />)).toContain('data-bars="3"');
  });

  it('is a shape of its own when urgent, not only a red colour', () => {
    const urgent = html(<PriorityMark priority="urgent" word={false} />);
    expect(urgent).toContain('data-urgent');
    expect(urgent).not.toContain('data-bars');
  });

  it('says its word to a screen reader, and uses no fixed colours', () => {
    const out = html(<PriorityMark priority="high" word={false} />);
    expect(out).toContain('High priority');
    expect(out).not.toMatch(RAW_COLOUR);
  });
});

const listGroups = (status?: string): BoardGroup<BoardTask>[] => [
  { id: 'in_progress', title: 'In progress', status, total: 1, items: [{ task: task({ dueDate: '2020-01-01' }), after: false }] },
];

const list = (groups: BoardGroup<BoardTask>[]) =>
  html(
    <TaskList
      groups={groups}
      display={{ fields: ['priority', 'labels', 'due', 'assignee'], size: 'comfortable' }}
      marks="none"
      onUpdate={() => {}}
      itemProps={() => ({})}
      separator={null}
    />
  );

describe('the list', () => {
  it('heads a status section with its shape, and does not say the status again on each row', () => {
    const out = list(listGroups('in_progress'));
    const header = out.slice(out.indexOf('<h2'), out.indexOf('</h2>'));
    expect(header).toContain('lucide-contrast');
    expect(header).toContain('In progress');
    const row = out.slice(out.indexOf('data-testid="task-row"'));
    expect(row).toContain('lucide-contrast');
    expect(row).not.toContain('aria-label="In progress"');
  });

  it('names each row’s status when the sections are not statuses', () => {
    const out = list(listGroups(undefined));
    const row = out.slice(out.indexOf('data-testid="task-row"'));
    expect(row).toContain('role="img" aria-label="In progress"');
  });

  it('marks an overdue date with the danger token, not a fixed red', () => {
    const out = list(listGroups('in_progress'));
    expect(out).toContain('text-destructive');
    expect(out).not.toMatch(RAW_COLOUR);
  });
});

describe('the board', () => {
  it('heads a status column with its shape on a quiet header, not a coloured band', () => {
    const groups: BoardGroup<BoardTask>[] = [
      { id: 'blocked', title: 'Blocked', status: 'blocked', dropStatus: 'blocked', total: 1, items: [{ task: task({ status: 'blocked' }), after: false }] },
    ];
    const out = html(<BoardColumns groups={groups} dragging={false} separator={null} renderItem={(t) => <p>{t.title}</p>} />);
    expect(out).toContain('lucide-ban');
    expect(out).not.toMatch(RAW_COLOUR);
  });

  it('gives every column header the height of the tallest, so a header whose news count wraps does not stand taller', () => {
    const groups: BoardGroup<BoardTask>[] = ['todo', 'in_progress'].map((id) => ({
      id,
      title: id,
      status: id,
      dropStatus: id,
      total: 1,
      updated: id === 'in_progress' ? 3 : 0,
      items: [{ task: task({ id, status: id as BoardTask['status'] }), after: false }],
    }));
    const out = html(<BoardColumns groups={groups} dragging={false} separator={null} renderItem={(t) => <p>{t.title}</p>} />);
    // The headers share one grid row: each column is a subgrid of the board's two rows.
    expect(out).toContain('grid-rows-[auto_minmax(0,1fr)]');
    expect(out.match(/grid-rows-subgrid/g)).toHaveLength(2);
  });
});


describe('the list', () => {
  const list = (over: Partial<BoardTask> = {}, picked = false) =>
    html(
      <TaskList
        groups={[{ id: 'todo', title: 'To do', status: 'todo', dropStatus: 'todo', total: 1, updated: 0, items: [{ task: task({ status: 'todo', ...over }), after: false }] }]}
        display={{ fields: ['priority', 'due', 'assignee'], size: 'comfortable' }}
        marks="none"
        onUpdate={() => {}}
        itemProps={() => ({})}
        separator={null}
        selection={{ has: () => picked, toggle: () => {} }}
      />
    );

  it('shows the date alone in its column, as the boards do, and still says due or overdue', () => {
    const out = list({ dueDate: '2020-01-01' });
    expect(out).toMatch(/<span class="sr-only">Overdue <\/span>/);
    expect(out).not.toMatch(/>Overdue [A-Z]/);
  });

  it('tints a picked row in the primary token', () => {
    expect(list({}, true)).toContain('bg-primary-subtle');
    expect(list({}, false)).not.toContain('bg-primary-subtle');
  });
});

describe('the page header', () => {
  const header = (layout: 'board' | 'list') => html(<BoardHeader layout={layout} onLayout={() => {}} onNew={() => {}} />);

  it('chooses Board or List as a radio group, the chosen one checked', () => {
    const out = header('list');
    expect(out).toContain('role="radiogroup" aria-label="Layout"');
    expect(out).toMatch(/role="radio" aria-checked="true"[^>]*>.*?List/);
    expect(out).toMatch(/role="radio" aria-checked="false"[^>]*>.*?Board/);
  });

  it('keeps the way to the reports and to the projects', () => {
    const out = header('board');
    expect(out).toContain('href="/tasks/reports"');
    expect(out).toContain('href="/projects"');
  });

  it('has one main button, New task', () => {
    const out = header('board');
    expect(out.match(/bg-primary text-primary-foreground/g)?.length).toBe(1);
    expect(out).toContain('New task');
  });
});

describe('the views', () => {
  const bar = (counts: Record<string, number>) =>
    html(
      <ViewsBar
        views={[BUILT_IN.mine, BUILT_IN.overdue]}
        saved={[]}
        active="mine"
        counts={counts}
        modified={false}
        onPick={() => {}}
        onSaveNew={async () => {}}
        onSaveChanges={() => {}}
        onRevert={() => {}}
        onRename={async () => {}}
        onDelete={() => {}}
      />
    );

  it('counts what is overdue in the danger token', () => {
    const out = bar({ overdue: 2 });
    expect(out).toContain('text-destructive');
    expect(out).not.toMatch(RAW_COLOUR);
  });
});

describe('an empty board', () => {
  const base = { loaded: true, total: 0, filtered: false, searching: false, updatedOnly: false };

  it('says nothing while tasks are there or still loading', () => {
    expect(boardEmpty({ ...base, total: 3 })).toBeNull();
    expect(boardEmpty({ ...base, loaded: false })).toBeNull();
  });

  it('tells no results apart from nothing added yet', () => {
    expect(boardEmpty({ ...base, filtered: true })).toBe('no-results');
    expect(boardEmpty({ ...base, searching: true })).toBe('no-results');
    expect(boardEmpty(base)).toBe('nothing-yet');
  });

  it('says a ready-made view with its own filter is clear, not that nothing was ever added', () => {
    // Overdue with no overdue task is good news, not an empty workspace.
    expect(boardEmpty({ ...base, viewFiltered: true })).toBe('view-clear');
    expect(boardEmpty({ ...base, viewFiltered: true, filtered: true })).toBe('no-results');
    expect(boardEmpty({ ...base, viewFiltered: true, searching: true })).toBe('no-results');
  });

  it('words a clear ready-made view as good news about what it holds', () => {
    expect(clearViewWords(BUILT_IN.overdue.filter).title).toBe('Nothing overdue');
    expect(clearViewWords(BUILT_IN.blocked.filter).title).toBe('Nothing blocked');
    expect(clearViewWords(BUILT_IN.overdue.filter).body).toMatch(/due date/);
  });

  it('is caught up when only updated tasks are asked for', () => {
    expect(boardEmpty({ ...base, updatedOnly: true })).toBe('caught-up');
    expect(boardEmpty({ ...base, updatedOnly: true, searching: true })).toBe('no-results');
  });
});

describe('the task page', () => {
  it('shows the status as its shape beside the word', () => {
    expect(html(<StatusMark status="blocked" />)).toContain('lucide-ban');
    expect(html(<StatusMark status="done" />)).toContain('lucide-circle-check');
  });

  it('draws the priority with the same bars as the list', () => {
    expect(html(<PagePriority priority="medium" />)).toContain('data-bars="2"');
    expect(html(<PagePriority priority="urgent" />)).toContain('data-urgent');
  });

  it('lights a changed property with the warning token, not a fixed amber', () => {
    const out = html(
      <PropertyRow label="Status" changed>
        x
      </PropertyRow>
    );
    expect(out).toContain('bg-warning-subtle');
    expect(out).not.toMatch(RAW_COLOUR);
  });

  it('says where the task lives above it: its project and key', () => {
    const out = html(<TaskCrumb projectName="Photon" taskKey="PHO-212" />);
    expect(out).toMatch(/Photon.*PHO-212/);
    expect(out).toContain('data-testid="task-key"');
    expect(html(<TaskCrumb taskKey="PHO-212" />)).not.toContain('Photon');
  });
});

describe('waiting for tasks', () => {
  it('is named for a screen reader, and draws nothing for the first 300 ms', () => {
    for (const out of [html(<BoardSkeleton layout="list" />), html(<TaskPageSkeleton />)]) {
      expect(out).toContain('role="status"');
      expect(out).toContain('aria-busy="true"');
      expect(out).toContain('data-testid="view-loading"');
      expect(out).not.toContain('animate-pulse');
    }
    expect(html(<BoardSkeleton layout="board" />)).toContain('aria-label="Loading tasks"');
    expect(html(<TaskPageSkeleton />)).toContain('aria-label="Loading the task"');
  });
});

describe('a task on a phone', () => {
  const row = (over: Partial<BoardTask> = {}) =>
    html(<PhoneTaskRow task={task(over)} onUpdate={() => {}} display={{ fields: ['priority', 'due', 'assignee', 'labels'], size: 'comfortable' }} />);

  it('is a row: the title, then its priority in words, key and date on one line', () => {
    const out = row({ dueDate: '2020-01-01' });
    expect(out).toContain('Reconnect loops on 2G networks');
    const meta = out.slice(out.indexOf('data-testid="task-meta"'));
    expect(meta.indexOf('Urgent')).toBeGreaterThan(-1);
    expect(meta.indexOf('PHO-212')).toBeGreaterThan(meta.indexOf('Urgent'));
    expect(meta).toContain('text-destructive');
  });

  it('keeps the menu a thumb can reach, and tells who it is for', () => {
    const out = row();
    expect(out).toContain('aria-label="Task actions"');
    expect(out).toContain('Assigned to Alice Adams');
  });

  it('keeps a long title to one line, cut short as the boards draw it, so it cannot push the row wider', () => {
    const out = row({ title: 'x'.repeat(300) });
    expect(out).toMatch(/class="block truncate[^"]*"/);
    expect(out).toContain(`title="${'x'.repeat(300)}"`);
  });

  it('shows a box to pick it while several are being picked, ticked when it is', () => {
    const picking = (selected: boolean) =>
      html(
        <PhoneTaskRow
          task={task()}
          onUpdate={() => {}}
          display={{ fields: ['priority'], size: 'comfortable' }}
          selection={{ selecting: true, selected, onToggle: () => {}, onStart: () => {} }}
        />
      );
    expect(row()).not.toContain('type="checkbox"');
    expect(picking(false)).toMatch(/type="checkbox"[^>]*aria-label="Select PHO-212 Reconnect loops on 2G networks"/);
    expect(picking(true)).toMatch(/type="checkbox"[^>]*checked=""/);
  });

  it('ends the list with how a finger works it, as the boards word it', () => {
    const groups: BoardGroup<BoardTask>[] = [{ id: 'todo', title: 'To do', status: 'todo', dropStatus: 'todo', total: 1, updated: 0, items: [{ task: task(), after: false }] }];
    const out = html(<PhoneList groups={groups} renderItem={(t) => <p>{t.title}</p>} separator={null} />);
    expect(out).toContain('Swipe right to mark done · press and hold to change status or select several');
  });
});

describe('a pull request on the task page', () => {
  it('shows its state in the theme’s tokens, which have a dark pair, not fixed colours', () => {
    for (const state of Object.values(PR_STATE)) expect(state.tone).not.toMatch(RAW_COLOUR);
    expect(PR_STATE.open.tone).toContain('success');
    expect(PR_STATE.closed.tone).toContain('destructive');
  });
});
