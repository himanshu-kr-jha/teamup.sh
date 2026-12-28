import { describe, expect, it } from 'vitest';
import { logoBox, rowSender, senderLook, unconfirmedNote } from './senders';

// Sender pictures (.scratch/mail/spec.md, "Sender pictures and BIMI"): the
// server says who a sender is; the screen only draws it, and never draws a
// picture from anywhere but this server.

const LOGO = '/api/branding/logo?v=abc123';

describe('senderLook', () => {
  it('draws a colleague with their TeamUp picture', () => {
    expect(senderLook({ name: 'Asha Patel', address: 'asha@example.com', picture: '/api/users/u1/avatar?v=1' }, LOGO)).toEqual({
      kind: 'picture',
      src: '/api/users/u1/avatar?v=1',
    });
  });
  it('draws the organization with its logo', () => {
    expect(senderLook({ name: 'Orders', address: 'orders@example.com', organization: true }, LOGO)).toEqual({ kind: 'logo', src: LOGO });
  });
  it("draws the organization with TeamUp's mark when it has no logo", () => {
    expect(senderLook({ address: 'noreply@example.com', organization: true }, '')).toEqual({ kind: 'logo', src: null });
    expect(senderLook({ address: 'noreply@example.com', organization: true }, undefined)).toEqual({ kind: 'logo', src: null });
  });
  it('draws everybody else with initials', () => {
    expect(senderLook({ name: 'Priya Outside', address: 'priya@outside.test' }, LOGO)).toEqual({ kind: 'initials' });
    expect(senderLook(undefined, LOGO)).toEqual({ kind: 'initials' });
  });
  it('never draws a picture from outside, whatever it is told', () => {
    for (const picture of ['https://pictures.outside.test/a.png', '//pictures.outside.test/a.png', 'javascript:alert(1)', 'data:image/png;base64,AAAA', '']) {
      expect(senderLook({ name: 'X', address: 'x@example.com', picture }, LOGO)).toEqual({ kind: 'initials' });
    }
  });
  it('lets the organization win over a picture', () => {
    expect(senderLook({ address: 'orders@example.com', organization: true, picture: '/api/users/u1/avatar?v=1' }, LOGO).kind).toBe('logo');
  });
});

describe('rowSender', () => {
  it('is the first person of the conversation, as the row names them first', () => {
    const asha = { name: 'Asha Patel', address: 'asha@example.com' };
    expect(rowSender([asha, { address: 'ravi@example.com' }])).toBe(asha);
  });
  it('is nobody for a conversation with no sender', () => {
    expect(rowSender([])).toBeUndefined();
    expect(rowSender(undefined)).toBeUndefined();
  });
});

describe('logoBox', () => {
  it('fits a square logo inside the disc with room around it', () => {
    const box = logoBox(1);
    expect(box.width).toBeCloseTo(box.height, 5);
    expect(box.width).toBeGreaterThan(60);
    expect(box.width).toBeLessThan(70.8);
  });
  it('lets a wide logo use nearly the whole width, so it stays readable', () => {
    const box = logoBox(4);
    expect(box.width).toBeGreaterThan(85);
    expect(box.width / box.height).toBeCloseTo(4, 5);
  });
  it('keeps every corner of the logo inside the circle', () => {
    for (const aspect of [0.25, 0.5, 1, 1.5, 3, 4]) {
      const { width, height } = logoBox(aspect);
      expect(Math.hypot(width, height)).toBeLessThanOrEqual(100);
    }
  });
  it('takes an unknown shape as square', () => {
    expect(logoBox(NaN)).toEqual(logoBox(1));
    expect(logoBox(0)).toEqual(logoBox(1));
  });
});

describe('unconfirmedNote', () => {
  it('says whose address could not be confirmed', () => {
    expect(unconfirmedNote({ name: 'Asha Patel', address: 'asha@example.com', unconfirmed: true })).toBe('Could not confirm this came from Asha Patel.');
    expect(unconfirmedNote({ address: 'noreply@example.com', unconfirmed: true })).toBe('Could not confirm this came from noreply@example.com.');
  });
  it('says nothing about a sender the server confirmed, or does not know', () => {
    expect(unconfirmedNote({ name: 'Asha Patel', address: 'asha@example.com' })).toBe('');
    expect(unconfirmedNote(undefined)).toBe('');
  });
});
