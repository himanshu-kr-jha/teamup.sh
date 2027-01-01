/** What the person looking may do on the Members list. */
export interface MemberAbilities {
  canMembers: boolean;
  canRoles: boolean;
  /** Approves leave, and so keeps people's joining dates. */
  canLeave: boolean;
  isOwner: boolean;
  currentUserId?: string;
}

export type MemberActionKey = 'edit' | 'assign' | 'reset' | 'recovery' | 'deactivate';

export interface MemberAction {
  key: MemberActionKey;
  label: string;
  destructive?: boolean;
}

interface MemberLike {
  id: string;
  roles?: string[] | null;
  workAddress?: string | null;
  recoveryOnMail?: boolean;
}

/**
 * The actions in a member's row menu, in order, the same ones the row had as
 * buttons before the revamp. Nobody resets, deactivates or changes the
 * recovery email of themselves, and only an owner does so for an owner.
 */
export function memberActions(member: MemberLike, may: MemberAbilities): MemberAction[] {
  const other = member.id !== may.currentUserId;
  const reachable = may.isOwner || !(member.roles ?? []).includes('owner');
  const actions: MemberAction[] = [];
  if (may.canMembers || may.canLeave) actions.push({ key: 'edit', label: 'Edit' });
  if (may.canRoles) actions.push({ key: 'assign', label: 'Assign role' });
  if (may.canMembers && other && reachable) actions.push({ key: 'reset', label: 'Reset password' });
  if (may.canMembers && other && reachable && (member.workAddress || member.recoveryOnMail)) {
    actions.push({ key: 'recovery', label: 'Recovery email' });
  }
  if (may.canMembers && other) actions.push({ key: 'deactivate', label: 'Deactivate…', destructive: true });
  return actions;
}
