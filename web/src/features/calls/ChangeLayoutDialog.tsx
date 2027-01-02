import { LayoutGrid } from 'lucide-react';
import { IconButton } from '@teamup/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@teamup/ui/dialog';
import { cn } from '@/shared/utils/cn';
import { CALL_SURFACE, controlClass } from './controlLook';
import { useCloseMore } from './CallBar';
import { LAYOUTS, MAX_TILES, MIN_TILES, useCallLayout, type LayoutMode } from './callLayout';

/** A small drawing of each layout, as the board has beside its name. */
const PICTURE: Record<LayoutMode, { columns: string; cells: string[] }> = {
  auto: { columns: '1fr 1fr', cells: ['1 / 3', 'auto', 'auto'] },
  tiled: { columns: '1fr 1fr 1fr', cells: ['auto', 'auto', 'auto', 'auto', 'auto', 'auto'] },
  spotlight: { columns: '1fr', cells: ['auto'] },
  sidebar: { columns: '3fr 1fr', cells: ['auto', 'auto'] },
};

/**
 * Change layout (CallGrid board): how you see the call. Each choice applies as it
 * is made; only you see it.
 */
export function ChangeLayoutDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const layout = useCallLayout();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className={cn(CALL_SURFACE, 'max-w-[420px] gap-0 rounded-2xl bg-call-tile p-4')} data-testid="change-layout">
        <DialogTitle className="mb-2 flex h-8 items-center text-body font-semibold sm:text-body">Change layout</DialogTitle>
        <div role="radiogroup" aria-label="Layout" className="flex flex-col gap-0.5">
          {LAYOUTS.map((l) => {
            const picture = PICTURE[l.mode];
            const on = layout.mode === l.mode;
            return (
              <label
                key={l.mode}
                className={cn('flex cursor-pointer items-center gap-3 rounded-[10px] px-3 py-2.5 text-small hover:bg-call-hover', on && 'bg-call-tab hover:bg-call-tab')}
              >
                <input type="radio" name="call-layout" checked={on} onChange={() => layout.set({ mode: l.mode })} className="size-[18px]" />
                <span className="min-w-0 flex-1 leading-snug">
                  <b className="font-semibold">{l.name}</b>
                  <span className="block text-caption text-muted-foreground">{l.description}</span>
                </span>
                <span
                  aria-hidden="true"
                  className="grid h-[34px] w-[52px] shrink-0 gap-0.5 rounded-md border border-input p-[3px]"
                  style={{ gridTemplateColumns: picture.columns }}
                >
                  {picture.cells.map((column, i) => (
                    <span key={i} className="rounded-[2px] bg-muted-foreground/40" style={{ gridColumn: column }} />
                  ))}
                </span>
              </label>
            );
          })}
        </div>
        <div className="mt-2.5 border-t border-border pt-3 text-small">
          <label className="block">
            <span className="flex justify-between">
              <span>Most tiles on screen</span>
              <b className="font-semibold tabular-nums">{layout.maxTiles}</b>
            </span>
            <input
              type="range"
              aria-label="Most tiles on screen"
              min={MIN_TILES}
              max={MAX_TILES}
              value={layout.maxTiles}
              onChange={(e) => layout.set({ maxTiles: Number(e.target.value) })}
              className="mt-1 w-full accent-ring"
            />
          </label>
          <span className="flex justify-between text-tiny text-muted-foreground" aria-hidden="true">
            <span>{MIN_TILES}</span>
            <span>{MAX_TILES}</span>
          </span>
          <label className="mt-2.5 flex cursor-pointer items-center gap-2.5">
            <input
              type="checkbox"
              checked={layout.hideNoVideo}
              onChange={(e) => layout.set({ hideNoVideo: e.target.checked })}
              className="size-4 accent-ring"
            />
            Hide tiles without video
          </label>
          <label className="mt-2 flex cursor-pointer items-center gap-2.5">
            <input
              type="checkbox"
              checked={layout.showSelf}
              onChange={(e) => layout.set({ showSelf: e.target.checked })}
              className="size-4 accent-ring"
            />
            Show my own tile in the grid
          </label>
          <DialogDescription className="mt-2.5 text-caption text-muted-foreground">
            Only you see this change. Whoever speaks moves into view, so the grid never hides the talker.
          </DialogDescription>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** The dialog where the call is, opened from More options or, on a phone, from More. */
export function CallLayoutDialog() {
  const open = useCallLayout((s) => s.dialogOpen);
  const setOpen = useCallLayout((s) => s.setDialogOpen);
  return <ChangeLayoutDialog open={open} onOpenChange={setOpen} />;
}

/** Change layout as a round control, in a phone's More sheet. */
export function ChangeLayoutButton() {
  const setOpen = useCallLayout((s) => s.setDialogOpen);
  const closeMore = useCloseMore();
  return (
    <IconButton
      label="Change layout"
      variant="secondary"
      className={controlClass('normal')}
      onClick={() => {
        closeMore();
        setOpen(true);
      }}
    >
      <LayoutGrid aria-hidden="true" />
    </IconButton>
  );
}
