import type { ReactNode } from 'react';
import { Check, SlidersHorizontal } from 'lucide-react';
import { Popover, PopoverContent, PopoverTrigger } from '@/shared/components/ui/popover';
import { Button } from '@/shared/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { cn } from '@/shared/utils/cn';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { CARD_FIELDS, GROUP_WORDS, SORT_WORDS, sameDisplay, type BoardDisplay, type CardField, type GroupBy, type SortBy } from './boardState';

function Segmented<T extends string>({ value, options, onChange, label }: { value: T; options: { value: T; label: string }[]; onChange: (v: T) => void; label: string }) {
  return (
    <div role="radiogroup" aria-label={label} className="inline-flex rounded-md border border-border p-0.5">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={cn(
            'h-7 rounded px-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
            value === o.value ? 'bg-secondary text-secondary-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-3">
      <span className="text-sm text-muted-foreground">{label}</span>
      {children}
    </div>
  );
}

/**
 * How the board is laid out: grouping, order, card size and what a card
 * shows. Kept per view on this device, and in a view when it is saved.
 */
export function DisplayMenu({
  display,
  base,
  onChange,
  open,
  onOpenChange,
  compact = false,
  groupings,
}: {
  display: BoardDisplay;
  /** The view's own, for Reset. */
  base: BoardDisplay;
  onChange: (next: BoardDisplay) => void;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  compact?: boolean;
  /** What the board can be grouped by here. */
  groupings: GroupBy[];
}) {
  const toggle = (f: CardField) =>
    onChange({ ...display, fields: display.fields.includes(f) ? display.fields.filter((x) => x !== f) : [...display.fields, f] });
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>
        <Button
          variant="outline"
          size={compact ? 'icon' : 'sm'}
          className={cn('shrink-0', compact ? 'h-9 w-9' : 'h-9 gap-1.5 px-3')}
          aria-label="Display"
          {...shortcutHint('board.display', 'Display')}
          data-testid="board-display"
        >
          <SlidersHorizontal className="h-4 w-4" aria-hidden />
          {!compact && 'Display'}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80 max-w-[calc(100vw-1.5rem)] space-y-3 p-3" collisionPadding={12} aria-label="Display options">
        <Row label="Layout">
          <Segmented
            label="Layout"
            value={display.layout}
            onChange={(layout) => onChange({ ...display, layout })}
            options={[
              { value: 'board', label: 'Board' },
              { value: 'list', label: 'List' },
            ]}
          />
        </Row>
        <Row label="Group by">
          <Select value={display.groupBy} onValueChange={(v) => onChange({ ...display, groupBy: v as GroupBy })}>
            <SelectTrigger className="h-8 w-40 text-sm" aria-label="Group by">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {groupings.map((g) => (
                <SelectItem key={g} value={g}>
                  {GROUP_WORDS[g]}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Row>
        <Row label="Sort by">
          <Select value={display.sort} onValueChange={(v) => onChange({ ...display, sort: v as SortBy })}>
            <SelectTrigger className="h-8 w-40 text-sm" aria-label="Sort by">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {(Object.keys(SORT_WORDS) as SortBy[]).map((s) => (
                <SelectItem key={s} value={s}>
                  {SORT_WORDS[s]}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Row>
        <Row label="Card size">
          <Segmented
            label="Card size"
            value={display.size}
            onChange={(size) => onChange({ ...display, size })}
            options={[
              { value: 'comfortable', label: 'Comfortable' },
              { value: 'compact', label: 'Compact' },
            ]}
          />
        </Row>
        <div className="border-t border-border pt-3">
          <p className="mb-2 text-sm text-muted-foreground">Show on cards</p>
          <div className="flex flex-wrap gap-1.5" role="group" aria-label="Show on cards">
            {CARD_FIELDS.map((f) => {
              const on = display.fields.includes(f.id);
              return (
                <button
                  key={f.id}
                  type="button"
                  aria-pressed={on}
                  onClick={() => toggle(f.id)}
                  className={cn(
                    'inline-flex h-7 items-center gap-1 rounded-full border px-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                    on ? 'border-primary/40 bg-primary/10 text-foreground' : 'border-border text-muted-foreground hover:text-foreground'
                  )}
                >
                  {on && <Check className="h-3 w-3" aria-hidden />}
                  {f.label}
                </button>
              );
            })}
          </div>
        </div>
        {!sameDisplay(display, base) && (
          <div className="flex justify-end border-t border-border pt-2">
            <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => onChange(base)}>
              Reset to the view’s own
            </Button>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
