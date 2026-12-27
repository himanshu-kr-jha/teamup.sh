import { describe, expect, it } from 'vitest';
import { rowSender, senderLook } from './senders';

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
