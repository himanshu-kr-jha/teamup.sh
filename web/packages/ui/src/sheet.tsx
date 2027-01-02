import * as React from 'react';
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { X } from 'lucide-react';
import { cn } from './cn';

/*
 * A panel that slides over the page: from the right on a laptop (details of a
 * file, a task), from the bottom on a phone (More, a menu of actions). It is a
 * dialog underneath, so focus stays inside it and Escape closes it.
 */
const Sheet = DialogPrimitive.Root;
const SheetTrigger = DialogPrimitive.Trigger;
const SheetClose = DialogPrimitive.Close;

const SIDE = {
  right:
    'inset-y-0 right-0 h-full w-full max-w-md border-l data-[state=open]:slide-in-from-right data-[state=closed]:slide-out-to-right',
  bottom:
    'inset-x-0 bottom-0 max-h-[85vh] rounded-t-2xl border-t pb-[env(safe-area-inset-bottom)] data-[state=open]:slide-in-from-bottom data-[state=closed]:slide-out-to-bottom',
} as const;

const SheetContent = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Content>,
  Omit<React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content>, 'title'> & {
    side?: keyof typeof SIDE;
    /** The title, read out when it opens and shown at the top. */
    title: React.ReactNode;
    /** Hide the title from sight, keeping it for screen readers. */
    hideTitle?: boolean;
  }
>(({ side = 'right', title, hideTitle, className, children, ...props }, ref) => (
  <DialogPrimitive.Portal>
    <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0" />
    <DialogPrimitive.Content
      ref={ref}
      aria-describedby={undefined}
      className={cn(
        'fixed z-50 flex flex-col overflow-y-auto border-border bg-background shadow-dialog duration-slow ease-out data-[state=open]:animate-in data-[state=closed]:animate-out',
        SIDE[side],
        className
      )}
      {...props}
    >
      {side === 'bottom' && <div className="mx-auto mt-2 h-1 w-10 shrink-0 rounded-full bg-border" aria-hidden="true" />}
      <div className={cn('flex items-center gap-2 px-4 pt-3', hideTitle && 'sr-only')}>
        <DialogPrimitive.Title className="min-w-0 flex-1 truncate text-large font-semibold">{title}</DialogPrimitive.Title>
        <DialogPrimitive.Close className="-mr-1 rounded-md p-2 text-muted-foreground transition-colors duration-fast hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <X className="size-4" aria-hidden="true" />
          <span className="sr-only">Close</span>
        </DialogPrimitive.Close>
      </div>
      <div className="min-h-0 flex-1 p-4">{children}</div>
    </DialogPrimitive.Content>
  </DialogPrimitive.Portal>
));
SheetContent.displayName = 'SheetContent';

export { Sheet, SheetTrigger, SheetClose, SheetContent };
