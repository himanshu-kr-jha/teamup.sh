import type { ReactNode } from 'react';
import { Check, SlidersHorizontal } from 'lucide-react';
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from '@teamup/ui/popover';
import { Button } from '@teamup/ui/button';
import { SegmentedControl } from '@teamup/ui/segmented-control';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@teamup/ui/select';
import { cn } from '@/shared/utils/cn';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { CARD_FIELDS, GROUP_WORDS, SORT_WORDS, sameDisplay, type BoardDisplay, type CardField, type GroupBy, type SortBy } from './boardState';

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
  className,
  anchorOnly = false,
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
  className?: string;
  /**
   * A phone's: no button of its own, as the Filter button's list opens it,
   * under this spot; and no layout, as a phone always lists its tasks.
   */
  anchorOnly?: boolean;
}) {
  const toggle = (f: CardField) =>
    onChange({ ...display, fields: display.fields.includes(f) ? display.fields.filter((x) => x !== f) : [...display.fields, f] });
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      {anchorOnly ? (
        <PopoverAnchor asChild>
          <span className={cn('block h-0', className)} aria-hidden="true" />
        </PopoverAnchor>
      ) : (
      <PopoverTrigger asChild>
        <Button
          variant="outline"
          size={compact ? 'icon' : 'sm'}
          className={cn('shrink-0', compact ? 'h-9 w-9' : 'h-9 gap-1.5 px-3', className)}
          aria-label="Display"
          {...shortcutHint('board.display', 'Display')}
          data-testid="board-display"
        >
          <SlidersHorizontal className="h-4 w-4" aria-hidden />
          {!compact && 'Display'}
        </Button>
      </PopoverTrigger>
      )}
      <PopoverContent align="end" className="w-80 max-w-[calc(100vw-1.5rem)] space-y-3 p-3" collisionPadding={12} aria-label="Display options">
        {/* A phone always lists its tasks, so it has no layout to choose. */}
        {!anchorOnly && (
          <Row label="Layout">
            <SegmentedControl
              size="sm"
              label="Layout"
              value={display.layout}
              onChange={(layout) => onChange({ ...display, layout })}
              options={[
                { value: 'board', label: 'Board' },
                { value: 'list', label: 'List' },
              ]}
            />
          </Row>
        )}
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
          <SegmentedControl
            size="sm"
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
                <Button
                  key={f.id}
                  variant="outline"
                  size="sm"
                  aria-pressed={on}
                  onClick={() => toggle(f.id)}
                  className={cn(
                    'h-7 gap-1 rounded-full px-2.5 text-xs shadow-none',
                    on ? 'border-primary/40 bg-primary-subtle text-primary-subtle-foreground hover:bg-primary-subtle' : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  {on && <Check className="h-3 w-3" aria-hidden />}
                  {f.label}
                </Button>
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
