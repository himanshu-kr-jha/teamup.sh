import { useCallback, useEffect } from 'react';
import { useQueryClient, type InfiniteData, type QueryClient } from '@tanstack/react-query';
import { create } from 'zustand';
import { Undo2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { useToast } from '@/shared/hooks/useToast';
import { MAIL_UNDO_MS, movedWords, undoOf, type FolderRole, type MailMessage, type MoveTo } from './list';
import { MAIL_KEYS, mailError, mailReadApi, type ThreadPage } from './readApi';

/** The key of a conversation's messages; `pictures` is whether outside pictures were asked for. */
export const threadKey = (box: string, id: string, pictures = false, folder = '') => [...MAIL_KEYS.thread, box, id, pictures, folder] as const;

interface UndoState {
  box: string;
  ids: string[];
  to: MoveTo | null;
  serial: number;
  show: (box: string, ids: string[], to: MoveTo) => void;
  clear: () => void;
}

/** What was last moved, while it can still be taken back. */
export const useMailUndo = create<UndoState>((set) => ({
  box: '',
  ids: [],
  to: null,
  serial: 0,
  show: (box, ids, to) => set((s) => ({ box, ids, to, serial: s.serial + 1 })),
  clear: () => set({ ids: [], to: null }),
}));

/** Everything the lists and counters show is read again. */
export function refreshMail(client: QueryClient) {
  void client.invalidateQueries({ queryKey: MAIL_KEYS.threads });
  void client.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
  void client.invalidateQueries({ queryKey: MAIL_KEYS.unread });
}

/** Takes conversations out of every cached list of this mailbox, so a row goes at once. */
function dropRows(client: QueryClient, box: string, threadIds: string[]) {
  const gone = new Set(threadIds);
  client.setQueriesData<InfiniteData<ThreadPage>>({ queryKey: [...MAIL_KEYS.threads, box] }, (data) =>
    data ? { ...data, pages: data.pages.map((page) => ({ ...page, threads: page.threads.filter((t) => !gone.has(t.id)) })) } : data
  );
}

/** Marks rows read or unread in every cached list, so their dots change at once. */
function markRows(client: QueryClient, box: string, threadIds: string[], unread: boolean) {
  const set = new Set(threadIds);
  client.setQueriesData<InfiniteData<ThreadPage>>({ queryKey: [...MAIL_KEYS.threads, box] }, (data) =>
    data
      ? { ...data, pages: data.pages.map((page) => ({ ...page, threads: page.threads.map((t) => (set.has(t.id) ? { ...t, unread } : t)) })) }
      : data
  );
}

/**
 * The messages of a conversation, for the routes that act on messages. The
 * opened conversation already has them; a row in a list is asked for with
 * peek, which does not mark it read.
 */
async function messageIds(client: QueryClient, box: string, folder: FolderRole, thread: string): Promise<string[]> {
  const cached = client.getQueriesData<MailMessage[]>({ queryKey: [...MAIL_KEYS.thread, box, thread] });
  for (const [, data] of cached) if (data && data.length > 0) return data.map((m) => m.id);
  // The row in the list already names its messages.
  const lists = client.getQueriesData<InfiniteData<ThreadPage>>({ queryKey: [...MAIL_KEYS.threads, box] });
  for (const [, data] of lists) {
    for (const page of data?.pages ?? []) {
      const row = page.threads.find((t) => t.id === thread);
      if (row?.messageIds?.length) return row.messageIds;
    }
  }
  const messages = await mailReadApi.thread(box, thread, { peek: true, pictures: false, folder });
  return messages.map((m) => m.id);
}

/** Archive, trash, spam and the read flag, for whole conversations of one mailbox. */
export function useMailMoves(box: string, folder: FolderRole) {
  const client = useQueryClient();
  const toast = useToast();
  const show = useMailUndo((s) => s.show);

  const ids = useCallback(
    async (threads: string[]) => (await Promise.all(threads.map((t) => messageIds(client, box, folder, t)))).flat(),
    [client, box, folder]
  );

  const move = useCallback(
    async (threads: string[], to: MoveTo, offerUndo = true): Promise<boolean> => {
      if (threads.length === 0) return false;
      try {
        const messages = await ids(threads);
        dropRows(client, box, threads);
        await mailReadApi.move(box, messages, to);
        if (offerUndo) show(box, messages, to);
        return true;
      } catch (err) {
        toast.error(mailError(err, 'Could not move that mail.'));
        return false;
      } finally {
        refreshMail(client);
      }
    },
    [client, box, ids, show, toast]
  );

  const mark = useCallback(
    async (threads: string[], read: boolean): Promise<boolean> => {
      if (threads.length === 0) return false;
      try {
        const messages = await ids(threads);
        markRows(client, box, threads, !read);
        await mailReadApi.flags(box, messages, read);
        return true;
      } catch (err) {
        toast.error(mailError(err, 'Could not change that mail.'));
        return false;
      } finally {
        refreshMail(client);
      }
    },
    [client, box, ids, toast]
  );

  return { move, mark };
}

/** "Archived." with Undo, for ten seconds. */
export function UndoToast() {
  const { box, ids, to, serial, clear } = useMailUndo();
  const client = useQueryClient();
  const toast = useToast();

  useEffect(() => {
    if (!to) return;
    const timer = setTimeout(clear, MAIL_UNDO_MS);
    return () => clearTimeout(timer);
  }, [to, serial, clear]);

  if (!to) return null;
  const undo = async () => {
    const back = undoOf(to);
    clear();
    try {
      await mailReadApi.move(box, ids, back);
    } catch (err) {
      toast.error(mailError(err, 'Could not take that back.'));
    }
    refreshMail(client);
  };
  return (
    <div
      role="status"
      data-testid="mail-undo"
      className="absolute bottom-4 left-1/2 z-30 flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-card px-4 py-2 text-sm shadow-lg lg:bottom-6"
    >
      <Undo2 className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span>{movedWords(to)}</span>
      <Button variant="ghost" size="sm" className="h-8" onClick={() => void undo()}>
        Undo
      </Button>
    </div>
  );
}
