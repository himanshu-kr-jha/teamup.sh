import { describe, expect, it } from 'vitest';
import { COMMON_PAIRS, COMMON_WORDS } from './commonWords';
import { emptyLearned, insertion, learn, MAX_WORDS, prune, suggest, type Learned } from './engine';

const NOW = Date.UTC(2026, 10, 25, 6);
const DAY = 24 * 60 * 60 * 1000;
const after = (...messages: string[]) => messages.reduce<Learned>((known, m) => learn(known, m, NOW), emptyLearned());
const offered = (text: string, known: Learned = emptyLearned(), now = NOW) => suggest(text, text.length, known, now).words;

describe('suggesting from everyday words', () => {
  it('completes a word once two letters are typed, three at most', () => {
    expect(offered('can you plea')).toEqual(['please']);
    expect(offered('th')).toHaveLength(3);
    expect(offered('t')).toEqual([]);
    expect(offered('')).toEqual([]);
  });

  it('offers what usually comes next after a space', () => {
    expect(offered('thank ')).toEqual(['you']);
    expect(offered('let me ')).toEqual(['know']);
    expect(offered('good m')).toEqual(['morning']);
    expect(offered('xylophone ')).toEqual([]);
  });

  it('follows the capitals being typed', () => {
    expect(offered('Plea')).toEqual(['Please']);
    expect(offered('PLEA')).toEqual(['PLEASE']);
    expect(offered('on Tues')).toEqual(['Tuesday']);
  });

  it('reads both kinds of apostrophe', () => {
    expect(offered("we could")).toContain("couldn't");
    expect(offered('couldn’')).toEqual(["couldn't"]);
  });

  it('stays out of names, addresses, code and the middle of words', () => {
    for (const text of ['@plea', '#plea', 'https://plea', 'a.b/plea', '`plea', '```\nplea', 'x2plea', 'plea2']) {
      expect(offered(text), text).toEqual([]);
    }
    expect(suggest('please', 4, emptyLearned(), NOW).words).toEqual([]);
    expect(suggest('plea now', 4, emptyLearned(), NOW).words).toEqual(['please']);
    // Out of the code again.
    expect(offered('`x` plea')).toEqual(['please']);
  });

  it('has a list with no repeats, and pairs that are plain words', () => {
    expect(new Set(COMMON_WORDS).size).toBe(COMMON_WORDS.length);
    expect(Object.keys(COMMON_PAIRS).every((w) => /^[a-z']+$/.test(w))).toBe(true);
    // A word that is also a property of every object.
    expect(offered('constructor ')).toEqual([]);
  });
});

describe('learning from sent messages', () => {
  it('offers a new word once it has been used twice, and puts it first', () => {
    expect(offered('the plin', after('check the plinth'))).toEqual([]);
    expect(offered('the plin', after('check the plinth', 'plinth is ready'))).toEqual(['plinth']);
    expect(offered('pl', after('plinth', 'plinth', 'plinth'))[0]).toBe('plinth');
  });

  it('offers what this person says next', () => {
    const known = after('deploy on friday evening', 'we deploy on friday evening');
    expect(offered('deploy ', known)).toEqual(['on']);
    expect(offered('friday ', known)).toEqual(['evening']);
    // One letter is enough when the word before points at it.
    expect(offered('deploy o', known)).toEqual(['on']);
  });

  it('does not join words across a sentence, a comma or a line', () => {
    const known = after('alpha beta. gamma, delta\nepsilon', 'alpha beta. gamma, delta\nepsilon');
    expect([...known.pairs.keys()]).toEqual(['alpha']);
  });

  it('remembers how a name is written, not the capital a sentence starts with', () => {
    const known = after('ask Cognecto about the GitHub plinth', 'Plinth from Cognecto on GitHub');
    expect(offered('cogn', known)).toEqual(['Cognecto']);
    expect(offered('gith', known)).toEqual(['GitHub']);
    expect(offered('plin', known)).toEqual(['plinth']);
  });

  it('learns Hindi and Hinglish as it finds them', () => {
    const known = after('kal milte hain', 'kal milte hain', 'धन्यवाद दोस्त', 'धन्यवाद दोस्त');
    expect(offered('kal ', known)).toEqual(['milte']);
    expect(offered('धन्', known)).toEqual(['धन्यवाद']);
  });

  it('skips code, addresses, numbers, names after @, quotes and anything that looks like a key', () => {
    const known = after(
      'see https://example.com/zebra and me@zebra.com `zebra` @zebra 4471zebra TEA-12 aBcDeFgH zebra_zebra\n> quoted zebra\n```\nzebra\n```'
    );
    expect([...known.words.keys()].sort()).toEqual(['and', 'see']);
  });

  it('learns nothing from a message about a secret', () => {
    for (const m of ['the password is correcthorse', 'OTP\ncorrecthorse', 'new API key correcthorse', 'my pin correcthorse']) {
      expect(after(m, m).words.size, m).toBe(0);
    }
  });

  it('lets old habits fade', () => {
    const old = [...Array(5)].reduce<Learned>((k) => learn(k, 'plinth', NOW - 400 * DAY), emptyLearned());
    const known = learn(learn(old, 'plimsoll', NOW), 'plimsoll', NOW);
    expect(offered('pli', known)).toEqual(['plimsoll', 'plinth']);
  });

  it('forgets the least useful past the limit', () => {
    const words = new Map([...Array(MAX_WORDS + 1)].map((_, i) => [`w${i}`, { count: i === 0 ? 1 : 2, day: 20_000 }]));
    const kept = prune({ words, pairs: new Map() }, NOW).words;
    expect(kept.size).toBe(MAX_WORDS * 0.9);
    expect(kept.has('w0')).toBe(false);
    const pairs = new Map([['a', new Map([...Array(20)].map((_, i) => [`n${i}`, { count: i + 1, day: 20_000 }]))]]);
    const keptPairs = prune({ words: new Map(), pairs }, NOW, 10, 10).pairs.get('a')!;
    expect(keptPairs.size).toBe(9);
    expect(keptPairs.has('n19')).toBe(true);
  });

  it('leaves what was known before as it was', () => {
    const before = after('alpha beta');
    learn(before, 'alpha beta', NOW);
    expect(before.words.get('alpha')!.count).toBe(1);
    expect(before.pairs.get('alpha')!.get('beta')!.count).toBe(1);
  });
});

describe('what a suggestion puts in', () => {
  it('is the word and a space, unless one is there', () => {
    expect(insertion('please', 'plea', 4)).toBe('please ');
    expect(insertion('please', 'plea now', 4)).toBe('please');
  });
});
