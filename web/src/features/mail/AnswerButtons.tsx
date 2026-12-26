import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Check, CircleQuestionMark, LoaderCircle, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { useToast } from '@/shared/hooks/useToast';
import { INVITE_ANSWERS, answerWord, type InviteAnswer, type InviteState } from './invites';
import { MAIL_KEYS, mailError, mailReadApi } from './readApi';

const ICON = { accepted: Check, tentative: CircleQuestionMark, declined: X } as const;

const CHOSEN: Partial<Record<InviteState, InviteAnswer>> = { accepted: 'accepted', tentative: 'tentative', declined: 'declined' };

/** The chosen answer's colour, readable in both themes. */
const CHOSEN_STYLE: Record<InviteAnswer, string> = {
  accepted: 'border-emerald-700 bg-emerald-700 text-white hover:bg-emerald-800 dark:border-emerald-500 dark:bg-emerald-600 dark:hover:bg-emerald-700',
  tentative: 'border-amber-600 bg-amber-500 text-amber-950 hover:bg-amber-600 dark:border-amber-400 dark:bg-amber-400 dark:hover:bg-amber-500',
  declined: 'border-rose-700 bg-rose-700 text-white hover:bg-rose-800 dark:border-rose-500 dark:bg-rose-600 dark:hover:bg-rose-700',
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
            disabled={disabled || busy !== null}
            onClick={() => void answer(a)}
          >
            {busy === a ? <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" /> : <Icon className="h-4 w-4" aria-hidden="true" />}
            {answerWord(a)}
          </Button>
        );
      })}
    </div>
  );
}
