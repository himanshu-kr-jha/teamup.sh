import { cn } from '@/shared/utils/cn';

/**
 * An email address that is never cut off and, when it has to wrap, wraps at
 * the @ rather than at a hyphen or in the middle of a word (mail stage 9:
 * a sign-in address whose domain was lost to an ellipsis, or broken at its
 * hyphen, is no use to read off). Each side breaks inside only when it is
 * wider than the space it has. The whole address is its title, and copying
 * it copies the address.
 */
export function EmailAddress({ value, className, testId }: { value: string; className?: string; testId?: string }) {
  const at = value.lastIndexOf('@');
  if (at <= 0) {
    return (
      <span className={cn('[overflow-wrap:anywhere]', className)} title={value} data-testid={testId}>
        {value}
      </span>
    );
  }
  return (
    <span className={cn('[overflow-wrap:anywhere]', className)} title={value} data-testid={testId}>
      <span className="inline-block max-w-full">{value.slice(0, at)}</span>
      <wbr />
      <span className="inline-block max-w-full">{value.slice(at)}</span>
    </span>
  );
}
