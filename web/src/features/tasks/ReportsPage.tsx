import { useState } from 'react';
import { LayoutGrid, Plus } from 'lucide-react';
import { Link } from 'react-router-dom';
import { Button } from '@teamup/ui/button';
import { Skeleton } from '@teamup/ui/skeleton';
import { UNDERLINE_TAB, UNDERLINE_TABS } from './ViewsBar';
import { Tabs, TabsContent, TabsTrigger } from '@teamup/ui/tabs';
import { ScrollTabsList } from '@teamup/ui/scroll-tabs-list';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { CreateTaskDialog } from './CreateTaskDialog';
import { ByPersonTab } from './dashboard/ByPersonTab';
import { ContributionTab } from './dashboard/ContributionTab';
import { HistoryTab } from './dashboard/HistoryTab';
import { resolveTab, TAB_LABELS, tabsForScope, type TabId } from './dashboard/logic';
import { OverviewTab } from './dashboard/OverviewTab';
import { ScrumTab } from './dashboard/ScrumTab';
import { useDashboard } from './dashboard/useDashboard';
import { useTabParams } from './dashboard/useTabParams';

/**
 * /tasks/reports: the dashboards, apart from the board, with one row of tabs.
 * Which tabs somebody gets is decided by the scope the server returns with
 * the dashboard, never by looking at their roles here.
 */
export function ReportsPage() {
  const params = useTabParams();
  const { data, isPending } = useDashboard(params.team);
  const [createOpen, setCreateOpen] = useState(false);
  useShortcut('task.new', () => setCreateOpen(true));

  const scope = data?.scope;
  const tab = resolveTab(params.tab, scope);
  // If the dashboard failed there is no scope to go on; the tab asked for shows its own error.
  const tabs: TabId[] = scope ? tabsForScope(scope) : [...new Set<TabId>(['overview', tab])];

  return (
    <Tabs value={tab} onValueChange={params.selectTab} className="flex h-full min-h-0 flex-col bg-background">
      <div className="flex shrink-0 items-center gap-2 border-b border-border px-3 pt-2 md:gap-4 md:px-6" data-testid="reports-header" aria-busy={isPending}>
        <h1 className={tabs.length > 1 ? 'hidden text-page font-semibold md:block' : 'text-page font-semibold'}>Reports</h1>
        {isPending ? (
          <Skeleton className="my-1 h-8 min-w-0 flex-1 md:max-w-md" />
        ) : (
          tabs.length > 1 && (
            <ScrollTabsList value={tab} aria-label="Reports" className={UNDERLINE_TABS} wrapperClassName="flex-1 md:flex-none">
              {tabs.map((id) => (
                <TabsTrigger key={id} value={id} className={UNDERLINE_TAB}>
                  {TAB_LABELS[id]}
                </TabsTrigger>
              ))}
            </ScrollTabsList>
          )
        )}
        <div className="ml-auto flex shrink-0 items-center gap-2 pb-2">
          <Button asChild variant="outline" size="sm" className="hidden h-9 gap-1.5 md:inline-flex">
            <Link to="/tasks">
              <LayoutGrid className="h-4 w-4" aria-hidden />
              Board
            </Link>
          </Button>
          <Button asChild variant="outline" size="icon" className="shrink-0 md:hidden" aria-label="Board">
            <Link to="/tasks">
              <LayoutGrid className="h-5 w-5" aria-hidden />
            </Link>
          </Button>
          <Button onClick={() => setCreateOpen(true)} aria-label="New task" {...shortcutHint('task.new', 'New task')} className="px-2.5 md:px-4">
            <Plus aria-hidden="true" />
            <span className="hidden md:inline">New task</span>
          </Button>
        </div>
      </div>

      <TabsContent value={tab} className="mt-0 min-h-0 flex-1 focus-visible:ring-0 focus-visible:ring-offset-0">
        {tab === 'overview' && <OverviewTab />}
        {tab === 'person' && <ByPersonTab />}
        {tab === 'scrum' && <ScrumTab />}
        {tab === 'history' && <HistoryTab />}
        {tab === 'contribution' && <ContributionTab />}
      </TabsContent>

      <CreateTaskDialog open={createOpen} onOpenChange={setCreateOpen} />
    </Tabs>
  );
}
