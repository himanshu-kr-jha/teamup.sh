import { describe, expect, it } from 'vitest';
import { joinedLabel, memberStatus } from './memberStatus';

// The Joined and Status columns of the member table (Settings board).
describe('member status and joined', () => {
  it('says Active, Invited for somebody still on the password they were given, or Deactivated', () => {
    expect(memberStatus({ isActive: true, mustChangePassword: false })).toEqual({ label: 'Active', tone: 'success' });
    expect(memberStatus({ isActive: true, mustChangePassword: true })).toEqual({ label: 'Invited', tone: 'warning' });
    expect(memberStatus({ isActive: false })).toEqual({ label: 'Deactivated', tone: 'neutral' });
  });

  it('says the month they joined, "Mar 2024", and "Not yet" before they first sign in', () => {
    expect(joinedLabel({ createdAt: '2024-03-14T10:00:00Z', mustChangePassword: false })).toBe('Mar 2024');
    expect(joinedLabel({ createdAt: '2024-03-14T10:00:00Z', mustChangePassword: true })).toBe('Not yet');
    expect(joinedLabel({ createdAt: 'nonsense' })).toBe('');
  });
});
