import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Check, HelpCircle, Loader2, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { useToast } from '@/shared/hooks/useToast';
import { INVITE_ANSWERS, answerWord, type InviteAnswer, type InviteState } from './invites';
import { MAIL_KEYS, mailError, mailReadApi } from './readApi';

const ICON = { accepted: Check, tentative: HelpCircle, declined: X } as const;

const CHOSEN: Partial<Record<InviteState, InviteAnswer>> = { accepted: 'accepted', tentative: 'tentative', declined: 'declined' };

/** Answers an invitation that came by mail; the answer is what the server says it now is. */
export function useAnswerInvite(inviteId: string, onState: (state: InviteState) => void) {
  const client = useQueryClient();
  const toast = useToast();
  const [busy, setBusy] = useState<InviteAnswer | null>(null);
  const answer = async (response: InviteAnswer) => {
    setBusy(response);
    try {
      const state = await mailReadApi.answerInvite(inviteId, response);
      onState(state ?? response);
      void client.invalidateQueries({ queryKey: MAIL_KEYS.thread });
      void client.invalidateQueries({ queryKey: ['calendar'] });
    } catch (err) {
      toast.error(mailError(err, 'Could not send your answer.'));
    } finally {
      setBusy(null);
    }
  };
  return { answer, busy };
}

/** Accept, Maybe and Decline, the one chosen marked. */
export function AnswerButtons({
  inviteId,
  state,
  onState,
  disabled,
  className,
}: {
  inviteId: string;
  state: InviteState;
  onState: (state: InviteState) => void;
  disabled?: boolean;
  className?: string;
}) {
  const { answer, busy } = useAnswerInvite(inviteId, onState);
  const chosen = CHOSEN[state];
  return (
    <div role="group" aria-label="Your answer" className={cn('grid grid-cols-3 gap-2 sm:flex sm:flex-wrap', className)}>
      {INVITE_ANSWERS.map((a) => {
        const Icon = ICON[a];
        const on = chosen === a;
        return (
          <Button
            key={a}
            type="button"
            size="sm"
            variant={on ? 'default' : 'outline'}
            className="h-9 min-w-0 gap-1 px-2 sm:px-3"
            aria-pressed={on}
            disabled={disabled || busy !== null}
            onClick={() => void answer(a)}
          >
            {busy === a ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Icon className="h-4 w-4" aria-hidden="true" />}
            {answerWord(a)}
          </Button>
        );
      })}
    </div>
  );
}
