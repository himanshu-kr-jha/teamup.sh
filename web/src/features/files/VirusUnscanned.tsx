import { ShieldExclamationPoint } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { unscannedWarning, type ScanMark } from './risky';

/**
 * The line above a file's Download when TeamUp did not check it for viruses:
 * too large to send to the scanner, or stored while this server had none.
 * Nothing for a file that was checked, or one from before scanning began.
 * `onDark` is for the full-screen viewers, drawn over black.
 */
export function VirusUnscanned({ scan, onDark = false, className }: { scan?: ScanMark; onDark?: boolean; className?: string }) {
  const words = unscannedWarning(scan);
  if (!words) return null;
  return (
    <p
      data-testid="virus-unscanned"
      data-scan={scan ?? ''}
      className={cn(
        'flex items-start gap-2 text-sm',
        onDark ? 'text-amber-200' : 'text-amber-800 dark:text-amber-300',
        className
      )}
    >
      <ShieldExclamationPoint className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 break-anywhere">{words}</span>
    </p>
  );
}
