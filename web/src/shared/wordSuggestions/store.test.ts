import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

let stored: Map<string, string>;
beforeEach(() => {
  stored = new Map();
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => stored.get(k) ?? null,
    setItem: (k: string, v: string) => stored.set(k, v),
    removeItem: (k: string) => stored.delete(k),
    key: (i: number) => [...stored.keys()][i] ?? null,
    get length() {
      return stored.size;
    },
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

describe('what word suggestions keep', () => {
  it('is under the person, and is there again in a new page', async () => {
    const first = await import('./store');
    first.learnFrom('alice', 'plinth plinth GitHub');
    expect(first.learnedOf('bob').words.size).toBe(0);
    vi.resetModules();
    const later = await import('./store');
    expect(later.learnedOf('alice').words.get('plinth')!.count).toBe(2);
    expect(later.learnedOf('alice').words.get('github')!.form).toBe('GitHub');
    expect(later.learnedOf('alice').pairs.get('plinth')!.get('github')!.count).toBe(1);
  });

  it('adds to what another tab has learned since', async () => {
    const { learnFrom, learnedOf, serialize } = await import('./store');
    const { emptyLearned, learn } = await import('./engine');
    learnFrom('alice', 'plinth');
    stored.set('teamup.words.alice', serialize(learn(emptyLearned(), 'zebra', Date.now())));
    learnFrom('alice', 'quokka');
    expect([...learnedOf('alice').words.keys()]).toEqual(['zebra', 'quokka']);
  });

  it('stays when they sign out', async () => {
    const { learnFrom } = await import('./store');
    const { endLocalSession } = await import('@/features/auth/session');
    learnFrom('alice', 'plinth');
    stored.set('teamup.upload.x', '1');
    await endLocalSession({ clearStore() {}, clearQueries() {}, clearOfflineCache: async () => {}, goToLogin() {} });
    expect([...stored.keys()]).toEqual(['teamup.words.alice']);
  });

  it('can be cleared, and learns nothing while off', async () => {
    const { forgetWords, learnFrom, learnedOf, setSuggestions, suggestionsOn } = await import('./store');
    learnFrom('alice', 'plinth');
    forgetWords('alice');
    expect(learnedOf('alice').words.size).toBe(0);
    expect(stored.size).toBe(0);
    setSuggestions(false);
    expect(suggestionsOn()).toBe(false);
    learnFrom('alice', 'plinth');
    expect(learnedOf('alice').words.size).toBe(0);
    setSuggestions(true);
    expect(stored.size).toBe(0);
  });

  it('starts again from something it cannot read', async () => {
    const { parse } = await import('./store');
    for (const raw of ['{', '[]', '{"v":2}', '{"v":1,"words":[["a",["x"]]],"pairs":[]}', 'null']) {
      expect(parse(raw).words.size, raw).toBe(0);
    }
  });

  it('works for this tab where storage is refused', async () => {
    const refuse = () => {
      throw new Error('SecurityError');
    };
    vi.stubGlobal('localStorage', { getItem: refuse, setItem: refuse, removeItem: refuse });
    const { learnFrom, learnedOf } = await import('./store');
    learnFrom('alice', 'plinth');
    learnFrom('alice', 'plinth');
    expect(learnedOf('alice').words.get('plinth')!.count).toBe(2);
  });
});
