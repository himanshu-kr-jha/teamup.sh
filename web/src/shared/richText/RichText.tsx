import { Fragment, useMemo, type ReactNode } from 'react';
import { cn } from '@/shared/utils/cn';
import { TextLink } from '@/shared/components/LinkedText';
import { hasFormatting, hiddenHost, listTree, parseBlocks, runsText, type Block, type Flavor, type Inline, type ListGroup } from './format';

/**
 * Text shown with its formatting: bold, italic, struck, code, lists, quotes
 * and links, and in Markdown headings, tables, rules and task boxes. Never
 * HTML: everything is drawn as text. renderText draws the plain runs, for
 * example with the people it mentions.
 */
export function RichText({
  text,
  flavor = 'chat',
  onPrimary = false,
  renderText = (t) => t,
  className,
  'data-testid': testId,
}: {
  text: string;
  /** 'chat' for messages, where *this* is bold; 'markdown' for longer writing, where it is italic. */
  flavor?: Flavor;
  /** On a primary-coloured background, such as your own chat message. */
  onPrimary?: boolean;
  renderText?: (text: string) => ReactNode;
  className?: string;
  'data-testid'?: string;
}) {
  const blocks = useMemo(() => parseBlocks(text, flavor), [text, flavor]);
  const tint = onPrimary ? 'bg-primary-foreground/15' : 'bg-foreground/[0.07]';
  const rule = onPrimary ? 'border-primary-foreground/50' : 'border-foreground/25';

  // Inside a link the words are the link's alone: an @ in an address, as in
  // medium.com/@name, is not somebody mentioned.
  const inline = (runs: Inline[], inLink = false): ReactNode =>
    runs.map((r, i) => {
      switch (r.t) {
        case 'text':
          return <Fragment key={i}>{inLink ? r.text : renderText(r.text)}</Fragment>;
        case 'code':
          return (
            <code key={i} className={cn('rounded px-1 py-px font-mono text-[0.88em]', tint)}>
              {r.text}
            </code>
          );
        case 'bold':
          return <strong key={i} className="font-semibold">{inline(r.children, inLink)}</strong>;
        case 'italic':
          return <em key={i}>{inline(r.children, inLink)}</em>;
        case 'strike':
          return <s key={i}>{inline(r.children, inLink)}</s>;
        case 'link': {
          const real = hiddenHost(runsText(r.children), r.href);
          return (
            <Fragment key={i}>
              <TextLink href={r.href} onPrimary={onPrimary}>
                {inline(r.children, true)}
              </TextLink>
              {real && <span className="opacity-75"> ({real})</span>}
            </Fragment>
          );
        }
      }
    });

  const block = (b: Block, i: number): ReactNode => {
    switch (b.t) {
      case 'para':
        return (
          <p key={i}>
            {b.lines.map((line, j) => (
              <Fragment key={j}>
                {j > 0 && <br />}
                {inline(line)}
              </Fragment>
            ))}
          </p>
        );
      case 'code':
        return (
          <pre key={i} className={cn('overflow-x-auto whitespace-pre rounded-md px-2.5 py-1.5 font-mono text-[0.85em] leading-snug', tint)}>
            <code>{b.text}</code>
          </pre>
        );
      case 'quote':
        return (
          <blockquote key={i} className={cn('space-y-1 border-l-2 pl-2.5 opacity-90', rule)}>
            {b.blocks.map(block)}
          </blockquote>
        );
      case 'list':
        return <Fragment key={i}>{listTree(b.items, b.ordered).map((g, k) => list(g, k, 0))}</Fragment>;
      case 'heading': {
        const H = `h${Math.min(6, b.level + 1)}` as 'h2';
        return (
          <H key={i} className={cn('font-semibold leading-snug', b.level === 1 ? 'text-[1.15em]' : b.level === 2 ? 'text-[1.07em]' : 'text-[1em]', i > 0 && 'pt-1')}>
            {inline(b.content)}
          </H>
        );
      }
      case 'rule':
        return <hr key={i} className={cn('!my-3 border-t', rule)} />;
      case 'table':
        return (
          <div key={i} className="overflow-x-auto">
            <table className="border-collapse text-[0.95em]">
              <thead>
                <tr>
                  {b.head.map((c, k) => (
                    <th key={k} className={cn('border px-2 py-1 text-left font-semibold', rule, tint)} style={b.align[k] ? { textAlign: b.align[k]! } : undefined}>
                      {inline(c)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {b.rows.map((r, j) => (
                  <tr key={j}>
                    {r.map((c, k) => (
                      <td key={k} className={cn('border px-2 py-1 align-top', rule)} style={b.align[k] ? { textAlign: b.align[k]! } : undefined}>
                        {inline(c)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        );
    }
  };

  const list = (g: ListGroup, key: number, depth: number): ReactNode => {
    const List = g.ordered ? 'ol' : 'ul';
    return (
      <List
        key={key}
        start={g.ordered && g.start !== 1 ? g.start : undefined}
        className={cn('space-y-0.5 pl-5', g.ordered ? 'list-decimal' : depth % 2 === 1 ? 'list-[circle]' : 'list-disc', depth > 0 && 'mt-0.5')}
      >
        {g.nodes.map((n, j) => (
          <li key={j} className={cn('pl-0.5', n.item.checked !== undefined && 'list-none')}>
            {n.item.checked !== undefined && (
              <input
                type="checkbox"
                checked={n.item.checked}
                disabled
                readOnly
                aria-label={n.item.checked ? 'Done' : 'Not done'}
                className="-ml-5 mr-1.5 h-3.5 w-3.5 translate-y-[0.1em] accent-primary"
              />
            )}
            {inline(n.item.content)}
            {n.item.more?.map((l, k) => (
              <Fragment key={k}>
                <br />
                {inline(l)}
              </Fragment>
            ))}
            {n.groups.map((sg, k) => list(sg, k, depth + 1))}
          </li>
        ))}
      </List>
    );
  };

  return (
    <div className={cn('space-y-1.5 whitespace-pre-wrap break-anywhere', className)} data-testid={testId}>
      {blocks.map(block)}
    </div>
  );
}


/** Said under a box where Markdown can be written. */
export const MARKDOWN_HINT = 'Markdown works here: **bold**, *italic*, `code`, - lists, # headings, [links](https://…).';

/** How Markdown being written will look, under the box it is written in. Nothing while it has no formatting. */
export function MarkdownPreview({ text, className }: { text: string; className?: string }) {
  if (!hasFormatting(text)) return null;
  return (
    <section aria-label="Preview" data-testid="markdown-preview" className={cn('rounded-md border border-dashed border-border px-3 py-2', className)}>
      <h3 className="mb-1 text-xs font-medium text-muted-foreground">Preview</h3>
      <RichText text={text} flavor="markdown" className="text-sm leading-relaxed" />
    </section>
  );
}
