/**
 * The rules and words of writing mail (.scratch/mail/spec.md, section 4):
 * who a typed address is, what the attachments add up to, when a file is
 * offered as a Drive link, who is outside the organization, how a reply is
 * quoted and addressed. Pure: no React, no requests, so each can be tested on
 * its own.
 */
import { formatBytes } from '@/features/storage/storage';
import type { Person } from './list';
import { domainOf } from './settings';

/** Everything a message may carry as attachments, in all: the server says the same. */
export const ATTACH_LIMIT_BYTES = 25 * 1024 * 1024;

/** The most people one message may go to. */
export const MAX_RECIPIENTS = 100;

/** How long typing rests before the draft is saved. */
export const AUTOSAVE_MS = 5000;

/** The same with attachments on the message: every save sends them all again, so it waits longer. */
export const AUTOSAVE_FILES_MS = 30000;

/** The most a request may carry when it has to outlive the page (the browser's keepalive limit is 64 KB). */
export const KEEPALIVE_LIMIT_BYTES = 60000;

/** The sentence under the fields when a Drive link goes to somebody outside. */
export const OUTSIDE_DRIVE_WARNING = 'People outside your organization cannot open Drive links.';

/** Somebody the message goes to: a member by name, anybody else as typed. */
export interface Recipient {
  address: string;
  name?: string;
  /** Whether the address belongs to a member of the organization. */
  member?: boolean;
}

const sameAddress = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

/**
 * What was typed or pasted into a recipient field, as recipients: split at
 * commas, semicolons and line breaks, and at spaces between addresses. "Ravi
 * Kumar <ravi@x.com>" keeps its name. Anything else is kept as typed, so the
 * server can say what is wrong with it in its own words.
 */
export function parseTyped(text: string): Recipient[] {
  const out: Recipient[] = [];
  for (const part of text.split(/[,;\n]+/)) {
    const piece = part.trim();
    if (!piece) continue;
    const named = /^(.*?)\s*<([^<>\s]+)>$/.exec(piece);
    if (named) {
      const name = named[1].replace(/^"(.*)"$/, '$1').trim();
      out.push(name ? { address: named[2], name } : { address: named[2] });
      continue;
    }
    // Two addresses with a space between them are two people.
    const bits = piece.split(/\s+/);
    if (bits.length > 1 && bits.every((b) => b.includes('@'))) bits.forEach((b) => out.push({ address: b }));
    else out.push({ address: piece });
  }
  return out;
}

/** Whether the text typed so far is ready to become a chip when a space is pressed: an address with something after the @. */
export function looksFinished(text: string): boolean {
  return /^[^\s@,;<>]+@[^\s@,;<>]+$/.test(text.trim());
}

/** The list with these added, each address once (case aside), in the order given. */
export function addRecipients(list: Recipient[], added: Recipient[]): Recipient[] {
  const next = [...list];
  for (const r of added) {
    const known = next.findIndex((x) => sameAddress(x.address, r.address));
    if (known < 0) next.push(r);
    // A name or a membership learned later is kept.
    else {
      const learned = { name: r.name, member: r.member };
      next[known] = {
        ...next[known],
        ...Object.fromEntries(Object.entries(learned).filter(([, v]) => v !== undefined)),
      };
    }
  }
  return next;
}

/** What a chip says: a member's name, or the address as typed. */
export function chipLabel(r: Recipient): string {
  return r.name?.trim() || r.address;
}

/** How many people the message goes to in all, each once. */
export function recipientCount(...lists: Recipient[][]): number {
  const seen = new Set<string>();
  for (const r of lists.flat()) seen.add(r.address.trim().toLowerCase());
  return seen.size;
}

/** The sentence for too many recipients, or '' when there are few enough. */
export function tooManyRecipients(count: number): string {
  return count > MAX_RECIPIENTS ? `A message can go to at most ${MAX_RECIPIENTS} people.` : '';
}

/** One file a message carries, or will. */
export interface Sized {
  name: string;
  size: number;
}

/** What the attachments add up to. */
export function attachmentsTotal(items: Array<Pick<Sized, 'size'>>): number {
  return items.reduce((n, a) => n + a.size, 0);
}

/** Whether adding one more file would take the message past the limit. */
export function wouldExceed(current: number, adding: number, limit = ATTACH_LIMIT_BYTES): boolean {
  return current + adding > limit;
}

/** The server's sentence for attachments over the limit, which names the file offered as a link. */
export function tooBigSentence(name: string, limit = ATTACH_LIMIT_BYTES): string {
  return `Attachments can be ${formatBytes(limit)} in all. Send ${name} as a Drive link instead.`;
}

/** The file the server's own sentence names, when this is that sentence. */
export function tooBigName(sentence: string): string | null {
  const m = /^Attachments can be [^.]+ in all\. Send (.+) as a Drive link instead\.$/.exec(sentence.trim());
  return m ? m[1] : null;
}

/** What the attachments weigh, said beside them: "3.2 MB of 25 MB". */
export function sizeSum(total: number, limit = ATTACH_LIMIT_BYTES): string {
  return `${formatBytes(total)} of ${formatBytes(limit)}`;
}

/** A file refused as an attachment that can go as a link to Drive instead. */
export interface TooBig {
  id: string;
  name: string;
  size: number;
  /** The file itself, which goes up to Drive first. */
  file?: File;
  /** Or the Drive file it was picked from, which only needs a link. */
  driveItemId?: string;
}

/**
 * Where a new set of files goes: each file in turn is an attachment while the
 * total stays within the limit, and is offered as a Drive link once it would
 * not be. A file over the limit by itself is offered at once.
 */
export function splitByLimit<T extends Sized>(already: number, files: T[], limit = ATTACH_LIMIT_BYTES): { fit: T[]; offered: T[] } {
  const fit: T[] = [];
  const offered: T[] = [];
  let total = already;
  for (const f of files) {
    if (total + f.size > limit) offered.push(f);
    else {
      fit.push(f);
      total += f.size;
    }
  }
  return { fit, offered };
}

/** Whether an address is outside the organization: not a member, and not on one of its mail domains. */
export function isOutside(r: Recipient, ownDomains: string[]): boolean {
  if (r.member) return false;
  const domain = domainOf(r.address).toLowerCase();
  if (!domain) return true;
  return !ownDomains.some((d) => d.toLowerCase() === domain);
}

/** The mail domains of the person's own addresses, each once. */
export function ownDomainsOf(addresses: string[]): string[] {
  return [...new Set(addresses.map((a) => domainOf(a).toLowerCase()).filter(Boolean))];
}

/** The people outside the organization among the recipients. */
export function outsideRecipients(all: Recipient[], ownDomains: string[]): Recipient[] {
  return all.filter((r) => isOutside(r, ownDomains));
}

/** The warning to show: when a Drive link is in the message and somebody outside is getting it. */
export function outsideWarning(hasDriveLinks: boolean, all: Recipient[], ownDomains: string[]): string {
  if (!hasDriveLinks) return '';
  return outsideRecipients(all, ownDomains).length > 0 ? OUTSIDE_DRIVE_WARNING : '';
}

/** An address as the server takes it: "Asha Patel <asha@x.test>", or the bare address. */
export function formatAddress(r: Recipient): string {
  const name = r.name?.trim();
  if (!name) return r.address.trim();
  const plain = /^[\w .'-]+$/.test(name) ? name : `"${name.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
  return `${plain} <${r.address.trim()}>`;
}

/** One address as the server writes it: "Name <address>" or bare. */
export function parseAddress(text: string): Recipient {
  const named = /^\s*(.*?)\s*<([^<>\s]+)>\s*$/.exec(text);
  if (!named) return { address: text.trim() };
  const name = named[1]
    .replace(/^"(.*)"$/, '$1')
    .replace(/\\(.)/g, '$1')
    .trim();
  return name ? { address: named[2], name } : { address: named[2] };
}

/** Somebody the server names, as a chip: it does not say who is a member, so the organization's domains decide. */
export function fromPerson(p: Person): Recipient {
  return p.name?.trim() ? { address: p.address, name: p.name.trim() } : { address: p.address };
}

/** What the body says as plain text: how a draft with nothing in it is told from one with something. */
export function bodyText(html: string): string {
  return html
    .replace(/<(style|script)[\s\S]*?<\/\1>/gi, ' ')
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<\/(p|div|li|blockquote)>/gi, '\n')
    .replace(/<[^>]*>/g, '')
    .replace(/&nbsp;/g, ' ')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&amp;/g, '&')
    .trim();
}

/** A draft with nothing in it is not worth keeping: no people, no subject, no words, no files. */
export function isBlank(d: { to: Recipient[]; cc: Recipient[]; bcc: Recipient[]; subject: string; html: string; files: number; signature?: string; quoted?: boolean }): boolean {
  if (d.to.length || d.cc.length || d.bcc.length || d.files > 0 || d.subject.trim()) return false;
  if (d.quoted) return false;
  const text = bodyText(d.html);
  if (!text) return true;
  // The signature sits under a "-- " line, which is not words either.
  const flat = (t: string) =>
    t
      .replace(/^\s*--\s/, '')
      .replace(/\s+/g, ' ')
      .trim();
  return !!d.signature?.trim() && flat(text) === flat(d.signature);
}

/** What the page says beside Send: nothing while there is nothing to say, then Saving, then Saved. */
export function saveState(w: { saving: boolean; saved: boolean }): 'saving' | 'saved' | 'idle' {
  if (w.saving) return 'saving';
  return w.saved ? 'saved' : 'idle';
}

/**
 * The body the server starts a message with, tidied for writing: runs of empty
 * lines are one, so there is no gap above the first words, and the signature
 * sits under a "-- " line of its own.
 */
export function tidyStart(html: string, signature: string): string {
  // The server's empty line is a paragraph and the editor's is a div: both are the same empty line.
  let out = html.replace(/<(?:p|div)>\s*<br\s*\/?>\s*<\/(?:p|div)>/gi, '<div><br></div>').replace(/(?:<div><br><\/div>\s*){2,}/gi, '<div><br></div>');
  const first = signature.trim().split(/\r?\n/)[0]?.trim();
  if (first) {
    const at = out.indexOf(first.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;'));
    const block = at < 0 ? -1 : out.lastIndexOf('<div', at);
    // A signature that opens on the very first line is left as the server made it.
    if (block > 0) out = `${out.slice(0, block)}<div>-- </div>${out.slice(block)}`;
  }
  // One empty line between a signature and the quote under it.
  const quote = out.indexOf('<blockquote');
  const line = quote < 0 ? -1 : out.lastIndexOf('<p>', quote);
  if (first && line > 0 && !/<div><br><\/div>\s*$/i.test(out.slice(0, line))) out = `${out.slice(0, line)}<div><br></div>${out.slice(line)}`;
  // Always a first empty line to write in.
  return /^<div><br><\/div>/i.test(out) ? out : `<div><br></div>${out}`;
}

/** Whether the draft is due a timed save: 5 seconds after the last, 30 when files are attached. */
export function autosaveDue(files: number, sinceLastSaveMs: number): boolean {
  return sinceLastSaveMs >= (files > 0 ? AUTOSAVE_FILES_MS : AUTOSAVE_MS);
}

/** Whether a body of this text fits a request that must outlive the page. */
export function fitsKeepalive(body: string): boolean {
  return new TextEncoder().encode(body).length <= KEEPALIVE_LIMIT_BYTES;
}

/**
 * Takes the blob ids the server answered a save with. `sent` is what the save
 * carried and `answered` what came back, in the same order; a file is matched
 * by its place and, when the places do not agree, by its name. A file still
 * uploading, or added after the save began, is left as it is.
 */
export function adoptAttachments<T extends { blobId?: string; name: string }>(
  current: T[],
  sent: Array<{ blobId: string; name: string }>,
  answered: Array<{ blobId: string; name: string }>
): T[] {
  const taken = new Set<number>();
  return current.map((a) => {
    if (!a.blobId) return a;
    let at = sent.findIndex((s, i) => !taken.has(i) && s.blobId === a.blobId);
    if (at < 0) return a;
    taken.add(at);
    if (answered[at]?.name !== sent[at].name) {
      const byName = answered.findIndex((r) => r.name === sent[at].name);
      if (byName < 0) return a;
      at = byName;
    }
    const next = answered[at];
    return next && next.blobId !== a.blobId ? { ...a, blobId: next.blobId } : a;
  });
}

/** The title of a message being written, which is also the name of its panel and the heading of its page. */
export function composeTitle(w: { inReplyTo?: string; forwardOf?: string }): 'New message' | 'Reply' | 'Forward' {
  if (w.forwardOf) return 'Forward';
  if (w.inReplyTo) return 'Reply';
  return 'New message';
}

/** An address on the From line that the person may no longer send as. */
export function fromGone(from: string, options: string[]): boolean {
  return !!from && options.length > 0 && !options.some((o) => o.toLowerCase() === from.toLowerCase());
}
