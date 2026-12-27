import { Hash } from 'lucide-react';
import { useBranding } from '@/features/branding/useBranding';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { cn } from '@/shared/utils/cn';
import { personLabel, type Person } from './list';
import { senderLook } from './senders';

/**
 * A sender's picture beside their name (.scratch/mail/spec.md, "Sender
 * pictures and BIMI"): a colleague's TeamUp picture, the organization's logo
 * (or TeamUp's mark while it has none) for the organization's own addresses,
 * and initials for everybody else. Only what the server says is drawn, and
 * nothing from outside is ever fetched. Decorative: the name is beside it.
 */
export function SenderAvatar({ person, className, fallbackClassName }: { person: Person | undefined; className?: string; fallbackClassName?: string }) {
  const branding = useBranding();
  const look = senderLook(person, branding?.logoUrl);
  const size = cn('h-8 w-8', className);
  if (look.kind === 'logo') {
    return (
      <span
        data-testid="mail-sender-avatar"
        data-look="logo"
        aria-hidden="true"
        className={cn(
          'flex shrink-0 items-center justify-center overflow-hidden rounded-full border border-border',
          // A logo is drawn for a light page; on a dark one it keeps its own white disc.
          look.src ? 'bg-white' : 'bg-primary/10',
          size
        )}
      >
        {look.src ? <img src={look.src} alt="" className="h-[70%] w-[70%] object-contain" /> : <Hash className="h-1/2 w-1/2 text-primary" />}
      </span>
    );
  }
  return (
    <span data-testid="mail-sender-avatar" data-look={look.kind} aria-hidden="true" className={cn('flex shrink-0', size)}>
      <UserAvatar
        name={personLabel(person) || '?'}
        src={look.kind === 'picture' ? look.src : undefined}
        className="h-full w-full"
        fallbackClassName={cn('text-xs', fallbackClassName)}
        decorative
      />
    </span>
  );
}
