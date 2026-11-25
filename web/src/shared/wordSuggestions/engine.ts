import { COMMON_PAIRS, COMMON_WORDS } from './commonWords';

/**
 * Guessing the word somebody is typing, or the one that comes next, from the
 * messages they have sent. Pure: what was learned comes in and goes out, and
 * useWordSuggestions and store.ts do the rest.
 */

/** How often something was used, the day it last was, and how it is written if not in small letters. */
export interface Use {
  count: number;
  day: number;
  form?: string;
}

/** Words by their small-letter form, and what followed each of them. */
export interface Learned {
  words: Map<string, Use>;
  pairs: Map<string, Map<string, Use>>;
}

export const emptyLearned = (): Learned => ({ words: new Map(), pairs: new Map() });

export const SUGGESTIONS = 3;
/** Past these the least useful are forgotten, so storage stays small. */
export const MAX_WORDS = 4000;
export const MAX_PAIRS = 6000;

const DAY_MS = 24 * 60 * 60 * 1000;
const HALF_LIFE_DAYS = 60;
const MAX_WORD_LENGTH = 24;

const WORD = /^[\p{L}\p{M}]+(?:['-][\p{L}\p{M}]+)*$/u;
/** A message about one of these may hold a secret, so nothing in it is learned. */
const SECRET = /\b(?:password|passwd|passphrase|passcode|pwd|otp|pin|secret|token|credentials?|cvv|api[ _-]?key|private[ _-]?key)s?\b/i;
const RANK = new Map(COMMON_WORDS.map((w, i) => [w.toLowerCase(), i]));
const COMMON_FORM = new Map(COMMON_WORDS.map((w) => [w.toLowerCase(), w]));

const today = (now: number) => Math.floor(now / DAY_MS);
const plainQuotes = (text: string) => text.replace(/[’‘]/g, "'");

/** Letters only, and not a jumble of small and capital ones as a key or a password is. */
function isWord(token: string): boolean {
  return token.length <= MAX_WORD_LENGTH && WORD.test(token) && (token.match(/\p{Ll}\p{Lu}/gu)?.length ?? 0) <= 2;
}

/** The words of a message worth learning; null where the run of words is broken. */
function wordsOf(message: string): Array<{ text: string; starts: boolean } | null> {
  if (SECRET.test(message)) return [];
  const out: Array<{ text: string; starts: boolean } | null> = [];
  const prose = plainQuotes(message).replace(/```[\s\S]*?(?:```|$)/g, ' \n ').replace(/`[^`\n]*`/g, ' ` ');
  for (const line of prose.split('\n')) {
    // A quoted line is somebody else's words.
    if (/^\s*>/.test(line)) continue;
    let starts = true;
    for (const raw of line.split(/\s+/)) {
      if (raw === '') continue;
      const token = raw.replace(/^["'“”([{*_~]+/, '').replace(/["'“”)\]}*_~,.!?:;…]+$/, '');
      if (!isWord(token)) {
        // An address, a number, a name after @, a path: not a word, and what follows it is not a pair.
        out.push(null);
        starts = false;
        continue;
      }
      out.push({ text: token, starts });
      starts = /[.!?…]["'”)\]}*_~]*$/.test(raw);
      if (/[,.!?:;…]["'”)\]}*_~]*$/.test(raw)) out.push(null);
    }
    out.push(null);
  }
  return out;
}

/** How it is written, from one use of it; the start of a sentence says nothing about capitals. */
function formFrom(text: string, starts: boolean, before: string | undefined): string | undefined {
  const lower = text.toLowerCase();
  if (text === lower) return undefined;
  const onlyFirst = text === lower[0].toUpperCase() + lower.slice(1);
  return starts && onlyFirst ? before : text;
}

/** What is known once this message has been sent too. */
export function learn(known: Learned, message: string, now: number): Learned {
  const day = today(now);
  const words = new Map(known.words);
  const pairs = new Map(known.pairs);
  const copied = new Set<string>();
  let previous: string | null = null;
  for (const word of wordsOf(message)) {
    if (!word) {
      previous = null;
      continue;
    }
    const key = word.text.toLowerCase();
    if (key.length > 1) {
      const old = words.get(key);
      const form = formFrom(word.text, word.starts, old?.form);
      words.set(key, { count: (old?.count ?? 0) + 1, day, ...(form ? { form } : {}) });
    }
    if (previous) {
      if (!copied.has(previous)) {
        copied.add(previous);
        pairs.set(previous, new Map(pairs.get(previous)));
      }
      const after = pairs.get(previous)!;
      after.set(key, { count: (after.get(key)?.count ?? 0) + 1, day });
    }
    previous = key;
  }
  return prune({ words, pairs }, now);
}

function weight(use: Use, now: number): number {
  return use.count * Math.pow(0.5, Math.max(0, today(now) - use.day) / HALF_LIFE_DAYS);
}

/** The least useful forgotten, once there are too many to keep. */
export function prune(known: Learned, now: number, maxWords = MAX_WORDS, maxPairs = MAX_PAIRS): Learned {
  let { words, pairs } = known;
  if (words.size > maxWords) {
    const kept = [...words].sort((a, b) => weight(b[1], now) - weight(a[1], now)).slice(0, Math.floor(maxWords * 0.9));
    words = new Map(kept);
  }
  let total = 0;
  for (const after of pairs.values()) total += after.size;
  if (total > maxPairs) {
    const all = [...pairs].flatMap(([first, after]) => [...after].map(([next, use]) => ({ first, next, use })));
    all.sort((a, b) => weight(b.use, now) - weight(a.use, now));
    pairs = new Map();
    for (const { first, next, use } of all.slice(0, Math.floor(maxPairs * 0.9))) {
      if (!pairs.has(first)) pairs.set(first, new Map());
      pairs.get(first)!.set(next, use);
    }
  }
  return { words, pairs };
}

export interface Suggestions {
  /** Where the typed start of the word begins; the caret itself for a word not started. */
  from: number;
  words: string[];
}

const NONE: Suggestions = { from: 0, words: [] };
const PARTIAL = /(?:^|[\s"'“([{*_~])([\p{L}\p{M}]+(?:'[\p{L}\p{M}]*)?)$/u;
const PREVIOUS = /(?:^|[\s"'“([{*_~])([\p{L}\p{M}]+(?:['-][\p{L}\p{M}]+)*) +$/u;

/** Written as what is being typed is: a capital first letter, or all capitals. */
function matchCase(word: string, typed: string): string {
  if (typed.length > 1 && typed === typed.toUpperCase() && typed !== typed.toLowerCase()) return word.toUpperCase();
  const first = typed[0];
  if (first !== first.toLowerCase()) return first + word.slice(1);
  return word;
}

/**
 * The words to offer with the caret here, best first. Nothing in code, in an
 * address or a name, or in the middle of a word. A word learned is offered
 * once it has been used twice, so one slip of the keys is not repeated back.
 */
export function suggest(text: string, caret: number, known: Learned, now: number): Suggestions {
  const next = text[caret];
  if (next !== undefined && !/[\s.,!?;:)\]}"”]/.test(next)) return NONE;
  const before = plainQuotes(text.slice(0, caret));
  const line = before.slice(before.lastIndexOf('\n') + 1);
  if ((before.match(/```/g)?.length ?? 0) % 2 === 1 || (line.match(/`/g)?.length ?? 0) % 2 === 1) return NONE;

  const typed = PARTIAL.exec(line)?.[1] ?? '';
  const start = line.length - typed.length;
  if (typed === '' && !/ $/.test(line)) return NONE;
  const previous = PREVIOUS.exec(line.slice(0, start))?.[1]?.toLowerCase();
  const prefix = typed.toLowerCase();
  if (typed === '' && !previous) return NONE;

  const scores = new Map<string, number>();
  const add = (word: string, score: number) => {
    if (word.length > prefix.length && word.startsWith(prefix)) scores.set(word, (scores.get(word) ?? 0) + score);
  };
  const usable = (word: string, use: Use) => use.count >= 2 || RANK.has(word);

  if (previous) {
    for (const [word, use] of known.pairs.get(previous) ?? []) {
      const own = known.words.get(word);
      if (use.count >= 2 || (own && usable(word, own) && typed !== '')) add(word, 5 * weight(use, now));
    }
    // Own-property only: "constructor" is a word too.
    const usual = Object.prototype.hasOwnProperty.call(COMMON_PAIRS, previous) ? COMMON_PAIRS[previous] : [];
    usual.forEach((word, i) => add(word, 3 - i * 0.5));
  }
  // One letter says little, so on its own it only narrows what usually comes next.
  if (prefix.length >= 2) {
    for (const [word, use] of known.words) if (usable(word, use)) add(word, weight(use, now));
    for (const [word, rank] of RANK) add(word, 1 - rank / RANK.size);
  }

  const words = [...scores]
    .sort((a, b) => b[1] - a[1] || a[0].length - b[0].length || a[0].localeCompare(b[0]))
    .slice(0, SUGGESTIONS)
    .map(([word]) => {
      const form = known.words.get(word)?.form ?? COMMON_FORM.get(word) ?? word;
      return typed === '' ? form : matchCase(form, typed);
    });
  return { from: caret - typed.length, words };
}

/** The text a suggestion puts in from `from` to the caret: the word, and the space after it. */
export function insertion(word: string, text: string, caret: number): string {
  return text[caret] === ' ' ? word : `${word} `;
}
