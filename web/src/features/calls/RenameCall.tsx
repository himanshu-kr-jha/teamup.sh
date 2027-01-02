import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { CALL_SURFACE } from './controlLook';
import { FormDialog, KeepOpen } from '@/shared/components/FormDialog';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { callsApi } from '@/shared/api/client';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { useAuth } from '@/features/auth/AuthProvider';
import { useToast } from '@teamup/ui/use-toast';
import { MAX_CALL_TITLE, callTitleProblem, cleanCallTitle } from './callTitle';

/** Puts a call's new name wherever the call is already shown. */
function useApplyRename() {
  const queryClient = useQueryClient();
  return (callId: string, title: string) => {
    queryClient.setQueryData(['call', callId], (old: unknown) =>
      old && typeof old === 'object' ? { ...old, title, displayTitle: title } : old
    );
    // The calls list, the calendar and the meeting notes read it fresh.
    void queryClient.invalidateQueries({ queryKey: ['calls'] });
    void queryClient.invalidateQueries({ queryKey: ['calendar'] });
    void queryClient.invalidateQueries({ queryKey: ['call-log', callId] });
    void queryClient.invalidateQueries({ queryKey: ['meeting-notes'] });
  };
}

/**
 * Hears a call being renamed by somebody else and shows the new name at once,
 * with a word about who did it. Mounted inside the call.
 */
export function useCallRenames(callId: string) {
  const { on } = useWebSocket();
  const { user } = useAuth();
  const toast = useToast();
  const apply = useApplyRename();
  useEffect(
    () =>
      on('call.renamed', (msg) => {
        const p = msg.payload as { callId?: string; title?: string; by?: string; byId?: string } | undefined;
        if (!p?.callId || p.callId !== callId || !p.title) return;
        apply(p.callId, p.title);
        // Whoever renamed it saw it change under their hands.
        if (p.byId !== user?.id) toast.toast(`${p.by?.trim() || 'Somebody'} renamed the call to “${p.title}”.`);
      }),
    // apply and toast are new each render but do the same thing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [on, callId, user?.id]
  );
}

/** A box to give the call a new name, for whoever started it or runs meetings. */
export function RenameCallDialog({
  callId,
  current,
  open,
  onOpenChange,
}: {
  callId: string;
  /** What it is called now, to start from. */
  current: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [draft, setDraft] = useState(current);
  const apply = useApplyRename();
  useEffect(() => {
    if (open) setDraft(current);
  }, [open, current]);
  const clean = cleanCallTitle(draft);
  const problem = callTitleProblem(clean);
  return (
    <FormDialog
      className={CALL_SURFACE}
      open={open}
      onOpenChange={onOpenChange}
      title="Rename the call"
      description="Everybody in the call sees the new name, and it stays in the call's history."
      submitLabel="Rename"
      disabledReason={problem ?? (clean === current ? 'That is its name already' : undefined)}
      onSubmit={async () => {
        if (problem) throw new KeepOpen();
        const { data } = await callsApi.rename(callId, clean);
        apply(callId, data.displayTitle || clean);
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="call-new-name">Name</Label>
        <Input
          id="call-new-name"
          value={draft}
          autoFocus
          maxLength={MAX_CALL_TITLE * 2}
          onChange={(e) => setDraft(e.target.value)}
          onFocus={(e) => e.currentTarget.select()}
        />
        <p className="text-right text-xs text-muted-foreground" aria-live="polite">
          {[...clean].length}/{MAX_CALL_TITLE}
        </p>
      </div>
    </FormDialog>
  );
}
