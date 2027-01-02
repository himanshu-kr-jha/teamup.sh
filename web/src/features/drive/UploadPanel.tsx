import { useEffect } from 'react';
import { Link } from 'react-router-dom';
import { CircleCheck, LoaderCircle, X, CircleX } from 'lucide-react';
import { IconButton } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';
import { PANEL_CLOSE_MS, closesBySelf } from './drive';
import { useUploads, type UploadRow } from './uploads';

const STATUS_WORDS: Record<UploadRow['status'], string> = {
  waiting: 'Waiting',
  uploading: 'Uploading',
  done: 'Uploaded',
  failed: 'Not uploaded',
  cancelled: 'Cancelled',
};

function Row({ row, onCancel }: { row: UploadRow; onCancel: () => void }) {
  const going = row.status === 'waiting' || row.status === 'uploading';
  return (
    <li data-testid="upload-row" data-name={row.name} data-status={row.status} className="space-y-1 px-3 py-2">
      <div className="flex items-center gap-2">
        {row.status === 'done' ? (
          <CircleCheck className="h-4 w-4 shrink-0 text-success" aria-hidden="true" />
        ) : row.status === 'failed' ? (
          <CircleX className="h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />
        ) : row.status === 'uploading' ? (
          <LoaderCircle className="h-4 w-4 shrink-0 animate-spin text-primary" aria-hidden="true" />
        ) : (
          <span className="h-4 w-4 shrink-0" aria-hidden="true" />
        )}
        <span className="min-w-0 flex-1 truncate text-sm" title={row.name}>
          {row.name}
        </span>
        <span className="shrink-0 text-xs text-muted-foreground">{STATUS_WORDS[row.status]}</span>
        {going && (
          <IconButton label={`Cancel upload of ${row.name}`} title="Cancel" size="sm" onClick={onCancel} className="text-muted-foreground">
            <X aria-hidden="true" />
          </IconButton>
        )}
      </div>
      {going && (
        <div
          role="progressbar"
          aria-label={`Uploading ${row.name}`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={row.progress}
          className="h-1.5 w-full overflow-hidden rounded-full bg-muted"
        >
          <div className="h-full rounded-full bg-primary transition-[width] duration-200" style={{ width: `${row.progress}%` }} />
        </div>
      )}
      {row.status === 'failed' && (
        // Indented past the status icon, so the reason starts under the name it is about.
        <p role="alert" data-testid="upload-error" className="break-anywhere pl-6 text-xs text-destructive">
          {row.error}
          {row.quota && (
            <>
              {' '}
              <Link to="/settings?tab=storage" className="whitespace-nowrap font-medium underline underline-offset-2">
                See storage
              </Link>
            </>
          )}
        </p>
      )}
    </li>
  );
}

/**
 * Every file going up, at the bottom right: its progress, a way to cancel it,
 * and why it failed if it did. It closes by itself a few seconds after the
 * last one finishes, unless one failed, which stays until it has been read.
 */
export function UploadPanel() {
  const { rows, cancel, close } = useUploads();
  const statuses = rows.map((r) => r.status);
  const finished = closesBySelf(statuses);

  useEffect(() => {
    if (!finished) return;
    const timer = setTimeout(close, PANEL_CLOSE_MS);
    return () => clearTimeout(timer);
  }, [finished, close, rows.length]);

  if (rows.length === 0) return null;
  const going = statuses.filter((s) => s === 'waiting' || s === 'uploading').length;
  const failed = statuses.filter((s) => s === 'failed').length;
  const heading = going > 0 ? `Uploading ${going} of ${rows.length}` : failed > 0 ? `${failed} not uploaded` : 'Uploads finished';

  return (
    <section
      role="region"
      aria-label="Uploads"
      data-testid="upload-panel"
      className={cn(
        'absolute bottom-20 right-3 z-30 flex max-h-[60%] w-[min(22rem,calc(100%-1.5rem))] flex-col overflow-hidden rounded-lg border border-border bg-card shadow-xl lg:bottom-4 lg:right-4'
      )}
    >
      <div className="flex items-center gap-2 border-b border-border px-3 py-2">
        <h2 className="min-w-0 flex-1 truncate text-sm font-semibold">{heading}</h2>
        <IconButton label="Close uploads" title="Close" size="sm" onClick={close} className="text-muted-foreground">
          <X aria-hidden="true" />
        </IconButton>
      </div>
      <ul className="min-h-0 divide-y divide-border overflow-y-auto">
        {rows.map((row) => (
          <Row key={row.key} row={row} onCancel={() => cancel(row.key)} />
        ))}
      </ul>
    </section>
  );
}
