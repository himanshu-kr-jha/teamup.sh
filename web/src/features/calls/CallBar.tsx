import { createContext, useContext, useState, type ReactNode } from 'react';
import { Ellipsis, PhoneOff } from 'lucide-react';
import { IconButton } from '@teamup/ui/button';
import { Sheet, SheetContent, SheetTrigger } from '@teamup/ui/sheet';
import { cn } from '@/shared/utils/cn';
import { CALL_SURFACE, controlClass } from './controlLook';

/**
 * The one control bar under a call (round one, ticket 09): what is going on at
 * the left (raised hands), the controls in the middle, and Leave at the right
 * end, apart from them, so it is never pressed on the way to something else.
 * On a phone the side columns give their room to the controls.
 */
export function CallBar({
  status,
  leave,
  children,
  className,
}: {
  status?: ReactNode;
  leave?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      role="group"
      aria-label="Call controls"
      className={cn(
        // The boards' bar: what is going on at the left, the controls centred, and
        // the People, the chat and Leave at the right, on a laptop. Below one the
        // left gives its room to the controls, so a hand going up never moves them.
        'grid w-full grid-cols-[minmax(0,1fr)_auto] items-center gap-2 sm:gap-3 lg:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)]',
        className
      )}
    >
      {/* What is going on, at the left, on a laptop. */}
      <div className="hidden min-w-0 items-center gap-2 text-small text-muted-foreground lg:flex" data-testid="call-bar-status">{status}</div>
      {/* A phone's 360 px holds four round buttons and Leave in one row. */}
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5 sm:justify-center sm:gap-2.5">{children}</div>
      <div className="flex items-center justify-end gap-2">{leave}</div>
    </div>
  );
}

/** Leave the call: a wide red pill at the end of the bar. */
export function LeaveCallButton({ onLeave, disabled, className }: { onLeave: () => void; disabled?: boolean; className?: string }) {
  return (
    <IconButton
      label="Leave the call"
      variant="destructive"
      disabled={disabled}
      className={cn(controlClass('leave'), className)}
      onClick={onLeave}
    >
      <PhoneOff aria-hidden="true" />
    </IconButton>
  );
}

/**
 * A guest's Leave, at the end of the same bar. Leaving takes a moment, so the
 * button stays pressed once it has been pressed.
 */
export function GuestLeaveView({ onLeave }: { onLeave: () => void }) {
  const [leaving, setLeaving] = useState(false);
  return (
    <LeaveCallButton
      disabled={leaving}
      onLeave={() => {
        if (leaving) return;
        setLeaving(true);
        onLeave();
      }}
    />
  );
}

/**
 * On a phone, the controls that do not fit one row (background, recording,
 * sharing, which microphone and camera) are under More, in a sheet from the
 * bottom, each with its name under it.
 */
const CloseMoreContext = createContext<(() => void) | null>(null);

/** Closes More, for a control in it that opens something of its own over the call (the chat). */
export function useCloseMore(): () => void {
  return useContext(CloseMoreContext) ?? (() => undefined);
}

export function PhoneMoreControls({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <CloseMoreContext.Provider value={() => setOpen(false)}>
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger asChild>
        <IconButton label="More call controls" variant="secondary" className={controlClass('normal')}>
          <Ellipsis aria-hidden="true" />
        </IconButton>
      </SheetTrigger>
      <SheetContent
        side="bottom"
        title="More"
        className={CALL_SURFACE}
        data-testid="call-more-sheet"
        // A choice from a menu in here (the call's options) opens something of its own,
        // such as Rename: More gets out of its way. Menus are portals, but their clicks
        // still come up through here in React.
        onClick={(e) => {
          if ((e.target as HTMLElement).closest('[role="menuitem"]')) setOpen(false);
        }}
      >
        <div className="flex flex-wrap items-start justify-center gap-4 pb-2">{children}</div>
      </SheetContent>
    </Sheet>
    </CloseMoreContext.Provider>
  );
}

/**
 * One control in the More sheet, with its name under it. A control that is not
 * there for you (recording without the right to) takes its name away with it.
 */
export function MoreItem({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="hidden w-20 flex-col items-center gap-1.5 text-center has-[button]:flex">
      {children}
      <span className="text-caption text-muted-foreground" aria-hidden="true">
        {label}
      </span>
    </div>
  );
}
