import { readsNotes } from '@/shared/permissions';
import { useAuth } from '@/features/auth/AuthProvider';
import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { format } from 'date-fns';
import { TriangleExclamationPoint, ChevronLeft, Copy, LoaderCircle, NotebookPen, RefreshCw, Send, Share2 } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { notetakerApi, type MeetingMinutes } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { canShare, copyFormatted, shareText } from '@/shared/richText/share';
import { RichText } from '@/shared/richText/RichText';
import { ForwardDialog } from '@/features/chat/ForwardDialog';
import { pauseText, transcriptWithGaps } from './notetaker';

const WAITING: Partial<Record<MeetingMinutes['status'], string>> = {
  taking: 'Notes are still being taken: the call has not ended.',
  writing: 'The call has ended and the minutes are being written. This takes a minute or two.',
  failed: 'The minutes could not be written.',
  empty: 'Nothing was heard that could be written down.',
};

/** What was said, in order, with the time and who said it. */
function Transcript({ lines, pauses }: { lines: MeetingMinutes['transcript']; pauses?: MeetingMinutes['pauses'] }) {
  return (
    <section aria-label="Transcript" className="space-y-2 rounded-lg border border-border p-4 text-left text-sm">
      {transcriptWithGaps(lines, pauses).map((e, i) =>
        e.kind === 'gap' ? (
          <p key={i} className="italic text-muted-foreground" data-testid="transcript-gap">
            {e.text}
          </p>
        ) : (
          <p key={i}>
            <span className="tabular-nums text-muted-foreground">{format(new Date(e.at), 'HH:mm')}</span>{' '}
            <span className="font-medium">{e.speaker}</span>: {e.text}
          </p>
        )
      )}
    </section>
  );
}

/**
 * Minutes written out with the marks a message uses, so they read the same
 * in a TeamUp conversation, in WhatsApp or Slack, and, copied as HTML, in a
 * document or an email. Ends with the way back to the full minutes.
 */
export function minutesText(m: NonNullable<MeetingMinutes['minutes']>, link?: string): string {
  const parts = [
    `*Minutes: ${m.title}*\n${format(new Date(m.date), 'EEEE d MMMM yyyy, HH:mm')}`,
    `*Attendees:* ${m.attendees.join(', ')}`,
    `*Summary*\n${m.summary.trim()}`,
  ];
  if (m.decisions.length) parts.push(['*Decisions*', ...m.decisions.map((d) => `- ${d}`)].join('\n'));
  if (m.actionItems.length)
    parts.push(['*Action items*', ...m.actionItems.map((a) => `- *${a.owner}:* ${a.task}${a.due ? ` _(by ${a.due})_` : ''}`)].join('\n'));
  if (m.openQuestions.length) parts.push(['*Open questions*', ...m.openQuestions.map((q) => `- ${q}`)].join('\n'));
  if (m.pauses?.length) parts.push(['*Not written down*', ...m.pauses.map((p) => `- ${pauseText(p)}`)].join('\n'));
  if (link) parts.push(`Full minutes and transcript: ${link}`);
  return parts.join('\n\n');
}

/** The minutes of one call, for whoever was in it. */

/** Meeting notes are only for whoever is given them under Roles (16 November). */
export function MinutesPage() {
  const { user } = useAuth();
  if (!readsNotes(user)) {
    return (
      <div className="flex h-full items-center justify-center p-6 text-center">
        <div className="max-w-sm space-y-1">
          <p className="font-medium">Meeting notes are not for you to see</p>
          <p className="text-sm text-muted-foreground">
            They are for whoever is given Read minutes of their meetings, or Read every meeting&rsquo;s minutes, under Roles.
          </p>
        </div>
      </div>
    );
  }
  return <MinutesPageReadable />;
}

function MinutesPageReadable() {
  const { callId = '' } = useParams();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [showTranscript, setShowTranscript] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const [sending, setSending] = useState(false);
  const link = `${window.location.origin}/calls/${callId}/minutes`;
  const { data, error, isPending } = useQuery({
    queryKey: ['minutes', callId],
    queryFn: async () => (await notetakerApi.minutes(callId)).data,
    // Keeps looking while the minutes are still being written.
    refetchInterval: (q) => (q.state.data && (q.state.data.status === 'taking' || q.state.data.status === 'writing') ? 10_000 : false),
  });
  const m = data?.minutes;

  const retry = async () => {
    setRetrying(true);
    try {
      await notetakerApi.retry(callId);
      await queryClient.invalidateQueries({ queryKey: ['minutes', callId] });
      void queryClient.invalidateQueries({ queryKey: ['meeting-notes'] });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not start writing the minutes again.'));
    } finally {
      setRetrying(false);
    }
  };

  return (
    <div className="h-full overflow-y-auto bg-background">
      <div className="mx-auto max-w-3xl px-4 py-6 md:py-8">
        <Button asChild variant="ghost" size="sm" className="-ml-2 mb-4">
          <Link to="/meetings/notes">
            <ChevronLeft aria-hidden="true" />
            Meeting notes
          </Link>
        </Button>

        {isPending ? (
          <SkeletonRows rows={3} avatar={false} label="Loading the minutes" className="px-0" />
        ) : error ? (
          <p className="text-sm text-muted-foreground">{apiErrorMessage(error, 'There are no minutes for this call.')}</p>
        ) : !m ? (
          <div className="space-y-4">
            <div className="rounded-lg border border-border p-6 text-center" data-testid="minutes-state">
              {data.status === 'failed' ? (
                <TriangleExclamationPoint className="mx-auto mb-3 h-8 w-8 text-destructive" aria-hidden="true" />
              ) : data.status === 'writing' ? (
                <LoaderCircle className="mx-auto mb-3 h-8 w-8 animate-spin text-muted-foreground" aria-hidden="true" />
              ) : (
                <NotebookPen className="mx-auto mb-3 h-8 w-8 text-muted-foreground" aria-hidden="true" />
              )}
              <p className="font-medium">{WAITING[data.status] ?? 'There are no minutes for this call.'}</p>
              {data.status === 'failed' && data.transcript.length > 0 && (
                <p className="mt-1 text-sm text-muted-foreground">
                  What was said is kept, so they can be written again once the reason below is put right.
                </p>
              )}
              {data.error && (
                <p className="mx-auto mt-3 max-w-xl break-words rounded-md bg-muted px-3 py-2 text-left font-mono text-xs text-muted-foreground">
                  {data.error}
                </p>
              )}
              {(data.status === 'failed' || data.transcript.length > 0) && (
                <div className="mt-4 flex flex-wrap justify-center gap-2">
                  {data.status === 'failed' && data.transcript.length > 0 && (
                    <Button size="sm" onClick={retry} disabled={retrying}>
                      {retrying ? <LoaderCircle className="mr-2 h-4 w-4 animate-spin" /> : <RefreshCw className="mr-2 h-4 w-4" />}
                      Write the minutes again
                    </Button>
                  )}
                  {data.transcript.length > 0 && (
                    <Button variant="ghost" size="sm" onClick={() => setShowTranscript((v) => !v)} aria-expanded={showTranscript}>
                      {showTranscript ? 'Hide the transcript' : 'Show the transcript'}
                    </Button>
                  )}
                </div>
              )}
            </div>
            {showTranscript && <Transcript lines={data.transcript} pauses={data.pauses} />}
          </div>
        ) : (
          <article className="space-y-6" data-testid="minutes">
            <header className="space-y-1">
              <p className="text-small font-medium text-primary">Minutes</p>
              <h1 className="break-anywhere text-title font-semibold tracking-tight">{m.title}</h1>
              <p className="text-sm text-muted-foreground">
                {format(new Date(m.date), 'EEEE d MMMM yyyy, HH:mm')} · {m.attendees.join(', ')}
              </p>
            </header>

            <section>
              <h2 className="mb-2 font-semibold">Summary</h2>
              <RichText text={m.summary} flavor="markdown" className="leading-relaxed" />
            </section>

            {m.decisions.length > 0 && (
              <section>
                <h2 className="mb-2 font-semibold">Decisions</h2>
                <ul className="list-disc space-y-1 pl-5">
                  {m.decisions.map((d, i) => (
                    <li key={i}>
                      <RichText text={d} flavor="markdown" />
                    </li>
                  ))}
                </ul>
              </section>
            )}

            {m.actionItems.length > 0 && (
              <section>
                <h2 className="mb-2 font-semibold">Action items</h2>
                <ul className="divide-y divide-border rounded-lg border border-border">
                  {m.actionItems.map((a, i) => (
                    <li key={i} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 p-3">
                      <span className="font-medium">{a.owner}</span>
                      <RichText text={a.task} flavor="markdown" className="min-w-0 flex-1" />
                      {a.due && <span className="text-sm text-muted-foreground">by {a.due}</span>}
                    </li>
                  ))}
                </ul>
              </section>
            )}

            {m.openQuestions.length > 0 && (
              <section>
                <h2 className="mb-2 font-semibold">Open questions</h2>
                <ul className="list-disc space-y-1 pl-5">
                  {m.openQuestions.map((q, i) => (
                    <li key={i}>{q}</li>
                  ))}
                </ul>
              </section>
            )}

            {(m.pauses?.length ?? 0) > 0 && (
              <section data-testid="minutes-pauses">
                <h2 className="mb-2 font-semibold">Not written down</h2>
                <ul className="list-disc space-y-1 pl-5 text-muted-foreground">
                  {m.pauses!.map((p, i) => (
                    <li key={i}>{pauseText(p)}</li>
                  ))}
                </ul>
              </section>
            )}

            <div className="flex flex-wrap gap-2">
              <Button variant="outline" size="sm" onClick={() => setSending(true)}>
                <Send className="mr-2 h-4 w-4" />
                Send to a conversation
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={async () => {
                  try {
                    await copyFormatted(minutesText(m, link));
                    toast.success('Copied. Paste into a document, an email or another app.');
                  } catch {
                    toast.error('Could not copy. Select the text instead.');
                  }
                }}
              >
                <Copy className="mr-2 h-4 w-4" />
                Copy
              </Button>
              {canShare() && (
                <Button variant="outline" size="sm" onClick={() => void shareText(minutesText(m, link), `Minutes: ${m.title}`)}>
                  <Share2 className="mr-2 h-4 w-4" />
                  Share
                </Button>
              )}
              <Button variant="ghost" size="sm" onClick={() => setShowTranscript((v) => !v)} aria-expanded={showTranscript}>
                {showTranscript ? 'Hide the transcript' : 'Show the transcript'}
              </Button>
            </div>

            {showTranscript && <Transcript lines={data.transcript} pauses={data.pauses} />}
            <ForwardDialog
              message={sending ? { id: callId, content: minutesText(m, link) } : null}
              onClose={() => setSending(false)}
              asNew={{
                title: 'Send the minutes',
                description: 'They arrive as a message from you, formatted, with a link back to these minutes.',
                done: 'Sent the minutes.',
              }}
            />
          </article>
        )}
      </div>
    </div>
  );
}
