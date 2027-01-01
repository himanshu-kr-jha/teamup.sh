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

import { PriorityMark, type BoardTask } from './TaskCard';
import { TaskList } from './TaskList';
import { BoardColumns, type BoardGroup } from './BoardColumns';

const RAW_COLOUR = /\b(?:bg|text|border|ring)-(?:red|orange|amber|blue|gray|green|purple)-\d{2,3}\b/;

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
});
