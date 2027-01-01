import { useEffect, useRef, type MutableRefObject } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { tasksApi } from '@/shared/api/client';
import { DropdownMenuItem } from '@/shared/components/ui/dropdown-menu';
import { shortcutText } from '@/shared/shortcuts/catalogue';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { singleKeysOn } from '@/shared/shortcuts/preference';
import { Kbd } from './parts';
import { TaskBody } from './TaskBody';
import { usePeek } from './usePeek';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const TASK_LINK = /^\/tasks\/([^/?#]+)$/;

/**
 * The quick look: a task opened beside the board without leaving it, in a
 * panel on the right on a laptop and over the whole screen on a phone. It is
 * the task's own page body, so anything done in it is done to the task, and
 * the board behind it changes with it.
 *
 * Mounted once on /tasks. It reads ?peek= and listens for Space on a focused
 * link to a task, which opens that task here.
 */
export function QuickLook() {
  const { peek, open, close } = usePeek();
  // The id of the task showing, whichever way the address names it.
  const shownId = useRef<string | null>(null);
  usePeekKey(peek, shownId, open, close);
  if (!peek) return null;
  return <QuickLookPanel peek={peek} shownId={shownId} onClose={close} />;
}

/** Space on a focused link to a task opens its quick look, and Space again closes it. */
function usePeekKey(
  peek: string | null,
  shownId: MutableRefObject<string | null>,
  open: (task: { id: string }) => void,
  close: () => void
) {
  const latest = useRef({ peek, open, close });
  latest.current = { peek, open, close };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== ' ' || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || e.repeat || e.defaultPrevented) return;
      if (!singleKeysOn()) return;
      const link = (e.target as HTMLElement | null)?.closest?.('a[href]') as HTMLAnchorElement | null;
      const match = link && TASK_LINK.exec(new URL(link.href, window.location.origin).pathname);
      if (!link || !match || link.closest('[data-testid="quick-look"]')) return;
      e.preventDefault();
      e.stopPropagation();
      const { peek: now, open: show, close: hide } = latest.current;
      if (now && (now === match[1] || shownId.current === match[1])) hide();
      else show({ id: match[1] });
    };
    // In the capture phase: a card's link stops its keys from reaching the
    // card, where Space or Enter would pick it up to move it.
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [shownId]);
}

function QuickLookPanel({
  peek,
  shownId,
  onClose,
}: {
  peek: string;
  shownId: MutableRefObject<string | null>;
  onClose: () => void;
}) {
  const { settle, href } = usePeek();
  const panel = useRef<HTMLDivElement>(null);
  // Where the focus was, to go back to when the quick look closes: the card.
  const returnTo = useRef<HTMLElement | null>(null);
  const byKey = !UUID.test(peek);
  const { data, isError } = useQuery({
    queryKey: ['task', peek],
    queryFn: () => tasksApi.get(peek),
    retry: false,
    select: (r) => r.data as { id: string; key?: string },
  });
  const taskId = byKey ? data?.id : peek;
  // Esc closes it while its key is still being looked up, or names no task;
  // once the task is there, its body's own Esc does.
  useShortcut('close', () => onClose(), { priority: 10, enabled: !taskId });
  useEffect(() => {
    shownId.current = taskId ?? null;
    return () => {
      shownId.current = null;
    };
  }, [taskId, shownId]);

  useEffect(() => {
    if (data?.key) settle(data.key);
  }, [data?.key, settle]);

  useEffect(() => {
    returnTo.current = document.activeElement as HTMLElement | null;
    panel.current?.focus({ preventScroll: true });
    return () => {
      const back = returnTo.current;
      if (back && document.contains(back)) back.focus({ preventScroll: true });
    };
  }, []);

  return (
    <div
      ref={panel}
      tabIndex={-1}
      role="complementary"
      aria-label="Quick look"
      data-testid="quick-look"
      className="fixed inset-0 z-50 flex flex-col bg-background outline-none duration-200 animate-in fade-in-0 slide-in-from-bottom-4 md:bottom-0 md:left-auto md:right-0 md:top-16 md:z-40 md:w-[min(40rem,calc(100vw-4rem))] md:border-l md:border-border md:shadow-2xl md:slide-in-from-bottom-0 md:slide-in-from-right-8 xl:w-[44rem]"
    >
      {isError && byKey ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
          <p className="font-medium">There is no task {peek.toUpperCase()}.</p>
          <button type="button" onClick={onClose} className="text-sm text-primary hover:underline">
            Close
          </button>
        </div>
      ) : taskId ? (
        <TaskBody key={taskId} taskId={taskId} variant="peek" onClose={onClose} peekHref={(t) => href(t)} />
      ) : (
        <p className="flex flex-1 items-center justify-center text-sm text-muted-foreground">Opening {peek.toUpperCase()}…</p>
      )}
    </div>
  );
}

/** "Quick look" in a card's actions menu, beside Open. */
export function QuickLookMenuItem({ task }: { task: { id: string; key?: string } }) {
  const { href } = usePeek();
  return (
    <DropdownMenuItem asChild>
      <Link to={href(task)} state={{ peekOpened: true }}>
        Quick look
        <Kbd className="ml-auto">{shortcutText('task.peek')}</Kbd>
      </Link>
    </DropdownMenuItem>
  );
}
