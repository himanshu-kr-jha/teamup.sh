import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, SquareCheckBig, Hash, LoaderCircle, Megaphone, Search, Send, User } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { channelsApi, tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { PERMS, can } from '@/shared/permissions';
import { cn } from '@/shared/utils/cn';
import { useAuth } from '@/features/auth/AuthProvider';
import { MAX_FORWARD_TARGETS } from '@/features/chat/ForwardDialog';
import { formatBytes } from '@/features/storage/storage';
import { quotaRefusal, refreshStorage } from '@/features/storage/api';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { driveApi, refreshDrive, type DriveItem } from './api';
import { copyNote } from './DriveFilePicker';

interface Conversation {
  id: string;
  name?: string;
  type: string;
}

interface TaskChoice {
  id: string;
  key?: string;
  title: string;
}

/** What sending to n places costs: one copy in each, all counted against the sender. */
export function copiesNote(size: number, places: number): string {
  if (places <= 1) return copyNote(size);
  return `Sends ${places} copies (${formatBytes(size * places)}). They count towards your storage.`;
}

/**
 * Send to... from Drive: a copy of the file into conversations, with words if
 * wanted, and onto tasks, in a comment of its own. Everybody there can open
 * their copy whatever the file's sharing in Drive.
 */
export function SendToDialog({ item, onClose }: { item: DriveItem; onClose: () => void }) {
  const toast = useToast();
  const client = useQueryClient();
  const { user } = useAuth();
  const isAdmin = can(user, PERMS.channelsAll);
  const [query, setQuery] = useState('');
  const [channels, setChannels] = useState<string[]>([]);
  const [tasks, setTasks] = useState<string[]>([]);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [refusal, setRefusal] = useState('');

  const { data: channelList } = useQuery({ queryKey: ['channels'], queryFn: () => channelsApi.list() });
  const { data: taskList } = useQuery({
    queryKey: ['tasks', 'drive-send'],
    queryFn: () => tasksApi.list({ scope: 'mine', as: 'all' }),
  });

  const term = query.trim().toLowerCase();
  const conversations = useMemo(
    () =>
      ((channelList?.data ?? []) as Conversation[])
        // Only administrators post announcements, so the others are not offered them.
        .filter((c) => c.type !== 'announcement' || isAdmin)
        .filter((c) => !term || (c.name ?? '').toLowerCase().includes(term)),
    [channelList, term, isAdmin]
  );
  const taskChoices = useMemo(
    () =>
      ((taskList?.data ?? []) as TaskChoice[])
        .filter((t) => !term || t.title.toLowerCase().includes(term) || (t.key ?? '').toLowerCase().includes(term))
        .slice(0, 20),
    [taskList, term]
  );

  const places = channels.length + tasks.length;
  const full = places >= MAX_FORWARD_TARGETS;
  const flip = (list: string[], set: (next: string[]) => void, id: string) =>
    set(list.includes(id) ? list.filter((x) => x !== id) : full ? list : [...list, id]);

  const send = async () => {
    if (places === 0) return;
    setBusy(true);
    setError('');
    setRefusal('');
    try {
      if (channels.length > 0) {
        await driveApi.send([item.id], channels, message.trim());
        for (const id of channels) void client.invalidateQueries({ queryKey: ['messages', id] });
        void client.invalidateQueries({ queryKey: ['channels'] });
      }
      for (const id of tasks) {
        await driveApi.attach(item.id, id);
        void client.invalidateQueries({ queryKey: ['task-comments', id] });
      }
      refreshStorage(client);
      void refreshDrive(client);
      toast.success(places === 1 ? `Sent ${item.name}.` : `Sent ${item.name} to ${places} places.`);
      onClose();
    } catch (err) {
      const quota = quotaRefusal(err);
      if (quota) setRefusal(quota);
      else setError(apiErrorMessage(err, `Could not send ${item.name}.`));
    } finally {
      setBusy(false);
    }
  };

  const option = (key: string, on: boolean, icon: React.ReactNode, label: string, onClick: () => void) => (
    <li key={key}>
      <button
        type="button"
        role="option"
        aria-selected={on}
        disabled={!on && full}
        onClick={onClick}
        className={cn(
          'flex min-h-10 w-full min-w-0 items-center gap-3 rounded-md px-3 py-2 text-left text-sm transition-colors',
          on ? 'bg-primary/10' : 'hover:bg-accent',
          !on && full && 'opacity-50'
        )}
      >
        {icon}
        <span className="min-w-0 flex-1 truncate">{label}</span>
        <span
          className={cn(
            'flex h-5 w-5 shrink-0 items-center justify-center rounded border',
            on ? 'border-primary bg-primary text-primary-foreground' : 'border-input'
          )}
          aria-hidden="true"
        >
          {on && <Check className="h-3.5 w-3.5" />}
        </span>
      </button>
    </li>
  );
  const iconCls = 'h-4 w-4 shrink-0 text-muted-foreground';

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">Send {item.name}</DialogTitle>
          <DialogDescription>Everybody there can open their copy, whoever the file is shared with in Drive.</DialogDescription>
        </DialogHeader>

        <div className="relative">
          <Search className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" aria-hidden="true" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Find a conversation or task"
            className="pl-8"
            aria-label="Find a conversation or task"
          />
        </div>

        <div className="-mx-1 max-h-64 space-y-2 overflow-y-auto">
          <ul role="listbox" aria-multiselectable="true" aria-label="Conversations">
            {conversations.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground">No conversations match.</li>}
            {conversations.map((c) =>
              option(
                c.id,
                channels.includes(c.id),
                c.type === 'dm' || c.type === 'self' ? (
                  <User className={iconCls} aria-hidden="true" />
                ) : c.type === 'announcement' ? (
                  <Megaphone className={iconCls} aria-hidden="true" />
                ) : (
                  <Hash className={iconCls} aria-hidden="true" />
                ),
                c.name || 'Unnamed',
                () => flip(channels, setChannels, c.id)
              )
            )}
          </ul>
          {taskChoices.length > 0 && (
            <ul role="listbox" aria-multiselectable="true" aria-label="Tasks" className="border-t border-border pt-2">
              {taskChoices.map((t) =>
                option(
                  t.id,
                  tasks.includes(t.id),
                  <SquareCheckBig className={iconCls} aria-hidden="true" />,
                  t.key ? `${t.key} ${t.title}` : t.title,
                  () => flip(tasks, setTasks, t.id)
                )
              )}
            </ul>
          )}
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="drive-send-message">Message</Label>
          <Input
            id="drive-send-message"
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            placeholder="With the file in conversations (optional)"
            autoComplete="off"
          />
        </div>

        <p data-testid="drive-send-note" className="text-sm text-muted-foreground">
          {copiesNote(item.sizeBytes, Math.max(places, 1))}
        </p>
        {refusal && <UploadRefusal text={refusal} />}
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}

        <DialogFooter className="gap-2 sm:items-center">
          <span className="order-last mr-auto text-xs text-muted-foreground sm:order-none">
            {places === 0 ? 'Pick one or more' : full ? `${MAX_FORWARD_TARGETS} at most` : `${places} chosen`}
          </span>
          <Button variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={() => void send()} disabled={places === 0 || busy}>
            {busy ? <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" /> : <Send className="mr-2 h-4 w-4" aria-hidden="true" />}
            Send
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
