import { describe, expect, it } from 'vitest';
import {
  estimateLine,
  fileLine,
  fileProblem,
  gmailFormProblem,
  importProgress,
  imapFormProblem,
  importStateTone,
  notCopiedLabel,
  PRESETS,
  problemWords,
  roomLine,
  uploadLine,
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
    // AV-14: a message the virus scanner refused is one not copied too.
    expect(notCopiedLabel({ tooLarge: 0, unreadable: 0, infected: 1 } as MailImport)).toBe('Show 1 message not copied');
    expect(problemWords({ reason: 'infected', folder: 'INBOX', size: 1, subject: 'x', signature: 'Win.Test', sentence: 'Not copied: it carries a virus (Win.Test).' })).toBe(
      'Not copied: it carries a virus (Win.Test).'
    );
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

describe('fileProblem', () => {
  it('takes an .mbox, a .zip or an .eml, in any case', () => {
    for (const name of ['All mail Including Spam and Trash.mbox', 'takeout-20261229T000000Z-001.zip', 'one.eml', 'OLD.MBX', 'Inbox.MBOX']) {
      expect(fileProblem({ name, size: 1024 })).toBeNull();
    }
  });
  it('says which files it takes', () => {
    expect(fileProblem({ name: 'Outlook.pst', size: 1024 })).toBe('Choose a .mbox, .zip or .eml file. Outlook files (.pst) are not read; export the mail as .mbox from Thunderbird.');
    expect(fileProblem({ name: 'notes.txt', size: 1024 })).toBe('Choose a .mbox, .zip or .eml file.');
  });
  it('refuses an empty file and one past 50 GB', () => {
    expect(fileProblem({ name: 'a.mbox', size: 0 })).toBe('That file is empty.');
    expect(fileProblem({ name: 'a.zip', size: 50 * 1024 ** 3 })).toBeNull();
    expect(fileProblem({ name: 'a.zip', size: 51 * 1024 ** 3 })).toBe('That file is 51 GB; the largest TeamUp brings in is 50 GB. Split it and upload the parts.');
  });
});

describe('fileLine and uploadLine', () => {
  it('says the file and its size', () => {
    expect(fileLine('takeout.zip', 3.1 * 1024 ** 3)).toBe('takeout.zip, 3.1 GB.');
  });
  it('says how far the upload is', () => {
    expect(uploadLine(0)).toBe('Uploading, 0%');
    expect(uploadLine(42)).toBe('Uploading, 42%');
    expect(uploadLine(100)).toBe('Uploading, 100%');
  });
});

describe('importProgress', () => {
  const base: MailImport = {
    id: 'i',
    mailboxId: 'm',
    source: 'imap',
    sourceAddress: 'a@old.test',
    options: { trash: false, markRead: false },
    state: 'running',
    sentence: '',
    estimateCount: 0,
    estimateBytes: 0,
    found: 0,
    written: 0,
    duplicates: 0,
    tooLarge: 0,
    unreadable: 0,
    bytesWritten: 0,
    createdAt: '',
    mine: true,
  };
  it('counts messages against the estimate for a server', () => {
    expect(importProgress({ ...base, estimateCount: 200, written: 40, duplicates: 10 })).toBe(25);
    expect(importProgress({ ...base, estimateCount: 10, found: 20, written: 5 })).toBe(25);
    expect(importProgress({ ...base, estimateCount: 0 })).toBeNull();
  });
  it('measures a file by the bytes of mail read, never 100 until Done', () => {
    const file = { ...base, source: 'file' as const, estimateBytes: 1000 };
    expect(importProgress({ ...file, bytesWritten: 250, found: 3, written: 3 })).toBe(25);
    expect(importProgress({ ...file, bytesWritten: 1200, found: 9, written: 9 })).toBe(99);
    expect(importProgress({ ...file, estimateBytes: 0 })).toBeNull();
  });
});
