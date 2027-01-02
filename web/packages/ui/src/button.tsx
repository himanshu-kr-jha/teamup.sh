import * as React from 'react';
import { Slot } from '@radix-ui/react-slot';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from './cn';
import { Spinner } from './spinner';

/*
 * Every button has the same six looks: normal, hovered, focused from the
 * keyboard (a ring, never on a mouse click), pressed (it sinks a pixel),
 * disabled, and busy (a spinner in place of its words, at the same width, and
 * a second press does nothing).
 *
 * On a touch screen the button keeps its size but catches taps in a 44 px
 * square around it, so a small button in a dense row is still easy to hit.
 */
const buttonVariants = cva(
  [
    'relative inline-flex shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-md font-medium',
    'ring-offset-background transition-[color,background-color,border-color,box-shadow,transform] duration-fast ease-out',
    'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2',
    'active:translate-y-px disabled:pointer-events-none disabled:opacity-50',
    'aria-busy:cursor-progress aria-busy:active:translate-y-0',
    '[&_svg]:pointer-events-none [&_svg]:shrink-0',
    "coarse:after:absolute coarse:after:left-1/2 coarse:after:top-1/2 coarse:after:h-full coarse:after:min-h-11 coarse:after:w-full coarse:after:min-w-11 coarse:after:-translate-x-1/2 coarse:after:-translate-y-1/2 coarse:after:content-['']",
  ],
  {
    variants: {
      variant: {
        // In the dark the primary button's words are dark: at half opacity on a dark page a disabled one all but
        // vanished, so there it is a faint primary with light words instead. In the light, half opacity left
        // white words on a pale primary at about 2.3:1, so there it is a faint primary with dark words.
        default:
          'bg-primary text-primary-foreground shadow-raised hover:bg-primary/90 disabled:bg-primary/15 disabled:text-foreground/70 disabled:opacity-100 disabled:shadow-none dark:disabled:bg-primary/30 dark:disabled:text-foreground/70 dark:disabled:opacity-100',
        destructive: 'bg-destructive text-destructive-foreground shadow-raised hover:bg-destructive/90',
        outline: 'border border-input/60 bg-background shadow-raised hover:bg-accent hover:text-accent-foreground',
        secondary: 'bg-secondary text-secondary-foreground hover:bg-secondary/70 dark:hover:bg-accent',
        ghost: 'hover:bg-accent hover:text-accent-foreground',
        link: 'text-primary underline-offset-4 hover:underline',
      },
      size: {
        default: 'h-9 px-4 text-sm [&_svg]:size-4',
        sm: 'h-8 px-3 text-sm [&_svg]:size-4',
        lg: 'h-10 px-5 text-body [&_svg]:size-5',
        icon: 'size-9 [&_svg]:size-[1.125rem]',
        'icon-sm': 'size-8 [&_svg]:size-4',
      },
    },
    // A link has no box to pad: it sits in a line of text at the text's own height.
    compoundVariants: [{ variant: 'link', className: 'h-auto px-0 py-0' }],
    defaultVariants: { variant: 'default', size: 'default' },
  }
);

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean;
  /**
   * Working on it: a spinner shows in place of the words and presses do
   * nothing. A click handler that returns a promise makes the button busy by
   * itself until the promise settles, so most callers never set this.
   */
  busy?: boolean;
}

/** Whether a value is a promise, so a click handler that returns one makes the button busy. */
function isThenable(value: unknown): value is PromiseLike<unknown> {
  return !!value && typeof (value as PromiseLike<unknown>).then === 'function';
}

/** The busy state of a button: its own while its click's promise runs, or the caller's. */
function useBusy(busy: boolean | undefined, onClick: ButtonProps['onClick']) {
  const [working, setWorking] = React.useState(false);
  const mounted = React.useRef(true);
  React.useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const isBusy = !!busy || working;
  const handleClick = React.useCallback(
    (event: React.MouseEvent<HTMLButtonElement>) => {
      if (isBusy) {
        event.preventDefault();
        event.stopPropagation();
        return;
      }
      const result = (onClick as ((e: React.MouseEvent<HTMLButtonElement>) => unknown) | undefined)?.(event);
      if (isThenable(result)) {
        setWorking(true);
        const done = () => {
          if (mounted.current) setWorking(false);
        };
        result.then(done, done);
      }
    },
    [isBusy, onClick]
  );
  return { isBusy, handleClick };
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, asChild = false, busy, onClick, children, type, ...props }, ref) => {
    const { isBusy, handleClick } = useBusy(busy, onClick);
    if (asChild) {
      return (
        <Slot className={cn(buttonVariants({ variant, size }), className)} ref={ref} onClick={onClick} {...props}>
          {children}
        </Slot>
      );
    }
    return (
      <button
        type={type}
        className={cn(buttonVariants({ variant, size }), className)}
        ref={ref}
        {...props}
        aria-busy={isBusy || undefined}
        aria-disabled={isBusy || props['aria-disabled'] || undefined}
        onClick={handleClick}
      >
        {isBusy ? (
          <>
            {/* The words stay, unseen, so the button keeps its width. */}
            <span className="invisible inline-flex items-center gap-2">{children}</span>
            <span className="absolute inset-0 flex items-center justify-center">
              <Spinner />
            </span>
          </>
        ) : (
          children
        )}
      </button>
    );
  }
);
Button.displayName = 'Button';

export interface IconButtonProps extends Omit<ButtonProps, 'size' | 'aria-label' | 'children'> {
  /** What the button does, for screen readers and as its tooltip. Required: an icon alone says nothing. */
  label: string;
  /** The icon, from lucide-react. */
  children: React.ReactNode;
  size?: 'default' | 'sm';
}

/** A button that is only an icon. It always says what it does, to screen readers and on hover. */
const IconButton = React.forwardRef<HTMLButtonElement, IconButtonProps>(
  ({ label, size = 'default', variant = 'ghost', title, ...props }, ref) => (
    <Button
      ref={ref}
      variant={variant}
      size={size === 'sm' ? 'icon-sm' : 'icon'}
      aria-label={label}
      title={title ?? label}
      {...props}
    />
  )
);
IconButton.displayName = 'IconButton';

export { Button, IconButton, buttonVariants };
