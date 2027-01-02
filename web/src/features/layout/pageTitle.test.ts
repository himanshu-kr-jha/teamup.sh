import { describe, expect, it } from 'vitest';
import { pageTitle } from './pageTitle';

describe('the title of each page', () => {
  const cases: [string, string][] = [
    ['/activity', 'Activity - TeamUp'],
    ['/chat', 'Chat - TeamUp'],
    ['/mail', 'Mail - TeamUp'],
    ['/mail/b1/INBOX/t1', 'Mail - TeamUp'],
    ['/meetings', 'Calendar - TeamUp'],
    ['/meetings/standups', 'Stand-ups - TeamUp'],
    ['/meetings/calls', 'Past calls - TeamUp'],
    ['/meetings/notes', 'Meeting notes - TeamUp'],
    ['/calls/room-1', 'Call - TeamUp'],
    ['/calls/c1/minutes', 'Meeting notes - TeamUp'],
    ['/calls/standing/s1/attendance', 'Attendance - TeamUp'],
    ['/calls/standing/s1/join', 'Stand-up - TeamUp'],
    ['/field-work', 'Field work - TeamUp'],
    ['/tasks', 'Tasks - TeamUp'],
    ['/tasks/reports', 'Task reports - TeamUp'],
    ['/tasks/t1', 'Task - TeamUp'],
    ['/projects', 'Projects - TeamUp'],
    ['/drive', 'Drive - TeamUp'],
    ['/drive/trash', 'Drive - TeamUp'],
    ['/leave', 'Leave - TeamUp'],
    ['/leave/requests', 'Leave requests - TeamUp'],
    ['/settings', 'Settings - TeamUp'],
    ['/organization', 'Organization - TeamUp'],
    ['/whats-new', 'What’s new - TeamUp'],
    ['/search', 'Search - TeamUp'],
    ['/share', 'Share - TeamUp'],
    ['/no-such-page', 'Page not found - TeamUp'],
  ];
  it.each(cases)('%s is "%s"', (path, title) => {
    expect(pageTitle(path)).toBe(title);
  });

  it('names the conversation open in Chat', () => {
    expect(pageTitle('/chat/c1', { conversation: '#release' })).toBe('Chat - #release - TeamUp');
    expect(pageTitle('/chat/c1', { conversation: 'Mia Kapoor' })).toBe('Chat - Mia Kapoor - TeamUp');
  });

  it('is only Chat while the conversation is not known yet', () => {
    expect(pageTitle('/chat/c1')).toBe('Chat - TeamUp');
  });

  it('ends with the organization’s own name when it has one', () => {
    expect(pageTitle('/tasks', { brand: 'Cognecto' })).toBe('Tasks - Cognecto');
    expect(pageTitle('/tasks', { brand: '  ' })).toBe('Tasks - TeamUp');
  });

  it('keeps a trailing slash from making a page unknown', () => {
    expect(pageTitle('/tasks/')).toBe('Tasks - TeamUp');
  });
});
