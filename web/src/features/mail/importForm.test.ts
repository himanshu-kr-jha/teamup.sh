import { describe, expect, it } from 'vitest';
import {
  estimateLine,
  gmailFormProblem,
  imapFormProblem,
  importStateTone,
  notCopiedLabel,
  PRESETS,
  roomLine,
  type MailImport,
} from './importForm';

describe('estimateLine', () => {
  it('says how many messages and how much', () => {
    expect(estimateLine(4210, 3.1 * 1024 ** 3)).toMatch(/^About 4,210 messages, 3\.1 GB\.$/);
    expect(estimateLine(1, 12 * 1024)).toBe('About 1 message, 12 KB.');
  });
  it('says plainly when there is nothing', () => {
    expect(estimateLine(0, 0)).toBe('There is no mail to copy.');
  });
  it('leaves the size out when only a count is known', () => {
    expect(estimateLine(12, 0)).toBe('About 12 messages.');
  });
});

describe('gmailFormProblem', () => {
  it('needs an address with an @ and an app password', () => {
    expect(gmailFormProblem({ address: '', password: 'abcd efgh ijkl mnop' })).toBe('Type the old Gmail address.');
    expect(gmailFormProblem({ address: 'asha', password: 'abcd efgh ijkl mnop' })).toBe('Type the old Gmail address.');
    expect(gmailFormProblem({ address: 'asha@gmail.com', password: '' })).toBe('Type the app password Google made for you.');
  });
  it('takes an app password with its spaces', () => {
    expect(gmailFormProblem({ address: 'asha@gmail.com', password: 'abcd efgh ijkl mnop' })).toBeNull();
  });
});

describe('imapFormProblem', () => {
  it('needs the address, server, port and password', () => {
    const ok = { address: 'a@old.test', host: 'imap.old.test', port: '993', password: 'x' };
    expect(imapFormProblem(ok)).toBeNull();
    expect(imapFormProblem({ ...ok, address: '' })).toBe('Type the old address.');
    expect(imapFormProblem({ ...ok, host: ' ' })).toBe('Type the old mail server, such as imap.example.com.');
    expect(imapFormProblem({ ...ok, port: '0' })).toBe('Type the server port, usually 993.');
    expect(imapFormProblem({ ...ok, port: 'abc' })).toBe('Type the server port, usually 993.');
    expect(imapFormProblem({ ...ok, password: '' })).toBe('Type the password of the old address.');
  });
});

describe('PRESETS', () => {
  it('fills the server for the usual services and warns about Outlook.com', () => {
    expect(PRESETS.find((p) => p.id === 'zoho')?.host).toBe('imap.zoho.com');
    expect(PRESETS.find((p) => p.id === 'yahoo')?.host).toBe('imap.mail.yahoo.com');
    const outlook = PRESETS.find((p) => p.id === 'outlook');
    expect(outlook?.note).toBe("Outlook.com needs your organization's Microsoft connection or a file.");
    expect(PRESETS.find((p) => p.id === 'other')?.host).toBe('');
  });
});

describe('importStateTone and notCopiedLabel', () => {
  it('marks what needs the person', () => {
    expect(importStateTone('needs_you')).toBe('warn');
    expect(importStateTone('failed')).toBe('bad');
    expect(importStateTone('done')).toBe('good');
    expect(importStateTone('running')).toBe('busy');
    expect(importStateTone('paused')).toBe('busy');
  });
  it('labels the list of messages not copied', () => {
    const im = { tooLarge: 1, unreadable: 0 } as MailImport;
    expect(notCopiedLabel(im)).toBe('Show 1 message not copied');
    expect(notCopiedLabel({ tooLarge: 1, unreadable: 2 } as MailImport)).toBe('Show 3 messages not copied');
    expect(notCopiedLabel({ tooLarge: 0, unreadable: 0 } as MailImport)).toBeNull();
  });
});

describe('roomLine', () => {
  it('says how much room is left beside the estimate', () => {
    expect(roomLine(6.4 * 1024 ** 3, 3.1 * 1024 ** 3, true)).toEqual({ line: 'You have 6.4 GB free.', over: false });
    expect(roomLine(6.4 * 1024 ** 3, 3.1 * 1024 ** 3, false)).toEqual({
      line: 'This mailbox has 6.4 GB free.',
      over: false,
    });
  });
  it('warns when the old mail is larger than the room', () => {
    const r = roomLine(1024 ** 3, 3 * 1024 ** 3, true);
    expect(r?.over).toBe(true);
    expect(r?.line).toBe('You have 1 GB free.');
  });
  it('says nothing when the mailbox has no limit', () => {
    expect(roomLine(undefined, 3 * 1024 ** 3, true)).toBeNull();
  });
});
