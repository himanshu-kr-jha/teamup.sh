/**
 * What the body editor keeps of pasted or quoted HTML: bold, italic, lists,
 * links and quotes, and the paragraph breaks between them. Everything else
 * loses its tags but keeps its words; scripts, styles, pictures and the like
 * go altogether. Needs a browser's DOMParser.
 */

const KEEP = new Set(['B', 'STRONG', 'I', 'EM', 'UL', 'OL', 'LI', 'A', 'BLOCKQUOTE', 'BR', 'P', 'DIV']);
const DROP = new Set(['SCRIPT', 'STYLE', 'HEAD', 'TITLE', 'META', 'LINK', 'IFRAME', 'OBJECT', 'EMBED', 'IMG', 'SVG', 'VIDEO', 'AUDIO', 'CANVAS', 'FORM', 'INPUT', 'BUTTON', 'SELECT', 'TEXTAREA', 'NOSCRIPT', 'TEMPLATE']);
/** Elements whose end is a line break, which are lost with their tags. */
const BREAKS = new Set(['H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'TR', 'PRE', 'SECTION', 'ARTICLE', 'HEADER', 'FOOTER', 'TABLE']);

/** Text as it goes inside an HTML attribute or element. */
export function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

/** Whether a link's target is one the editor keeps: a web address or an email address. */
export function safeHref(href: string): boolean {
  return /^(https?:|mailto:)/i.test(href.trim());
}

/** "example.com" typed into the link box becomes https://example.com; anything with a scheme is kept as it is. */
export function linkTarget(text: string): string {
  const t = text.trim();
  if (!t) return '';
  if (/^(https?:|mailto:)/i.test(t)) return t;
  if (/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(t)) return `mailto:${t}`;
  if (/^[a-z][a-z0-9+.-]*:/i.test(t)) return '';
  return `https://${t}`;
}

function clean(node: Node, out: Document, into: Node): void {
  node.childNodes.forEach((child) => {
    if (child.nodeType === Node.TEXT_NODE) {
      into.appendChild(out.createTextNode(child.textContent ?? ''));
      return;
    }
    if (child.nodeType !== Node.ELEMENT_NODE) return;
    const el = child as Element;
    const tag = el.tagName.toUpperCase();
    if (DROP.has(tag)) return;
    if (!KEEP.has(tag)) {
      clean(el, out, into);
      if (BREAKS.has(tag)) into.appendChild(out.createElement('br'));
      return;
    }
    if (tag === 'A') {
      const href = el.getAttribute('href') ?? '';
      if (!safeHref(href)) {
        clean(el, out, into);
        return;
      }
      const a = out.createElement('a');
      a.setAttribute('href', href.trim());
      a.setAttribute('rel', 'noopener noreferrer');
      a.setAttribute('target', '_blank');
      clean(el, out, a);
      into.appendChild(a);
      return;
    }
    const keep = out.createElement(tag.toLowerCase());
    if (tag !== 'BR') clean(el, out, keep);
    into.appendChild(keep);
  });
}

/** The HTML with only what the editor keeps. */
export function sanitizeHtml(html: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  const out = document.implementation.createHTMLDocument('');
  const holder = out.createElement('div');
  clean(doc.body, out, holder);
  return holder.innerHTML;
}
