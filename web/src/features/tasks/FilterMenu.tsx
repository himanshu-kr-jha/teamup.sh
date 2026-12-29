import { useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { Check, ChevronLeft, ChevronRight, ListFilter, Search, X } from 'lucide-react';
import { Popover, PopoverContent, PopoverTrigger } from '@/shared/components/ui/popover';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import type { BoardFilter, Chip } from './boardState';

export interface FilterOption {
  value: string;
  label: string;
  /** Said after the label, quieter: a project's name beside its key, an email. */
  hint?: string;
  /** A colour dot before it, as labels and priorities have. */
  dot?: string;
  /** A heading the option starts, such as "No project" apart from the projects. */
  apart?: boolean;
}

export interface FilterField {
  key: keyof BoardFilter;
  label: string;
  /** Several at once (projects), or one. */
  multi?: boolean;
  /** A search box over the options, for lists that grow. */
  searchable?: boolean;
  /** The value that means "not filtered", for a single choice. */
  any?: string;
  options: FilterOption[];
}

function matches(option: FilterOption, query: string) {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return `${option.label} ${option.hint ?? ''}`.toLowerCase().includes(q);
}

/** Arrow keys move between the options of a list, as in any menu. */
function arrowsMove(e: KeyboardEvent<HTMLElement>) {
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
  const items = Array.from(e.currentTarget.querySelectorAll<HTMLElement>('[data-filter-item]'));
  if (items.length === 0) return;
  e.preventDefault();
  const at = items.indexOf(document.activeElement as HTMLElement);
  const next = e.key === 'ArrowDown' ? (at + 1) % items.length : (at - 1 + items.length) % items.length;
  items[at < 0 ? 0 : next].focus();
}

/**
 * One Filter button for every way of narrowing the board. It opens on the
 * list of what can be filtered; picking one shows its choices in the same
 * place, with a way back. What is set shows outside, as chips.
 */
export function FilterMenu({
  filter,
  fields,
  onChange,
  open,
  onOpenChange,
  count,
  compact = false,
}: {
  filter: BoardFilter;
  fields: FilterField[];
  onChange: (next: BoardFilter) => void;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** How many chips are showing, said on the button too. */
  count: number;
  /** An icon button, on a phone. */
  compact?: boolean;
}) {
  const [fieldKey, setFieldKey] = useState<keyof BoardFilter | null>(null);
  const [query, setQuery] = useState('');
  const field = fields.find((f) => f.key === fieldKey) ?? null;
  const searchRef = useRef<HTMLInputElement>(null);

  const setOpen = (next: boolean) => {
    onOpenChange(next);
    if (!next) {
      setFieldKey(null);
      setQuery('');
    }
  };
  const pickField = (key: keyof BoardFilter) => {
    setFieldKey(key);
    setQuery('');
  };

  const current = (f: FilterField): string => {
    if (f.multi) {
      const list = filter[f.key] as string[];
      if (list.length === 0) return '';
      if (list.length === 1) return f.options.find((o) => o.value === list[0])?.label ?? list[0];
      return `${list.length}`;
    }
    const value = filter[f.key] as string;
    if (value === f.any) return '';
    return f.options.find((o) => o.value === value)?.label ?? '';
  };

  const choose = (f: FilterField, value: string) => {
    if (f.multi) {
      const list = filter[f.key] as string[];
      const next = list.includes(value) ? list.filter((v) => v !== value) : [...list, value];
      onChange({ ...filter, [f.key]: next });
      return;
    }
    const value0 = filter[f.key] as string;
    onChange({ ...filter, [f.key]: value0 === value ? f.any : value });
    // One choice made: back to the list of filters, which shows it.
    setFieldKey(null);
  };

  const shown = useMemo(() => (field ? field.options.filter((o) => matches(o, query)) : []), [field, query]);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          variant="outline"
          size={compact ? 'icon' : 'sm'}
          className={cn('shrink-0', compact ? 'relative h-9 w-9' : 'h-9 gap-1.5 px-3')}
          aria-label={count > 0 ? `Filter, ${count} on` : 'Filter'}
          {...shortcutHint('board.filter', 'Filter')}
          data-testid="board-filter"
        >
          <ListFilter className="h-4 w-4" aria-hidden />
          {!compact && 'Filter'}
          {count > 0 &&
            (compact ? (
              <span className="absolute -right-1 -top-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold text-primary-foreground" aria-hidden>
                {count}
              </span>
            ) : (
              <span className="rounded-full bg-primary/10 px-1.5 text-xs font-semibold tabular-nums text-primary" aria-hidden>
                {count}
              </span>
            ))}
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        className="w-72 max-w-[calc(100vw-1.5rem)] p-0"
        collisionPadding={12}
        aria-label={field ? `Filter by ${field.label.toLowerCase()}` : 'Filter by'}
        onOpenAutoFocus={(e) => {
          // On a phone the keyboard would cover the list; elsewhere the first item.
          e.preventDefault();
          const content = e.currentTarget as HTMLElement;
          requestAnimationFrame(() => content.querySelector<HTMLElement>('[data-filter-item]')?.focus({ preventScroll: true }));
        }}
      >
        {!field ? (
          <div role="menu" aria-label="Filter by" className="p-1" onKeyDown={arrowsMove}>
            <p className="px-2 pb-1 pt-1.5 text-xs font-medium text-muted-foreground">Filter by</p>
            {fields.map((f) => {
              const now = current(f);
              return (
                <button
                  key={f.key}
                  type="button"
                  role="menuitem"
                  data-filter-item
                  className="flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm outline-none hover:bg-accent focus-visible:bg-accent"
                  onClick={() => pickField(f.key)}
                  aria-label={now ? `${f.label}: ${f.multi && /^\d+$/.test(now) ? `${now} chosen` : now}` : f.label}
                >
                  <span className="flex-1">{f.label}</span>
                  {now && <span className="max-w-[8rem] truncate text-xs text-muted-foreground">{f.multi && /^\d+$/.test(now) ? `${now} chosen` : now}</span>}
                  <ChevronRight className="h-4 w-4 text-muted-foreground" aria-hidden />
                </button>
              );
            })}
          </div>
        ) : (
          <div className="flex max-h-[min(26rem,70vh)] flex-col">
            <div className="flex items-center gap-1 border-b border-border p-1">
              <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => setFieldKey(null)} aria-label="Back to filters">
                <ChevronLeft className="h-4 w-4" />
              </Button>
              <span className="flex-1 text-sm font-medium">{field.label}</span>
              {field.multi && (filter[field.key] as string[]).length > 0 && (
                <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => onChange({ ...filter, [field.key]: [] })}>
                  Clear
                </Button>
              )}
            </div>
            {field.searchable && (
              <div className="relative border-b border-border">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
                <input
                  ref={searchRef}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder={`Search ${field.label.toLowerCase()}`}
                  aria-label={`Search ${field.label.toLowerCase()}`}
                  className="h-9 w-full bg-transparent pl-8 pr-2 text-sm outline-none placeholder:text-muted-foreground"
                  onKeyDown={(e) => {
                    if (e.key === 'ArrowDown') {
                      e.preventDefault();
                      (e.currentTarget.parentElement?.nextElementSibling?.querySelector('[data-filter-item]') as HTMLElement | null)?.focus();
                    }
                    if (e.key === 'Enter' && shown.length === 1) choose(field, shown[0].value);
                  }}
                />
              </div>
            )}
            <div
              role="listbox"
              aria-label={field.label}
              aria-multiselectable={field.multi || undefined}
              className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-1"
              onKeyDown={arrowsMove}
            >
              {shown.length === 0 && <p className="px-2 py-3 text-center text-sm text-muted-foreground">Nothing matches “{query.trim()}”.</p>}
              {shown.map((o, i) => {
                const on = field.multi ? (filter[field.key] as string[]).includes(o.value) : filter[field.key] === o.value;
                return (
                  <OptionRow key={o.value} option={o} on={on} multi={!!field.multi} divider={o.apart && i > 0} onPick={() => choose(field, o.value)} />
                );
              })}
            </div>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}

function OptionRow({ option, on, multi, divider, onPick }: { option: FilterOption; on: boolean; multi: boolean; divider?: boolean; onPick: () => void }) {
  return (
    <>
      {divider && <div role="presentation" className="-mx-1 my-1 h-px bg-border" />}
      <div
        role="option"
        aria-selected={on}
        tabIndex={-1}
        data-filter-item
        onClick={onPick}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onPick();
          }
        }}
        className="flex cursor-pointer select-none items-center gap-2 rounded-sm px-2 py-1.5 text-sm outline-none hover:bg-accent focus-visible:bg-accent"
      >
        <span
          className={cn(
            'flex h-4 w-4 shrink-0 items-center justify-center',
            multi && 'rounded-[4px] border border-input',
            multi && on && 'border-primary bg-primary text-primary-foreground'
          )}
          aria-hidden
        >
          {on && <Check className="h-3.5 w-3.5" />}
        </span>
        {option.dot && <span className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: option.dot }} aria-hidden />}
        <span className="min-w-0 flex-1 truncate">
          {option.label}
          {option.hint && <span className="ml-1.5 text-muted-foreground">{option.hint}</span>}
        </span>
      </div>
    </>
  );
}

/** What narrows the board, each with a way to take it off, and Clear all. */
export function FilterChips({ chips, onRemove, onClear, children }: { chips: Chip[]; onRemove: (chip: Chip) => void; onClear: () => void; children?: ReactNode }) {
  if (chips.length === 0) return null;
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5" role="group" aria-label="Filters on" data-testid="filter-chips">
      {chips.map((chip) => (
        <span
          key={chip.key}
          className="inline-flex h-7 max-w-full items-center gap-1 rounded-md border border-border bg-muted/60 pl-2 pr-0.5 text-xs"
          data-testid="filter-chip"
        >
          <span className="shrink-0 text-muted-foreground">{chip.label}:</span>
          <span className="min-w-0 truncate font-medium">{chip.value}</span>
          <button
            type="button"
            className="ml-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded text-muted-foreground hover:bg-background hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            aria-label={`Remove ${chip.label.toLowerCase()} filter`}
            onClick={() => onRemove(chip)}
          >
            <X className="h-3.5 w-3.5" aria-hidden />
          </button>
        </span>
      ))}
      <Button variant="ghost" size="sm" className="h-7 px-2 text-xs text-muted-foreground" onClick={onClear}>
        Clear all
      </Button>
      {children}
    </div>
  );
}
