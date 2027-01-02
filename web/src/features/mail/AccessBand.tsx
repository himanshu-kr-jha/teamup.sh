import { useState } from 'react';
import { Eye } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { useQueryClient } from '@tanstack/react-query';
import { mailAdminApi, ACCESS_LOG_KEY } from './admin/api';
import { MAIL_KEYS } from './readApi';
import { useToast } from '@teamup/ui/use-toast';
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
      className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 bg-destructive px-4 py-2 text-small font-semibold text-destructive-foreground"
    >
      <Eye className="h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 flex-1 basis-56">{bandText(bareName(name))}</span>
      {when && <span className="shrink-0 text-caption font-medium">Open {when}</span>}
      {sessionId && (
        <Button
          size="sm"
          variant="outline"
          busy={ending}
          onClick={() => void end()}
          className="h-7 shrink-0 border-destructive-foreground/70 bg-transparent px-2.5 text-destructive-foreground shadow-none hover:bg-destructive-foreground/15 hover:text-destructive-foreground focus-visible:ring-destructive-foreground"
        >
          End now
        </Button>
      )}
    </div>
  );
}
