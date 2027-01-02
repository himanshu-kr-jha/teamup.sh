import { useCallback, useEffect } from 'react';
import { useQueryClient, type InfiniteData, type QueryClient } from '@tanstack/react-query';
import { create } from 'zustand';
import { Undo2 } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { useToast } from '@teamup/ui/use-toast';
import { MAIL_UNDO_MS, movedWords, type FolderKey, type MoveTo } from './list';
import { MAIL_KEYS, mailError, mailReadApi, type Previous, type ThreadPage } from './readApi';

/** The key of a conversation's messages; `pictures` is whether outside pictures were asked for. */
export const threadKey = (box: string, id: string, pictures = false, folder = '') => [...MAIL_KEYS.thread, box, id, pictures, folder] as const;

interface UndoState {
  box: string;
  /** Where each moved message was: Undo puts it back exactly. */
  items: Previous[];
  to: MoveTo | null;
  serial: number;
  show: (box: string, items: Previous[], to: MoveTo) => void;
  clear: () => void;
}

/** What was last moved, while it can still be taken back. */
export const useMailUndo = create<UndoState>((set) => ({
  box: '',
  items: [],
  to: null,
  serial: 0,
  show: (box, items, to) => set((s) => ({ box, items, to, serial: s.serial + 1 })),
  clear: () => set({ items: [], to: null }),
}));

/** Everything the lists and counters show is read again. */
export function refreshMail(client: QueryClient) {
  void client.invalidateQueries({ queryKey: MAIL_KEYS.threads });
  void client.invalidateQueries({ queryKey: MAIL_KEYS.boxes });
  void client.invalidateQueries({ queryKey: MAIL_KEYS.unread });
  // A draft saved or sent may have been one waiting in Scheduled.
  void client.invalidateQueries({ queryKey: ['mail', 'scheduled'] });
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
 * Archive, trash, spam and the read flag, for whole conversations of one
 * mailbox, as they are in the folder the person is looking at. The server
 * leaves the person's own replies in Sent and their drafts where they are.
 */
export function useMailMoves(box: string, folder: FolderKey) {
  const client = useQueryClient();
  const toast = useToast();
  const show = useMailUndo((s) => s.show);

  const move = useCallback(
    async (threads: string[], to: MoveTo, offerUndo = true): Promise<boolean> => {
      if (threads.length === 0) return false;
      try {
        dropRows(client, box, threads);
        const done = await mailReadApi.move(box, { threadIds: threads, from: folder }, to);
        // Undo is offered for what moved, and puts exactly that back.
        if (offerUndo && done.restore.length > 0) show(box, done.restore, to);
        return true;
      } catch (err) {
        toast.error(mailError(err, 'Could not move that mail.'));
        return false;
      } finally {
        refreshMail(client);
      }
    },
    [client, box, folder, show, toast]
  );

  const mark = useCallback(
    async (threads: string[], read: boolean): Promise<boolean> => {
      if (threads.length === 0) return false;
      try {
        markRows(client, box, threads, !read);
        await mailReadApi.flags(box, { threadIds: threads, from: folder }, read);
        return true;
      } catch (err) {
        toast.error(mailError(err, 'Could not change that mail.'));
        return false;
      } finally {
        refreshMail(client);
      }
    },
    [client, box, folder, toast]
  );

  return { move, mark };
}

/** "Archived." with Undo, for ten seconds. */
export function UndoToast() {
  const { box, items, to, serial, clear } = useMailUndo();
  const client = useQueryClient();
  const toast = useToast();

  useEffect(() => {
    if (!to) return;
    const timer = setTimeout(clear, MAIL_UNDO_MS);
    return () => clearTimeout(timer);
  }, [to, serial, clear]);

  if (!to) return null;
  const undo = async () => {
    clear();
    try {
      await mailReadApi.restore(box, items);
    } catch (err) {
      toast.error(mailError(err, 'Could not take that back.'));
    }
    refreshMail(client);
  };
  return (
    <div
      role="status"
      data-testid="mail-undo"
      className="absolute bottom-4 left-1/2 z-30 flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-3 rounded-lg border border-border bg-card px-4 py-2 text-small shadow-menu lg:bottom-6"
    >
      <Undo2 className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span>{movedWords(to)}</span>
      <Button variant="ghost" size="sm" className="h-8" onClick={() => void undo()}>
        Undo
      </Button>
    </div>
  );
}
