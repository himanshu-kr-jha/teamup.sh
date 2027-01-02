import { describe, expect, it } from 'vitest';
import { currentPlace, morePlaces, phoneTabs, sidebarPlaces } from './places';

const ids = (list: { id: string }[]) => list.map((p) => p.id);

describe('the sidebar', () => {
  it('lists Activity, Chat, Mail, Meetings, Tasks and Drive, in that order', () => {
    expect(ids(sidebarPlaces({ hasMailbox: true }))).toEqual(['activity', 'chat', 'mail', 'meetings', 'tasks', 'drive']);
  });

  it('has no Mail for somebody without a mailbox', () => {
    expect(ids(sidebarPlaces({ hasMailbox: false }))).toEqual(['activity', 'chat', 'meetings', 'tasks', 'drive']);
  });

  it('sends Meetings to the Meetings page', () => {
    const meetings = sidebarPlaces({ hasMailbox: false }).find((p) => p.id === 'meetings')!;
    expect(meetings.path).toBe('/meetings');
    expect(meetings.label).toBe('Meetings');
  });

  it('takes Activity to its own page', () => {
    expect(sidebarPlaces({ hasMailbox: false })[0]).toMatchObject({ id: 'activity', label: 'Activity', path: '/activity' });
  });
});

describe('which place is current', () => {
  const cases: [string, string | null][] = [
    ['/activity', 'activity'],
    ['/chat', 'chat'],
    ['/chat/abc', 'chat'],
    ['/mail/inbox/INBOX', 'mail'],
    // Calls, the calendar and meeting notes are all Meetings now.
    ['/meetings', 'meetings'],
    ['/meetings/standups', 'meetings'],
    ['/meetings/calls', 'meetings'],
    ['/meetings/notes', 'meetings'],
    ['/calendar', 'meetings'],
    ['/calls', 'meetings'],
    ['/calls/room-1', 'meetings'],
    ['/calls/c1/minutes', 'meetings'],
    ['/meeting-notes', 'meetings'],
    ['/calls/standing/s1/attendance', 'meetings'],
    ['/field-work', 'meetings'],
    // Projects went into Tasks.
    ['/tasks', 'tasks'],
    ['/tasks/t1', 'tasks'],
    ['/projects', 'tasks'],
    ['/drive', 'drive'],
    ['/drive/folder/f1', 'drive'],
    // A place that is not in the sidebar leaves nothing current there.
    ['/settings', null],
    ['/chatter', null],
    ['/mailbox', null],
    ['/meetingsroom', null],
  ];
  it.each(cases)('%s is %s', (path, id) => {
    expect(currentPlace(path, sidebarPlaces({ hasMailbox: true }))?.id ?? null).toBe(id);
  });
});

describe('the phone tabs', () => {
  it('are Chat, Mail, Meetings, Tasks and More with a mailbox; Activity moves to the header', () => {
    expect(ids(phoneTabs({ hasMailbox: true }))).toEqual(['chat', 'mail', 'meetings', 'tasks', 'more']);
  });

  it('are Activity, Chat, Meetings, Tasks and More without one', () => {
    expect(ids(phoneTabs({ hasMailbox: false }))).toEqual(['activity', 'chat', 'meetings', 'tasks', 'more']);
  });

  it('never number more than five, which is what fits 360 pixels with the words whole', () => {
    for (const hasMailbox of [true, false]) expect(phoneTabs({ hasMailbox })).toHaveLength(5);
  });

  it('make More current on a page it holds', () => {
    const tabs = phoneTabs({ hasMailbox: true });
    for (const path of ['/drive', '/projects', '/leave', '/leave/requests', '/settings', '/organization', '/whats-new']) {
      expect(currentPlace(path, tabs)?.id, path).toBe('more');
    }
    // Projects is Tasks in the sidebar, but on a phone it is reached from More.
    expect(currentPlace('/tasks', tabs)?.id).toBe('tasks');
  });
});

describe('More on a phone', () => {
  it('holds Drive, Projects, Leave, What’s new and Settings', () => {
    expect(ids(morePlaces({ mayAdminister: false }))).toEqual(['drive', 'projects', 'leave', 'whats-new', 'settings']);
  });

  it('adds Organization for whoever runs something there', () => {
    expect(ids(morePlaces({ mayAdminister: true }))).toEqual(['drive', 'projects', 'leave', 'organization', 'whats-new', 'settings']);
  });
});
