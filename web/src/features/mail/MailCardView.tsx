import { Mail } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { fullTime } from './list';
import type { MailCard } from './mailLinks';

/**
 * A mail somebody shared into a conversation: who sent it, its subject, when,
 * and the start of its text. It stands on its own surface, so it reads the same
 * inside a bubble of either colour, and it never links into the mailbox: the
 * people reading it may not be able to open it. `compact` is for the preview
 * in the dialog that shares it.
 */
export function MailCardView({ card, compact }: { card: MailCard; compact?: boolean }) {
  const when = card.date ? fullTime(card.date) : '';
  return (
    <div
      data-testid="mail-card-message"
      // In a bubble the card sets the bubble's width, so it asks for a width
      // of its own rather than shrinking to its shortest line.
      className={cn(
        'min-w-0 max-w-full rounded-xl border border-border bg-card px-3 py-2.5 text-left text-card-foreground',
        compact ? 'w-full' : 'w-72 sm:w-80'
      )}
    >
      <p className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
        <Mail className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        Shared mail
      </p>
      <p className={cn('mt-1 break-anywhere text-sm font-semibold leading-snug', compact && 'line-clamp-2')} data-testid="mail-card-subject">
        {card.subject.trim() || '(no subject)'}
      </p>
      <p className="mt-0.5 break-anywhere text-xs text-muted-foreground" data-testid="mail-card-from">
        From {card.from}
        {when && <span> &middot; {when}</span>}
      </p>
      {card.excerpt && (
        <p
          className={cn(
            'mt-2 whitespace-pre-line break-anywhere border-t border-border pt-2 text-sm text-foreground/90',
            compact ? 'line-clamp-3' : 'line-clamp-6'
          )}
          data-testid="mail-card-excerpt"
        >
          {card.excerpt}
        </p>
      )}
    </div>
  );
}
