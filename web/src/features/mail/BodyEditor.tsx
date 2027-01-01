import { forwardRef, useImperativeHandle, useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent, type ReactNode, type RefObject } from 'react';
import { LetterB, Italic, LinkHorizontal, List, ListOrdered, Quote } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { escapeHtml, linkTarget, sanitizeHtml } from './sanitize';

export interface BodyEditorHandle {
  focus: () => void;
  /** Where the caret was when the editor lost it, so a toolbar button works on it. */
  command: (name: 'bold' | 'italic' | 'ul' | 'ol' | 'quote') => void;
  link: (url: string, range: Range | null) => void;
}

/**
 * The body of a message: a small editor that does bold, italic, lists, links
 * and quotes, and keeps only those of whatever is pasted into it. Its HTML is
 * the message's; it is set once and the editor is the truth after that.
 */
export const BodyEditor = forwardRef<BodyEditorHandle, { initial: string; onHtml: (html: string) => void; onSend: () => void; onBlur?: () => void; autoFocus?: boolean; className?: string }>(
  function BodyEditor({ initial, onHtml, onSend, onBlur, autoFocus, className }, handle) {
    const el = useRef<HTMLDivElement>(null);
    const pristine = useRef(true);

    useLayoutEffect(() => {
      if (el.current) el.current.innerHTML = initial || '<div><br></div>';
      if (autoFocus && el.current) {
        el.current.focus();
        // A reply starts above its quote; a new message at its start.
        const sel = window.getSelection();
        const range = document.createRange();
        range.setStart(el.current.firstElementChild ?? el.current, 0);
        range.collapse(true);
        sel?.removeAllRanges();
        sel?.addRange(range);
      }
      // The initial HTML is read once: after that the editor holds the text.
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    const changed = () => {
      pristine.current = false;
      if (el.current) onHtml(el.current.innerHTML);
    };

    useImperativeHandle(handle, () => ({
      focus: () => el.current?.focus(),
      command: (name) => {
        el.current?.focus();
        switch (name) {
          case 'bold':
            document.execCommand('bold');
            break;
          case 'italic':
            document.execCommand('italic');
            break;
          case 'ul':
            document.execCommand('insertUnorderedList');
            break;
          case 'ol':
            document.execCommand('insertOrderedList');
            break;
          case 'quote':
            document.execCommand('formatBlock', false, 'blockquote');
            break;
        }
        changed();
      },
      link: (url, range) => {
        el.current?.focus();
        const sel = window.getSelection();
        if (range) {
          sel?.removeAllRanges();
          sel?.addRange(range);
        }
        if (!sel || sel.isCollapsed) document.execCommand('insertHTML', false, `<a href="${escapeHtml(url)}">${escapeHtml(url.replace(/^mailto:/, ''))}</a>`);
        else document.execCommand('createLink', false, url);
        changed();
      },
    }));

    const paste = (e: ClipboardEvent<HTMLDivElement>) => {
      const html = e.clipboardData.getData('text/html');
      if (!html) return; // plain text pastes as it is
      e.preventDefault();
      document.execCommand('insertHTML', false, sanitizeHtml(html));
      changed();
    };

    const key = (e: KeyboardEvent<HTMLDivElement>) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        onSend();
      }
    };

    return (
      <div
        ref={el}
        role="textbox"
        aria-multiline="true"
        aria-label="Message"
        contentEditable
        suppressContentEditableWarning
        spellCheck
        // Until the person has typed, the first click or Tab into the body lands in its
        // first empty line, above the signature, before anything can be typed.
        onMouseDown={(e) => {
          if (!pristine.current || !el.current || document.activeElement === el.current) return;
          e.preventDefault();
          el.current.focus();
        }}
        onFocus={() => {
          if (!pristine.current || !el.current) return;
          pristine.current = false;
          const range = document.createRange();
          range.setStart(el.current.firstElementChild ?? el.current, 0);
          range.collapse(true);
          const sel = window.getSelection();
          sel?.removeAllRanges();
          sel?.addRange(range);
        }}
        onInput={changed}
        onBlur={onBlur}
        onPaste={paste}
        onKeyDown={key}
        // Dropping rich text is pasting it; dropping a file is not the editor's.
        onDrop={(e) => {
          const html = e.dataTransfer.getData('text/html');
          if (!html) return;
          e.preventDefault();
          document.execCommand('insertHTML', false, sanitizeHtml(html));
          changed();
        }}
        className={cn(
          'min-h-[8rem] break-words px-3 pb-3 pt-2 text-sm leading-6 outline-none [overflow-wrap:anywhere]',
          '[&_a]:text-primary [&_a]:underline [&_blockquote]:my-1 [&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-3 [&_blockquote]:text-muted-foreground',
          '[&_ol]:list-decimal [&_ol]:pl-6 [&_ul]:list-disc [&_ul]:pl-6',
          className
        )}
      />
    );
  }
);

function Tool({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      // Pressing a tool must not take the caret out of the text it acts on.
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground lg:h-8 lg:w-8"
    >
      {children}
    </button>
  );
}

/** LetterB, italic, the two lists, a link and a quote, for the editor above or below it. */
export function FormatBar({ editor, className }: { editor: RefObject<BodyEditorHandle>; className?: string }) {
  const [linking, setLinking] = useState(false);
  const [url, setUrl] = useState('');
  const saved = useRef<Range | null>(null);

  const openLink = () => {
    const sel = window.getSelection();
    saved.current = sel && sel.rangeCount > 0 ? sel.getRangeAt(0).cloneRange() : null;
    setUrl('');
    setLinking(true);
  };
  const addLink = () => {
    const target = linkTarget(url);
    if (!target) return;
    editor.current?.link(target, saved.current);
    setLinking(false);
  };

  if (linking) {
    return (
      <form
        className={cn('flex min-w-0 items-center gap-2', className)}
        onSubmit={(e) => {
          e.preventDefault();
          addLink();
        }}
      >
        <input
          type="text"
          aria-label="Link address"
          placeholder="Paste or type a link"
          autoFocus
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Escape') {
              e.stopPropagation();
              setLinking(false);
            }
          }}
          className="h-8 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring"
        />
        <Button type="submit" size="sm" className="h-8" disabled={!linkTarget(url)}>
          Add link
        </Button>
        <Button type="button" size="sm" variant="ghost" className="h-8" onClick={() => setLinking(false)}>
          Cancel
        </Button>
      </form>
    );
  }
  return (
    <div role="toolbar" aria-label="Formatting" className={cn('flex items-center gap-0.5', className)}>
      <Tool label="LetterB" onClick={() => editor.current?.command('bold')}>
        <LetterB className="h-4 w-4" aria-hidden="true" />
      </Tool>
      <Tool label="Italic" onClick={() => editor.current?.command('italic')}>
        <Italic className="h-4 w-4" aria-hidden="true" />
      </Tool>
      <Tool label="Bulleted list" onClick={() => editor.current?.command('ul')}>
        <List className="h-4 w-4" aria-hidden="true" />
      </Tool>
      <Tool label="Numbered list" onClick={() => editor.current?.command('ol')}>
        <ListOrdered className="h-4 w-4" aria-hidden="true" />
      </Tool>
      <Tool label="Add a link" onClick={openLink}>
        <LinkHorizontal className="h-4 w-4" aria-hidden="true" />
      </Tool>
      <Tool label="Quote" onClick={() => editor.current?.command('quote')}>
        <Quote className="h-4 w-4" aria-hidden="true" />
      </Tool>
    </div>
  );
}
