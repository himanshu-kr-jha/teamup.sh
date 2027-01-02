import * as React from 'react';
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { X } from 'lucide-react';
import { cn } from './cn';
import { keepOpenWhileSearchHasText, skipSearchFocusOnPhone } from './search-escape';

// Radix handles focus trapping, escape-to-close, backdrop clicks and returning
// focus to whatever opened the dialog, so none of that is reimplemented here.
const Dialog = DialogPrimitive.Root;
const DialogTrigger = DialogPrimitive.Trigger;
const DialogPortal = DialogPrimitive.Portal;
const DialogClose = DialogPrimitive.Close;

const DialogOverlay = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Overlay>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Overlay>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Overlay
    ref={ref}
    className={cn(
      'fixed inset-0 z-50 bg-black/50 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0',
      className
    )}
    {...props}
  />
));
DialogOverlay.displayName = DialogPrimitive.Overlay.displayName;

const DialogContent = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
    /** For a dialog that must sit above something layered higher than dialogs, with its className's z-index. */
    overlayClassName?: string;
  }
>(({ className, overlayClassName, children, onEscapeKeyDown, onOpenAutoFocus, ...props }, ref) => (
  <DialogPortal>
    <DialogOverlay className={overlayClassName} />
    <DialogPrimitive.Content
      ref={ref}
      onEscapeKeyDown={(event) => {
        keepOpenWhileSearchHasText(event);
        onEscapeKeyDown?.(event);
      }}
      onOpenAutoFocus={(event) => {
        onOpenAutoFocus?.(event);
        if (!event.defaultPrevented) skipSearchFocusOnPhone(event);
      }}
      className={cn(
        // One column that may shrink to the dialog's width: a grid track is otherwise as
        // wide as its widest unbreakable child, and a long name pushed the whole dialog
        // past a phone's edge, where it scrolled sideways and cut off its right side.
        // A gutter of 16px each side on a phone, with its corners rounded as on a laptop, so it never touches the
        // screen's edges. Centred by its margins, not by a transform: the opening animation's keyframe
        // sets a transform of its own, which replaced -translate-x/y-1/2 while it ran,
        // so every dialog slid in from the screen's middle to the bottom right of it,
        // and on a phone it ran off the right edge for that moment.
        'fixed inset-0 z-50 m-auto grid h-fit w-[calc(100%-2rem)] max-w-lg grid-cols-[minmax(0,1fr)] gap-4',
        'border border-border bg-background p-6 shadow-dialog rounded-xl',
        'max-h-[90vh] overflow-y-auto overflow-x-hidden',
        // It grows into place only from a small laptop's width up. On a phone many dialogs are full-screen
        // sheets, and a sheet that grows is for that moment smaller than the screen and off its edges, so there
        // it only fades in.
        'duration-base data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 sm:data-[state=closed]:zoom-out-95 sm:data-[state=open]:zoom-in-95',
        className
      )}
      {...props}
    >
      {children}
      {/* The icon stays where it was, 16px from the corner; the padding around it is
          what a finger needs to hit it on a phone. */}
      <DialogPrimitive.Close className="absolute right-1 top-1 rounded-md p-3 opacity-70 transition-opacity hover:opacity-100 focus:outline-none focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring">
        <X className="h-4 w-4" />
        <span className="sr-only">Close</span>
      </DialogPrimitive.Close>
    </DialogPrimitive.Content>
  </DialogPortal>
));
DialogContent.displayName = DialogPrimitive.Content.displayName;

function DialogHeader({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('flex flex-col space-y-1.5 text-left', className)} {...props} />;
}

function DialogFooter({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div className={cn('flex flex-col-reverse gap-2 sm:flex-row sm:justify-end', className)} {...props} />
  );
}

const DialogTitle = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Title>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Title ref={ref} className={cn('break-anywhere text-large font-semibold', className)} {...props} />
));
DialogTitle.displayName = DialogPrimitive.Title.displayName;

const DialogDescription = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Description>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Description
    ref={ref}
    className={cn('text-sm text-muted-foreground', className)}
    {...props}
  />
));
DialogDescription.displayName = DialogPrimitive.Description.displayName;

export {
  Dialog,
  DialogTrigger,
  DialogPortal,
  DialogClose,
  DialogOverlay,
  DialogContent,
  DialogHeader,
  DialogFooter,
  DialogTitle,
  DialogDescription,
};
