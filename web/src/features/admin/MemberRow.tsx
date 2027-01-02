import { Fragment } from 'react';
import { MoreHorizontal, X } from 'lucide-react';
import { Badge } from '@teamup/ui/badge';
import { Button, IconButton } from '@teamup/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { cn } from '@teamup/ui/cn';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { PresenceDot } from '@/features/presence/PresenceDot';
import type { MemberAction, MemberActionKey } from './memberActions';
import { joinedLabel, memberStatus } from './memberStatus';

const STATUS_TONE = { success: 'success', warning: 'warning', neutral: 'secondary' } as const;

export interface MemberRowMember {
  id: string;
  name: string;
  email: string;
  avatarUrl?: string | null;
  jobTitle?: string | null;
  teams?: string[] | null;
  workAddress?: string | null;
  recoveryOnMail?: boolean;
  isActive?: boolean;
  mustChangePassword?: boolean;
  createdAt?: string;
}

/** The table's columns from lg up: name, roles, team, joined, status, menu. Shared with the header. */
export const MEMBER_GRID = 'lg:grid-cols-[minmax(0,2.4fr)_minmax(0,1.3fr)_minmax(0,1fr)_5.5rem_6.5rem_2.25rem]';

/**
 * One person on the Members list: a row of the table on a wide screen, a card
 * of its own on a phone. What can be done to them is in one menu at the end.
 */
export function MemberRow({
  member: u,
  status,
  roleBadges,
  actions,
  onAction,
}: {
  member: MemberRowMember;
  status: Parameters<typeof PresenceDot>[0]['status'];
  /** Their roles; a role with onRemove can be taken off here. */
  roleBadges: Array<{ name: string; onRemove?: () => void }>;
  actions: MemberAction[];
  onAction: (key: MemberActionKey) => void;
}) {
  const teams = u.teams ?? [];
  const last = actions[actions.length - 1];
  return (
    // A table row from lg up; below it, beside the settings list on a tablet or
    // alone on a phone, a card, so a long name keeps its width.
    <div
      role="listitem"
      aria-label={u.name}
      className={cn(
        'grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-3 rounded-xl border border-border bg-card p-4',
        MEMBER_GRID,
        'lg:items-center lg:gap-4 lg:rounded-none lg:border-0 lg:bg-transparent lg:px-4 lg:py-3'
      )}
    >
      <div className="flex min-w-0 items-start gap-3 lg:items-center">
        <div className="relative shrink-0">
          <UserAvatar name={u.name} src={u.avatarUrl} className="size-9" />
          <PresenceDot status={status} className="absolute -bottom-0.5 -right-0.5" />
        </div>
        <div className="min-w-0 flex-1">
          <p className="break-words font-semibold leading-snug lg:truncate" title={u.name}>{u.name}</p>
          {/* One line, as the Settings board draws it: the address they sign in with, then their company role. The
              recovery email of somebody on a work address is its title. */}
          <p
            className="break-anywhere text-small text-muted-foreground lg:truncate lg:[overflow-wrap:normal]"
            title={u.workAddress ? `Recovery email ${u.email}` : undefined}
          >
            {/* Plain text, not the address split at its @: on a laptop the line is cut at its end, never broken in two. */}
            {u.workAddress ? (
              <span title={u.workAddress} data-testid="member-work-address">
                {u.workAddress}
              </span>
            ) : (
              <span title={u.email}>{u.email}</span>
            )}
            {u.jobTitle && (
              <>
                {' \u00b7 '}
                <span data-testid="member-job-title">{u.jobTitle}</span>
              </>
            )}
          </p>
          {u.recoveryOnMail && (
            <p className="mt-1 text-caption text-warning-subtle-foreground" data-testid="member-recovery-on-mail">
              Their email is on TeamUp Mail, so password reset links would not reach them outside it.
            </p>
          )}
        </div>
      </div>

      {/* On a phone the menu sits beside the name, top right of the card. */}
      <div className="col-start-2 row-start-1 lg:col-start-6">
        {actions.length > 0 && (
          <DropdownMenu modal={false}>
            <DropdownMenuTrigger asChild>
              <IconButton label={`Actions for ${u.name}`} size="sm">
                <MoreHorizontal aria-hidden="true" />
              </IconButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-48">
              {actions.map((a) => (
                <Fragment key={a.key}>
                  {a.destructive && a === last && actions.length > 1 && <DropdownMenuSeparator />}
                  <DropdownMenuItem
                    onSelect={() => onAction(a.key)}
                    className={cn(a.destructive && 'text-destructive focus:text-destructive')}
                  >
                    {a.label}
                  </DropdownMenuItem>
                </Fragment>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      <div className="col-span-2 flex flex-wrap items-center gap-1 lg:col-span-1 lg:col-start-2 lg:row-start-1">
        <span className="sr-only">Roles: </span>
        {roleBadges.map((r) => (
          <Badge key={r.name} variant="secondary" className="gap-1">
            {r.name}
            {r.onRemove && (
              <Button
                variant="ghost"
                size="icon-sm"
                onClick={r.onRemove}
                aria-label={`Remove ${r.name} from ${u.name}`}
                title={`Remove ${r.name}`}
                className="-my-1 -mr-1.5 ml-0.5 size-5 rounded-full opacity-70 hover:bg-background/60 hover:opacity-100 [&_svg]:size-3"
              >
                <X aria-hidden="true" />
              </Button>
            )}
          </Badge>
        ))}
        {roleBadges.length === 0 && <span className="text-small text-muted-foreground">No roles</span>}
      </div>

      <div className="col-span-2 min-w-0 text-small lg:col-span-1 lg:col-start-3 lg:row-start-1">
        {teams.length > 0 ? (
          <p className="break-words" data-testid="member-teams">
            <span className="text-muted-foreground lg:sr-only">Team: </span>
            {teams.join(', ')}
          </p>
        ) : (
          <p className="text-muted-foreground">No team</p>
        )}
      </div>

      <p className="col-span-2 text-small text-muted-foreground lg:col-span-1 lg:col-start-4 lg:row-start-1 lg:text-foreground" data-testid="member-joined">
        <span className="lg:sr-only">Joined </span>
        {joinedLabel(u)}
      </p>
      <div className="col-span-2 lg:col-span-1 lg:col-start-5 lg:row-start-1">
        <Badge variant={STATUS_TONE[memberStatus(u).tone]} data-testid="member-status">
          {memberStatus(u).label}
        </Badge>
      </div>
    </div>
  );
}
