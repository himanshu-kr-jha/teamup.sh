import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Check, CircleQuestionMark, X } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';
import { useToast } from '@teamup/ui/use-toast';
import { INVITE_ANSWERS, answerWord, type InviteAnswer, type InviteState } from './invites';
import { MAIL_KEYS, mailError, mailReadApi } from './readApi';

const ICON = { accepted: Check, tentative: CircleQuestionMark, declined: X } as const;

const CHOSEN: Partial<Record<InviteState, InviteAnswer>> = { accepted: 'accepted', tentative: 'tentative', declined: 'declined' };

/** The chosen answer's colour, readable in both themes. */
const CHOSEN_STYLE: Record<InviteAnswer, string> = {
  accepted: 'border-success bg-success text-success-foreground hover:bg-success/90 hover:text-success-foreground',
  tentative: 'border-warning bg-warning text-warning-foreground hover:bg-warning/90 hover:text-warning-foreground',
  declined: 'border-destructive bg-destructive text-destructive-foreground hover:bg-destructive/90 hover:text-destructive-foreground',
};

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
  disabledReason,
  className,
}: {
  inviteId: string;
  state: InviteState;
  onState: (state: InviteState) => void;
  disabled?: boolean;
  /** Said on each button while they cannot be pressed. */
  disabledReason?: string;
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
            variant="outline"
            className={cn('h-11 min-w-0 gap-1 px-2 sm:h-9 sm:px-3', on && CHOSEN_STYLE[a])}
            aria-pressed={on}
            title={disabled ? disabledReason : undefined}
            disabled={disabled || (busy !== null && busy !== a)}
            busy={busy === a}
            onClick={() => void answer(a)}
          >
            <Icon aria-hidden="true" />
            {answerWord(a)}
          </Button>
        );
      })}
    </div>
  );
}
