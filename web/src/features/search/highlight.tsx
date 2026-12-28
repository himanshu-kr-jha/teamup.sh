// The server delimits matches with control characters rather than markup:
// Postgres does not escape the message it highlights, so returning HTML would
// hand user-authored markup straight to the browser. Rendered as React nodes,
// never as innerHTML.
import { previewText } from '@/shared/richText/format';

const HIGHLIGHT_START = '\u0002';
const HIGHLIGHT_END = '\u0003';

/**
 * A snippet with its matches marked, as text nodes only. A found message is a
 * preview, so its formatting marks are left out as in every other preview:
 * "*deploy*" reads "deploy", not with its stars.
 */
export function renderHighlight(snippet: string) {
  return previewText(snippet, 'chat').split(HIGHLIGHT_START).flatMap((chunk, i) => {
    if (i === 0) return [<span key={`t${i}`}>{chunk}</span>];
    const [match, ...rest] = chunk.split(HIGHLIGHT_END);
    return [
      <mark key={`m${i}`} className="bg-yellow-200 text-inherit dark:bg-yellow-700">
        {match}
      </mark>,
      <span key={`t${i}`}>{rest.join(HIGHLIGHT_END)}</span>,
    ];
  });
}

/** What opens a found message: its conversation, at the message. */
export function messageLink(hit: { channelId: string; id: string }): string {
  return `/chat/${hit.channelId}?message=${hit.id}`;
}
