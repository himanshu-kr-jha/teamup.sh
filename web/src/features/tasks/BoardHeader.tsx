import { BarChart3, FolderGit2, Kanban, List, Plus } from 'lucide-react';
import { Link } from 'react-router-dom';
import { Button } from '@teamup/ui/button';
import { SegmentedControl } from '@teamup/ui/segmented-control';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import type { BoardDisplay } from './boardState';

/**
 * The page's one header: where you are, how the tasks are laid out, the way to
 * the reports and the projects, and its one main button, New task.
 */
export function BoardHeader({
  layout,
  onLayout,
  onNew,
}: {
  layout: BoardDisplay['layout'];
  onLayout: (layout: BoardDisplay['layout']) => void;
  onNew: () => void;
}) {
  return (
    <div className="flex shrink-0 items-center gap-3 px-3 pb-1 pt-3 md:px-6 md:pt-4">
      <h1 className="text-page font-semibold">Tasks</h1>
      {/* A phone shows one status at a time, so the choice is for wider screens. */}
      <SegmentedControl
        label="Layout"
        size="sm"
        className="hidden md:inline-flex"
        value={layout}
        onChange={onLayout}
        options={[
          { value: 'board', title: 'Board', icon: <Kanban aria-hidden />, label: <span className="sr-only">Board</span> },
          { value: 'list', title: 'List', icon: <List aria-hidden />, label: <span className="sr-only">List</span> },
        ]}
      />
      <div className="ml-auto flex shrink-0 items-center gap-2">
        <Button asChild variant="outline" size="icon" title="Projects">
          <Link to="/projects" aria-label="Projects">
            <FolderGit2 aria-hidden="true" />
          </Link>
        </Button>
        <Button asChild variant="outline" size="icon" title="Reports">
          <Link to="/tasks/reports" aria-label="Reports">
            <BarChart3 aria-hidden="true" />
          </Link>
        </Button>
        <Button onClick={onNew} aria-label="New task" {...shortcutHint('task.new', 'New task')} className="px-2.5 md:px-4">
          <Plus aria-hidden="true" />
          <span className="hidden md:inline">New task</span>
        </Button>
      </div>
    </div>
  );
}
