import { splitLinks } from '@/shared/utils/links';

/**
 * Formatted text.
 *
 * Text is stored as it was written, with marks in it, and read in one of two
 * flavours.
 *
 * 'chat', for messages, reads the marks people already type in WhatsApp,
 * Slack and Telegram:
 *
 *   *bold*  _italic_  ~struck~  `code`  ```a block of code```
 *   - a list   1. a numbered list   > a quote
 *
 * **bold** and ~~struck~~, as Markdown writes them, are read too, and so is a
 * [named link](https://…). Because the marks are the ones other chat apps
 * use, the text itself is what goes out to them, and formatted text pasted in
 * from a document or a web page is turned into the same marks.
 *
 * 'markdown', for longer writing such as a task's description, which people
 * and agents write in Markdown: *italic* and _italic_, **bold** and __bold__,
 * ***both***, ~~struck~~, # headings, - * + bullets, numbered and nested
 * lists, - [ ] task boxes, > quotes, ``` code, tables, --- rules, links, and
 * \* for a mark meant as itself. No HTML is ever read: < and > are text.
 */

export type Flavor = 'chat' | 'markdown';

export type Inline =
  | { t: 'text'; text: string }
  | { t: 'code'; text: string }
  | { t: 'link'; href: string; children: Inline[] }
  | { t: 'bold' | 'italic' | 'strike'; children: Inline[] };

export type ListItem = {
  level: number;
  marker: string;
  content: Inline[];
  /** A bullet or a number. Absent means the list's own kind. */
  ordered?: boolean;
  /** A task box, - [ ] or - [x], ticked or not. */
  checked?: boolean;
  /** Lines written under the item, indented to it. */
  more?: Inline[][];
};

export type Align = 'left' | 'center' | 'right' | null;

export type Block =
  | { t: 'para'; lines: Inline[][] }
  | { t: 'list'; ordered: boolean; items: ListItem[] }
  | { t: 'quote'; blocks: Block[] }
  | { t: 'code'; text: string }
  | { t: 'heading'; level: number; content: Inline[] }
  | { t: 'rule' }
  | { t: 'table'; align: Align[]; head: Inline[][]; rows: Inline[][][] };

// ---------------------------------------------------------------------------
// Reading the marks

const FENCE = /^\s*```/;
const BULLET = /^(\s*)[-*•]\s+(.*)$/;
const MD_BULLET = /^(\s*)[-*+•]\s+(.*)$/;
const NUMBERED = /^(\s*)(\d{1,4})[.)]\s+(.*)$/;
const QUOTE = /^\s*>\s?(.*)$/;
const HEADING = /^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/;
const RULE = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
const TASK_BOX = /^\[([ xX])\]\s+(.*)$/;
const TABLE_DIVIDER = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

const indentOf = (s: string) => s.replace(/\t/g, '  ').length;

/** A line of a table, as its cells. */
function cells(line: string): string[] {
  let s = line.trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (s.endsWith('|') && !s.endsWith('\\|')) s = s.slice(0, -1);
  const out: string[] = [];
  let cur = '';
  let code = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (ch === '\\' && s[i + 1] === '|') {
      cur += '|';
      i++;
    } else if (ch === '`') {
      code = !code;
      cur += ch;
    } else if (ch === '|' && !code) {
      out.push(cur.trim());
      cur = '';
    } else cur += ch;
  }
  out.push(cur.trim());
  return out;
}

const isTableStart = (lines: string[], i: number) =>
  lines[i].includes('|') && i + 1 < lines.length && lines[i + 1].includes('-') && TABLE_DIVIDER.test(lines[i + 1]) &&
  (lines[i + 1].includes('|') || cells(lines[i]).length === 1) && cells(lines[i]).length === cells(lines[i + 1]).length;

/** Text read into blocks: paragraphs, lists, quotes, code, and in Markdown headings, rules and tables. */
export function parseBlocks(text: string, flavor: Flavor = 'chat'): Block[] {
  const md = flavor === 'markdown';
  const inline = (line: string) => parseInline(line, flavor);
  const bullet = md ? MD_BULLET : BULLET;
  const lines = text.replace(/\r\n?/g, '\n').split('\n');
  const blocks: Block[] = [];
  let para: Inline[][] = [];
  const endPara = () => {
    if (para.length) blocks.push({ t: 'para', lines: para });
    para = [];
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    // ``` opens a block of code, unless the closing ``` is on the same line,
    // which is code in a sentence.
    if (FENCE.test(line) && !line.replace(FENCE, '').includes('```')) {
      endPara();
      const first = line.replace(FENCE, '');
      const body: string[] = [];
      // Text right after the opening fence is code, not a language name: chat
      // apps put it there.
      if (first.trim() && !/^[A-Za-z0-9+#-]+$/.test(first.trim())) body.push(first);
      let j = i + 1;
      let closed = false;
      for (; j < lines.length; j++) {
        const end = lines[j].indexOf('```');
        if (end >= 0) {
          if (lines[j].slice(0, end).length) body.push(lines[j].slice(0, end));
          closed = true;
          break;
        }
        body.push(lines[j]);
      }
      if (!closed && body.length === 0) {
        // A lone ``` with nothing after it is just three backticks.
        para.push(inline(line));
        continue;
      }
      blocks.push({ t: 'code', text: body.join('\n') });
      i = closed ? j : lines.length;
      continue;
    }

    if (md && RULE.test(line)) {
      endPara();
      blocks.push({ t: 'rule' });
      continue;
    }

    const h = md ? HEADING.exec(line) : null;
    if (h) {
      endPara();
      blocks.push({ t: 'heading', level: h[1].length, content: inline(h[2]) });
      continue;
    }

    if (md && isTableStart(lines, i)) {
      endPara();
      const align: Align[] = cells(lines[i + 1]).map((c) =>
        c.startsWith(':') && c.endsWith(':') ? 'center' : c.endsWith(':') ? 'right' : c.startsWith(':') ? 'left' : null
      );
      const width = align.length;
      const row = (l: string) => {
        const cs = cells(l).slice(0, width);
        while (cs.length < width) cs.push('');
        return cs.map(inline);
      };
      const head = row(lines[i]);
      const rows: Inline[][][] = [];
      let j = i + 2;
      for (; j < lines.length && lines[j].trim() && lines[j].includes('|'); j++) rows.push(row(lines[j]));
      blocks.push({ t: 'table', align, head, rows });
      i = j - 1;
      continue;
    }

    if (QUOTE.test(line)) {
      endPara();
      const inner: string[] = [];
      let j = i;
      for (; j < lines.length && QUOTE.test(lines[j]); j++) inner.push(lines[j].replace(QUOTE, '$1'));
      blocks.push({ t: 'quote', blocks: parseBlocks(inner.join('\n'), flavor) });
      i = j - 1;
      continue;
    }

    if (bullet.test(line) || NUMBERED.test(line)) {
      endPara();
      const ordered = !bullet.test(line);
      const items: ListItem[] = [];
      // The indents of the items this one may sit under, outermost first.
      const indents: number[] = [];
      let j = i;
      for (; j < lines.length; j++) {
        const l = lines[j];
        const b = bullet.exec(l);
        const n = b ? null : NUMBERED.exec(l);
        if (!b && !n) {
          const last = items[items.length - 1];
          if (md && last && l.trim() && !FENCE.test(l) && indentOf(/^\s*/.exec(l)![0]) >= 2) {
            // Indented under the item: more of it.
            (last.more ??= []).push(inline(l.trim()));
            continue;
          }
          if (md && !l.trim()) {
            // In Markdown a list goes on past blank lines, to the next item.
            let k = j;
            while (k < lines.length && !lines[k].trim()) k++;
            const next = k < lines.length ? lines[k] : '';
            const nb = bullet.exec(next);
            const nn = nb ? null : NUMBERED.exec(next);
            const nested = (nb || nn) && indentOf((nb ? nb[1] : nn![1])) > 0;
            if ((nb && !ordered) || (nn && ordered) || nested) {
              j = k - 1;
              continue;
            }
          }
          break;
        }
        const indent = indentOf(b ? b[1] : n![1]);
        let level: number;
        if (md) {
          while (indents.length && indents[indents.length - 1] >= indent) indents.pop();
          level = Math.min(3, indents.length);
          indents.push(indent);
        } else {
          level = Math.min(3, Math.floor(indent / 2));
        }
        // Never deeper than one below the item before it.
        level = Math.min(level, items.length ? items[items.length - 1].level + 1 : 0);
        if (level === 0 && !!n !== ordered && items.length) break;
        let body = b ? b[2] : n![3];
        let checked: boolean | undefined;
        const box = md ? TASK_BOX.exec(body) : null;
        if (box) {
          checked = box[1] !== ' ';
          body = box[2];
        }
        items.push({
          level,
          marker: n ? `${n[2]}.` : '•',
          ordered: !!n,
          ...(checked === undefined ? {} : { checked }),
          content: inline(body),
        });
      }
      blocks.push({ t: 'list', ordered, items });
      i = j - 1;
      continue;
    }

    if (!line.trim()) {
      endPara();
      continue;
    }
    para.push(inline(line));
  }
  endPara();
  return blocks;
}

export type ListGroup = { ordered: boolean; start: number; nodes: ListNode[] };
export type ListNode = { item: ListItem; groups: ListGroup[] };

/** A list's items as a tree: each item with the lists under it. */
export function listTree(items: ListItem[], ordered: boolean): ListGroup[] {
  let i = 0;
  const groups = (level: number): ListGroup[] => {
    const out: ListGroup[] = [];
    while (i < items.length && items[i].level >= level) {
      const it = items[i++];
      const ord = it.ordered ?? ordered;
      let g = out[out.length - 1];
      if (!g || g.ordered !== ord) {
        g = { ordered: ord, start: ord ? parseInt(it.marker, 10) || 1 : 1, nodes: [] };
        out.push(g);
      }
      const node: ListNode = { item: it, groups: [] };
      if (i < items.length && items[i].level > level) node.groups = groups(level + 1);
      g.nodes.push(node);
    }
    return out;
  };
  return groups(0);
}

type Atom = { atom: Inline };
type Token = string | Atom;

const MD_LINK = /\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)/g;
const CODE_SPAN = /```([^`\n]+)```|`([^`\n]+)`/g;

const ESCAPABLE = /[!-/:-@[-`{-~]/;

/** One line of text read into its runs of formatting. */
export function parseInline(line: string, flavor: Flavor = 'chat'): Inline[] {
  // Code and addresses are read first and kept whole: a * or _ inside them is
  // part of them, not formatting.
  const tokens: Token[] = [];
  const pushText = (s: string) => {
    for (const part of splitLinks(s)) {
      if (part.href) tokens.push({ atom: { t: 'link', href: part.href, children: [{ t: 'text', text: part.text }] } });
      else {
        const chars = [...part.text];
        for (let k = 0; k < chars.length; k++) {
          // In Markdown \* is a * meant as itself, never a mark.
          if (flavor === 'markdown' && chars[k] === '\\' && k + 1 < chars.length && ESCAPABLE.test(chars[k + 1])) {
            tokens.push({ atom: { t: 'text', text: chars[++k] } });
          } else tokens.push(chars[k]);
        }
      }
    }
  };
  // In Markdown a \` or \[ is the character itself, so it opens no code and no link.
  const escaped = (i: number) => flavor === 'markdown' && (line.slice(0, i).match(/\\*$/)?.[0].length ?? 0) % 2 === 1;
  const special = [...line.matchAll(MD_LINK), ...line.matchAll(CODE_SPAN)]
    .filter((m) => !escaped(m.index!))
    .sort((a, b) => a.index! - b.index!);
  let at = 0;
  for (const m of special) {
    if (m.index! < at) continue;
    pushText(line.slice(at, m.index));
    if (m[0].startsWith('[')) {
      // An address in the name is words here, not a second link inside the first.
      tokens.push({ atom: { t: 'link', href: m[2], children: unlinked(parseInline(m[1], flavor)) } });
    } else {
      tokens.push({ atom: { t: 'code', text: m[1] ?? m[2] } });
    }
    at = m.index! + m[0].length;
  }
  pushText(line.slice(at));
  return joinText(emphasis(tokens, 0, tokens.length, flavor === 'markdown' ? MD_MARKS : MARKS));
}

/** Runs of plain text next to each other made one, as an escaped mark leaves them. */
function joinText(runs: Inline[]): Inline[] {
  const out: Inline[] = [];
  for (const r of runs) {
    const prev = out[out.length - 1];
    if (r.t === 'text' && prev?.t === 'text') out[out.length - 1] = { t: 'text', text: prev.text + r.text };
    else if (r.t === 'bold' || r.t === 'italic' || r.t === 'strike') out.push({ ...r, children: joinText(r.children) });
    else out.push(r);
  }
  return out;
}

function unlinked(runs: Inline[]): Inline[] {
  return runs.flatMap((r): Inline[] => {
    if (r.t === 'link') return unlinked(r.children);
    if (r.t === 'text' || r.t === 'code') return [r];
    return [{ ...r, children: unlinked(r.children) }];
  });
}

/** The words of some runs, without their marks. */
export function runsText(runs: Inline[]): string {
  return runs.map((r) => (r.t === 'text' || r.t === 'code' ? r.text : runsText(r.children))).join('');
}

const ADDRESS_LIKE = /^(?:https?:\/\/)?((?:[\p{L}\p{N}-]+\.)+[\p{L}]{2,})(?::\d+)?(?:[/?#]\S*)?$/iu;

const hostOf = (href: string) => {
  try {
    return new URL(href).hostname.replace(/^www\./, '');
  } catch {
    return null;
  }
};

/**
 * Where a named link really goes, when its name passes for another address:
 * [paypal.com](https://evil.example) is shown with (evil.example) after it, so
 * the name cannot pass the link off as somewhere else. Null when the name is
 * plain words, or names the same site.
 */
export function hiddenHost(label: string, href: string): string | null {
  const m = ADDRESS_LIKE.exec(label.trim().replace(/[.,;:!?]+$/, ''));
  if (!m) return null;
  const real = hostOf(href);
  if (!real) return null;
  return hostOf(`https://${m[1]}`) === real ? null : real;
}

type Mark = { mark: string; kind: 'bold' | 'italic' | 'strike' | 'both' };

const MARKS: Mark[] = [
  { mark: '***', kind: 'both' },
  { mark: '**', kind: 'bold' },
  { mark: '__', kind: 'bold' },
  { mark: '~~', kind: 'strike' },
  { mark: '*', kind: 'bold' },
  { mark: '_', kind: 'italic' },
  { mark: '~', kind: 'strike' },
];

/** Markdown's: a single * or _ is italic. */
const MD_MARKS: Mark[] = [
  { mark: '***', kind: 'both' },
  { mark: '___', kind: 'both' },
  { mark: '**', kind: 'bold' },
  { mark: '__', kind: 'bold' },
  { mark: '~~', kind: 'strike' },
  { mark: '*', kind: 'italic' },
  { mark: '_', kind: 'italic' },
  { mark: '~', kind: 'strike' },
];

const isWord = (t: Token | undefined) => typeof t === 'string' && /[\p{L}\p{N}]/u.test(t);
const isSpace = (t: Token | undefined) => t === undefined || (typeof t === 'string' && /\s/.test(t));

function markAt(tokens: Token[], i: number, mark: string): boolean {
  for (let k = 0; k < mark.length; k++) if (tokens[i + k] !== mark[k]) return false;
  return true;
}

function emphasis(tokens: Token[], from: number, to: number, marks: Mark[]): Inline[] {
  const out: Inline[] = [];
  let text = '';
  const flush = () => {
    if (text) out.push({ t: 'text', text });
    text = '';
  };

  for (let i = from; i < to; ) {
    const tok = tokens[i];
    if (typeof tok !== 'string') {
      flush();
      out.push(tok.atom);
      i++;
      continue;
    }
    let matched = false;
    for (const { mark, kind } of marks) {
      if (!markAt(tokens, i, mark)) continue;
      const open = i + mark.length;
      // Opens only before text and not in the middle of a word, so snake_case
      // and 2*3*4 stay as they are.
      if (isSpace(tokens[open]) || isWord(tokens[i - 1]) || tokens[open] === mark[0]) break;
      for (let j = open + 1; j + mark.length <= to; j++) {
        if (!markAt(tokens, j, mark)) continue;
        if (isSpace(tokens[j - 1]) || isWord(tokens[j + mark.length]) || tokens[j + mark.length] === mark[0]) continue;
        // A single mark does not close on the end of a double one inside it: *a **b** c*.
        if (mark.length === 1 && tokens[j - 1] === mark && j - 1 > open) continue;
        flush();
        const children = emphasis(tokens, open, j, marks);
        out.push(kind === 'both' ? { t: 'bold', children: [{ t: 'italic', children }] } : { t: kind, children });
        i = j + mark.length;
        matched = true;
        break;
      }
      break;
    }
    if (!matched) {
      text += tok;
      i++;
    }
  }
  flush();
  return out;
}

/** The characters that mark something up inside a line of Markdown. */
const INLINE_MARKS = /[\\*_~`[\]|]/g;

/** Something a word links to as it stands: an address, a web address, an email address. */
const LINK_LIKE = (word: string) => word.includes('@') || /^https?:\/\//i.test(word) || ADDRESS_LIKE.test(word);

/**
 * Plain text, such as a mail's, written so Markdown shows it as it is: every
 * mark escaped with a backslash, and a line that would start a heading, a
 * quote, a list, a rule, a table or a block of code made an ordinary line.
 * Addresses are left as they are, so they still link.
 */
export function escapeMarkdown(text: string): string {
  return text
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .map((line) => {
      const out = line
        .split(/(\s+)/)
        .map((word) => (/^\s*$/.test(word) || LINK_LIKE(word) ? word : word.replace(INLINE_MARKS, '\\$&')))
        .join('');
      // What is left to mean something is at the start of the line: a heading, a quote, a
      // list item, a rule or a table's dividing line, a numbered item.
      const block = /^(\s*)(#|>|-|\+(?=\s|$)|:(?=-))/.exec(out) ?? /^(\s*\d{1,4})([.)])/.exec(out);
      if (block) return `${block[1]}\\${block[2]}${out.slice(block[0].length)}`;
      return out;
    })
    .join('\n');
}

// ---------------------------------------------------------------------------
// Writing it out again

/** The words alone, as a notification or a preview shows them. */
export function plainText(text: string, flavor: Flavor = 'chat'): string {
  return parseBlocks(text, flavor)
    .map((b) => blockPlain(b))
    .filter((s, i, all) => s || (i > 0 && i < all.length - 1))
    .join('\n');
}

/**
 * The words alone on one line, for a card, a search result or anywhere text is
 * cut short: no marks, and lists and paragraphs run on.
 */
export function previewText(text: string, flavor: Flavor = 'markdown'): string {
  return parseBlocks(text, flavor)
    .map((b) =>
      b.t === 'list' ? b.items.map((it) => [`${it.marker} ${inlinePlain(it.content)}`, ...(it.more ?? []).map(inlinePlain)].join(' ')).join(' ') : blockPlain(b)
    )
    .join(' ')
    .replace(/\s+/g, ' ')
    .trim();
}

/** Whether the text has any formatting in it at all, so that a preview of it would show something the text does not. */
export function hasFormatting(text: string, flavor: Flavor = 'markdown'): boolean {
  const formatted = (runs: Inline[]) => runs.some((r) => r.t !== 'text');
  return parseBlocks(text, flavor).some((b) => b.t !== 'para' || b.lines.some(formatted));
}

function inlinePlain(runs: Inline[]): string {
  return runs
    .map((r) => {
      if (r.t === 'text' || r.t === 'code') return r.text;
      if (r.t === 'link') {
        const label = inlinePlain(r.children);
        return sameAddress(label, r.href) ? label : `${label} (${r.href})`;
      }
      return inlinePlain(r.children);
    })
    .join('');
}

const listMarker = (it: ListItem) => (it.marker === '•' ? '-' : it.marker);

function blockPlain(b: Block): string {
  switch (b.t) {
    case 'para':
      return b.lines.map(inlinePlain).join('\n');
    case 'code':
      return b.text;
    case 'quote':
      return b.blocks.map(blockPlain).join('\n');
    case 'list':
      return b.items
        .map((it) =>
          [`${'  '.repeat(it.level)}${listMarker(it)} ${inlinePlain(it.content)}`, ...(it.more ?? []).map((l) => `${'  '.repeat(it.level + 1)}${inlinePlain(l)}`)].join('\n')
        )
        .join('\n');
    case 'heading':
      return inlinePlain(b.content);
    case 'rule':
      return '';
    case 'table':
      return [b.head, ...b.rows].map((r) => r.map(inlinePlain).join(' | ')).join('\n');
  }
}

function sameAddress(label: string, href: string): boolean {
  const bare = (s: string) => s.replace(/^https?:\/\//i, '').replace(/\/$/, '');
  return bare(label) === bare(href);
}

/**
 * The text with the marks chat apps read: WhatsApp, Telegram, Slack and
 * TeamUp itself. A named link becomes its name and its address, since only
 * TeamUp reads [name](address).
 */
export function chatText(blocks: Block[], { namedLinks = false }: { namedLinks?: boolean } = {}): string {
  const inline = (runs: Inline[]): string =>
    runs
      .map((r) => {
        switch (r.t) {
          case 'text':
            return r.text;
          case 'code':
            return `\`${r.text}\``;
          case 'bold':
            return wrap('*', inline(r.children));
          case 'italic':
            return wrap('_', inline(r.children));
          case 'strike':
            return wrap('~', inline(r.children));
          case 'link': {
            const label = inline(r.children);
            if (sameAddress(label, r.href)) return r.href;
            return namedLinks ? `[${label}](${r.href})` : `${label} (${r.href})`;
          }
        }
      })
      .join('');
  const block = (b: Block): string => {
    switch (b.t) {
      case 'para':
        return b.lines.map(inline).join('\n');
      case 'code':
        return '```\n' + b.text + '\n```';
      case 'quote':
        return b.blocks
          .map(block)
          .join('\n\n')
          .split('\n')
          .map((l) => `> ${l}`.trimEnd())
          .join('\n');
      case 'list':
        return b.items
          .map((it) =>
            [`${'  '.repeat(it.level)}${listMarker(it)} ${inline(it.content)}`, ...(it.more ?? []).map((l) => `${'  '.repeat(it.level + 1)}${inline(l)}`)].join('\n')
          )
          .join('\n');
      case 'heading':
        return wrap('*', inline(b.content));
      case 'rule':
        return '---';
      case 'table':
        return [b.head, ...b.rows].map((r) => r.map(inline).join(' | ')).join('\n');
    }
  };
  return blocks.map(block).join('\n\n');
}

/** Marks around a run, with its spaces kept outside them, which is where they must be to count. */
function wrap(mark: string, inner: string): string {
  const m = /^(\s*)([\s\S]*?)(\s*)$/.exec(inner)!;
  return m[2] ? `${m[1]}${mark}${m[2]}${mark}${m[3]}` : inner;
}

const escapeHtml = (s: string) =>
  s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** The text as HTML, for pasting into a document, an email or a page that keeps formatting. */
export function toHtml(blocks: Block[]): string {
  const inline = (runs: Inline[]): string =>
    runs
      .map((r) => {
        switch (r.t) {
          case 'text':
            return escapeHtml(r.text);
          case 'code':
            return `<code>${escapeHtml(r.text)}</code>`;
          case 'bold':
            return `<strong>${inline(r.children)}</strong>`;
          case 'italic':
            return `<em>${inline(r.children)}</em>`;
          case 'strike':
            return `<s>${inline(r.children)}</s>`;
          case 'link': {
            const real = hiddenHost(runsText(r.children), r.href);
            const a = `<a href="${escapeHtml(r.href)}">${inline(r.children)}</a>`;
            return real ? `${a} (${escapeHtml(real)})` : a;
          }
        }
      })
      .join('');
  const block = (b: Block): string => {
    switch (b.t) {
      case 'para':
        return `<p>${b.lines.map(inline).join('<br>')}</p>`;
      case 'code':
        return `<pre><code>${escapeHtml(b.text)}</code></pre>`;
      case 'quote':
        return `<blockquote>${b.blocks.map(block).join('')}</blockquote>`;
      case 'list':
        return listHtml(b.items, b.ordered, inline);
      case 'heading':
        return `<h${b.level}>${inline(b.content)}</h${b.level}>`;
      case 'rule':
        return '<hr>';
      case 'table': {
        const cell = (tag: string, i: number, c: Inline[]) =>
          `<${tag}${b.align[i] ? ` style="text-align:${b.align[i]}"` : ''}>${inline(c)}</${tag}>`;
        const head = `<thead><tr>${b.head.map((c, i) => cell('th', i, c)).join('')}</tr></thead>`;
        const body = b.rows.length ? `<tbody>${b.rows.map((r) => `<tr>${r.map((c, i) => cell('td', i, c)).join('')}</tr>`).join('')}</tbody>` : '';
        return `<table>${head}${body}</table>`;
      }
    }
  };
  return blocks.map(block).join('');
}

function listHtml(items: ListItem[], ordered: boolean, inline: (r: Inline[]) => string): string {
  const group = (g: ListGroup): string => {
    const tag = g.ordered ? 'ol' : 'ul';
    const start = g.ordered && g.start !== 1 ? ` start="${g.start}"` : '';
    const lis = g.nodes
      .map((n) => {
        const box = n.item.checked === undefined ? '' : `<input type="checkbox" disabled${n.item.checked ? ' checked' : ''}> `;
        const more = (n.item.more ?? []).map((l) => `<br>${inline(l)}`).join('');
        return `<li>${box}${inline(n.item.content)}${more}${n.groups.map(group).join('')}</li>`;
      })
      .join('');
    return `<${tag}${start}>${lis}</${tag}>`;
  };
  return listTree(items, ordered).map(group).join('');
}

// ---------------------------------------------------------------------------
// Formatted text pasted in

const BLOCK_TAGS = new Set([
  'P', 'DIV', 'SECTION', 'ARTICLE', 'HEADER', 'FOOTER', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6',
  'UL', 'OL', 'LI', 'BLOCKQUOTE', 'PRE', 'TABLE', 'TR', 'HR', 'DL', 'DT', 'DD', 'FIGURE',
]);
const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'HEAD', 'TITLE', 'META', 'TEMPLATE', 'NOSCRIPT', 'IMG', 'SVG', 'BUTTON']);

type Style = { bold: boolean; italic: boolean; strike: boolean; code: boolean };

/**
 * HTML from the clipboard, as copied from Google Docs, Word, Gmail, Notion, a
 * web page or TeamUp itself, written out with the marks a message uses, so it
 * looks the same once sent. Null when there is no text in it.
 */
export function htmlToChatText(html: string): string | null {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  const blocks = readBlocks(doc.body);
  const text = chatText(blocks, { namedLinks: true }).replace(/\n{3,}/g, '\n\n').trim();
  return text ? text : null;
}

function styleOf(el: Element, inherited: Style): Style {
  const s = { ...inherited };
  const tag = el.tagName;
  if (tag === 'B' || tag === 'STRONG' || /^H[1-6]$/.test(tag) || tag === 'TH') s.bold = true;
  if (tag === 'I' || tag === 'EM' || tag === 'CITE') s.italic = true;
  if (tag === 'S' || tag === 'DEL' || tag === 'STRIKE') s.strike = true;
  if (tag === 'CODE' || tag === 'KBD' || tag === 'SAMP' || tag === 'TT') s.code = true;
  const css = (el as HTMLElement).style;
  if (css) {
    const weight = css.fontWeight;
    // Google Docs wraps everything in <b style="font-weight:normal">.
    if (weight === 'normal' || weight === '400' || weight === 'lighter') s.bold = false;
    else if (weight === 'bold' || weight === 'bolder' || Number(weight) >= 600) s.bold = true;
    if (css.fontStyle === 'italic') s.italic = true;
    else if (css.fontStyle === 'normal') s.italic = false;
    if ((css.textDecoration || css.textDecorationLine || '').includes('line-through')) s.strike = true;
  }
  return s;
}

function readBlocks(root: Element): Block[] {
  const blocks: Block[] = [];
  let lines: Inline[][] = [];
  let line: Inline[] = [];
  const endLine = () => {
    if (line.some((r) => r.t !== 'text' || r.text.trim())) lines.push(trimRuns(line));
    line = [];
  };
  const endPara = () => {
    endLine();
    if (lines.length) blocks.push({ t: 'para', lines });
    lines = [];
  };

  const plain: Style = { bold: false, italic: false, strike: false, code: false };

  const walk = (node: Node, style: Style) => {
    if (node.nodeType === 3) {
      const text = (node.textContent ?? '').replace(/[\s\u00a0]+/g, ' ');
      if (text) line.push(...styled(text, style));
      return;
    }
    if (node.nodeType !== 1) return;
    const el = node as Element;
    const tag = el.tagName;
    if (SKIP_TAGS.has(tag)) return;
    if (tag === 'BR') {
      endLine();
      return;
    }
    if (tag === 'PRE') {
      endPara();
      blocks.push({ t: 'code', text: (el.textContent ?? '').replace(/\n$/, '') });
      return;
    }
    if (tag === 'UL' || tag === 'OL') {
      endPara();
      const items: ListItem[] = [];
      readList(el, 0, items, style);
      if (items.length) blocks.push({ t: 'list', ordered: tag === 'OL', items });
      return;
    }
    if (tag === 'BLOCKQUOTE') {
      endPara();
      const inner = readBlocks(el);
      if (inner.length) blocks.push({ t: 'quote', blocks: inner });
      return;
    }
    if (tag === 'A') {
      line.push(...inlineOf(el, style));
      return;
    }
    const s = styleOf(el, style);
    const block = BLOCK_TAGS.has(tag);
    if (block) endPara();
    if (tag === 'TD' || tag === 'TH') {
      if (line.length) line.push({ t: 'text', text: ' | ' });
    }
    for (const child of Array.from(el.childNodes)) walk(child, s);
    if (block) endPara();
  };

  const readList = (list: Element, level: number, items: ListItem[], style: Style) => {
    let n = Number(list.getAttribute('start') ?? '1') || 1;
    for (const li of Array.from(list.children)) {
      if (li.tagName !== 'LI') continue;
      const content: Inline[] = [];
      const nested: Element[] = [];
      for (const child of Array.from(li.childNodes)) {
        if (child.nodeType === 1 && ((child as Element).tagName === 'UL' || (child as Element).tagName === 'OL')) nested.push(child as Element);
        else content.push(...inlineOf(child, styleOf(li, style)));
      }
      items.push({ level, marker: list.tagName === 'OL' ? `${n++}.` : '•', content: trimRuns(content) });
      for (const sub of nested) readList(sub, Math.min(3, level + 1), items, style);
    }
  };

  for (const child of Array.from(root.childNodes)) walk(child, plain);
  endPara();
  return blocks;
}

/** Everything inside an element as one line of runs. */
function inlineOf(node: Node, style: Style): Inline[] {
  if (node.nodeType === 3) return styled((node.textContent ?? '').replace(/[\s\u00a0]+/g, ' '), style);
  if (node.nodeType !== 1) return [];
  const el = node as Element;
  if (SKIP_TAGS.has(el.tagName)) return [];
  if (el.tagName === 'BR') return [{ t: 'text', text: ' ' }];
  if (el.tagName === 'A') {
    const href = el.getAttribute('href') ?? '';
    const label = trimRuns(Array.from(el.childNodes).flatMap((c) => inlineOf(c, styleOf(el, style))));
    return /^https?:\/\//i.test(href) && label.length ? [{ t: 'link', href, children: label }] : label;
  }
  const s = styleOf(el, style);
  const runs = Array.from(el.childNodes).flatMap((c) => inlineOf(c, s));
  return BLOCK_TAGS.has(el.tagName) ? [...runs, { t: 'text', text: ' ' }] : runs;
}

function styled(text: string, s: Style): Inline[] {
  if (s.code) return text.trim() ? [{ t: 'code', text }] : [{ t: 'text', text }];
  let run: Inline = { t: 'text', text };
  if (!text.trim()) return [run];
  if (s.strike) run = { t: 'strike', children: [run] };
  if (s.italic) run = { t: 'italic', children: [run] };
  if (s.bold) run = { t: 'bold', children: [run] };
  return [run];
}

/** A line's runs with the spaces at its ends dropped, and runs of the same formatting joined. */
function trimRuns(runs: Inline[]): Inline[] {
  const merged: Inline[] = [];
  for (const r of runs) {
    const prev = merged[merged.length - 1];
    if (prev && prev.t === 'text' && r.t === 'text') prev.text = (prev.text + r.text).replace(/ {2,}/g, ' ');
    else if (prev && r.t === prev.t && (r.t === 'bold' || r.t === 'italic' || r.t === 'strike') && 'children' in prev)
      prev.children = trimRuns([...prev.children, ...r.children]);
    else merged.push(r.t === 'text' ? { ...r } : r);
  }
  const first = merged[0];
  if (first?.t === 'text') first.text = first.text.trimStart();
  const last = merged[merged.length - 1];
  if (last?.t === 'text') last.text = last.text.trimEnd();
  return merged.filter((r) => r.t !== 'text' || r.text);
}

// ---------------------------------------------------------------------------
// Writing with the keyboard or the buttons

export type Edit = { text: string; start: number; end: number };

/** Marks put around what is selected, or taken off if they are already there. */
export function toggleMark(text: string, start: number, end: number, mark: string): Edit {
  const before = text.slice(0, start);
  const sel = text.slice(start, end);
  const after = text.slice(end);
  if (before.endsWith(mark) && after.startsWith(mark)) {
    return { text: before.slice(0, -mark.length) + sel + after.slice(mark.length), start: start - mark.length, end: end - mark.length };
  }
  if (sel.length > 2 * mark.length && sel.startsWith(mark) && sel.endsWith(mark)) {
    const inner = sel.slice(mark.length, -mark.length);
    return { text: before + inner + after, start, end: start + inner.length };
  }
  // Spaces selected at the ends stay outside the marks.
  const lead = /^\s*/.exec(sel)![0];
  const trail = /\s*$/.exec(sel.slice(lead.length))![0];
  const core = sel.slice(lead.length, sel.length - trail.length);
  const close = mark === '```' ? '```' : mark;
  const open = mark === '```' && core.includes('\n') ? '```\n' : mark;
  const shut = mark === '```' && core.includes('\n') ? '\n```' : close;
  const next = before + lead + open + core + shut + trail + after;
  const s = start + lead.length + open.length;
  return { text: next, start: s, end: s + core.length };
}

/** Every line the selection touches started with a prefix, or has it taken off if all of them have it. */
export function toggleLinePrefix(text: string, start: number, end: number, kind: 'bullet' | 'numbered' | 'quote'): Edit {
  const lineStart = text.lastIndexOf('\n', start - 1) + 1;
  let lineEnd = text.indexOf('\n', end > start && text[end - 1] === '\n' ? end - 1 : end);
  if (lineEnd < 0) lineEnd = text.length;
  const lines = text.slice(lineStart, lineEnd).split('\n');
  const has = { bullet: /^\s*[-*•]\s/, numbered: /^\s*\d{1,4}[.)]\s/, quote: /^\s*>\s?/ }[kind];
  const all = lines.every((l) => has.test(l));
  const changed = lines.map((l, i) =>
    all ? l.replace(has, '') : kind === 'bullet' ? `- ${l}` : kind === 'numbered' ? `${i + 1}. ${l}` : `> ${l}`
  );
  const block = changed.join('\n');
  const next = text.slice(0, lineStart) + block + text.slice(lineEnd);
  return { text: next, start: lineStart + block.length, end: lineStart + block.length };
}
