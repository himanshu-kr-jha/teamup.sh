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
import { EmailAddress } from '@/shared/components/EmailAddress';
import { PresenceDot } from '@/features/presence/PresenceDot';
import type { MemberAction, MemberActionKey } from './memberActions';

export interface MemberRowMember {
  id: string;
  name: string;
  email: string;
  avatarUrl?: string | null;
  jobTitle?: string | null;
  teams?: string[] | null;
  workAddress?: string | null;
  recoveryOnMail?: boolean;
}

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
        'lg:grid-cols-[minmax(0,2.4fr)_minmax(0,1.4fr)_minmax(0,1fr)_2.25rem] lg:items-center lg:gap-4 lg:rounded-none lg:border-0 lg:bg-transparent lg:px-4 lg:py-3'
      )}
    >
      <div className="flex min-w-0 items-start gap-3 lg:items-center">
        <div className="relative shrink-0">
          <UserAvatar name={u.name} src={u.avatarUrl} className="size-9" />
          <PresenceDot status={status} className="absolute -bottom-0.5 -right-0.5" />
        </div>
        <div className="min-w-0 flex-1">
          <p className="break-words font-semibold leading-snug">{u.name}</p>
          {u.workAddress ? (
            <>
              <p className="break-anywhere text-small">
                <span className="text-muted-foreground">Signs in with </span>
                <EmailAddress value={u.workAddress} className="font-medium" testId="member-work-address" />
              </p>
              <p className="break-anywhere text-small text-muted-foreground">
                Recovery email <EmailAddress value={u.email} />
              </p>
            </>
          ) : (
            <p className="break-anywhere text-small text-muted-foreground">
              <EmailAddress value={u.email} />
            </p>
          )}
          {u.jobTitle && (
            <p className="break-words text-small text-muted-foreground" data-testid="member-job-title">
              {u.jobTitle}
            </p>
          )}
          {u.recoveryOnMail && (
            <p className="mt-1 text-caption text-warning-subtle-foreground" data-testid="member-recovery-on-mail">
              Their email is on TeamUp Mail, so password reset links would not reach them outside it.
            </p>
          )}
        </div>
      </div>

      {/* On a phone the menu sits beside the name, top right of the card. */}
      <div className="col-start-2 row-start-1 lg:col-start-4">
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
    </div>
  );
}
