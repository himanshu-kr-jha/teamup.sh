import { describe, expect, it } from 'vitest';
import type { LeaveRecord } from '@/shared/api/client';
import {
  addDays,
  allowanceText,
  balanceParts,
  balancesCsv,
  daysText,
  describeChange,
  describeLeave,
  draftFrom,
  holidayRange,
  joiningProblem,
  joiningText,
  leaveDays,
  leaveDraftBody,
  leaveDraftProblem,
  ownRemoval,
  provenance,
  quoteText,
  recordedAfterTheFact,
  splitLeave,
} from './leave';

const today = '2026-11-16';

const record = (over: Partial<LeaveRecord>): LeaveRecord => ({
  id: over.startsOn ?? 'x',
  userId: 'ann',
  userName: 'Ann Archer',
  startsOn: '2026-11-18',
  endsOn: '2026-11-20',
  part: 'full',
  note: '',
  addedBy: { id: 'ann', name: 'Ann Archer' },
  addedAt: '2026-11-10T09:00:00Z',
  changedBy: { id: 'ann', name: 'Ann Archer' },
  changedAt: '2026-11-10T09:00:00Z',
  typeId: null,
  typeName: '',
  status: 'approved',
  decidedBy: null,
  decidedAt: null,
  decisionNote: '',
  ...over,
});

describe('leave', () => {
  it('moves dates across a month end', () => {
    expect(addDays('2026-11-30', 1)).toBe('2026-12-01');
    expect(addDays('2026-03-01', -1)).toBe('2026-02-28');
  });

  it('says which days a record covers', () => {
    expect(describeLeave(record({}), today)).toBe('Wed, Nov 18 to Fri, Nov 20');
    expect(describeLeave(record({ endsOn: '2026-11-18' }), today)).toBe('Wed, Nov 18');
    expect(describeLeave(record({ endsOn: null }), today)).toBe('From Wed, Nov 18, no return date yet');
    expect(describeLeave(record({ endsOn: '2026-11-18', part: 'afternoon' }), today)).toBe('Wed, Nov 18, afternoon');
    expect(describeLeave(record({ startsOn: '2027-01-04', endsOn: '2027-01-04' }), today)).toBe('Mon, Jan 4, 2027');
  });

  it('counts days, half days as halves', () => {
    expect(leaveDays(record({}))).toBe(3);
    expect(leaveDays(record({ endsOn: '2026-11-18', part: 'morning' }))).toBe(0.5);
    expect(leaveDays(record({ endsOn: null }))).toBeNull();
  });

  it('puts what is to come first, soonest first, and the past after, latest first', () => {
    const { upcoming, past } = splitLeave(
      [
        record({ startsOn: '2026-12-01', endsOn: '2026-12-02' }),
        record({ startsOn: '2026-11-14', endsOn: '2026-11-17' }),
        record({ startsOn: '2026-10-01', endsOn: '2026-10-01' }),
        record({ startsOn: '2026-11-02', endsOn: '2026-11-03' }),
        record({ startsOn: '2026-09-01', endsOn: null }),
      ],
      today
    );
    expect(upcoming.map((l) => l.startsOn)).toEqual(['2026-09-01', '2026-11-14', '2026-12-01']);
    expect(past.map((l) => l.startsOn)).toEqual(['2026-11-02', '2026-10-01']);
  });

  it('checks a draft before it is sent', () => {
    const draft = { half: false, startsOn: '2026-11-18', endsOn: '2026-11-20', part: 'morning' as const, note: '' };
    expect(leaveDraftProblem(draft)).toBeNull();
    expect(leaveDraftProblem({ ...draft, startsOn: '' })).toMatch(/first day/);
    expect(leaveDraftProblem({ ...draft, endsOn: '2026-11-17' })).toMatch(/before/);
    expect(leaveDraftProblem({ ...draft, endsOn: '2027-11-20' })).toMatch(/year/);
    expect(leaveDraftProblem({ ...draft, note: 'x'.repeat(201) })).toMatch(/200/);
    expect(leaveDraftProblem({ ...draft, endsOn: '' })).toBeNull();
  });

  it('sends a half day as one date and an empty last day as no return date', () => {
    expect(leaveDraftBody({ half: true, startsOn: '2026-11-18', endsOn: '2026-11-25', part: 'afternoon', note: ' Dentist ' })).toEqual({
      startsOn: '2026-11-18',
      endsOn: '2026-11-18',
      part: 'afternoon',
      note: 'Dentist',
    });
    expect(leaveDraftBody({ half: false, startsOn: '2026-11-18', endsOn: '', part: 'morning', note: '' })).toEqual({
      startsOn: '2026-11-18',
      endsOn: null,
      part: 'full',
      note: '',
    });
    expect(draftFrom(record({ endsOn: null })).endsOn).toBe('');
    expect(draftFrom(record({ part: 'afternoon', endsOn: '2026-11-18' }))).toMatchObject({ half: true, part: 'afternoon' });
  });

  it('says who added it, and who changed it', () => {
    expect(provenance(record({}))).toBe('Added by Ann Archer on Nov 10, 2026');
    expect(
      provenance(record({ changedBy: { id: 'mia', name: 'Mia Manager' }, changedAt: '2026-11-12T09:00:00Z' }))
    ).toBe('Added by Ann Archer on Nov 10, 2026. Changed by Mia Manager on Nov 12, 2026');
    expect(provenance(record({ addedBy: null }))).toMatch(/since left/);
  });

  it('notices leave recorded once its first day was already under way', () => {
    expect(recordedAfterTheFact(record({}))).toBe(false);
    expect(recordedAfterTheFact(record({ startsOn: '2026-11-05', addedAt: '2026-11-10T09:00:00Z' }))).toBe(true);
  });

  it('reads a change as a line of history', () => {
    expect(
      describeChange(
        { action: 'changed', startsOn: '2026-11-18', endsOn: '2026-11-19', part: 'full', note: '', actor: { id: 'm', name: 'Mia Manager' }, at: '', typeName: '' },
        today
      )
    ).toBe('Changed by Mia Manager: Wed, Nov 18 to Thu, Nov 19');
    expect(
      describeChange(
        { action: 'rejected', startsOn: '2026-11-18', endsOn: '2026-11-18', part: 'full', note: '', actor: { id: 'm', name: 'Mia Manager' }, at: '', typeName: '' },
        today
      )
    ).toBe('Turned down by Mia Manager: Wed, Nov 18');
  });

  it('says days in words', () => {
    expect(daysText(1)).toBe('1 day');
    expect(daysText(2.5)).toBe('2.5 days');
    expect(daysText(0.8333333)).toBe('0.83 days');
    expect(allowanceText({ daysPerYear: 12, carryOverMax: 5 })).toBe('12 days a year, carry over up to 5 days');
    expect(allowanceText({ daysPerYear: 6, carryOverMax: 0 })).toBe('6 days a year, unused days lapse on 31 December');
    expect(allowanceText({ daysPerYear: null, carryOverMax: 0 })).toBe('No limit');
  });

  it('says what asking does to the allowance', () => {
    expect(quoteText({ days: 3, left: 9, overBy: 0 })).toBe('3 days. 9 days left after this.');
    expect(quoteText({ days: 6, left: -0.5, overBy: 0.5 })).toBe('6 days. Over the allowance by 0.5 days.');
    expect(quoteText({ days: 2, left: null, overBy: 0 })).toBe('2 days.');
    expect(quoteText({ days: 0, left: 4, overBy: 0 })).toBe('No working days. 4 days left after this.');
  });

  it('lets you withdraw a request, and cancel approved leave only until it starts', () => {
    expect(ownRemoval({ status: 'pending', startsOn: '2026-11-10' }, today)).toBe('withdraw');
    expect(ownRemoval({ status: 'approved', startsOn: '2026-11-17' }, today)).toBe('cancel');
    expect(ownRemoval({ status: 'approved', startsOn: '2026-11-16' }, today)).toBeNull();
    expect(ownRemoval({ status: 'rejected', startsOn: '2026-11-17' }, today)).toBe('clear');
  });

  it('writes the balances as a spreadsheet', () => {
    const b = {
      typeId: 't',
      typeName: 'Casual',
      daysPerYear: 12,
      own: false,
      carryOverMax: 5,
      carried: 2,
      earned: 11,
      adjustments: -1,
      used: 3,
      pending: 1,
      left: 8,
    };
    expect(balanceParts(b)).toBe('11 days earned, 2 days carried over, -1 day adjusted, 3 days used, 1 day asked');
    const csv = balancesCsv([
      { name: '=Sam, Sales', joinedOn: '2026-03-09', balances: [b, { ...b, typeName: 'Unpaid', daysPerYear: null, left: null }] },
      { name: 'Nia New', joinedOn: null, balances: [b] },
    ]);
    expect(csv.split('\r\n')).toEqual([
      '\ufeffName,Joining date,Type,Days a year,Carried over,Earned,Adjusted,Used,Asked,Left',
      `"'=Sam, Sales",2026-03-09,Casual,12,2,11,-1,3,1,8`,
      `"'=Sam, Sales",2026-03-09,Unpaid,No limit,2,11,-1,3,1,`,
      'Nia New,,Casual,12,2,11,-1,3,1,8',
      '',
    ]);
  });

  it('says what a joining date means, and keeps it believable', () => {
    expect(joiningText({ joinedOn: '2026-03-09', accountOn: '2026-11-01' })).toBe('Joined on Mar 9, 2026. Leave is earned from that month.');
    expect(joiningText({ joinedOn: null, accountOn: '2026-11-01' })).toBe(
      'No joining date set, so leave is earned from when the account was made, Nov 1, 2026.'
    );
    expect(joiningProblem('', today)).toBeNull();
    expect(joiningProblem('1969-12-31', today)).toMatch(/1970/);
    expect(joiningProblem('2027-11-16', today)).toBeNull();
    expect(joiningProblem('2027-11-17', today)).toMatch(/a year ahead/);
  });

  it('lists holidays from January to the end of next year, and in January from December too', () => {
    expect(holidayRange('2026-11-16')).toEqual({ from: '2026-01-01', to: '2027-12-31' });
    expect(holidayRange('2026-02-01')).toEqual({ from: '2026-01-01', to: '2027-12-31' });
    // On New Year's day a holiday added for the week before is still there to see and remove.
    expect(holidayRange('2027-01-01')).toEqual({ from: '2026-12-01', to: '2028-12-31' });
    expect(holidayRange('2027-01-31')).toEqual({ from: '2026-12-01', to: '2028-12-31' });
    expect(holidayRange('2026-12-31')).toEqual({ from: '2026-01-01', to: '2027-12-31' });
  });
});
