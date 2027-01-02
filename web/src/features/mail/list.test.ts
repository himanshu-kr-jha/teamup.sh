import { describe, expect, it } from 'vitest';
import {
  mailStorageLine,
  filterThreads,
  fromPerson,
  positionWords,
  type ThreadItem,
  FOLDER_LABEL,
  FOLDER_ROLES,
  MAIL_UNDO_MS,
  apiFolder,
  folderLabel,
  isFolderKey,
  otherFolderKey,
  attachmentNote,
  collapsedLine,
  emptyWords,
  frameTitle,
  mailBadgeSpoken,
  mailHref,
  movedWords,
  offersArchive,
  offersMoves,
  openMessages,
  rowTime,
  senderLine,
  stepCursor,
  subjectLine,
  unreadDot,
} from './list';

// TeamUp Mail stage 3, the words and rules of the screens (spec section 3, UI;
// .scratch/mail/stage-3-test-contract.md). Pure: no React, no requests.

const ravi = { name: 'Ravi Kumar', address: 'ravi@acme.test' };
const asha = { name: 'Asha Patel', address: 'asha@acme.test' };

describe('a row', () => {
  it('names the people of the conversation, each once, with its size when it holds several messages', () => {
    expect(senderLine([ravi])).toBe('Ravi Kumar');
    expect(senderLine([ravi, ravi, asha], 3)).toBe('Ravi Kumar, Asha Patel (3)');
    expect(senderLine([ravi, asha, { name: 'Sam', address: 'sam@x.test' }, { address: 'z@x.test' }], 4)).toBe('Ravi Kumar, Asha Patel +2 (4)');
  });

  it('says the address when the mail gave no name, and something when it gave nobody', () => {
    expect(senderLine([{ address: 'news@shop.test' }])).toBe('news@shop.test');
    expect(senderLine([{ name: '  ', address: 'a@b.test' }])).toBe('a@b.test');
    expect(senderLine([])).toBe('Unknown sender');
  });

  it('has a subject line even for a mail with no subject', () => {
    expect(subjectLine('Quarterly plan')).toBe('Quarterly plan');
    expect(subjectLine('   ')).toBe('(no subject)');
    expect(subjectLine(undefined)).toBe('(no subject)');
  });

  it('shows an unread dot, with words for a screen reader, only on unread mail', () => {
    expect(unreadDot({ unread: true })).toEqual({ shown: true, spoken: 'Unread' });
    expect(unreadDot({ unread: false })).toEqual({ shown: false, spoken: '' });
  });

  it('says a paper-clip means attachments', () => {
    expect(attachmentNote({ hasAttachments: true })).toBe('Has attachments');
    expect(attachmentNote({ hasAttachments: false })).toBe('');
  });
});

describe('when a row arrived', () => {
  const now = new Date(2026, 11, 22, 15, 30);

  it('is the time for today', () => {
    expect(rowTime(new Date(2026, 11, 22, 9, 5).toISOString(), now)).toBe('09:05');
    expect(rowTime(new Date(2026, 11, 22, 0, 0).toISOString(), now)).toBe('00:00');
  });

  it('is the day and month earlier this year', () => {
    expect(rowTime(new Date(2026, 11, 21, 23, 59).toISOString(), now)).toBe('21 Dec');
    expect(rowTime(new Date(2026, 0, 3, 8, 0).toISOString(), now)).toBe('3 Jan');
  });

  it('adds the year before this one, and says nothing for a time that is not one', () => {
    expect(rowTime(new Date(2025, 11, 31, 8, 0).toISOString(), now)).toBe('31 Dec 2025');
    expect(rowTime('not a time', now)).toBe('');
  });
});

describe('a conversation', () => {
  it('opens its newest message and every unread one, and folds the rest', () => {
    expect(openMessages([{ unread: false }, { unread: false }, { unread: false }])).toEqual([false, false, true]);
    expect(openMessages([{ unread: true }, { unread: false }, { unread: true }, { unread: false }])).toEqual([true, false, true, true]);
    expect(openMessages([{ unread: false }])).toEqual([true]);
    expect(openMessages([])).toEqual([]);
  });

  it('folds a message to its sender and the start of what they said', () => {
    expect(collapsedLine({ from: [ravi], text: 'Hello   there,\nsee the plan.' })).toEqual({ who: 'Ravi Kumar', said: 'Hello there, see the plan.' });
    expect(collapsedLine({ from: ravi, html: '<p>Hi <b>Asha</b>&nbsp;&amp; team</p><style>p{color:red}</style>' })).toEqual({ who: 'Ravi Kumar', said: 'Hi Asha & team' });
  });

  it('cuts a long folded line with an ellipsis', () => {
    const line = collapsedLine({ from: [asha], text: 'word '.repeat(60) }, 20);
    expect(line.said.length).toBeLessThanOrEqual(20);
    expect(line.said.endsWith('…')).toBe(true);
  });

  it('titles the frame holding a message with the sender', () => {
    expect(frameTitle(ravi)).toBe('Message from Ravi Kumar');
    expect(frameTitle({ address: 'a@b.test' })).toBe('Message from a@b.test');
    expect(frameTitle(undefined)).toBe('Message from unknown sender');
  });
});

describe('the folders', () => {
  it('are the spec\'s six, with junk called Spam', () => {
    expect(FOLDER_ROLES.map((r) => FOLDER_LABEL[r])).toEqual(['Inbox', 'Sent', 'Drafts', 'Archive', 'Spam', 'Trash']);
  });

  it('say the spec\'s words when empty', () => {
    expect(emptyWords('inbox', false)).toBe('No mail yet.');
    expect(emptyWords('inbox', true)).toBe('Nothing matches.');
    expect(emptyWords('junk', false)).toBe('No spam. Spam is deleted after 30 days.');
    expect(emptyWords('trash', false)).toBe('Trash is empty. Mail in the trash is deleted after 30 days.');
    for (const role of FOLDER_ROLES) expect(emptyWords(role, true)).toBe('Nothing matches.');
  });

  it('live at /mail/:box/:folder/:thread, keeping a search', () => {
    expect(mailHref('b1', 'inbox')).toBe('/mail/b1/inbox');
    expect(mailHref('b1', 'junk', 't9')).toBe('/mail/b1/junk/t9');
    expect(mailHref('b1', 'inbox', 't9', ' quarterly plan ')).toBe('/mail/b1/inbox/t9?q=quarterly%20plan');
    expect(mailHref('b1', 'inbox', undefined, '  ')).toBe('/mail/b1/inbox');
  });

  it('offer Archive where mail can still be archived', () => {
    expect(offersArchive('inbox')).toBe(true);
    expect(['sent', 'drafts', 'archive', 'junk', 'trash'].some((r) => offersArchive(r as never))).toBe(false);
    // The person's own mail in Sent and Drafts is never moved.
    expect(['sent', 'drafts'].some((r) => offersMoves(r as never))).toBe(false);
    expect(['inbox', 'archive', 'junk', 'trash'].every((r) => offersMoves(r as never))).toBe(true);
  });
});

describe('moving mail', () => {
  it('offers Undo for ten seconds', () => {
    expect(MAIL_UNDO_MS).toBe(10_000);
  });

  it('says what happened in the toast', () => {
    expect(movedWords('archive')).toBe('Archived.');
    expect(movedWords('trash')).toBe('Moved to trash.');
    expect(movedWords('junk')).toBe('Reported as spam.');
  });
});

describe('the keyboard', () => {
  it('moves J and K one row, from the top or bottom when there is no cursor, and stops at the ends', () => {
    const ids = ['a', 'b', 'c'];
    expect(stepCursor(ids, null, 1)).toBe('a');
    expect(stepCursor(ids, null, -1)).toBe('c');
    expect(stepCursor(ids, 'a', 1)).toBe('b');
    expect(stepCursor(ids, 'c', 1)).toBe('c');
    expect(stepCursor(ids, 'a', -1)).toBe('a');
    expect(stepCursor(ids, 'gone', 1)).toBe('a');
    expect(stepCursor([], 'a', 1)).toBeNull();
  });
});

describe('the badge', () => {
  it('is said as conversations', () => {
    expect(mailBadgeSpoken(1)).toBe('1 unread conversation in Mail');
    expect(mailBadgeSpoken(3)).toBe('3 unread conversations in Mail');
  });
});

describe('other folders (stage 10)', () => {
  it('are in the address bar by id, and told to the server by id', () => {
    const key = otherFolderKey('b7');
    expect(key).toBe('folder-b7');
    expect(isFolderKey(key)).toBe(true);
    expect(isFolderKey('folder-')).toBe(false);
    expect(isFolderKey('inbox')).toBe(true);
    expect(apiFolder(key)).toBe('b7');
    expect(apiFolder('archive')).toBe('archive');
    expect(mailHref('box1', key)).toBe('/mail/box1/folder-b7');
  });
  it('are called by their path, offer Archive and have their own empty words', () => {
    expect(folderLabel(otherFolderKey('b7'), [{ id: 'b7', name: 'Imported from Gmail/Work' }])).toBe('Imported from Gmail/Work');
    expect(folderLabel('junk')).toBe('Spam');
    expect(offersArchive(otherFolderKey('b7'))).toBe(true);
    expect(emptyWords(otherFolderKey('b7'), false)).toBe('Nothing in this folder.');
  });
});

describe('list filters (MailMain board: All, Unread, From people, Attachments)', () => {
  const row = (over: Partial<ThreadItem>): ThreadItem => ({
    id: Math.random().toString(36),
    subject: 's',
    from: [{ name: 'Mia Kapoor', address: 'mia@outside.test' }],
    snippet: '',
    receivedAt: '2026-12-30T11:42:00Z',
    unread: false,
    hasAttachments: false,
    count: 1,
    ...over,
  });
  const mia = row({ unread: true });
  const bank = row({ from: [{ name: 'Bank', address: 'alerts@bank.test' }], hasAttachments: true });
  const gh = row({ from: [{ name: 'GitHub', address: 'notifications@github.com' }] });
  const org = row({ from: [{ name: 'TeamUp', address: 'noreply@e2e.test', organization: true }] });
  const all = [mia, bank, gh, org];

  it('keeps every row for All, the unread ones for Unread, those with files for Attachments', () => {
    expect(filterThreads(all, 'all')).toEqual(all);
    expect(filterThreads(all, 'unread')).toEqual([mia]);
    expect(filterThreads(all, 'attachments')).toEqual([bank]);
  });

  it('leaves out automatic senders for From people', () => {
    expect(filterThreads(all, 'people')).toEqual([mia]);
    expect(fromPerson(row({ from: [{ address: 'no-reply@x.test' }] }))).toBe(false);
    expect(fromPerson(row({ from: [{ address: 'ravi@x.test' }] }))).toBe(true);
  });

  it('says where the open conversation is in the list: "3 of 40"', () => {
    expect(positionWords(['a', 'b', 'c'], 'c', 40)).toBe('3 of 40');
    expect(positionWords(['a', 'b', 'c'], 'c', 0)).toBe('3 of 3');
    expect(positionWords(['a'], 'z', 10)).toBe('');
  });
});

describe('the storage line at the foot of the folders (MailMain board)', () => {
  it('says "Mail and Drive: 3.4 of 10 GB", or the use alone with no limit', () => {
    const GB = 1024 ** 3;
    expect(mailStorageLine(3.4 * GB, 10 * GB)).toBe('Mail and Drive: 3.4 GB of 10 GB');
    expect(mailStorageLine(3.4 * GB, null)).toBe('Mail and Drive: 3.4 GB used');
  });
});
