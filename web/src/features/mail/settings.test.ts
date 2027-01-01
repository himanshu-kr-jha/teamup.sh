import { describe, expect, it } from 'vitest';
import {
  addressKindNote,
  connectionSettings,
  connectionText,
  domainOf,
  groupSecret,
  labelProblem,
  localPartOf,
  mailUsageLine,
  mxSentence,
  turnOnLabel,
  unsavedLine,
} from './settings';

// TeamUp Mail stage 2, a person's mail settings and the Mailboxes card's words
// (.scratch/mail/spec.md section 2; .scratch/mail/stage-2-test-contract.md).

const MB = 1024 * 1024;
const GB = 1024 * MB;

const CONNECT = {
  imapHost: 'mail.cognecto.com',
  imapPort: 993,
  smtpHost: 'mail.cognecto.com',
  smtpPort: 465,
  smtpStartTlsPort: 587,
  username: 'asha.patel@example.com',
};

describe('app password grouping', () => {
  it('keeps the prefix whole and groups the rest in fours', () => {
    expect(groupSecret('app_abcdefgh12345678')).toBe('app_ abcd efgh 1234 5678');
  });

  it('leaves a short last group as it is', () => {
    expect(groupSecret('app_abcdefghij')).toBe('app_ abcd efgh ij');
  });

  it('groups a secret without the prefix from its first character', () => {
    expect(groupSecret('abcdefghi')).toBe('abcd efgh i');
  });

  it('removing the spaces gives the secret back', () => {
    const secret = 'app_Zx9Qw3Er7Ty1Ui5Op2As';
    expect(groupSecret(secret).replace(/ /g, '')).toBe(secret);
  });

  it('shows nothing for nothing', () => {
    expect(groupSecret('')).toBe('');
    expect(groupSecret('app_')).toBe('app_');
  });
});

describe('connection settings', () => {
  it('lists IMAP on 993 and SMTP on 465 with SSL/TLS, 587 with STARTTLS, and the address as user name', () => {
    const groups = connectionSettings(CONNECT);
    expect(groups.map((g) => g.title)).toEqual(['Incoming mail (IMAP)', 'Outgoing mail (SMTP)', 'Signing in']);
    const [imap, smtp, signIn] = groups;
    expect(imap.rows).toEqual([
      { label: 'Server', value: 'mail.cognecto.com', copy: 'Copy IMAP server' },
      { label: 'Port', value: '993', copy: 'Copy IMAP port' },
      { label: 'Security', value: 'SSL/TLS', copy: '' },
    ]);
    expect(smtp.rows.map((r) => r.value)).toEqual(['mail.cognecto.com', '465', 'SSL/TLS, or port 587 with STARTTLS']);
    expect(smtp.rows.map((r) => r.copy)).toEqual(['Copy SMTP server', 'Copy SMTP port', '']);
    expect(signIn.rows).toEqual([
      { label: 'User name', value: 'asha.patel@example.com', copy: 'Copy user name' },
      { label: 'Password', value: 'An app password from below', copy: '' },
    ]);
  });

  it('writes them as plain lines for copying all at once', () => {
    expect(connectionText(CONNECT)).toBe(
      [
        'IMAP server: mail.cognecto.com, port 993, SSL/TLS',
        'SMTP server: mail.cognecto.com, port 465, SSL/TLS (or port 587, STARTTLS)',
        'User name: asha.patel@example.com',
        'Password: an app password',
      ].join('\n')
    );
  });
});

describe('usage line', () => {
  it('says how much of the storage mail uses', () => {
    expect(mailUsageLine(120 * MB, 5 * GB)).toBe('Mail uses 120 MB of your 5 GB storage');
  });

  it('leaves the limit out when there is none', () => {
    expect(mailUsageLine(120 * MB, null)).toBe('Mail uses 120 MB of your storage');
  });

  it('counts an empty mailbox in bytes', () => {
    expect(mailUsageLine(0, 5 * GB)).toBe('Mail uses 0 bytes of your 5 GB storage');
    expect(mailUsageLine(1.5 * MB, 5 * GB)).toBe('Mail uses 1.5 MB of your 5 GB storage');
  });
});

describe('the other words', () => {
  it('notes an old address and not the main one', () => {
    expect(addressKindNote('old')).toBe('Old address, still delivering');
    expect(addressKindNote('main')).toBe('');
  });

  it('asks for a label of 1 to 60 characters', () => {
    expect(labelProblem('Phone')).toBe('');
    expect(labelProblem('   ')).toBe('Give it a label, such as Phone or Thunderbird.');
    expect(labelProblem('x'.repeat(60))).toBe('');
    expect(labelProblem('x'.repeat(61))).toBe('Keep the label to 60 characters.');
  });

  it('counts people on the turn-on button', () => {
    expect(turnOnLabel(1)).toBe('Turn on for 1 person');
    expect(turnOnLabel(4)).toBe('Turn on for 4 people');
  });

  it('says where MX goes', () => {
    expect(mxSentence('example.com', 'mail.cognecto.com')).toBe(
      'Point MX for example.com to mail.cognecto.com. Until you do, mail keeps going where it goes today.'
    );
  });

  it('splits an address', () => {
    expect(localPartOf('asha.patel@Example.com')).toBe('asha.patel');
    expect(domainOf('asha.patel@Example.com')).toBe('example.com');
    expect(domainOf('nobody')).toBe('');
  });
});

describe('the save bar', () => {
  it('names what is not saved yet, one part or two', () => {
    expect(unsavedLine(['Signature'])).toBe('Changes to Signature are not saved yet.');
    expect(unsavedLine(['Signature', 'Automatic reply'])).toBe('Changes to Signature and Automatic reply are not saved yet.');
    expect(unsavedLine([])).toBe('');
  });
});
