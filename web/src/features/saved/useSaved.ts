import { useCallback, useMemo } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useToast } from '@teamup/ui/use-toast';
import { pinsApi, savedApi, type PinKind, type PinnedItem, type SavedItem, type SavedKind } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { savedKey } from './saved';

export const SAVED_KEY = ['saved'] as const;
export const PINS_KEY = ['pins'] as const;

/** Everything the person saved for later, newest first. */
export function useSavedItems(enabled = true) {
  return useQuery({ queryKey: SAVED_KEY, queryFn: savedApi.list, enabled, staleTime: 30_000 });
}

/** The person's pinned things, in their order. */
export function usePins(enabled = true) {
  return useQuery({ queryKey: PINS_KEY, queryFn: pinsApi.list, enabled, staleTime: 30_000 });
}

/**
 * Whether one thing is saved, and a toggle for it: saved, it is taken off the
 * list; not saved, it goes on, with a toast either way.
 */
export function useSaveToggle(given: { kind: SavedKind; itemId: string; place?: string; label?: string } | null) {
  // Callers pass a fresh object each render; only what it says matters.
  const at = given ? JSON.stringify([given.kind, given.itemId, given.place ?? '', given.label ?? '']) : '';
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const target = useMemo(() => given, [at]);
  const queryClient = useQueryClient();
  const toast = useToast();
  const saved = useSavedItems(target !== null);
  const entry: SavedItem | undefined = useMemo(() => {
    if (!target) return undefined;
    const key = savedKey(target.kind, target.itemId);
    return saved.data?.find((s) => savedKey(s.kind, s.itemId) === key);
  }, [saved.data, target]);

  const toggle = useCallback(async () => {
    if (!target) return;
    try {
      if (entry) {
        await savedApi.remove(entry.id);
        queryClient.setQueryData<SavedItem[]>(SAVED_KEY, (old) => old?.filter((s) => s.id !== entry.id));
        toast.success('Removed from Saved.');
      } else {
        const made = await savedApi.save(target);
        queryClient.setQueryData<SavedItem[]>(SAVED_KEY, (old) => [made, ...(old ?? []).filter((s) => s.id !== made.id)]);
        toast.success('Saved for later. Find it under Saved in Activity.');
      }
    } catch (err) {
      toast.error(apiErrorMessage(err, entry ? 'Could not remove that from Saved.' : 'Could not save that for later.'));
    } finally {
      void queryClient.invalidateQueries({ queryKey: SAVED_KEY });
    }
  }, [entry, target, queryClient, toast]);

  return { saved: !!entry, entry, toggle };
}

/** Whether one thing is pinned, and a toggle for it. */
export function usePinToggle(kind: PinKind, itemId: string | undefined) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const pins = usePins(!!itemId);
  const pin: PinnedItem | undefined = pins.data?.find((p) => p.kind === kind && p.itemId === itemId);
  const toggle = useCallback(async () => {
    if (!itemId) return;
    try {
      if (pin) {
        await pinsApi.unpin(pin.id);
        queryClient.setQueryData<PinnedItem[]>(PINS_KEY, (old) => old?.filter((p) => p.id !== pin.id));
      } else {
        const made = await pinsApi.pin(kind, itemId);
        queryClient.setQueryData<PinnedItem[]>(PINS_KEY, (old) => [...(old ?? []).filter((p) => p.id !== made.id), made]);
      }
    } catch (err) {
      toast.error(apiErrorMessage(err, pin ? 'Could not unpin that.' : 'Could not pin that.'));
    } finally {
      void queryClient.invalidateQueries({ queryKey: PINS_KEY });
    }
  }, [kind, itemId, pin, queryClient, toast]);
  return { pinned: !!pin, toggle };
}

/**
 * Saves one thing for later, where a menu offers only that: saving again what
 * is already saved keeps the one entry, so it needs no state of its own.
 */
export function useSaveForLater() {
  const queryClient = useQueryClient();
  const toast = useToast();
  return useCallback(
    async (target: { kind: SavedKind; itemId: string; place?: string; label?: string }) => {
      try {
        const made = await savedApi.save(target);
        queryClient.setQueryData<SavedItem[]>(SAVED_KEY, (old) => [made, ...(old ?? []).filter((s) => s.id !== made.id)]);
        toast.success('Saved for later. Find it under Saved in Activity.');
      } catch (err) {
        toast.error(apiErrorMessage(err, 'Could not save that for later.'));
      } finally {
        void queryClient.invalidateQueries({ queryKey: SAVED_KEY });
      }
    },
    [queryClient, toast]
  );
}
