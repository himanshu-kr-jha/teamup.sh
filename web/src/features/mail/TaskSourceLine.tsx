import { Link } from 'react-router-dom';
import { Mail } from 'lucide-react';
import { sourceOf, type TaskMailSource } from './mailLinks';

/**
 * Where a task made from a mail came from: "From mail: <subject>", which opens
 * the message for anybody who may open that mailbox, and "From a mail you
 * cannot open" for everybody else. Nothing for a task made some other way.
 */
export function TaskSourceLine({ source }: { source: TaskMailSource | null | undefined }) {
  const line = sourceOf(source);
  if (!line) return null;
  return (
    <p data-testid="task-mail-source" className="flex min-w-0 items-center gap-2 rounded-md border border-border bg-muted/40 px-3 py-2 text-sm">
      <Mail className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      {line.href ? (
        <Link to={line.href} className="min-w-0 break-anywhere text-primary hover:underline">
          {line.line}
        </Link>
      ) : (
        <span className="min-w-0 break-anywhere text-muted-foreground">{line.line}</span>
      )}
    </p>
  );
}
