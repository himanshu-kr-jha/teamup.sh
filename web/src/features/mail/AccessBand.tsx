import { Eye } from 'lucide-react';
import { bandText, bareName, untilWords } from './access';

/**
 * The red band over a mailbox opened for reading with a reason (spec section 8):
 * it says whose mail this is and that the reading is recorded, for as long as
 * the box is open.
 */
export function AccessBand({ name, until }: { name: string; until?: string }) {
  const when = untilWords(until);
  return (
    <div
      role="note"
      data-testid="access-band"
      className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-0.5 bg-red-700 px-4 py-2 text-sm font-medium text-white dark:bg-red-800"
    >
      <Eye className="h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 flex-1 basis-56">{bandText(bareName(name))}</span>
      {when && <span className="shrink-0 text-xs font-normal text-white/85">Open {when}</span>}
    </div>
  );
}
