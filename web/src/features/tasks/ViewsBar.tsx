import { useState } from 'react';
import { ChevronDown, Plus } from 'lucide-react';
import { Tabs, TabsTrigger } from '@teamup/ui/tabs';
import { ScrollTabsList } from '@teamup/ui/scroll-tabs-list';
import { Button } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { Input } from '@teamup/ui/input';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { cn } from '@/shared/utils/cn';
import type { ViewDef } from './boardState';
import { MAX_SAVED_VIEWS } from './useSavedViews';

const MAX_NAME = 60;

/** A tab with a line under it when chosen, as the canvas draws the views and the report tabs. */
export const UNDERLINE_TAB =
  'h-10 gap-1.5 rounded-none border-b-2 border-transparent px-2.5 py-1 text-sm text-muted-foreground hover:text-foreground data-[state=active]:border-primary data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none';
/** The row such tabs sit in: no box of its own. */
export const UNDERLINE_TABS = 'h-10 gap-1 rounded-none bg-transparent p-0';
/** A phone's views: round pills, the chosen one filled, as the phone board draws them. */
const PILL_TAB =
  'h-9 shrink-0 gap-1.5 rounded-full border border-border bg-background px-3.5 text-sm font-semibold text-foreground shadow-none data-[state=active]:border-foreground data-[state=active]:bg-foreground data-[state=active]:text-background data-[state=active]:shadow-none';
const PILL_TABS = 'h-auto gap-1.5 rounded-none bg-transparent p-0';

/**
 * The ready-made views and the ones somebody saved, as one row: picking one
 * is the whole of what most people do to the board. A saved view with
 * changes not yet saved carries a dot, and its menu saves or drops them.
 */
export function ViewsBar({
  views,
  saved,
  active,
  counts,
  modified,
  onPick,
  onSaveNew,
  onSaveChanges,
  onRevert,
  onRename,
  onDelete,
  pills = false,
}: {
  views: ViewDef[];
  saved: ViewDef[];
  active: string;
  /** Live counts, where they are cheap: Overdue and Blocked. */
  counts: Partial<Record<string, number>>;
  /** Whether what is showing differs from the active view. */
  modified: boolean;
  onPick: (id: string) => void;
  onSaveNew: (name: string) => Promise<void>;
  onSaveChanges: () => void;
  onRevert: () => void;
  onRename: (id: string, name: string) => Promise<void>;
  onDelete: (id: string) => void;
  /** A phone: pills, and no Save view button (saving a view is for a computer). */
  pills?: boolean;
}) {
  const [naming, setNaming] = useState<{ id?: string; name: string } | null>(null);
  const [confirming, setConfirming] = useState<ViewDef | null>(null);
  const activeSaved = saved.find((v) => v.id === active);
  const full = saved.length >= MAX_SAVED_VIEWS;
  const nameProblem = !naming ? '' : naming.name.trim() === '' ? 'Give the view a name.' : naming.name.trim().length > MAX_NAME ? `At most ${MAX_NAME} characters.` : '';

  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <Tabs value={active} onValueChange={onPick} className="min-w-0">
        <ScrollTabsList value={active} aria-label="Views" className={pills ? PILL_TABS : UNDERLINE_TABS} wrapperClassName="min-w-0">
          {[...views, ...saved].map((view) => (
            <TabsTrigger
              key={view.id}
              value={view.id}
              // An underline under the chosen view, as the canvas draws it, rather than a raised chip.
              className={pills ? PILL_TAB : UNDERLINE_TAB}
              data-testid={`view-${view.builtIn ? view.id : 'saved'}`}>
              <span className={cn(!view.builtIn && 'max-w-[10rem] truncate')}>{view.name}</span>
              {counts[view.id] !== undefined && (
                <span
                  className={cn(
                    'tabular-nums',
                    pills ? 'text-sm font-semibold' : 'text-caption font-semibold',
                    pills ? '' : (counts[view.id] ?? 0) > 0 ? 'text-destructive' : 'text-muted-foreground'
                  )}
                  aria-label={`${counts[view.id]} tasks`}
                >
                  {counts[view.id]}
                </span>
              )}
              {view.id === active && !view.builtIn && modified && (
                <span className="h-1.5 w-1.5 rounded-full bg-primary" role="img" aria-label="Unsaved changes" data-testid="view-unsaved" />
              )}
            </TabsTrigger>
          ))}
        </ScrollTabsList>
      </Tabs>

      {activeSaved ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" className="h-8 w-8 shrink-0" aria-label={`View ${activeSaved.name} options`}>
              <ChevronDown className="h-4 w-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            <DropdownMenuItem disabled={!modified} onSelect={onSaveChanges}>
              Save changes
            </DropdownMenuItem>
            <DropdownMenuItem disabled={!modified} onSelect={onRevert}>
              Discard changes
            </DropdownMenuItem>
            <DropdownMenuItem disabled={full} onSelect={() => setNaming({ name: `${activeSaved.name} copy`.slice(0, MAX_NAME) })}>
              Save as a new view
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => setNaming({ id: activeSaved.id, name: activeSaved.name })}>Rename</DropdownMenuItem>
            <DropdownMenuItem className="text-destructive focus:text-destructive" onSelect={() => setConfirming(activeSaved)}>
              Delete
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : pills ? null : (
        <Button
          variant="ghost"
          size="sm"
          className={cn('h-8 shrink-0 gap-1 px-2 text-muted-foreground', modified && 'text-foreground')}
          disabled={full}
          title={full ? `You can keep at most ${MAX_SAVED_VIEWS} views.` : 'Save what is showing as a view of your own'}
          onClick={() => setNaming({ name: '' })}
        >
          <Plus className="h-4 w-4" aria-hidden />
          <span className="hidden sm:inline">Save view</span>
          <span className="sr-only sm:hidden">Save view</span>
        </Button>
      )}

      {naming && (
        <FormDialog
          open
          onOpenChange={(open) => !open && setNaming(null)}
          title={naming.id ? 'Rename the view' : 'Save as a view'}
          description={naming.id ? undefined : 'The filters and display options showing now, under a name of your own. Only you see it, on every device.'}
          submitLabel={naming.id ? 'Rename' : 'Save view'}
          disabledReason={nameProblem || undefined}
          onSubmit={async () => {
            if (naming.id) await onRename(naming.id, naming.name.trim());
            else await onSaveNew(naming.name.trim());
          }}
        >
          <FormField name="name" label="Name">
            <Input
              autoFocus
              value={naming.name}
              maxLength={MAX_NAME + 20}
              onChange={(e) => setNaming({ ...naming, name: e.target.value })}
              placeholder="Stand-up, My bugs, Releases"
            />
          </FormField>
        </FormDialog>
      )}
      {confirming && (
        <FormDialog
          open
          onOpenChange={(open) => !open && setConfirming(null)}
          title={`Delete “${confirming.name}”?`}
          description="Only the view goes; no task changes."
          submitLabel="Delete"
          destructive
          onSubmit={async () => onDelete(confirming.id)}
        />
      )}
    </div>
  );
}
