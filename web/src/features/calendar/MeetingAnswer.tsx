import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Check, CircleQuestionMark, X } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { useToast } from '@teamup/ui/use-toast';
import { meetingsApi, type MeetingAnswer, type MeetingGoing } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';

const ANSWERS: { value: MeetingAnswer; word: string; Icon: typeof Check; chosen: string }[] = [
  { value: 'yes', word: 'Yes', Icon: Check, chosen: 'border-success bg-success text-success-foreground hover:bg-success/90 hover:text-success-foreground' },
  {
    value: 'maybe',
    word: 'Maybe',
    Icon: CircleQuestionMark,
    chosen: 'border-warning bg-warning text-warning-foreground hover:bg-warning/90 hover:text-warning-foreground',
  },
  {
    value: 'no',
    word: 'No',
    Icon: X,
    chosen: 'border-destructive bg-destructive text-destructive-foreground hover:bg-destructive/90 hover:text-destructive-foreground',
  },
];

/**
 * Yes, Maybe and No to a TeamUp meeting you are invited to. Everybody on it
 * sees the counts; the organizer hears of a No or a Maybe. Pressing the chosen
 * answer again takes it back.
 */
export function MeetingAnswerButtons({
  callId,
  answer,
  onAnswered,
}: {
  callId: string;
  answer?: MeetingAnswer;
  onAnswered: (answer: MeetingAnswer | undefined, going: MeetingGoing) => void;
}) {
  const client = useQueryClient();
  const toast = useToast();
  const [busy, setBusy] = useState<MeetingAnswer | null>(null);
  const choose = async (value: MeetingAnswer) => {
    const next = answer === value ? '' : value;
    setBusy(value);
    try {
      const res = await meetingsApi.respond(callId, next);
      onAnswered(next || undefined, res.data.going);
      void client.invalidateQueries({ queryKey: ['calendar'] });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not send your answer.'));
    } finally {
      setBusy(null);
    }
  };
  return (
    <div role="group" aria-label="Going?" className="flex items-center gap-2" data-testid="meeting-answer">
      <span className="mr-auto text-muted-foreground">Going?</span>
      {ANSWERS.map(({ value, word, Icon, chosen }) => {
        const on = answer === value;
        return (
          <Button
            key={value}
            type="button"
            size="sm"
            variant="outline"
            className={cn('h-9 min-w-0 gap-1 px-2.5', on && chosen)}
            aria-pressed={on}
            busy={busy === value}
            disabled={busy !== null && busy !== value}
            onClick={() => void choose(value)}
          >
            <Icon aria-hidden="true" />
            {word}
          </Button>
        );
      })}
    </div>
  );
}
