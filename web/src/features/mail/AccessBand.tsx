import { useState } from 'react';
import { Eye } from 'lucide-react';
import { useQueryClient } from '@tanstack/react-query';
import { mailAdminApi, ACCESS_LOG_KEY } from './admin/api';
import { MAIL_KEYS } from './readApi';
import { useToast } from '@/shared/hooks/useToast';
import { apiErrorMessage } from '@/shared/api/errors';
import { bandText, bareName, untilWords } from './access';

/**
 * The red band over a mailbox opened for reading with a reason (spec section 8):
 * it says whose mail this is and that the reading is recorded, for as long as
 * the box is open.
 */
export function AccessBand({ name, until, sessionId, onEnded }: { name: string; until?: string; sessionId?: string; onEnded?: () => void }) {
  const when = untilWords(until);
  const client = useQueryClient();
  const toast = useToast();
  const [ending, setEnding] = useState(false);
  const end = async () => {
    if (!sessionId) return;
    setEnding(true);
    try {
      await mailAdminApi.endAccess(sessionId);
      onEnded?.();
      void client.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
      void client.invalidateQueries({ queryKey: ACCESS_LOG_KEY });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not end it.'));
    } finally {
      setEnding(false);
    }
  };
  return (
    <div
      role="note"
      data-testid="access-band"
      className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-0.5 bg-red-700 px-4 py-2 text-sm font-medium text-white dark:bg-red-800"
    >
      <Eye className="h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 flex-1 basis-56">{bandText(bareName(name))}</span>
      {when && <span className="shrink-0 text-xs font-normal text-white/85">Open {when}</span>}
      {sessionId && (
        <button
          type="button"
          onClick={() => void end()}
          disabled={ending}
          className="shrink-0 rounded-md border border-white/60 px-2 py-0.5 text-xs font-medium text-white hover:bg-white/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white disabled:opacity-60"
        >
          End now
        </button>
      )}
    </div>
  );
}
