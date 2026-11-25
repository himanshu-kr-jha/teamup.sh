import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import { useAuth } from '@/features/auth/AuthProvider';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { cn } from '@/shared/utils/cn';
import { insertion, suggest } from './engine';
import { useLearned, useSuggestionsOn } from './store';

/**
 * Three words offered while a message is typed on a computer, as a phone's
 * keyboard does. Tab takes the marked one, Down marks the next, Esc puts them
 * away until the next word, and Enter still sends. Phones have their own.
 *
 * Give the box onType from its onChange, onMove from onSelect, close from
 * onBlur, and let onKey see each key first.
 */
export function useWordSuggestions(
  ref: RefObject<HTMLTextAreaElement>,
  value: string,
  setValue: (text: string) => void,
  { paused = false }: { paused?: boolean } = {}
) {
  const { user } = useAuth();
  const on = useSuggestionsOn();
  const known = useLearned(user?.id);
  const keyboard = useMediaQuery('(pointer: fine)');
  /** Where typing left the caret; null when they are only moving around. */
  const [caret, setCaret] = useState<number | null>(null);
  const [active, setActive] = useState(0);
  /** The start of the word they put the suggestions away at. */
  const [dismissed, setDismissed] = useState<number | null>(null);
  /** Just after the space a suggestion added, where a full stop takes its place. */
  const addedSpace = useRef<number | null>(null);

  const found = useMemo(
    () => (on && keyboard && caret !== null && caret <= value.length ? suggest(value, caret, known, Date.now()) : null),
    [on, keyboard, caret, value, known]
  );
  const words = found && !paused && found.from !== dismissed ? found.words : [];
  const marked = Math.min(active, Math.max(words.length - 1, 0));

  const close = () => setCaret(null);

  // Sent, or emptied: the next message starts afresh.
  useEffect(() => {
    if (value !== '') return;
    setCaret(null);
    setDismissed(null);
  }, [value]);

  const onType = (start: number, end: number) => {
    setCaret(start === end ? start : null);
    setActive(0);
  };

  const onMove = (start: number, end: number) => {
    if (start !== caret || end !== caret) close();
  };

  const take = (word: string) => {
    const el = ref.current;
    if (!el || !found || caret === null) return;
    const inserted = insertion(word, value, caret);
    const after = found.from + inserted.length;
    el.focus();
    el.setSelectionRange(found.from, caret);
    addedSpace.current = inserted.endsWith(' ') ? after : null;
    // insertText keeps the browser's undo; where it is missing the text is set outright.
    const text = value.slice(0, found.from) + inserted + value.slice(caret);
    const typed = typeof document.execCommand === 'function' && document.execCommand('insertText', false, inserted);
    if (!typed || el.value !== text) {
      setValue(text);
      setCaret(after);
      requestAnimationFrame(() => el.setSelectionRange(after, after));
    }
  };

  /** True if the key was for the suggestions, and is dealt with. */
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>): boolean => {
    const el = e.currentTarget;
    if (e.nativeEvent.isComposing || e.ctrlKey || e.metaKey || e.altKey) return false;
    if (/^[.,!?;]$/.test(e.key) && addedSpace.current !== null) {
      const at = addedSpace.current;
      if (el.selectionStart === at && el.selectionEnd === at && el.value[at - 1] === ' ') el.setSelectionRange(at - 1, at);
    }
    if (e.key !== 'Shift') addedSpace.current = null;
    if (words.length === 0 || e.shiftKey) return false;
    if (e.key === 'Tab') {
      e.preventDefault();
      take(words[marked]);
      return true;
    }
    if (e.key === 'Escape') {
      // Puts the suggestions away, not the conversation.
      e.preventDefault();
      setDismissed(found!.from);
      return true;
    }
    // At the end of the text Down has nowhere to go; anywhere else it still moves.
    if (e.key === 'ArrowDown' && words.length > 1 && el.selectionStart === el.value.length) {
      e.preventDefault();
      setActive((marked + 1) % words.length);
      return true;
    }
    return false;
  };

  return { words, marked, take, onType, onMove, onKey, close };
}

/** The words offered, on the line between the conversation and the box, so nothing moves as they come and go. */
export function WordChips({
  words,
  marked,
  onTake,
  className,
}: {
  words: string[];
  marked: number;
  onTake: (word: string) => void;
  className?: string;
}) {
  if (words.length === 0) return null;
  return (
    <div
      role="group"
      aria-label="Word suggestions"
      data-testid="word-suggestions"
      className={cn('absolute top-0 z-10 flex max-w-full -translate-y-[18px] gap-1.5', className)}
    >
      {words.map((word, i) => (
        <button
          key={word}
          type="button"
          // Not a stop for Tab, which takes the marked word.
          tabIndex={-1}
          title={i === marked ? 'Press Tab to use this word' : undefined}
          // Before the box loses focus, so the caret stays where the word goes.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => onTake(word)}
          className={cn(
            'flex h-[26px] min-w-0 items-center gap-1.5 rounded-full border bg-popover px-2.5 text-xs text-popover-foreground shadow-sm hover:bg-accent',
            i === marked ? 'border-primary/60' : 'border-border'
          )}
        >
          <span className="max-w-[10rem] truncate">{word}</span>
          {i === marked && (
            <kbd className="rounded bg-muted px-1 font-sans text-[10px] leading-4 text-muted-foreground" aria-hidden="true">
              Tab
            </kbd>
          )}
        </button>
      ))}
    </div>
  );
}
