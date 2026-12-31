import { describe, expect, it } from 'vitest';
import { directChatWith, findConversations, findPeople, findsYou, findTasks, unreadText } from './find';

const people = [
  { id: 'me', name: 'Olivia Owner', email: 'owner@x.test' },
  { id: 'a', name: 'Ann Idle', email: 'ann@x.test', jobTitle: 'Designer' },
  { id: 'b', name: 'Mia Manager', email: 'mia@x.test', teams: ['Backend'] },
  { id: 'c', name: 'Annika Gone', email: 'annika@x.test', isActive: false },
  { id: 'd', name: 'Joanne Smith', email: 'jo@x.test' },
];

describe('findPeople', () => {
  it('finds by name, best first, without yourself or anybody deactivated', () => {
    expect(findPeople(people, 'ann', 'me').map((p) => p.id)).toEqual(['a', 'd']);
    expect(findPeople(people, 'olivia', 'me')).toEqual([]);
  });

  it('finds by email, company role and team', () => {
    expect(findPeople(people, 'mia@', 'me').map((p) => p.id)).toEqual(['b']);
    expect(findPeople(people, 'design', 'me').map((p) => p.id)).toEqual(['a']);
    expect(findPeople(people, 'backend', 'me').map((p) => p.id)).toEqual(['b']);
  });
});

describe('findConversations', () => {
  const conversations = [
    { id: '1', name: 'general', type: 'public' },
    { id: '2', name: 'Ann Idle', type: 'dm', counterpartId: 'a' },
    { id: '3', name: 'design-review', type: 'group' },
    { id: '4', name: 'news', type: 'announcement' },
    { id: '5', name: 'Olivia Owner (You)', type: 'self', counterpartId: 'me' },
  ];

  it('finds channels and groups by name, never a chat with one person', () => {
    expect(findConversations(conversations, 'design').map((c) => c.id)).toEqual(['3']);
    expect(findConversations(conversations, 'ann')).toEqual([]);
    expect(findConversations(conversations, 'n').map((c) => c.id)).toEqual(['4', '1', '3']);
  });

  it('knows the chat you have with somebody', () => {
    expect(directChatWith(conversations, 'a')?.id).toBe('2');
    expect(directChatWith(conversations, 'b')).toBeUndefined();
  });

  it('finds your own chat as you, never as a group', () => {
    expect(findConversations(conversations, 'olivia')).toEqual([]);
    expect(directChatWith(conversations, 'me')?.id).toBe('5');
  });
});

describe('findsYou', () => {
  const me = people[0];

  it('finds you by your name or email, or by "you", "me" and "myself"', () => {
    for (const term of ['oli', 'Owner', 'owner@', 'you', 'YO', 'me', 'myse']) expect(findsYou(me, term), term).toBe(true);
  });

  it('is not found by one stray letter, somebody else, or nothing', () => {
    for (const term of ['y', 'ann', 'mia', '', '  ']) expect(findsYou(me, term), term).toBe(false);
    expect(findsYou(undefined, 'you')).toBe(false);
  });
});

describe('findTasks', () => {
  it('finds by title or key', () => {
    const tasks = [
      { id: '1', title: 'Fix the login', key: 'TEA-12' },
      { id: '2', title: 'Write TEA notes', key: 'DOC-3' },
      { id: '3', title: 'Other', key: 'TEA-120' },
    ];
    expect(findTasks(tasks, 'TEA-12').map((t) => t.id)).toEqual(['1', '3']);
    expect(findTasks(tasks, 'login').map((t) => t.id)).toEqual(['1']);
  });
});

it('shows an unread count as a badge does', () => {
  expect(unreadText(3)).toBe('3');
  expect(unreadText(12)).toBe('9+');
});
