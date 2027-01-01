import { useId, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, Paperclip, Share2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { ConversationPicker, MAX_FORWARD_TARGETS, toggleTarget } from '@/features/chat/ConversationPicker';
import { CreateTaskDialog } from '@/features/tasks/CreateTaskDialog';
import { humanSize } from '@/features/files/size';
import { useSaveToDrive } from '@/features/drive/SaveToDrive';
import { quotaRefusal } from '@/features/storage/api';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { useToast } from '@/shared/hooks/useToast';
import { cn } from '@/shared/utils/cn';
import { MailCardView } from './MailCardView';
import { mailApi } from './api';
import { peopleOf, type MailAttachment, type MailMessage } from './list';
import { cardExcerpt, messageText, taskFirstLine, taskFormDescription, taskTitle } from './mailLinks';
import { mailError } from './readApi';

/** The ticks of "Attach these too": which of a message's attachments go along. */
function AttachmentTicks({
  attachments,
  ticked,
  onToggle,
  legend,
}: {
  attachments: MailAttachment[];
  ticked: string[];
  onToggle: (id: string) => void;
  legend: string;
}) {
  const base = useId();
  if (attachments.length === 0) return null;
  return (
    <fieldset className="min-w-0 space-y-1.5" data-testid="mail-attachment-ticks">
      <legend className="flex items-center gap-1.5 text-sm font-medium">
        <Paperclip className="h-3.5 w-3.5 text-muted-foreground" aria-hidden="true" />
        {legend}
      </legend>
      <ul className="max-h-40 divide-y divide-border overflow-y-auto rounded-md border border-border">
        {attachments.map((a) => {
          const id = `${base}-${a.id}`;
          return (
            <li key={a.id}>
              <label htmlFor={id} className="flex min-h-10 min-w-0 cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-accent">
                <input
                  id={id}
                  type="checkbox"
                  checked={ticked.includes(a.id)}
                  onChange={() => onToggle(a.id)}
                  className="h-4 w-4 shrink-0 rounded border-input accent-primary"
                />
                <span className="min-w-0 flex-1 break-anywhere">{a.name || 'Attachment'}</span>
                <span className="shrink-0 text-xs text-muted-foreground">{humanSize(a.size)}</span>
              </label>
            </li>
          );
        })}
      </ul>
    </fieldset>
  );
}

/** The most attachments one action takes; the server holds the same number. */
export const MAX_PICKED = 10;

function useTicks() {
  const [ticked, setTicked] = useState<string[]>([]);
  return {
    ticked,
    toggle: (id: string) =>
      setTicked((now) => (now.includes(id) ? now.filter((x) => x !== id) : now.length >= MAX_PICKED ? now : [...now, id])),
  };
}

/** Make a task: the task form, filled from the message, with its attachments to tick. */
export function MakeTaskDialog({ box, message, onClose }: { box: string; message: MailMessage; onClose: () => void }) {
  const navigate = useNavigate();
  const toast = useToast();
  const { ticked, toggle } = useTicks();
  const sender = peopleOf(message.from)[0];
  // The description's first line is the server's, the same for every task
  // made from a mail; the form holds the words below it.
  const firstLine = taskFirstLine({ subject: message.subject, from: sender, date: message.date });
  const initial = useMemo(() => ({ title: taskTitle(message.subject), description: taskFormDescription(message) }), [message]);
  return (
    <CreateTaskDialog
      open
      onOpenChange={(open) => !open && onClose()}
      initial={initial}
      heading={{ title: 'New task', description: `Its description starts "${firstLine}", with the words below.` }}
      create={(fields) => mailApi.makeTask(box, message.id, { ...fields, attachmentIds: ticked })}
      extra={
        <AttachmentTicks
          attachments={message.attachments ?? []}
          ticked={ticked}
          onToggle={toggle}
          legend="Attach a copy of these to the task"
        />
      }
      onCreated={(id) => {
        toast.success('Task made from the mail.');
        void navigate(`/tasks/${id}`);
      }}
    />
  );
}

/** Share to chat: a card for the message, into the conversations picked, with the attachments ticked. */
export function ShareToChatDialog({ box, message, onClose }: { box: string; message: MailMessage; onClose: () => void }) {
  const toast = useToast();
  const client = useQueryClient();
  const { ticked, toggle } = useTicks();
  const [chosen, setChosen] = useState<string[]>([]);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');
  const [refusal, setRefusal] = useState('');
  const sender = peopleOf(message.from)[0];
  // As the server posts it: the sender as "Name <address>", and when the mail arrived.
  const card = {
    from: sender ? (sender.name?.trim() && sender.name.trim() !== sender.address ? `${sender.name.trim()} <${sender.address}>` : sender.address) : 'Unknown sender',
    subject: message.subject,
    date: message.date,
    excerpt: cardExcerpt(messageText(message)),
  };

  const send = async () => {
    setSending(true);
    setError('');
    setRefusal('');
    try {
      await mailApi.share(box, message.id, { channelIds: chosen, attachmentIds: ticked });
      for (const id of chosen) void client.invalidateQueries({ queryKey: ['messages', id] });
      void client.invalidateQueries({ queryKey: ['channels'] });
      toast.success(chosen.length === 1 ? 'Shared to chat.' : `Shared to ${chosen.length} conversations.`);
      onClose();
    } catch (err) {
      // Where it already went before the failure: not picked again, so trying again does not post twice.
      const went = ((err as { response?: { data?: { sharedTo?: string[] } } }).response?.data?.sharedTo ?? []).filter((id) =>
        chosen.includes(id)
      );
      if (went.length > 0) {
        setChosen((now) => now.filter((id) => !went.includes(id)));
        for (const id of went) void client.invalidateQueries({ queryKey: ['messages', id] });
      }
      const quota = quotaRefusal(err);
      const said = quota || mailError(err, 'Could not share that mail.');
      const prefix = went.length > 0 ? `Shared to ${went.length === 1 ? 'one conversation' : `${went.length} conversations`}, not the rest. ` : '';
      if (quota) setRefusal(prefix + said);
      else setError(prefix + said);
    } finally {
      setSending(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !sending && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Share to chat</DialogTitle>
          <DialogDescription>
            Posts a card with the sender, subject, date and the start of the text. It does not link to your mailbox.
          </DialogDescription>
        </DialogHeader>
        <MailCardView card={card} compact />
        <AttachmentTicks attachments={message.attachments ?? []} ticked={ticked} onToggle={toggle} legend="Share a copy of these too" />
        <ConversationPicker chosen={chosen} onToggle={(id) => setChosen((now) => toggleTarget(now, id))} />
        {refusal && <UploadRefusal text={refusal} />}
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter className="gap-2 sm:items-center">
          <span className={cn('order-last mr-auto text-xs text-muted-foreground sm:order-none')}>
            {chosen.length === 0 ? 'Pick one or more' : chosen.length >= MAX_FORWARD_TARGETS ? `${MAX_FORWARD_TARGETS} at most` : `${chosen.length} chosen`}
          </span>
          <Button variant="outline" onClick={onClose} disabled={sending}>
            Cancel
          </Button>
          <Button onClick={() => void send()} disabled={chosen.length === 0 || sending}>
            {sending ? <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" /> : <Share2 className="mr-2 h-4 w-4" aria-hidden="true" />}
            Share
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Save attachments to Drive: every attachment of the message into one folder the person may edit. */
export function useSaveAttachments(box: string, message: MailMessage | undefined) {
  const ids = (message?.attachments ?? []).map((a) => a.id);
  const heading = ids.length === 1 ? undefined : `Save ${ids.length} attachments to Drive`;
  const saving = useSaveToDrive(
    message
      ? {
          save: async (folderId: string) => {
            for (let i = 0; i < ids.length; i += MAX_PICKED) {
              await mailApi.saveAttachments(box, message.id, { attachmentIds: ids.slice(i, i + MAX_PICKED), folderId });
            }
          },
        }
      : undefined,
    message?.attachments?.[0]?.name ?? '',
    heading
  );
  return saving;
}
