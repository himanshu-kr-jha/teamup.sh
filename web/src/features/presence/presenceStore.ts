import type { Message } from '@/shared/types/protocol';

/**
 * Who is around, for the people this tab shows.
 *
 * It used to read the whole organization again two seconds after anybody's
 * socket opened or closed, in every open tab, which made presence the
 * server's main work: three quarters of all requests at 500 tabs. Now:
 *
 * - Components say which people they show (`watch`). The union goes to the
 *   server as `presence.subscribe`, and the server sends changes of those
 *   people only, gathered into `presence.batch` frames.
 * - A change carries the status to show, so it is put straight in place. Only
 *   what cannot be trusted is read again, one person at a time: a frame from an
 *   older server ("online"/"offline"), or leave judged on another date.
 * - The people newly shown are read once, in one request for all of them.
 * - After a reconnect, with changes missed while the socket was down, and every
 *   few minutes as a fallback, the people shown are read again, at a random
 *   moment so that tabs do not all ask at once.
 *
 * docs/PRESENCE.md has the whole design.
 */

export type PresenceStatus =
  | 'available'
  | 'away'
  | 'busy'
  | 'on_leave'
  /** @deprecated the server sends busy instead */
  | 'in_call'
  /** @deprecated the server sends away instead */
  | 'offline';

export interface Person {
  userId: string;
  name: string;
  status: PresenceStatus;
  /** What they wrote about it: "back on Monday", and so on. */
  note?: string;
  until?: string;
}

/** A change as the server announces it. */
export interface PresenceChange {
  userId: string;
  status: string;
  note?: string;
  until?: string;
  /** The date leave was judged on. */
  today?: string;
}

const SHOWN: ReadonlySet<string> = new Set(['available', 'away', 'busy', 'on_leave']);

export interface PresenceStoreOptions {
  /** Reads the people named, as the server's lookup does. */
  lookup: (ids: string[]) => Promise<Person[]>;
  /** The viewer's date, YYYY-MM-DD: what "on leave today" means here. */
  today: () => string;
  random?: () => number;
  /** How long changes to the set shown are gathered before going out. */
  settleMs?: number;
  /** The fallback read, on average; each wait is 80 % to 120 % of it. */
  fallbackMs?: number;
  /** After a reconnect, the read again waits a random part of this. */
  reconnectSpreadMs?: number;
}

/** The most ids in one lookup request. */
const LOOKUP_CHUNK = 500;

export class PresenceStore {
  private readonly opts: Required<PresenceStoreOptions>;
  private readonly people = new Map<string, Person>();
  private readonly counts = new Map<string, number>();
  private readonly listeners = new Set<() => void>();
  /** Ids to read at the next flush. */
  private readonly toRead = new Set<string>();
  /**
   * Ids of toRead that go out even with an answer on its way, because that
   * answer may be older than what happened since: a reconnect, a refresh, or
   * a change that cannot be trusted.
   */
  private readonly forced = new Set<string>();
  /** Ids asked about and not yet answered, with how many asks are open. */
  private readonly inFlight = new Map<string, number>();
  /** Ids whose entry may be out of date: not subscribed for a while. */
  private readonly stale = new Set<string>();
  /** The last change seen per id, against which an answer is judged. */
  private readonly changedAt = new Map<string, number>();
  private clock = 0;
  private version = 0;

  private send: ((ids: string[]) => void) | null = null;
  private sentKey: string | null = null;
  private everConnected = false;

  private flushTimer: ReturnType<typeof setTimeout> | undefined;
  private fallbackTimer: ReturnType<typeof setTimeout> | undefined;
  private reconnectTimer: ReturnType<typeof setTimeout> | undefined;
  private disposed = false;

  constructor(opts: PresenceStoreOptions) {
    this.opts = {
      random: Math.random,
      settleMs: 150,
      fallbackMs: 5 * 60_000,
      reconnectSpreadMs: 2_000,
      ...opts,
    };
    this.scheduleFallback();
  }

  // ---- what components use ------------------------------------------------

  /** Shows these people until the returned function is called. */
  watch(ids: Iterable<string>): () => void {
    const mine = [...new Set(ids)].filter(Boolean);
    for (const id of mine) {
      const n = this.counts.get(id) ?? 0;
      this.counts.set(id, n + 1);
      // Shown again while the first answer is on its way (a page swapping its
      // set of people) is not a reason to ask again.
      if (n === 0 && !this.inFlight.has(id) && (!this.people.has(id) || this.stale.has(id))) this.toRead.add(id);
    }
    if (mine.length) this.scheduleFlush();
    let done = false;
    return () => {
      if (done) return;
      done = true;
      for (const id of mine) {
        const n = (this.counts.get(id) ?? 1) - 1;
        if (n <= 0) this.counts.delete(id);
        else this.counts.set(id, n);
      }
      if (mine.length) this.scheduleFlush();
    };
  }

  get(userId: string | undefined | null): Person | undefined {
    return userId ? this.people.get(userId) : undefined;
  }

  /** Everybody known, which is everybody shown and some shown earlier. */
  all(): Person[] {
    return [...this.people.values()];
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  getVersion = (): number => this.version;

  /** Reads these people again now, or everybody shown. */
  refresh(ids?: string[]): void {
    for (const id of ids ?? this.watched()) this.readAgain(id);
    this.scheduleFlush(0);
  }

  // ---- what the socket feeds it ---------------------------------------------

  /** The socket is ready; `send` delivers a subscription. */
  connected(send: (ids: string[]) => void): void {
    this.send = send;
    this.sentKey = null;
    const reconnect = this.everConnected;
    this.everConnected = true;
    this.flush();
    if (reconnect) {
      // Whatever changed while the socket was down was not heard. Read again,
      // at a random moment: a restart reconnects every tab at once.
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = setTimeout(
        () => this.refresh(),
        Math.floor(this.opts.random() * this.opts.reconnectSpreadMs)
      );
    }
  }

  disconnected(): void {
    this.send = null;
    this.sentKey = null;
    clearTimeout(this.reconnectTimer);
  }

  /** A presence frame from the server, of either kind. */
  receive(msg: Message): void {
    if (msg.type === 'presence.batch') {
      const people = (msg.payload?.people ?? []) as PresenceChange[];
      this.applyChanges(people);
    } else if (msg.type === 'presence.changed') {
      if (msg.payload?.userId) this.applyChanges([msg.payload as PresenceChange]);
    }
  }

  dispose(): void {
    this.disposed = true;
    clearTimeout(this.flushTimer);
    clearTimeout(this.fallbackTimer);
    clearTimeout(this.reconnectTimer);
    this.listeners.clear();
  }

  // ---- inside ---------------------------------------------------------------

  private watched(): string[] {
    return [...this.counts.keys()];
  }

  private applyChanges(changes: PresenceChange[]): void {
    let changed = false;
    const today = this.opts.today();
    for (const c of changes) {
      if (!this.counts.has(c.userId)) {
        // Not shown here: an older server tells everybody about everybody.
        if (this.people.has(c.userId)) this.stale.add(c.userId);
        continue;
      }
      this.changedAt.set(c.userId, ++this.clock);
      if (!SHOWN.has(c.status) || (c.today && c.today !== today)) {
        // "online"/"offline" from an older server, or leave judged on a date
        // that is not ours: ask for this one person.
        this.readAgain(c.userId);
        continue;
      }
      const had = this.people.get(c.userId);
      this.people.set(c.userId, {
        userId: c.userId,
        name: had?.name ?? '',
        status: c.status as PresenceStatus,
        note: c.note || undefined,
        until: c.until || undefined,
      });
      this.stale.delete(c.userId);
      changed = true;
    }
    if (changed) this.bump();
    if (this.toRead.size) this.scheduleFlush();
  }

  private readAgain(id: string): void {
    this.toRead.add(id);
    this.forced.add(id);
  }

  private bump(): void {
    this.version++;
    for (const listener of [...this.listeners]) listener();
  }

  private scheduleFlush(delay = this.opts.settleMs): void {
    if (this.disposed) return;
    if (this.flushTimer !== undefined) {
      if (delay > 0) return;
      clearTimeout(this.flushTimer);
    }
    this.flushTimer = setTimeout(() => {
      this.flushTimer = undefined;
      this.flush();
    }, delay);
  }

  /** Sends the subscription if it changed, then reads whoever needs it. */
  private flush(): void {
    if (this.disposed) return;
    const ids = this.watched().sort();
    const key = ids.join(',');
    if (this.send && key !== this.sentKey) {
      // Whoever is no longer subscribed stops hearing changes, so their entry
      // is kept to draw with but read again if they are shown again.
      if (this.sentKey) {
        const now = new Set(ids);
        for (const id of this.sentKey.split(',')) if (!now.has(id)) this.stale.add(id);
      }
      this.sentKey = key;
      this.send(ids);
    }
    const read = [...this.toRead].filter((id) => this.counts.has(id) && (this.forced.has(id) || !this.inFlight.has(id)));
    this.toRead.clear();
    this.forced.clear();
    for (let i = 0; i < read.length; i += LOOKUP_CHUNK) void this.read(read.slice(i, i + LOOKUP_CHUNK));
  }

  private async read(ids: string[]): Promise<void> {
    const askedAt = this.clock;
    for (const id of ids) this.inFlight.set(id, (this.inFlight.get(id) ?? 0) + 1);
    let answer: Person[];
    try {
      answer = await this.opts.lookup(ids);
    } catch {
      return; // the fallback read tries again
    } finally {
      for (const id of ids) {
        const n = (this.inFlight.get(id) ?? 1) - 1;
        if (n <= 0) this.inFlight.delete(id);
        else this.inFlight.set(id, n);
      }
    }
    if (this.disposed) return;
    let changed = false;
    for (const p of answer) {
      // A change heard after asking is newer than this answer, except for
      // the name, which changes never carry.
      if ((this.changedAt.get(p.userId) ?? 0) > askedAt) {
        const had = this.people.get(p.userId);
        if (had && !had.name && p.name) {
          this.people.set(p.userId, { ...had, name: p.name });
          changed = true;
        }
        continue;
      }
      this.people.set(p.userId, { ...p, note: p.note || undefined, until: p.until || undefined });
      this.stale.delete(p.userId);
      changed = true;
    }
    if (changed) this.bump();
  }

  private scheduleFallback(): void {
    if (this.disposed) return;
    const wait = this.opts.fallbackMs * (0.8 + 0.4 * this.opts.random());
    this.fallbackTimer = setTimeout(() => {
      if (typeof document === 'undefined' || document.visibilityState !== 'hidden') this.refresh();
      else this.overdue = true;
      this.scheduleFallback();
    }, wait);
  }

  /** A fallback read skipped while the tab was hidden. */
  private overdue = false;

  /** The tab is visible again: make up a fallback read it skipped. */
  visible(): void {
    if (!this.overdue) return;
    this.overdue = false;
    this.refresh();
  }
}
