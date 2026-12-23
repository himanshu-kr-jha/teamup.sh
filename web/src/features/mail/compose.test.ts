import { describe, expect, it } from 'vitest';
import {
  ATTACH_LIMIT_BYTES,
  OUTSIDE_DRIVE_WARNING,
  addRecipients,
  attachmentsTotal,
  chipLabel,
  forwardSubject,
  isBlank,
  isOutside,
  looksFinished,
  outsideWarning,
  ownDomainsOf,
  parseTyped,
  quoteLine,
  recipientCount,
  replySubject,
  replyTargets,
  sizeSum,
  splitByLimit,
  startingBody,
  tooBigName,
  tooBigSentence,
  tooManyRecipients,
} from './compose';

// TeamUp Mail stage 4, the composer's rules (.scratch/mail/spec.md section 4;
// .scratch/mail/stage-4-test-contract.md): chips, the size sum, the Drive-link
// offer and the outside-recipient warning.

const MB = 1024 * 1024;

describe('address chips', () => {
  it('makes one chip from an address as typed, and keeps what is wrong with it for the server to say', () => {
    expect(parseTyped('ravi@example.com')).toEqual([{ address: 'ravi@example.com' }]);
    expect(parseTyped('  ravi@example ')).toEqual([{ address: 'ravi@example' }]);
    expect(parseTyped('ravi')).toEqual([{ address: 'ravi' }]);
  });

  it('splits at commas, semicolons, line breaks and spaces between addresses', () => {
    expect(parseTyped('a@x.com, b@x.com; c@x.com\nd@x.com e@x.com').map((r) => r.address)).toEqual([
      'a@x.com',
      'b@x.com',
      'c@x.com',
      'd@x.com',
      'e@x.com',
    ]);
    expect(parseTyped(' , ;; ')).toEqual([]);
  });

  it('reads "Name <address>" as a name and an address', () => {
    expect(parseTyped('Ravi Kumar <ravi@example.com>')).toEqual([{ address: 'ravi@example.com', name: 'Ravi Kumar' }]);
    expect(parseTyped('<ravi@example.com>')).toEqual([{ address: 'ravi@example.com' }]);
  });

  it('turns a space into a chip only after a whole address', () => {
    expect(looksFinished('ravi@example.com')).toBe(true);
    expect(looksFinished('ravi@')).toBe(false);
    expect(looksFinished('ravi')).toBe(false);
    expect(looksFinished('ravi kumar')).toBe(false);
  });

  it('shows a member by name and anybody else as typed', () => {
    expect(chipLabel({ address: 'asha@e2e.test', name: 'Asha Patel', member: true })).toBe('Asha Patel');
    expect(chipLabel({ address: 'priya@outside.test' })).toBe('priya@outside.test');
    expect(chipLabel({ address: 'priya@outside.test', name: '  ' })).toBe('priya@outside.test');
  });

  it('keeps each address once, whatever its case, and learns a name that comes later', () => {
    const list = addRecipients([{ address: 'Asha@e2e.test' }], [{ address: 'asha@e2e.test', name: 'Asha Patel', member: true }, { address: 'b@x.com' }]);
    expect(list).toEqual([{ address: 'Asha@e2e.test', name: 'Asha Patel', member: true }, { address: 'b@x.com' }]);
    expect(addRecipients(list, [{ address: 'B@X.com' }])).toHaveLength(2);
  });

  it('counts the people of a message once each across To, Cc and Bcc, and says the limit in words', () => {
    expect(recipientCount([{ address: 'a@x.com' }], [{ address: 'A@x.com' }], [{ address: 'b@x.com' }])).toBe(2);
    expect(tooManyRecipients(100)).toBe('');
    expect(tooManyRecipients(101)).toBe('A message can go to at most 100 people.');
  });
});

describe('the size of the attachments', () => {
  it('adds the files up', () => {
    expect(attachmentsTotal([])).toBe(0);
    expect(attachmentsTotal([{ size: 3 * MB }, { size: 2 * MB }])).toBe(5 * MB);
    expect(sizeSum(5 * MB)).toBe('5 MB of 25 MB');
  });

  it('allows 25 MB in all and refuses 26 MB', () => {
    expect(ATTACH_LIMIT_BYTES).toBe(25 * MB);
    const exactly = splitByLimit(0, [{ name: 'a.pdf', size: 25 * MB }]);
    expect(exactly.fit).toHaveLength(1);
    expect(exactly.offered).toHaveLength(0);
    const over = splitByLimit(0, [{ name: 'report.mp4', size: 26 * MB }]);
    expect(over.fit).toHaveLength(0);
    expect(over.offered.map((f) => f.name)).toEqual(['report.mp4']);
  });

  it('attaches files in turn while the total fits, and offers the one that would not', () => {
    const { fit, offered } = splitByLimit(10 * MB, [
      { name: 'a', size: 10 * MB },
      { name: 'b', size: 10 * MB },
      { name: 'c', size: 1 * MB },
    ]);
    expect(fit.map((f) => f.name)).toEqual(['a', 'c']);
    expect(offered.map((f) => f.name)).toEqual(['b']);
  });
});

describe('the Drive-link offer', () => {
  it('says what the server says, naming the file', () => {
    expect(tooBigSentence('report.mp4')).toBe('Attachments can be 25 MB in all. Send report.mp4 as a Drive link instead.');
  });

  it("finds the file in the server's own sentence", () => {
    expect(tooBigName('Attachments can be 25 MB in all. Send report.mp4 as a Drive link instead.')).toBe('report.mp4');
    expect(tooBigName('Attachments can be 25 MB in all. Send my report. final.mp4 as a Drive link instead.')).toBe('my report. final.mp4');
    expect(tooBigName('ravi@example is not a complete address.')).toBeNull();
  });
});

describe('who is outside the organization', () => {
  const domains = ownDomainsOf(['asha.patel@e2e.test', 'asha@old.e2e.test', 'asha.patel@E2E.test']);

  it("takes the organization's domains from the person's own addresses", () => {
    expect(domains).toEqual(['e2e.test', 'old.e2e.test']);
  });

  it('counts a member, or an address on one of those domains, as inside', () => {
    expect(isOutside({ address: 'ravi.kumar@e2e.test' }, domains)).toBe(false);
    expect(isOutside({ address: 'RAVI@E2E.TEST' }, domains)).toBe(false);
    expect(isOutside({ address: 'someone@member-alias.test', member: true }, domains)).toBe(false);
    expect(isOutside({ address: 'priya@outside.test' }, domains)).toBe(true);
    expect(isOutside({ address: 'ravi' }, domains)).toBe(true);
  });

  it('warns only when a Drive link is going to somebody outside', () => {
    const inside = [{ address: 'ravi.kumar@e2e.test' }];
    const mixed = [...inside, { address: 'priya@outside.test' }];
    expect(OUTSIDE_DRIVE_WARNING).toBe('People outside your organization cannot open Drive links.');
    expect(outsideWarning(true, mixed, domains)).toBe(OUTSIDE_DRIVE_WARNING);
    expect(outsideWarning(true, inside, domains)).toBe('');
    expect(outsideWarning(false, mixed, domains)).toBe('');
  });
});

describe('replying and forwarding', () => {
  const own = ['asha.patel@e2e.test'];
  const message = {
    from: [{ name: 'Ravi Kumar', address: 'ravi@e2e.test' }],
    to: [{ address: 'asha.patel@e2e.test' }, { name: 'Meena', address: 'meena@e2e.test' }],
    cc: [{ address: 'ASHA.PATEL@e2e.test' }, { address: 'dev@outside.test' }],
  };

  it('puts a subject under Re: or Fwd: once', () => {
    expect(replySubject('Plan')).toBe('Re: Plan');
    expect(replySubject('Re: Plan')).toBe('Re: Plan');
    expect(replySubject('RE: Plan')).toBe('RE: Plan');
    expect(forwardSubject('Plan')).toBe('Fwd: Plan');
    expect(forwardSubject('Fwd: Plan')).toBe('Fwd: Plan');
  });

  it('says who wrote it and when, as the spec does', () => {
    const iso = new Date(2026, 11, 19, 14, 3).toISOString();
    expect(quoteLine(iso, { name: 'Ravi Kumar', address: 'ravi@e2e.test' })).toBe('On 19 Dec 2026, at 14:03, Ravi Kumar wrote:');
    expect(quoteLine(iso, { address: 'ravi@e2e.test' })).toBe('On 19 Dec 2026, at 14:03, ravi@e2e.test wrote:');
  });

  it('answers the sender with Reply, and leaves Forward with nobody', () => {
    expect(replyTargets(message, 'reply', own)).toEqual({ to: [{ address: 'ravi@e2e.test', name: 'Ravi Kumar' }], cc: [] });
    expect(replyTargets(message, 'forward', own)).toEqual({ to: [], cc: [] });
  });

  it("adds everybody else with Reply all, and leaves out the person's own addresses", () => {
    const all = replyTargets(message, 'all', own);
    expect(all.to.map((r) => r.address)).toEqual(['ravi@e2e.test']);
    expect(all.cc.map((r) => r.address)).toEqual(['meena@e2e.test', 'dev@outside.test']);
  });

  it('answers the people a message went to when the person sent it', () => {
    const sent = { from: [{ address: 'asha.patel@e2e.test' }], to: [{ address: 'ravi@e2e.test' }], cc: [] };
    expect(replyTargets(sent, 'reply', own).to.map((r) => r.address)).toEqual(['ravi@e2e.test']);
  });
});

describe('the body a message starts with', () => {
  it('puts the signature below new text and above the quote', () => {
    const html = startingBody({ signature: 'Asha\nPlatform', quote: { line: 'On 19 Dec 2026, at 14:03, Ravi Kumar wrote:', html: '<p>Hello</p>' } });
    expect(html.indexOf('Asha<br>Platform')).toBeGreaterThan(-1);
    expect(html.indexOf('Asha<br>Platform')).toBeLessThan(html.indexOf('wrote:'));
    expect(html.indexOf('wrote:')).toBeLessThan(html.indexOf('<blockquote><p>Hello</p></blockquote>'));
  });

  it('has no signature block without a signature, and writes one as text, not as markup', () => {
    expect(startingBody({ signature: '  ' })).toBe('<div><br></div>');
    expect(startingBody({ signature: '<b>x</b>' })).toContain('&lt;b&gt;x&lt;/b&gt;');
  });

  it('tells a draft with nothing in it from one with something', () => {
    const blank = { to: [], cc: [], bcc: [], subject: '', html: startingBody({ signature: 'Asha' }), files: 0, signature: 'Asha' };
    expect(isBlank(blank)).toBe(true);
    expect(isBlank({ ...blank, subject: 'Hi' })).toBe(false);
    expect(isBlank({ ...blank, to: [{ address: 'a@x.com' }] })).toBe(false);
    expect(isBlank({ ...blank, files: 1 })).toBe(false);
    expect(isBlank({ ...blank, html: `${blank.html}<div>words</div>` })).toBe(false);
    expect(isBlank({ ...blank, quoted: true })).toBe(false);
  });
});
