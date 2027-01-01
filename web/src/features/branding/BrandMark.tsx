import { useState } from 'react';
import { Hash } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { nameBesideLogo } from './brandMarkRules';
import { useBranding } from './useBranding';

const LOGO = { sm: 'h-6 max-w-[6rem]', md: 'h-8 max-w-[8rem]', lg: 'h-10 max-w-[10rem]' };
const ICON = { sm: 'h-6 w-6', md: 'h-8 w-8', lg: 'h-10 w-10' };
// A long organization name is cut short on a phone rather than pushing the controls off.
const TEXT = { sm: 'max-w-[7.5rem] text-lg', md: 'text-xl', lg: 'text-2xl' };

/**
 * The organization's logo and name, or TeamUp's own mark when no logo has been
 * set. The name is the organization's only once it has a logo: a stock icon
 * beside a company's name looks like a placeholder. A wide logo is a wordmark
 * that carries the name itself, so the name is not written again beside it.
 */
export function BrandMark({
  size = 'md',
  showName = true,
  className,
}: {
  size?: 'sm' | 'md' | 'lg';
  showName?: boolean;
  className?: string;
}) {
  const branding = useBranding();
  const logo = branding?.logoUrl;
  const [aspect, setAspect] = useState<number | undefined>(undefined);
  const name = logo ? branding?.name || 'TeamUp' : 'TeamUp';
  const withName = showName && (!logo || nameBesideLogo(aspect));
  return (
    <span className={cn('flex min-w-0 items-center gap-2', className)}>
      {logo ? (
        <img
          src={logo}
          alt={withName ? '' : name}
          className={cn('shrink-0 rounded object-contain', LOGO[size])}
          data-testid="brand-logo"
          onLoad={(e) => {
            const img = e.currentTarget;
            if (img.naturalWidth > 0 && img.naturalHeight > 0) setAspect(img.naturalWidth / img.naturalHeight);
          }}
        />
      ) : (
        <Hash className={cn('shrink-0 text-primary', ICON[size])} aria-hidden="true" />
      )}
      {withName && <span className={cn('min-w-0 truncate font-bold', TEXT[size])}>{name}</span>}
    </span>
  );
}
