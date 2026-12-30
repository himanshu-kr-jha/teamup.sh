/**
 * Puts two server timestamps in time order, to the microsecond the server
 * keeps rather than the millisecond a JavaScript Date holds.
 *
 * Several messages forwarded together are written well inside one
 * millisecond. Compared as Dates they tied, and the tie went to whichever had
 * the smaller random id, so "first, second, file" could show as "first,
 * file, second". The server orders them by its own clock, and so does this.
 *
 * Returns below zero when `a` is earlier, above when later, zero when the
 * same moment. A timestamp that does not parse counts as the earliest.
 */
export function compareInstants(a: string | undefined, b: string | undefined): number {
  const [am, af] = parts(a);
  const [bm, bf] = parts(b);
  return am - bm || af - bf;
}

/**
 * Time order, then the id for messages written in the very same instant: the
 * order the server gives them, so the list never reshuffles between renders.
 */
export function byInstantThenId<T extends { id: string; createdAt?: string }>(a: T, b: T): number {
  return compareInstants(a.createdAt, b.createdAt) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

/** The whole milliseconds, then the nanoseconds past them. */
function parts(iso: string | undefined): [number, number] {
  const ms = iso ? Date.parse(iso) : NaN;
  if (Number.isNaN(ms)) return [-Infinity, 0];
  // The fraction of a second as written ("…:59.008618Z", "…:59.5+05:30"),
  // past the three digits a Date already holds.
  const fraction = /T\d{2}:\d{2}:\d{2}\.(\d+)/.exec(iso!)?.[1] ?? '';
  const beyond = fraction.padEnd(9, '0').slice(3, 9);
  return [ms, Number(beyond)];
}
