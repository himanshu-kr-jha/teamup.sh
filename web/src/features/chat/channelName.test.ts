import { describe, expect, it } from 'vitest';
import {
  CHANNEL_NAME_FORMAT_MESSAGE,
  MAX_CHANNEL_NAME,
  caretAfterTyping,
  channelNameProblem,
  channelNameSlug,
  finishChannelName,
  hasOwnName,
  isValidChannelName,
  typeChannelName,
} from './channelName';

// The same cases as internal/chat/channelname_test.go: the server refuses what
// these call invalid, and migration 0085 converted old names by channelNameSlug.
describe('a valid channel name', () => {
  it.each([
    'team-design',
    'proj-q4-launch',
    'help-it',
    'general',
    'a',
    '2026',
    'a'.repeat(80),
  ])('takes %s', (name) => {
    expect(isValidChannelName(name)).toBe(true);
  });

  it.each([
    'a'.repeat(81),
    '',
    'Team-design',
    'team design',
    'team_design',
    'team--design',
    '-team',
    'team-',
    '-',
    'café',
    '#general',
    ' general',
  ])('refuses %j', (name) => {
    expect(isValidChannelName(name)).toBe(false);
  });
});

describe('the slug of a name', () => {
  it.each([
    ['team-design', 'team-design'],
    ['Team Design', 'team-design'],
    ['  Team   Design  ', 'team-design'],
    ['Proj: Q4 Launch!', 'proj-q4-launch'],
    ['help_IT', 'help-it'],
    ['a--b', 'a-b'],
    ['--a--', 'a'],
    ['#general', 'general'],
    ['Café Crew', 'caf-crew'],
    ['टीम', ''],
    ['🎉🎉', ''],
    ['---', ''],
    ['', ''],
    ['abc '.repeat(25), 'abc-'.repeat(20).slice(0, -1)],
    ['x'.repeat(100), 'x'.repeat(80)],
  ])('of %j is %j', (input, want) => {
    expect(channelNameSlug(input)).toBe(want);
    if (want) expect(isValidChannelName(want)).toBe(true);
  });
});

describe('a name as it is typed', () => {
  it('turns capitals lowercase and anything else into one hyphen', () => {
    expect(typeChannelName('Team Design')).toBe('team-design');
    expect(typeChannelName('team  &  design')).toBe('team-design');
    expect(typeChannelName('Q4_Launch')).toBe('q4-launch');
  });

  it('drops a hyphen at the start, but keeps one at the end for the next word', () => {
    expect(typeChannelName(' team')).toBe('team');
    expect(typeChannelName('--team')).toBe('team');
    expect(typeChannelName('team ')).toBe('team-');
    expect(typeChannelName('team --')).toBe('team-');
    expect(typeChannelName(' ')).toBe('');
  });

  it('is not cut at 80, so the box can say it is too long', () => {
    expect(typeChannelName('x'.repeat(90))).toBe('x'.repeat(90));
    expect(channelNameProblem('x'.repeat(81))).toBe(`At most ${MAX_CHANNEL_NAME} characters.`);
    expect(channelNameProblem('x'.repeat(80))).toBe('');
    // The hyphen at the end goes on submit, so it does not count.
    expect(channelNameProblem('x'.repeat(80) + '-')).toBe('');
  });

  it('loses its hyphen at the end when it is sent', () => {
    expect(finishChannelName('team-')).toBe('team');
    expect(finishChannelName('team-design')).toBe('team-design');
  });

  it('keeps the caret where the person was typing', () => {
    // "team design" with the caret after the space: "team-|design".
    expect(caretAfterTyping('team design', 5)).toBe(5);
    // Two spaces typed in the middle collapse into one hyphen.
    expect(caretAfterTyping('team  design', 6)).toBe(5);
    // A space typed before the first letter is dropped.
    expect(caretAfterTyping(' team', 1)).toBe(0);
    expect(caretAfterTyping('Team', 4)).toBe(4);
  });

  it('says what the server says about the format', () => {
    expect(CHANNEL_NAME_FORMAT_MESSAGE).toBe('Use lowercase letters, numbers and hyphens, like team-design.');
  });
});

describe('a conversation that can be renamed', () => {
  it('is a channel people named, never a direct message, a feed or your own chat', () => {
    for (const type of ['group', 'public', 'announcement']) expect(hasOwnName(type)).toBe(true);
    for (const type of ['dm', 'feed', 'self']) expect(hasOwnName(type)).toBe(false);
  });
});
