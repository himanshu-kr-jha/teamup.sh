import { Link } from 'react-router-dom';
import { FileExclamationPoint, HardDrive, ShieldExclamationPoint, X } from 'lucide-react';
import { cn } from '@/shared/utils/cn';

/**
 * Where an upload was tried, why it was refused, in the server's own words:
 * it did not fit, with the way to the person's storage, (`kind` mismatch)
 * the file is not what its name says, or (`kind` virus) it carries a virus.
 */
export function UploadRefusal({
  text,
  onDismiss,
  className,
  kind = 'quota',
}: {
  text: string;
  onDismiss?: () => void;
  className?: string;
  kind?: 'quota' | 'mismatch' | 'virus';
}) {
  const Icon = kind === 'virus' ? ShieldExclamationPoint : kind === 'mismatch' ? FileExclamationPoint : HardDrive;
  return (
    <div
      role="alert"
      data-testid="upload-refusal"
      data-kind={kind}
      className={cn(
        'flex items-start gap-2 rounded-md border border-red-500/40 bg-red-500/10 px-3 py-2 text-sm text-red-900 dark:text-red-100',
        className
      )}
    >
      <Icon className="mt-0.5 h-4 w-4 shrink-0 text-red-600 dark:text-red-400" aria-hidden="true" />
      <p className="min-w-0 flex-1 break-anywhere">
        {text}
        {kind === 'quota' && (
          <>
            {' '}
            <Link to="/settings?tab=storage" className="whitespace-nowrap font-medium underline underline-offset-2">
              See storage
            </Link>
          </>
        )}
      </p>
      {onDismiss && (
        <button
          type="button"
          aria-label="Dismiss"
          className="-m-0.5 shrink-0 rounded p-0.5 opacity-70 hover:bg-black/5 hover:opacity-100 dark:hover:bg-white/10"
          onClick={onDismiss}
        >
          <X className="h-3.5 w-3.5" aria-hidden="true" />
        </button>
      )}
    </div>
  );
}
