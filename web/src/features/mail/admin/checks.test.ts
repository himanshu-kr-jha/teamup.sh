import { describe, expect, it } from 'vitest';
import {
  bytesToMB,
  checkedAtKnown,
  dnsValues,
  isLongValue,
  mbToBytes,
  needsText,
  parseDailyCap,
  recordLabel,
  stateWords,
  toneOf,
} from './checks';

// TeamUp Mail stage 1, the setup screen's words (.scratch/mail/spec.md
// section 1; .scratch/mail/stage-1-test-contract.md). Written before the build.

const RSA =
  'MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA6bdxoujwHEUOW7H90O+Olk3hpDIEdAoL5kLK/+jGy+W4oyiQPat7CstIagvx27Nh1pvRUtONU+JSE9awa50ED0cvsqbhBYhLIxB6XUOkxHjc';

describe('check rows', () => {
  it('names each record as the screen does', () => {
    expect(recordLabel('verify')).toBe('Ownership');
    expect(recordLabel('host')).toBe('Mail host');
    expect(recordLabel('ptr')).toBe('Reverse DNS');
    expect(['spf', 'dkim', 'dmarc', 'mx'].map((r) => recordLabel(r as 'spf'))).toEqual(['SPF', 'DKIM', 'DMARC', 'MX']);
  });

  it('is green when working, red when missing or wrong, grey for MX in stage 1', () => {
    expect(toneOf({ state: 'ok' })).toBe('green');
    expect(toneOf({ state: 'missing' })).toBe('red');
    expect(toneOf({ state: 'wrong' })).toBe('red');
    expect(toneOf({ state: 'not-yet' })).toBe('grey');
  });

  it('MD-8: DMARC p=none is amber, not red', () => {
    expect(toneOf({ state: 'ok', note: 'Move p=none to p=quarantine after a clean month of reports.' })).toBe('amber');
    expect(stateWords({ state: 'ok', note: 'x' })).toBe('Working, one suggestion');
  });

  it('MD-9: a DNS timeout is never red', () => {
    expect(toneOf({ state: 'error' })).not.toBe('red');
    expect(stateWords({ state: 'error' })).toBe('Could not ask DNS just now');
  });
});

describe('when a row was checked', () => {
  it('says nothing for a row not checked yet', () => {
    expect(checkedAtKnown('0001-01-01T00:00:00Z')).toBe(false);
    expect(checkedAtKnown('')).toBe(false);
    expect(checkedAtKnown('2026-12-21T06:00:00Z')).toBe(true);
  });
});

describe('the noreply@ switch', () => {
  it('MD-25: lists what it still needs', () => {
    expect(needsText(['SPF', 'DKIM'])).toBe('Needs: SPF, DKIM');
    expect(needsText([])).toBe('');
    expect(needsText(undefined)).toBe('');
  });

  it('AV-16: says the virus scanner need as a sentence of its own', () => {
    expect(needsText(['SPF', 'Virus scanning must be working first.'])).toBe('Needs: SPF. Virus scanning must be working first.');
    expect(needsText(['Virus scanning must be working first.'])).toBe('Virus scanning must be working first.');
  });
});

describe('DNS values', () => {
  it('reads each expected record into its type, name and value', () => {
    expect(dnsValues('TXT _teamup-verify.example.com = teamup-verify=abc')).toEqual([
      { type: 'TXT', name: '_teamup-verify.example.com', value: 'teamup-verify=abc' },
    ]);
    const two = dnsValues(`TXT a._domainkey.example.com = v=DKIM1; k=ed25519; p=xyz\nTXT b._domainkey.example.com = v=DKIM1; k=rsa; p=${RSA}`);
    expect(two).toHaveLength(2);
    expect(two[1].value).toBe(`v=DKIM1; k=rsa; p=${RSA}`);
  });

  it('keeps a line it cannot read as a value', () => {
    expect(dnsValues('The DKIM keys, once the mail server has made them.')).toEqual([
      { type: '', name: '', value: 'The DKIM keys, once the mail server has made them.' },
    ]);
  });

  it('MD-22: a DKIM key wraps in its own box, a short value does not', () => {
    expect(isLongValue(`v=DKIM1; k=rsa; p=${RSA}`)).toBe(true);
    expect(isLongValue('teamup-verify=0123456789abcdef0123456789abcdef')).toBe(true);
    expect(isLongValue('v=DMARC1; p=quarantine')).toBe(false);
  });
});

describe('limits', () => {
  it('shows attachment sizes in whole MB and reads them back', () => {
    expect(bytesToMB(26214400)).toBe(25);
    expect(mbToBytes('25')).toBe(26214400);
    expect(mbToBytes('0')).toBeNull();
    expect(mbToBytes('51')).toBeNull();
    expect(mbToBytes('2.5')).toBeNull();
  });

  it('reads the daily cap', () => {
    expect(parseDailyCap('500')).toBe(500);
    expect(parseDailyCap('10,000')).toBe(10000);
    expect(parseDailyCap('0')).toBeNull();
    expect(parseDailyCap('10001')).toBeNull();
  });
});
