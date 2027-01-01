import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useIsDark } from '@/shared/theme';

/**
 * What every message sits in: a light page with the app's font, a body that
 * never grows wider than the frame, and links that open in a new tab. Mail is
 * written for white paper whatever the app's theme is, so the frame is white
 * in both.
 */
const BASE_STYLE = `
  html { background: #ffffff; color-scheme: light; overflow-y: hidden; }
  body { margin: 0; padding: 14px 16px; font: 14px/1.55 -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; color: #1f2328; overflow-wrap: anywhere; word-break: break-word; }
  img { max-width: 100%; height: auto; }
  table { max-width: 100%; }
  a { color: #1a56db; }
  blockquote { margin: 8px 0; padding-left: 12px; border-left: 3px solid #d0d7de; color: #57606a; }
  pre { white-space: pre-wrap; }
`;

/** The page's own colours, as the tokens' "h s% l%" parts, for a plain-text message to be written in. */
export interface PageColours {
  dark: boolean;
  text: string;
  muted: string;
  link: string;
  rule: string;
}

/**
 * A plain-text message has no design of its own, so it sits on the page as
 * the rest of the app does: no paper of its own, the app's typeface and
 * colours, lined up with the sender above it. The frame stays see-through
 * only while it tells the browser the same light or dark as the page.
 */
function plainStyle(c: PageColours): string {
  return `
  html { background: transparent; color-scheme: ${c.dark ? 'dark' : 'light'}; overflow-y: hidden; }
  body { margin: 0; padding: 0; font: 15px/1.6 'IBM Plex Sans Variable', 'IBM Plex Sans', ui-sans-serif, system-ui, sans-serif; color: hsl(${c.text}); overflow-wrap: anywhere; word-break: break-word; }
  a { color: hsl(${c.link}); }
  blockquote { margin: 8px 0; padding-left: 12px; border-left: 3px solid hsl(${c.rule}); color: hsl(${c.muted}); }
  pre { white-space: pre-wrap; }
`;
}

/** The tokens as the page has them now; the light ones where there is no page to ask. */
function pageColours(dark: boolean): PageColours {
  const css = typeof document === 'undefined' ? null : getComputedStyle(document.documentElement);
  const token = (name: string, fallback: string) => css?.getPropertyValue(name).trim() || fallback;
  return {
    dark,
    text: token('--foreground', '223 14% 10%'),
    muted: token('--muted-foreground', '222 8% 41%'),
    link: token('--primary', '170 83% 25%'),
    rule: token('--border', '220 13% 91%'),
  };
}

/**
 * No script can run in the frame and nothing but pictures may be fetched, even
 * if the server's cleaning had missed something: a second wall, not the first.
 */
const CSP = "default-src 'none'; img-src 'self' data: https: http:; style-src 'unsafe-inline'; font-src data: https:; media-src 'none'; frame-src 'none'; object-src 'none'; form-action 'none'";

/**
 * A plain-text message as HTML for the same frame, so every message reads the
 * same way: its characters escaped, its lines kept.
 */
export function textAsHtml(text: string): string {
  const escaped = text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  return `<div style="white-space: pre-wrap">${escaped}</div>`;
}

/** The page the frame shows: the cleaned HTML in the wall above, on white paper, or for a plain-text message in the page's own colours. */
export function frameDocument(html: string, plain?: PageColours): string {
  const style = plain ? plainStyle(plain) : BASE_STYLE;
  return `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${CSP}"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer"><base target="_blank"><style>${style}</style></head><body>${html}</body></html>`;
}

/**
 * One message's HTML, in a sandboxed frame that is as tall as what it holds.
 *
 * The sandbox keeps scripts, forms and top-level navigation out and gives the
 * frame no powers beyond showing the page. Same-origin is allowed so this page
 * can read the height, which is safe because no script can run there.
 */
export function MessageFrame({ html, title, plain = false }: { html: string; title: string; plain?: boolean }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(80);
  const dark = useIsDark();
  const srcDoc = useMemo(() => frameDocument(html, plain ? pageColours(dark) : undefined), [html, plain, dark]);

  const fit = useCallback(() => {
    const doc = ref.current?.contentDocument;
    if (!doc?.documentElement) return;
    // Taller of the two, because a body with floats or margins reports less than its page.
    const h = Math.max(doc.body?.scrollHeight ?? 0, doc.documentElement.scrollHeight);
    setHeight((prev) => (Math.abs(prev - h) > 1 ? h : prev));
  }, []);

  useEffect(() => {
    const frame = ref.current;
    if (!frame) return;
    let observer: ResizeObserver | undefined;
    const attach = () => {
      fit();
      const doc = frame.contentDocument;
      if (!doc?.body || typeof ResizeObserver === 'undefined') return;
      observer?.disconnect();
      observer = new ResizeObserver(fit);
      observer.observe(doc.body);
      observer.observe(doc.documentElement);
      // Pictures arrive after the text and move what is under them.
      doc.querySelectorAll('img').forEach((img) => img.addEventListener('load', fit));
    };
    frame.addEventListener('load', attach);
    window.addEventListener('resize', fit);
    if (frame.contentDocument?.readyState === 'complete') attach();
    return () => {
      frame.removeEventListener('load', attach);
      window.removeEventListener('resize', fit);
      observer?.disconnect();
    };
  }, [srcDoc, fit]);

  return (
    <iframe
      ref={ref}
      title={title}
      srcDoc={srcDoc}
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
      referrerPolicy="no-referrer"
      className={plain ? 'block w-full bg-transparent' : 'block w-full rounded-md border border-border bg-white'}
      style={{ height }}
    />
  );
}
