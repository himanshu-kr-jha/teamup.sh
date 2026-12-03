import { describe, expect, it } from 'vitest';
import { callName, callTabTitle, callTitleProblem, cleanCallTitle, firstNameOf, MAX_CALL_TITLE } from './callTitle';

describe('callName', () => {
  it('is the name the server worked out for you', () => {
    expect(callName({ displayTitle: 'Call with Bob Builder' })).toBe('Call with Bob Builder');
    expect(callName({ displayTitle: '#design call', title: undefined })).toBe('#design call');
  });

  it('falls back to the typed title, then to a plain word, never "Untitled"', () => {
    expect(callName({ title: ' Release planning ' })).toBe('Release planning');
    expect(callName({ displayTitle: '  ', title: '' })).toBe('Call');
    expect(callName(undefined)).toBe('Call');
    expect(callName(null, 'this call')).toBe('this call');
  });
});

describe('renaming', () => {
  it('cleans a name the way the server keeps it', () => {
    expect(cleanCallTitle('  Budget\n\treview   with  Acme ')).toBe('Budget review with Acme');
  });

  it('refuses nothing and too much', () => {
    expect(callTitleProblem('')).toBe('Give the call a name');
    expect(callTitleProblem('x'.repeat(MAX_CALL_TITLE))).toBeUndefined();
    // Counted in characters, as the server counts them, not UTF-16 units.
    expect(callTitleProblem('\u{1F680}'.repeat(MAX_CALL_TITLE))).toBeUndefined();
    expect(callTitleProblem('x'.repeat(MAX_CALL_TITLE + 1))).toBe(`At most ${MAX_CALL_TITLE} characters`);
  });
});

describe('callTabTitle', () => {
  it('puts the call first, with a plain hyphen', () => {
    expect(callTabTitle('Call with Bob')).toBe('Call with Bob - TeamUp');
    expect(callTabTitle('')).toBe('TeamUp');
  });
});

describe('firstNameOf', () => {
  it('is the first word', () => {
    expect(firstNameOf('Alice Archer')).toBe('Alice');
    expect(firstNameOf('Zed')).toBe('Zed');
  });
});
