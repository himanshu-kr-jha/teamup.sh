import { Navigate, useLocation } from 'react-router-dom';
import { BoardView } from './BoardView';
import { QuickLook } from './detail/QuickLook';
import { usePeek } from './detail/usePeek';
import { REPORT_TABS } from './dashboard/logic';
import { useDashboard } from './dashboard/useDashboard';

/**
 * Where an old /tasks address goes now that the reports have a page of their
 * own: a report tab to /tasks/reports with everything else it said, the Board
 * tab to the board. Null when it is the board's own address.
 */
export function reportsRedirect(search: string): string | null {
  const params = new URLSearchParams(search);
  const tab = params.get('tab');
  if (!tab) return null;
  if ((REPORT_TABS as readonly string[]).includes(tab)) return `/tasks/reports?${params.toString()}`;
  params.delete('tab');
  const rest = params.toString();
  return `/tasks${rest ? `?${rest}` : ''}`;
}

/**
 * /tasks, the board. Whether somebody gets My team is decided by the scope
 * the server returns with the dashboard, never by looking at their roles here.
 */
export function TasksPage() {
  const location = useLocation();
  const { peek, open, close } = usePeek();
  const { data, isError } = useDashboard(undefined);
  const redirect = reportsRedirect(location.search);
  if (redirect) return <Navigate to={redirect} replace />;
  const scope = data?.scope;
  // A dashboard that failed says nothing about managing anybody, so the board
  // goes on as a member's rather than waiting for ever.
  const managesSomebody = scope ? scope === 'team' || scope === 'org' : isError ? false : undefined;
  return (
    <>
      {/* Space on a card, or Quick look in its menu, opens it beside the board. */}
      <BoardView managesSomebody={managesSomebody} onPeek={(task) => (peek === (task.key || task.id) ? close() : open(task))} />
      <QuickLook />
    </>
  );
}
