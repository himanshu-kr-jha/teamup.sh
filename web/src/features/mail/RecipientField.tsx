import { useEffect, useId, useRef, useState, type ClipboardEvent, type KeyboardEvent, type ReactNode } from 'react';
import { X } from 'lucide-react';
import { cn } from '@/shared/utils/cn';
import { addRecipients, chipLabel, looksFinished, parseTyped, type Recipient } from './compose';
import { composeApi, type Contact } from './composeApi';

/** How long typing rests before the suggestions follow it. */
const SUGGEST_PAUSE_MS = 150;

/**
 * One of To, Cc and Bcc: the people already chosen as chips, and a box to
 * type the next one into. Members are suggested by name; an address typed in
 * full stays as it was typed, and the server says whether it is a complete one.
 */
export function RecipientField({
  label,
  value,
  onChange,
  autoFocus,
  trailing,
}: {
  label: 'To' | 'Cc' | 'Bcc';
  value: Recipient[];
  onChange: (next: Recipient[]) => void;
  autoFocus?: boolean;
  /** Something at the row's right end, such as the Cc/Bcc button. */
  trailing?: ReactNode;
}) {
  const [text, setText] = useState('');
  const [found, setFound] = useState<Contact[]>([]);
  const [active, setActive] = useState(-1);
  const [focused, setFocused] = useState(false);
  const listId = useId();
  const input = useRef<HTMLInputElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  const asked = useRef<AbortController>();

  // Suggestions follow what is typed, a moment after the typing rests.
  useEffect(() => {
    clearTimeout(timer.current);
    asked.current?.abort();
    const q = text.trim();
    if (!q || q.includes('<')) {
      setFound([]);
      setActive(-1);
      return;
    }
    timer.current = setTimeout(() => {
      const ctl = new AbortController();
      asked.current = ctl;
      composeApi
        .contacts(q, ctl.signal)
        .then((list) => {
          if (ctl.signal.aborted) return;
          const fresh = list.filter((c) => !value.some((v) => v.address.toLowerCase() === c.address.toLowerCase())).slice(0, 8);
          setFound(fresh);
          // The first suggestion is the one Enter takes, unless a whole address is being typed.
          setActive(q.includes('@') ? -1 : fresh.length > 0 ? 0 : -1);
        })
        .catch(() => undefined);
    }, SUGGEST_PAUSE_MS);
    return () => {
      clearTimeout(timer.current);
    };
    // The chosen list only filters what is shown; it does not ask again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text]);
  useEffect(
    () => () => {
      asked.current?.abort();
    },
    []
  );

  const add = (people: Recipient[]) => {
    if (people.length === 0) return;
    onChange(addRecipients(value, people));
    setText('');
    setFound([]);
    setActive(-1);
  };
  const commitTyped = () => {
    if (!text.trim()) return;
    // An address typed in full that is a known person keeps their name.
    add(
      parseTyped(text).map((r) => {
        const known = found.find((c) => c.address.toLowerCase() === r.address.toLowerCase());
        return known
          ? {
              address: r.address,
              name: r.name ?? known.name,
              member: known.member,
            }
          : r;
      })
    );
  };
  const pick = (c: Contact) => add([{ address: c.address, name: c.name, member: c.member }]);

  const key = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter' || e.key === ',' || e.key === ';') {
      if (!text.trim()) {
        // Enter in an empty box is the form's: it must not submit anything here.
        if (e.key === 'Enter') e.preventDefault();
        return;
      }
      e.preventDefault();
      if (e.key === 'Enter' && active >= 0 && found[active]) pick(found[active]);
      else commitTyped();
    } else if (e.key === ' ' && looksFinished(text)) {
      e.preventDefault();
      commitTyped();
    } else if (e.key === 'ArrowDown' && found.length > 0) {
      e.preventDefault();
      setActive((a) => (a + 1) % found.length);
    } else if (e.key === 'ArrowUp' && found.length > 0) {
      e.preventDefault();
      setActive((a) => (a <= 0 ? found.length - 1 : a - 1));
    } else if (e.key === 'Escape' && found.length > 0) {
      e.stopPropagation();
      setFound([]);
    } else if (e.key === 'Backspace' && !text && value.length > 0) {
      onChange(value.slice(0, -1));
    }
  };

  const paste = (e: ClipboardEvent<HTMLInputElement>) => {
    const pasted = e.clipboardData.getData('text');
    if (/[,;\n\s<]/.test(pasted.trim())) {
      e.preventDefault();
      add(parseTyped(pasted));
    }
  };

  const open = focused && found.length > 0;
  return (
    <div className="relative flex min-h-10 items-start gap-2 border-b border-border px-3 py-1.5" onClick={() => input.current?.focus()}>
      <span className="w-8 shrink-0 pt-1.5 text-sm text-muted-foreground" aria-hidden="true">
        {label}
      </span>
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5 gap-y-1">
        {value.map((r) => (
          <span
            key={r.address.toLowerCase()}
            data-testid="recipient"
            data-address={r.address}
            title={r.address}
            className={cn(
              'inline-flex min-h-7 max-w-[calc(100%-1.75rem)] items-center gap-1 rounded-full border border-border bg-muted py-0.5 pl-2 pr-0.5 text-sm',
              r.member && 'border-primary/30 bg-primary/10'
            )}
          >
            <span className="min-w-0 truncate">{chipLabel(r)}</span>
            <button
              type="button"
              aria-label={`Remove ${chipLabel(r)} from ${label}`}
              className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-background hover:text-foreground"
              onClick={(e) => {
                e.stopPropagation();
                onChange(value.filter((x) => x.address !== r.address));
                input.current?.focus();
              }}
            >
              <X className="h-3 w-3" aria-hidden="true" />
            </button>
          </span>
        ))}
        <input
          ref={input}
          type="text"
          aria-label={label}
          role="combobox"
          aria-autocomplete="list"
          aria-haspopup="listbox"
          aria-expanded={open}
          aria-controls={listId}
          aria-activedescendant={open && active >= 0 ? `${listId}-${active}` : undefined}
          autoComplete="off"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          inputMode="email"
          enterKeyHint="done"
          autoFocus={autoFocus}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={key}
          onPaste={paste}
          onFocus={() => setFocused(true)}
          onBlur={() => {
            setFocused(false);
            commitTyped();
          }}
          className="h-6 min-w-[1rem] flex-1 basis-0 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
        />
      </div>
      {trailing}
      {/* Always there for aria-controls to point at; shown only while there is something to choose. */}
      <ul
        id={listId}
        role="listbox"
        aria-label={`${label} suggestions`}
        hidden={!open}
        className="absolute left-3 right-3 top-full z-50 mt-0.5 max-h-60 overflow-y-auto rounded-md border border-border bg-popover py-1 text-popover-foreground shadow-lg"
      >
        {found.map((c, i) => (
          <li
            key={c.address}
            id={`${listId}-${i}`}
            role="option"
            aria-selected={i === active}
            // Pressing must not blur the box before the choice is taken.
            onMouseDown={(e) => {
              e.preventDefault();
              pick(c);
            }}
            className={cn('flex min-w-0 cursor-pointer items-baseline gap-2 px-3 py-2 text-sm', i === active && 'bg-accent')}
          >
            <span className="min-w-0 truncate font-medium">{c.name?.trim() || c.address}</span>
            {c.name?.trim() && <span className="min-w-0 truncate text-xs text-muted-foreground">{c.address}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}
