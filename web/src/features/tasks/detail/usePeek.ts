import { useCallback } from 'react';
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom';

/** The search parameter that holds the task in the quick look: its key, PHO-13, or its id. */
export const PEEK_PARAM = 'peek';

interface PeekState {
  /** Set on the history entry the quick look's opening made, so closing can step back over it. */
  peekOpened?: boolean;
}

/** The address of the quick look of one task, keeping the board's own search (its tab, filters). */
export function peekSearch(params: URLSearchParams, task: { id: string; key?: string }): string {
  const next = new URLSearchParams(params);
  next.set(PEEK_PARAM, task.key || task.id);
  return `?${next.toString()}`;
}

/**
 * The quick look, kept in the address as ?peek=PHO-13 so it can be shared and
 * survives a reload, and so Back closes it on a phone. Opening adds a history
 * entry; closing steps back over that entry rather than adding another.
 */
export function usePeek() {
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const location = useLocation();
  const peek = params.get(PEEK_PARAM);
  const opened = (location.state as PeekState | null)?.peekOpened === true;

  const open = useCallback(
    (task: { id: string; key?: string }) => {
      const next = new URLSearchParams(params);
      next.set(PEEK_PARAM, task.key || task.id);
      // Moving from one quick look to another replaces it: Back still closes it.
      setParams(next, { replace: !!peek, state: { peekOpened: peek ? opened : true } satisfies PeekState });
    },
    [params, setParams, peek, opened]
  );

  const close = useCallback(() => {
    if (opened) {
      navigate(-1);
      return;
    }
    const next = new URLSearchParams(params);
    next.delete(PEEK_PARAM);
    setParams(next, { replace: true });
  }, [opened, navigate, params, setParams]);

  /** Puts the key in place of an id once it is known, so the address reads PHO-13. */
  const settle = useCallback(
    (key: string) => {
      if (!peek || peek === key) return;
      const next = new URLSearchParams(params);
      next.set(PEEK_PARAM, key);
      setParams(next, { replace: true, state: location.state });
    },
    [peek, params, setParams, location.state]
  );

  const href = useCallback((task: { id: string; key?: string }) => peekSearch(params, task), [params]);

  return { peek, open, close, settle, href };
}
