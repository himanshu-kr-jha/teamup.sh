import { describe, expect, it } from 'vitest';
import {
  CALL_TITLE_TOPIC,
  callName,
  callTabTitle,
  callTitlePacket,
  callTitleProblem,
  cleanCallTitle,
  firstNameOf,
  MAX_CALL_TITLE,
} from './callTitle';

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

// product-gaps-dec section 6, criterion 3: a guest learns a rename from a data
// packet the server sends into the room, and believes nobody else.
describe('callTitlePacket', () => {
  const packet = (body: unknown) => new TextEncoder().encode(JSON.stringify(body));

  it('takes the new name from the server, on its own topic', () => {
    expect(CALL_TITLE_TOPIC).toBe('teamup.call-title');
    expect(callTitlePacket(packet({ title: 'Budget review' }), undefined, 'teamup.call-title')).toBe('Budget review');
  });

  it('ignores the same packet from a participant', () => {
    expect(callTitlePacket(packet({ title: 'Hijacked' }), { identity: 'guest-1234' }, 'teamup.call-title')).toBeNull();
    expect(callTitlePacket(packet({ title: 'Hijacked' }), { identity: 'b5c0a0f6-0000-4000-8000-000000000001' }, 'teamup.call-title')).toBeNull();
  });

  it('ignores other topics', () => {
    expect(callTitlePacket(packet({ title: 'Chat' }), undefined, 'teamup.meeting-chat')).toBeNull();
    expect(callTitlePacket(packet({ title: 'No topic' }), undefined, undefined)).toBeNull();
  });

  it('ignores a packet that does not carry a name', () => {
    expect(callTitlePacket(new TextEncoder().encode('not json'), undefined, 'teamup.call-title')).toBeNull();
    expect(callTitlePacket(packet({ title: '' }), undefined, 'teamup.call-title')).toBeNull();
    expect(callTitlePacket(packet({ title: '   ' }), undefined, 'teamup.call-title')).toBeNull();
    expect(callTitlePacket(packet({ title: 42 }), undefined, 'teamup.call-title')).toBeNull();
    expect(callTitlePacket(packet({}), undefined, 'teamup.call-title')).toBeNull();
  });
});
