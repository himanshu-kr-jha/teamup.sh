import { Button, IconButton } from '@teamup/ui/button';
import { useMemo, useState } from 'react';
import { ChevronDown, ChevronUp, Pencil } from 'lucide-react';
import { RichText, MarkdownPreview, MARKDOWN_HINT } from '@/shared/richText/RichText';
import { Textarea } from '@teamup/ui/textarea';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { foldDescription } from './descriptionFold';
import { AddLink } from './parts';

/**
 * A task's description in Markdown, folded after its first lines when it is
 * long, with the count of what is folded. Edited in place, with a preview of
 * how it will look under the box.
 */
export function Description({
  text,
  editing,
  focus = false,
  mayChange,
  onEdit,
  onDone,
}: {
  text: string;
  editing: boolean;
  /** Take the focus when editing starts: E edits the description, Edit the title. */
  focus?: boolean;
  mayChange: boolean;
  onEdit: () => void;
  /** The text as written, and whether focus left the task's fields altogether. */
  onDone: (value: string, leaving: boolean) => void;
}) {
  const [open, setOpen] = useState(false);
  const fold = useMemo(() => foldDescription(text), [text]);

  if (editing) return <DescriptionEditor initial={text} focus={focus} onDone={onDone} />;
  if (!text.trim()) {
    return mayChange ? (
      <AddLink onClick={onEdit} {...shortcutHint('task.edit', 'Add a description')}>
        Add a description
      </AddLink>
    ) : (
      <p className="text-sm text-muted-foreground">No description</p>
    );
  }
  const folded = fold.folded && !open;
  return (
    <section aria-label="Description" className="group/description relative">
      {mayChange && (
        <IconButton
          size="sm"
          onClick={onEdit}
          label="Edit the description"
          {...shortcutHint('task.edit', 'Edit the description')}
          className="absolute -right-1 -top-1 z-10 size-7 text-muted-foreground opacity-0 transition-opacity hover:text-foreground focus-visible:opacity-100 group-hover/description:opacity-100 [@media(hover:none)]:opacity-100 [&_svg]:size-3.5"
        >
          <Pencil aria-hidden="true" />
        </IconButton>
      )}
      <div className="relative">
        <RichText
          text={folded ? fold.shown : text}
          flavor="markdown"
          className="pr-6 text-sm leading-relaxed"
          data-testid="task-description"
        />
        {folded && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-12 bg-gradient-to-t from-background to-transparent" aria-hidden="true" />
        )}
      </div>
      {fold.folded && (
        <Button
          variant="ghost"
          size="sm"
          onClick={() => setOpen((o) => !o)}
          aria-expanded={open}
          className="-ml-2 mt-1 h-7 gap-1 px-2 text-xs text-muted-foreground hover:text-foreground [&_svg]:size-3.5"
        >
          {open ? <ChevronUp className="h-3.5 w-3.5" aria-hidden="true" /> : <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />}
          {open ? 'Show less' : `Show more (${fold.hiddenLines} ${fold.hiddenLines === 1 ? 'line' : 'lines'})`}
        </Button>
      )}
    </section>
  );
}

/** Whether focus is going to another of the task's fields being edited, so editing goes on. */
export function stillEditing(next: EventTarget | null): boolean {
  return next instanceof HTMLElement && !!next.closest('[data-task-edit]');
}

/** A task's description being written: its Markdown as written, and below it how it will look. */
function DescriptionEditor({
  initial,
  focus,
  onDone,
}: {
  initial: string;
  focus: boolean;
  onDone: (value: string, leaving: boolean) => void;
}) {
  const [value, setValue] = useState(initial);
  return (
    <div className="space-y-2">
      <Textarea
        data-task-edit="description"
        aria-label="Description"
        aria-describedby="task-description-hint"
        value={value}
        autoFocus={focus}
        rows={Math.min(18, Math.max(6, value.split('\n').length + 1))}
        onChange={(e) => setValue(e.target.value)}
        onBlur={(e) => onDone(value, !stillEditing(e.relatedTarget))}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault();
            e.currentTarget.blur();
          }
        }}
      />
      <p id="task-description-hint" className="text-xs text-muted-foreground">
        {MARKDOWN_HINT}
      </p>
      <MarkdownPreview text={value} />
    </div>
  );
}
