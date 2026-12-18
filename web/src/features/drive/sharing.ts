// TeamUp Drive, stage 4: the rules behind the sharing dialog and Shared with
// me. Pure: no React, no requests. The server (internal/drive) has the same
// rules and is what decides.

import type { DriveGrant, DriveRole, GrantRole } from './api';

/** One person or team in the sharing dialog: the item's own, or from a folder above it. */
export interface ShareRow {
  key: string;
  kind: 'user' | 'team';
  id: string;
  name: string;
  role: GrantRole;
  inherited: boolean;
  /** The folder an inherited row comes from. */
  from: string | null;
}

/** The dialog's rows from what the server answered, the item's own first. */
export function grantRows(grants: DriveGrant[]): ShareRow[] {
  const rows = grants.flatMap((g): ShareRow[] => {
    const who = g.user ?? g.team;
    if (!who) return [];
    return [
      {
        key: g.inherited ? `inherited:${g.id}` : `${g.user ? 'user' : 'team'}:${who.id}`,
        kind: g.user ? 'user' : 'team',
        id: who.id,
        name: who.name,
        role: g.role,
        inherited: g.inherited,
        from: g.fromFolder?.name ?? null,
      },
    ];
  });
  return [...rows.filter((r) => !r.inherited), ...rows.filter((r) => r.inherited)];
}

/** The link switch's words. */
export function linkSwitchLabel(organization: string): string {
  return `Anyone in ${organization} with the link can view`;
}

/** A role as a person reads it. */
export function roleLabel(role: DriveRole): string {
  if (role === 'owner') return 'Owner';
  return role === 'editor' ? 'Editor' : 'Viewer';
}

/** Whether somebody with this role may change the item: rename, move, trash, share. */
export function canChange(role: DriveRole | undefined): boolean {
  return role === 'owner' || role === 'editor';
}

/** Where a drive.shared notification takes its reader. */
export function sharedNotificationPath(data: { itemId?: unknown; itemKind?: unknown } | undefined): string | null {
  if (!data || typeof data.itemId !== 'string' || data.itemId === '') return null;
  return data.itemKind === 'folder' ? `/drive/folder/${data.itemId}` : `/drive/f/${data.itemId}`;
}

export const NOTHING_SHARED = 'Nothing has been shared with you yet.';
export const NOT_FOUND = 'This file does not exist, or you do not have access to it. Ask the person who sent you the link.';
