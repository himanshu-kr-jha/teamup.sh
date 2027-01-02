import { useState } from 'react';
import { useBranding } from '@/features/branding/useBranding';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { cn } from '@/shared/utils/cn';
import { personLabel, type Person } from './list';
import { logoBox, senderLook, senderTint } from './senders';

/** TeamUp's own mark, the app's icon, for an organization that has no logo yet. */
const TEAMUP_MARK = '/favicon.svg';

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
      <span data-testid="mail-sender-avatar" data-look="logo" aria-hidden="true" className={cn('flex shrink-0', size)}>
        {look.src ? <LogoDisc src={look.src} /> : <img src={TEAMUP_MARK} alt="" className="h-full w-full rounded-full" />}
      </span>
    );
  }
  // Initials sit on the sender's own soft colour, a machine's in a rounded square (MailMain board).
  const { tint, shape } = senderTint(person);
  const square = shape === 'square' && look.kind !== 'picture';
  return (
    <span data-testid="mail-sender-avatar" data-look={look.kind} data-shape={square ? 'square' : 'round'} aria-hidden="true" className={cn('flex shrink-0', size)}>
      <UserAvatar
        name={personLabel(person) || '?'}
        src={look.kind === 'picture' ? look.src : undefined}
        className={cn('h-full w-full', square && 'rounded-lg')}
        fallbackClassName={cn('text-xs font-bold text-foreground', tint, square && 'rounded-lg', fallbackClassName)}
        decorative
      />
    </span>
  );
}

/**
 * The organization's logo in a white disc (logos are drawn for a light page),
 * as large as its shape allows inside the circle: a wide wordmark gets nearly
 * the whole width rather than shrinking to a speck.
 */
function LogoDisc({ src }: { src: string }) {
  const [aspect, setAspect] = useState(1);
  const box = logoBox(aspect);
  return (
    <span className="flex h-full w-full items-center justify-center overflow-hidden rounded-full border border-border bg-white">
      <img
        src={src}
        alt=""
        className="object-contain"
        style={{ width: `${box.width}%`, height: `${box.height}%` }}
        onLoad={(e) => {
          const img = e.currentTarget;
          if (img.naturalWidth > 0 && img.naturalHeight > 0) setAspect(img.naturalWidth / img.naturalHeight);
        }}
      />
    </span>
  );
}
