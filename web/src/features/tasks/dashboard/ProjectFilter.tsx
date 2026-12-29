import { useState } from 'react';
import { Check, ChevronDown, Search } from 'lucide-react';
import { Popover, PopoverContent, PopoverTrigger } from '@/shared/components/ui/popover';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { NO_PROJECT } from '../boardState';
import { useReportProjects } from './useReportProjects';

/** What the project filter's button says: all of them, the one, or how many. */
export function projectsWording(keys: string[], projects: { key: string; name: string }[]): string {
  if (keys.length === 0) return 'All projects';
  if (keys.length === 1) {
    if (keys[0] === NO_PROJECT) return 'No project';
    const p = projects.find((x) => x.key.toUpperCase() === keys[0]);
    return p ? `${p.key} ${p.name}` : keys[0];
  }
  return `${keys.length} projects`;
}

/**
 * Narrows a report to some projects, the same filter as the board's and
 * remembered with it: any number of projects, and No project for tasks in none.
 */
export function ProjectFilter({ className }: { className?: string }) {
  const { keys, projects, setProjects } = useReportProjects();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const q = query.trim().toLowerCase();
  const options = [
    { value: NO_PROJECT, label: 'No project', hint: '' },
    ...projects
      .slice()
      .sort((a, b) => a.key.localeCompare(b.key))
      .map((p) => ({ value: p.key.toUpperCase(), label: p.key, hint: p.name })),
  ].filter((o) => !q || `${o.label} ${o.hint}`.toLowerCase().includes(q));
  const toggle = (v: string) => setProjects(keys.includes(v) ? keys.filter((k) => k !== v) : [...keys, v]);

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setQuery('');
      }}
    >
      <PopoverTrigger asChild>
        <Button variant="outline" className={cn('h-9 w-full justify-between gap-2 px-3 font-normal sm:w-48', className)} aria-label={`Projects: ${projectsWording(keys, projects)}`}>
          <span className={cn('min-w-0 truncate', keys.length === 0 && 'text-muted-foreground')}>{projectsWording(keys, projects)}</span>
          <ChevronDown className="h-4 w-4 shrink-0 opacity-50" aria-hidden />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72 max-w-[calc(100vw-1.5rem)] p-0" collisionPadding={12}>
        <div className="relative border-b border-border">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search projects"
            aria-label="Search projects"
            className="h-9 w-full bg-transparent pl-8 pr-2 text-sm outline-none placeholder:text-muted-foreground"
          />
        </div>
        <div role="listbox" aria-label="Projects" aria-multiselectable className="max-h-72 overflow-y-auto overscroll-contain p-1">
          {options.map((o, i) => {
            const on = keys.includes(o.value);
            return (
              <div key={o.value}>
                {i === 1 && o.value !== NO_PROJECT && options[0]?.value === NO_PROJECT && <div className="-mx-1 my-1 h-px bg-border" />}
                <div
                  role="option"
                  aria-selected={on}
                  tabIndex={0}
                  onClick={() => toggle(o.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      toggle(o.value);
                    }
                  }}
                  className="flex cursor-pointer select-none items-center gap-2 rounded-sm px-2 py-1.5 text-sm outline-none hover:bg-accent focus-visible:bg-accent"
                >
                  <span className={cn('flex h-4 w-4 shrink-0 items-center justify-center rounded-[4px] border border-input', on && 'border-primary bg-primary text-primary-foreground')} aria-hidden>
                    {on && <Check className="h-3.5 w-3.5" />}
                  </span>
                  <span className="min-w-0 flex-1 truncate">
                    {o.label}
                    {o.hint && <span className="ml-1.5 text-muted-foreground">{o.hint}</span>}
                  </span>
                </div>
              </div>
            );
          })}
          {options.length === 0 && <p className="px-2 py-3 text-center text-sm text-muted-foreground">No project matches “{query.trim()}”.</p>}
        </div>
        {keys.length > 0 && (
          <div className="flex justify-end border-t border-border p-1">
            <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => setProjects([])}>
              Clear
            </Button>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
