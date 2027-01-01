import { createContext, useContext, useMemo, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Forward, LoaderCircle, Paperclip, Send } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { Button } from '@/shared/components/ui/button';
import { channelsApi, messagesApi } from '@/shared/api/client';
import { ConversationPicker, MAX_FORWARD_TARGETS, toggleTarget } from './ConversationPicker';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { compareInstants } from '@/shared/utils/instants';
import { plainText } from '@/shared/richText/format';

/** As much of a message as forwarding needs. */
export interface ForwardableMessage {
  id: string;
  content: string;
  /** When it was written: several arrive in this order, so they are shown in it. */
  createdAt?: string;
  attachments?: Array<{ filename: string }>;
}

/** Lets any message on the page ask to be forwarded, without threading a prop through. */
export const ForwardContext = createContext<((message: ForwardableMessage) => void) | null>(null);

export function useForward() {
  return useContext(ForwardContext);
}

export { MAX_FORWARD_TARGETS };

/** The most messages passed on together; the server says the same. */
export const MAX_FORWARD_MESSAGES = 50;

/**
 * Passing a message on to other conversations: pick one or several, and it
 * arrives there marked Forwarded, with its files.
 */
export function ForwardDialog({
  message,
  messages,
  onClose,
  onSent,
  asNew,
}: {
  message?: ForwardableMessage | null;
  /** Several picked together. They arrive in the order they were written. */
  messages?: ForwardableMessage[] | null;
  onClose: () => void;
  /** After a forward went, before the dialog closes. */
  onSent?: () => void;
  /**
   * Posts the text as a new message from you, rather than forwarding a
   * message: for something that is not a message yet, such as the minutes
   * of a meeting.
   */
  asNew?: { title: string; description: string; done: string };
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [chosen, setChosen] = useState<string[]>([]);
  const [sending, setSending] = useState(false);
  const picked = useMemo(
    () =>
      messages
        ? [...messages].sort((a, b) => compareInstants(a.createdAt, b.createdAt))
        : message
          ? [message]
          : [],
    [messages, message]
  );
  const open = picked.length > 0;
  const several = picked.length > 1;

  const close = () => {
    setChosen([]);
    onClose();
  };

  const toggle = (id: string) => setChosen((now) => toggleTarget(now, id));

  const send = async () => {
    if (!open || chosen.length === 0) return;
    setSending(true);
    try {
      if (asNew) {
        await Promise.all(
          chosen.map((id, i) => channelsApi.sendMessage(id, { content: picked[0].content, tempId: `temp-${Date.now()}-${i}` }))
        );
        toast.success(chosen.length === 1 ? asNew.done : `${asNew.done.replace(/\.$/, '')} to ${chosen.length} conversations.`);
      } else if (several) {
        await messagesApi.forwardMany(picked.map((m) => m.id), chosen);
        toast.success(
          chosen.length === 1
            ? `Forwarded ${picked.length} messages.`
            : `Forwarded ${picked.length} messages to ${chosen.length} conversations.`
        );
      } else {
        await messagesApi.forward(picked[0].id, chosen);
        toast.success(chosen.length === 1 ? 'Forwarded.' : `Forwarded to ${chosen.length} conversations.`);
      }
      onSent?.();
      void queryClient.invalidateQueries({ queryKey: ['channels'] });
      for (const id of chosen) void queryClient.invalidateQueries({ queryKey: ['messages', id] });
      close();
    } catch (err) {
      toast.error(
        apiErrorMessage(err, asNew ? 'Could not send it.' : several ? 'Could not forward those messages.' : 'Could not forward that message.')
      );
    } finally {
      setSending(false);
    }
  };

  const files = picked.reduce((n, m) => n + (m.attachments?.length ?? 0), 0);
  const first = picked[0];

  return (
    <Dialog open={open} onOpenChange={(isOpen) => !isOpen && close()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{asNew?.title ?? (several ? `Forward ${picked.length} messages` : 'Forward message')}</DialogTitle>
          <DialogDescription>
            {asNew?.description ??
              (several
                ? 'They arrive in the order they were written, each marked Forwarded, from you, with their files.'
                : 'It arrives marked Forwarded, from you, with its files.')}
          </DialogDescription>
        </DialogHeader>

        {several ? (
          <ul
            className="max-h-32 space-y-1 overflow-y-auto rounded-md border border-border bg-muted/40 px-3 py-2 text-sm"
            data-testid="forward-preview"
          >
            {picked.map((m) => (
              <li key={m.id} className="flex min-w-0 items-center gap-1.5">
                {m.content ? (
                  <span className="truncate">{plainText(m.content)}</span>
                ) : (
                  <span className="flex min-w-0 items-center gap-1 text-muted-foreground">
                    <Paperclip className="h-3 w-3 shrink-0" aria-hidden="true" />
                    <span className="truncate">
                      {(m.attachments?.length ?? 0) === 1 ? m.attachments![0].filename : `${m.attachments?.length ?? 0} files`}
                    </span>
                  </span>
                )}
                {m.content && (m.attachments?.length ?? 0) > 0 && (
                  <Paperclip className="h-3 w-3 shrink-0 text-muted-foreground" aria-label="with files" />
                )}
              </li>
            ))}
          </ul>
        ) : (
          first && (
            <div className="rounded-md border border-border bg-muted/40 px-3 py-2 text-sm" data-testid="forward-preview">
              {first.content && <p className="line-clamp-3 whitespace-pre-wrap break-anywhere">{plainText(first.content)}</p>}
              {files > 0 && (
                <p className={cn('flex items-center gap-1 text-xs text-muted-foreground', first.content && 'mt-1')}>
                  <Paperclip className="h-3 w-3" aria-hidden="true" />
                  {files === 1 ? first.attachments![0].filename : `${files} files`}
                </p>
              )}
            </div>
          )
        )}

        <ConversationPicker chosen={chosen} onToggle={toggle} />

        <DialogFooter className="gap-2 sm:items-center">
          <span className="order-last mr-auto text-xs text-muted-foreground sm:order-none">
            {chosen.length === 0
              ? 'Pick one or more'
              : chosen.length >= MAX_FORWARD_TARGETS
                ? `${MAX_FORWARD_TARGETS} at most`
                : `${chosen.length} chosen`}
          </span>
          <Button variant="outline" onClick={close}>
            Cancel
          </Button>
          <Button onClick={send} disabled={chosen.length === 0 || sending}>
            {sending ? (
              <LoaderCircle className="mr-2 h-4 w-4 animate-spin" />
            ) : asNew ? (
              <Send className="mr-2 h-4 w-4" />
            ) : (
              <Forward className="mr-2 h-4 w-4" />
            )}
            {asNew ? 'Send' : 'Forward'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
