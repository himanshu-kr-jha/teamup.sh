import { describe, expect, it } from 'vitest';
import { memberActions, type MemberAbilities } from './memberActions';

const all: MemberAbilities = { canMembers: true, canRoles: true, canLeave: true, isOwner: true, currentUserId: 'me' };
const labels = (member: Parameters<typeof memberActions>[0], may: MemberAbilities) => memberActions(member, may).map((a) => a.label);

const alice = { id: 'a', roles: ['member'], workAddress: null, recoveryOnMail: false };

describe('what can be done to a member, from the row’s menu', () => {
  it('gives somebody who manages members every action for a colleague, Deactivate last', () => {
    expect(labels(alice, all)).toEqual(['Edit', 'Assign role', 'Reset password', 'Deactivate…']);
  });

  it('offers Recovery email only for somebody who signs in with a work address or whose email is on Mail', () => {
    expect(labels({ ...alice, workAddress: 'alice@acme.test' }, all)).toContain('Recovery email');
    expect(labels({ ...alice, recoveryOnMail: true }, all)).toContain('Recovery email');
  });

  it('never offers to reset, deactivate or change the recovery of yourself', () => {
    expect(labels({ ...alice, id: 'me', workAddress: 'me@acme.test' }, all)).toEqual(['Edit', 'Assign role']);
  });

  it('keeps an owner’s password and recovery to other owners', () => {
    const owner = { ...alice, roles: ['owner'], workAddress: 'o@acme.test' };
    expect(labels(owner, { ...all, isOwner: false })).toEqual(['Edit', 'Assign role', 'Deactivate…']);
  });

  it('gives somebody who only approves leave Edit, for the joining date', () => {
    expect(labels(alice, { ...all, canMembers: false, canRoles: false })).toEqual(['Edit']);
  });

  it('gives somebody who only keeps roles Assign role', () => {
    expect(labels(alice, { ...all, canMembers: false, canLeave: false })).toEqual(['Assign role']);
  });

  it('gives somebody who may change nothing no actions, so no menu', () => {
    expect(labels(alice, { ...all, canMembers: false, canRoles: false, canLeave: false })).toEqual([]);
  });

  it('marks Deactivate as the one that cannot be undone', () => {
    expect(memberActions(alice, all).find((a) => a.key === 'deactivate')!.destructive).toBe(true);
  });
});
