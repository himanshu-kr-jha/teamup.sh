import { describe, expect, it } from 'vitest';
import {
  answerWord,
  countsAsBusy,
  guestResponseWord,
  inviteOrganizerTime,
  inviteDayTile,
  inviteTime,
  inviteStateWord,
  normalizeInviteState,
  organizerLabel,
  type MailInvite,
} from './invites';

function invite(over: Partial<MailInvite> = {}): MailInvite {
  return {
    id: 'i1',
    title: 'Design review',
    start: '2027-01-05T09:30:00Z',
    end: '2027-01-05T10:30:00Z',
    allDay: false,
    timeZone: 'Asia/Kolkata',
    organizer: { name: 'Ravi Kumar', address: 'ravi@partner.test' },
    state: 'invited',
    canAnswer: true,
    ...over,
  };
}

describe('inviteTime', () => {
  it('says the time in the viewer zone', () => {
    expect(inviteTime(invite(), 'Asia/Kolkata')).toBe('Tue 5 Jan 2027, 15:00 to 16:00');
    expect(inviteTime(invite(), 'UTC')).toBe('Tue 5 Jan 2027, 09:30 to 10:30');
  });
  it('moves the day when the zones are far apart', () => {
    expect(inviteTime(invite({ start: '2027-01-05T22:00:00Z', end: '2027-01-05T23:00:00Z' }), 'Asia/Kolkata')).toBe('Wed 6 Jan 2027, 03:30 to 04:30');
  });
  it('names both days when it crosses midnight', () => {
    expect(inviteTime(invite({ start: '2027-01-05T23:00:00Z', end: '2027-01-06T01:00:00Z' }), 'UTC')).toBe('Tue 5 Jan 2027, 23:00 to Wed 6 Jan 2027, 01:00');
  });
  it('says an all-day event by its days, whatever the zone', () => {
    const a = invite({ allDay: true, start: '2027-01-05', end: '2027-01-06' });
    expect(inviteTime(a, 'Pacific/Auckland')).toBe('Tue 5 Jan 2027, all day');
    expect(inviteTime(invite({ allDay: true, start: '2027-01-05', end: '2027-01-08' }), 'UTC')).toBe('Tue 5 Jan 2027 to Thu 7 Jan 2027, all day');
  });
});

describe('inviteOrganizerTime', () => {
  it('is the organizer zone when it differs', () => {
    expect(inviteOrganizerTime(invite({ timeZone: 'America/New_York' }), 'Asia/Kolkata')).toBe('04:30 to 05:30 in America/New_York');
  });
  it('is nothing when the zone is the same, or the clocks agree', () => {
    expect(inviteOrganizerTime(invite(), 'Asia/Kolkata')).toBeNull();
    expect(inviteOrganizerTime(invite({ timeZone: 'Europe/London' }), 'UTC')).toBeNull();
  });
  it('is nothing for an all-day event or an unknown zone', () => {
    expect(inviteOrganizerTime(invite({ allDay: true, start: '2027-01-05', end: '2027-01-06', timeZone: 'America/New_York' }), 'UTC')).toBeNull();
    expect(inviteOrganizerTime(invite({ timeZone: '' }), 'UTC')).toBeNull();
    expect(inviteOrganizerTime(invite({ timeZone: 'Not/AZone' }), 'UTC')).toBeNull();
  });
});

describe('states', () => {
  it('has the fixed words', () => {
    expect(inviteStateWord('invited')).toBe('Invited');
    expect(inviteStateWord('accepted')).toBe('Accepted');
    expect(inviteStateWord('tentative')).toBe('Maybe');
    expect(inviteStateWord('declined')).toBe('Declined');
    expect(inviteStateWord('cancelled')).toBe('Cancelled');
  });
  it('reads the words a server might use', () => {
    expect(normalizeInviteState('maybe')).toBe('tentative');
    expect(normalizeInviteState('Accepted')).toBe('accepted');
    expect(normalizeInviteState('needs-action')).toBe('invited');
    expect(normalizeInviteState('canceled')).toBe('cancelled');
    expect(normalizeInviteState(undefined)).toBeUndefined();
    expect(normalizeInviteState('what')).toBeUndefined();
  });
  it('counts an event as busy only once it is accepted', () => {
    expect(countsAsBusy(undefined)).toBe(true);
    expect(countsAsBusy('accepted')).toBe(true);
    expect(countsAsBusy('invited')).toBe(false);
    expect(countsAsBusy('tentative')).toBe(false);
    expect(countsAsBusy('declined')).toBe(false);
  });
  it('names the buttons', () => {
    expect(answerWord('accepted')).toBe('Accept');
    expect(answerWord('tentative')).toBe('Maybe');
    expect(answerWord('declined')).toBe('Decline');
  });
});

describe('guestResponseWord', () => {
  it('says what each guest answered', () => {
    expect(guestResponseWord('accepted')).toBe('Accepted');
    expect(guestResponseWord('declined')).toBe('Declined');
    expect(guestResponseWord('tentative')).toBe('Maybe');
    expect(guestResponseWord(undefined)).toBe('No answer yet');
    expect(guestResponseWord(null)).toBe('No answer yet');
    expect(guestResponseWord('')).toBe('No answer yet');
  });
});

describe('organizerLabel', () => {
  it('uses the name, the address, or a plain string', () => {
    expect(organizerLabel({ name: 'Ravi Kumar', address: 'r@x.test' })).toBe('Ravi Kumar (r@x.test)');
    expect(organizerLabel({ address: 'r@x.test' })).toBe('r@x.test');
    expect(organizerLabel('r@x.test')).toBe('r@x.test');
  });
});

describe('inviteDayTile', () => {
  it("is the first day in the viewer's zone: month, day and weekday", () => {
    expect(inviteDayTile(invite(), 'Asia/Kolkata')).toEqual({ month: 'Jan', day: '5', weekday: 'Tue' });
    expect(inviteDayTile(invite({ start: '2027-01-05T22:00:00Z', end: '2027-01-05T23:00:00Z' }), 'Asia/Kolkata')).toEqual({ month: 'Jan', day: '6', weekday: 'Wed' });
  });
  it('takes an all-day event by its date, whatever the zone', () => {
    expect(inviteDayTile(invite({ allDay: true, start: '2027-01-02', end: '2027-01-03' }), 'America/Los_Angeles')).toEqual({ month: 'Jan', day: '2', weekday: 'Sat' });
  });
});
