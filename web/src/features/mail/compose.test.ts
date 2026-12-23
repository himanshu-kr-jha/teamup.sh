import { describe, expect, it } from 'vitest';
import {
  ATTACH_LIMIT_BYTES,
  AUTOSAVE_FILES_MS,
  AUTOSAVE_MS,
  KEEPALIVE_LIMIT_BYTES,
  OUTSIDE_DRIVE_WARNING,
  addRecipients,
  adoptAttachments,
  attachmentsTotal,
  autosaveDue,
  chipLabel,
  composeTitle,
  fitsKeepalive,
  formatAddress,
  fromGone,
  isBlank,
  isOutside,
  looksFinished,
  outsideWarning,
  ownDomainsOf,
  parseAddress,
  parseTyped,
  recipientCount,
  sizeSum,
  splitByLimit,
  tidyStart,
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
    expect(tooBigSentence("report.mp4")).toBe('Attachments can be 25 MB in all. Send report.mp4 as a Drive link instead.');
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

describe('addresses as the server takes and gives them', () => {
  it('writes a member as "Name <address>" and anybody else bare, quoting names that need it', () => {
    expect(formatAddress({ address: 'priya@outside.test' })).toBe('priya@outside.test');
    expect(formatAddress({ address: 'asha@e2e.test', name: 'Asha Patel' })).toBe('Asha Patel <asha@e2e.test>');
    expect(formatAddress({ address: 'ravi@e2e.test', name: 'Kumar, Ravi' })).toBe('"Kumar, Ravi" <ravi@e2e.test>');
  });

  it('reads what the server wrote back', () => {
    expect(parseAddress('Asha Patel <asha@e2e.test>')).toEqual({ address: 'asha@e2e.test', name: 'Asha Patel' });
    expect(parseAddress('"Kumar, Ravi" <ravi@e2e.test>')).toEqual({ address: 'ravi@e2e.test', name: 'Kumar, Ravi' });
    expect(parseAddress('priya@outside.test')).toEqual({ address: 'priya@outside.test' });
  });
});

describe('a draft with nothing in it', () => {
  const sig = 'Asha\nPlatform';
  const blank = { to: [], cc: [], bcc: [], subject: '', html: '<div><br></div><div><br></div><div>Asha<br>Platform</div>', files: 0, signature: sig };

  it('is not worth keeping: no people, no subject, no words, no files', () => {
    expect(isBlank(blank)).toBe(true);
    expect(isBlank({ ...blank, html: '<div><br></div>', signature: '' })).toBe(true);
  });

  it('is worth keeping with anything in it', () => {
    expect(isBlank({ ...blank, subject: 'Hi' })).toBe(false);
    expect(isBlank({ ...blank, to: [{ address: 'a@x.com' }] })).toBe(false);
    expect(isBlank({ ...blank, files: 1 })).toBe(false);
    expect(isBlank({ ...blank, html: `${blank.html}<div>words</div>` })).toBe(false);
    expect(isBlank({ ...blank, quoted: true })).toBe(false);
  });
});

describe('the body a message starts with', () => {
  it('has one empty line to write in, then the signature under a "-- " line', () => {
    const html = '<div><br></div><div><br></div><div>Asha<br>Platform</div>';
    expect(tidyStart(html, 'Asha\nPlatform')).toBe('<div><br></div><div>-- </div><div>Asha<br>Platform</div>');
  });

  it('leaves a message without a signature alone, and keeps the quote below the signature', () => {
    expect(tidyStart('<div><br></div>', '')).toBe('<div><br></div>');
    const reply = '<div><br></div><div>Asha</div><div><br></div><div>On 19 Dec 2026, at 14:03, Ravi wrote:</div><blockquote>Hi</blockquote>';
    const out = tidyStart(reply, 'Asha');
    expect(out.indexOf('-- ')).toBeLessThan(out.indexOf('Asha'));
    expect(out.indexOf('Asha')).toBeLessThan(out.indexOf('wrote:'));
  });

  it('makes the server\'s empty paragraph the one line to write in, with one empty line before a quote', () => {
    const reply = '<p><br></p><p>On 19 Dec 2026, at 14:03, Ravi wrote:</p><blockquote>Hi</blockquote>';
    expect(tidyStart(reply, '')).toBe('<div><br></div><p>On 19 Dec 2026, at 14:03, Ravi wrote:</p><blockquote>Hi</blockquote>');
    const signed = '<p><br></p><div data-signature="">Asha</div><p>On 19 Dec 2026, at 14:03, Ravi wrote:</p><blockquote>Hi</blockquote>';
    expect(tidyStart(signed, 'Asha')).toBe('<div><br></div><div>-- </div><div data-signature="">Asha</div><div><br></div><p>On 19 Dec 2026, at 14:03, Ravi wrote:</p><blockquote>Hi</blockquote>');
  });

  it('adds the first empty line when the server did not', () => {
    expect(tidyStart('<div>Asha</div>', 'Asha').startsWith('<div><br></div>')).toBe(true);
  });
});

describe('a limit the server sets', () => {
  it('is the one the sentence and the sum name', () => {
    expect(tooBigSentence('a.mp4', 10 * MB)).toBe('Attachments can be 10 MB in all. Send a.mp4 as a Drive link instead.');
    expect(sizeSum(2 * MB, 10 * MB)).toBe('2 MB of 10 MB');
    expect(splitByLimit(0, [{ name: 'a', size: 11 * MB }], 10 * MB).offered).toHaveLength(1);
  });
});

describe('the timed save', () => {
  it('waits 5 seconds without files and 30 with them', () => {
    expect(autosaveDue(0, AUTOSAVE_MS - 1)).toBe(false);
    expect(autosaveDue(0, AUTOSAVE_MS)).toBe(true);
    expect(autosaveDue(2, AUTOSAVE_MS)).toBe(false);
    expect(autosaveDue(2, AUTOSAVE_FILES_MS - 1)).toBe(false);
    expect(autosaveDue(2, AUTOSAVE_FILES_MS)).toBe(true);
  });
});

describe('a save made as the page is left', () => {
  it('fits a request that outlives the page only while it is under the limit', () => {
    expect(fitsKeepalive('x'.repeat(KEEPALIVE_LIMIT_BYTES))).toBe(true);
    expect(fitsKeepalive('x'.repeat(KEEPALIVE_LIMIT_BYTES + 1))).toBe(false);
    // Bytes count, not characters.
    expect(fitsKeepalive('é'.repeat(KEEPALIVE_LIMIT_BYTES / 2 + 1))).toBe(false);
  });
});

describe('the blob ids a save answers with', () => {
  const sent = [
    { blobId: 'a1', name: 'a.pdf' },
    { blobId: 'b1', name: 'b.png' },
  ];
  const answered = [
    { blobId: 'a2', name: 'a.pdf' },
    { blobId: 'b2', name: 'b.png' },
  ];

  it('replace the ones the message holds, by place', () => {
    const out = adoptAttachments(
      [
        { blobId: 'a1', name: 'a.pdf' },
        { blobId: 'b1', name: 'b.png' },
      ],
      sent,
      answered
    );
    expect(out.map((a) => a.blobId)).toEqual(['a2', 'b2']);
  });

  it('leave a file still uploading, or added after the save began, as it is', () => {
    const out = adoptAttachments<{ blobId?: string; name: string }>([{ name: 'up.zip' }, { blobId: 'a1', name: 'a.pdf' }, { blobId: 'new', name: 'n.txt' }], sent, answered);
    expect(out.map((a) => a.blobId)).toEqual([undefined, 'a2', 'new']);
  });

  it('follow a file removed while the save ran', () => {
    const out = adoptAttachments([{ blobId: 'b1', name: 'b.png' }], sent, answered);
    expect(out).toEqual([{ blobId: 'b2', name: 'b.png' }]);
  });

  it('match by name when the places do not agree', () => {
    const swapped = [answered[1], answered[0]];
    const out = adoptAttachments([{ blobId: 'a1', name: 'a.pdf' }], sent, swapped);
    expect(out).toEqual([{ blobId: 'a2', name: 'a.pdf' }]);
  });

  it('keep the old id when the answer has nothing for the file', () => {
    expect(adoptAttachments([{ blobId: 'a1', name: 'a.pdf' }], sent, [])).toEqual([{ blobId: 'a1', name: 'a.pdf' }]);
  });
});

describe('the title of a message', () => {
  it('says what is being written', () => {
    expect(composeTitle({})).toBe('New message');
    expect(composeTitle({ inReplyTo: '<a@x>' })).toBe('Reply');
    expect(composeTitle({ forwardOf: 'm1' })).toBe('Forward');
    expect(composeTitle({ inReplyTo: '<a@x>', forwardOf: 'm1' })).toBe('Forward');
  });
});

describe('a From address that is no longer the persons', () => {
  it('is told from the ones on offer, whatever the case', () => {
    expect(fromGone('old@x.test', ['me@x.test'])).toBe(true);
    expect(fromGone('ME@x.test', ['me@x.test'])).toBe(false);
    expect(fromGone('', ['me@x.test'])).toBe(false);
    expect(fromGone('old@x.test', [])).toBe(false);
  });
});
