import { useCallback, useEffect, useRef, useState, type DragEvent } from 'react';
import { carriesFiles, checkDropped, type DropMessage, type DropRules } from './fileDrop';
import { filesFrom } from './pasted';

export interface FileDropOptions extends DropRules {
  /** The files kept from a drop; never called with none. */
  onFiles: (files: File[]) => void;
  /** Off while the place cannot take a file, such as with nothing open; a drop is then refused. On by default. */
  enabled?: boolean;
}

export interface FileDrop {
  /** Files are being dragged over the place: show where to let go. */
  dragging: boolean;
  /** What the last drop left out, or what it used; null when there is nothing to say. */
  message: DropMessage | null;
  clearMessage: () => void;
  /** Spread on the element that takes the drop. */
  zoneProps: {
    onDragEnter: (e: DragEvent) => void;
    onDragOver: (e: DragEvent) => void;
    onDragLeave: (e: DragEvent) => void;
    onDrop: (e: DragEvent) => void;
  };
}

/**
 * Makes an element take files dragged in from a folder, as its paperclip or
 * picker would. The drag is counted in and out of each element inside the
 * zone, since each says it is left as the pointer moves onto the next, so
 * `dragging` holds steady over the whole zone and ends when the pointer leaves
 * it, the drag is let go, or it is let go somewhere else.
 */
export function useFileDrop({ onFiles, enabled = true, accept, maxBytes, multiple, what }: FileDropOptions): FileDrop {
  const [depth, setDepth] = useState(0);
  const [message, setMessage] = useState<DropMessage | null>(null);
  // The latest, so a zone's handlers need not be rebuilt for each render's onFiles.
  const latest = useRef({ onFiles, enabled, rules: { accept, maxBytes, multiple, what } });
  useEffect(() => {
    latest.current = { onFiles, enabled, rules: { accept, maxBytes, multiple, what } };
  });

  const dragging = enabled && depth > 0;

  // A drag let go outside the zone, or one that stops taking files part way, leaves nothing showing.
  useEffect(() => {
    if (!dragging) return;
    const reset = () => setDepth(0);
    window.addEventListener('drop', reset);
    window.addEventListener('dragend', reset);
    return () => {
      window.removeEventListener('drop', reset);
      window.removeEventListener('dragend', reset);
    };
  }, [dragging]);

  const onDragEnter = useCallback((e: DragEvent) => {
    if (!latest.current.enabled || !carriesFiles(e.dataTransfer)) return;
    e.preventDefault();
    // A new drag puts away what the last drop said.
    setMessage(null);
    setDepth((n) => n + 1);
  }, []);

  const onDragOver = useCallback((e: DragEvent) => {
    if (!latest.current.enabled || !carriesFiles(e.dataTransfer)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  }, []);

  // Counted out even while the place is off, so a drag that began before it was turned off still ends.
  const onDragLeave = useCallback((e: DragEvent) => {
    if (!carriesFiles(e.dataTransfer)) return;
    setDepth((n) => Math.max(0, n - 1));
  }, []);

  const onDrop = useCallback((e: DragEvent) => {
    setDepth(0);
    // A zone inside this one has taken it already.
    if (e.defaultPrevented || !latest.current.enabled) return;
    const dropped = filesFrom(e.dataTransfer);
    if (dropped.length === 0) return;
    e.preventDefault();
    const { files, message: said } = checkDropped(dropped, latest.current.rules);
    setMessage(said);
    if (files.length > 0) latest.current.onFiles(files);
  }, []);

  const clearMessage = useCallback(() => setMessage(null), []);

  return { dragging, message, clearMessage, zoneProps: { onDragEnter, onDragOver, onDragLeave, onDrop } };
}
