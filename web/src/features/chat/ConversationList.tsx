import { useState } from 'react';
import { Bot, Ellipsis, EyeOff, Hash, Megaphone, MessagesSquare, SquarePen } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { SkeletonRows } from '@teamup/ui/skeleton';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { cn } from '@/shared/utils/cn';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { PresenceDot } from '@/features/presence/PresenceDot';
import type { PresenceStatus } from '@/features/presence/usePresence';
import { canHide } from './hidden';

/** A conversation as the list needs it: the server's channel row. */
type Conversation = any;

export interface ConversationGroup {
  label: string;
  items: Conversation[];
  /** Your own chat is pinned with no heading: its name already says it is you. */
  heading: boolean;
}

export interface ConversationListProps {
  groups: ConversationGroup[];
  activeId?: string | null;
  loading: boolean;
  statusOf: (userId: string) => PresenceStatus;
  personOf: (userId: string) => { note?: string } | undefined;
  onOpen: (id: string) => void;
  onHide: (conversation: Conversation) => void;
  onNewChat: () => void;
  onNewChannel: () => void;
  /**
   * Whether this conversation is being hidden right now: its menu must not
   * hand the focus back to a row that is going away, as the next row takes it.
   */
  isHiding?: (id: string) => boolean;
}

/**
 * Every conversation you are in: channels, then people, each section with the
 * latest on top. The open one is in the tint; anything unread is in bold with
 * a count. A channel is a #, a person is their picture with whether they are
 * around, which is what you want to know before starting to type.
 */
export function ConversationList({
  groups,
  activeId,
  loading,
  statusOf,
  personOf,
  onOpen,
  onHide,
  onNewChat,
  onNewChannel,
  isHiding = () => false,
}: ConversationListProps) {
  const [menuFor, setMenuFor] = useState<string | null>(null);
  const empty = !loading && groups.every((g) => g.items.length === 0);

  return (
    <div className="flex h-full flex-col">
      <div className="flex h-14 shrink-0 items-center gap-1 border-b border-border pl-4 pr-2">
        <h1 className="min-w-0 flex-1 truncate text-section font-semibold">Chat</h1>
        <IconButton label="New channel" onClick={onNewChannel}>
          <Hash />
        </IconButton>
        <IconButton label="New chat" onClick={onNewChat}>
          <SquarePen />
        </IconButton>
      </div>

      <nav aria-label="Conversations" className="flex-1 overflow-y-auto px-2 pb-4 pt-2">
        {loading ? (
          <SkeletonRows rows={6} label="Loading conversations" className="px-2" />
        ) : empty ? (
          <EmptyState
            icon={<MessagesSquare />}
            title="No conversations yet"
            actions={<Button onClick={onNewChat}>Start a chat</Button>}
          >
            Chat with one person, or make a channel for a team or a topic.
          </EmptyState>
        ) : (
          groups.map((group) =>
            group.items.length === 0 ? null : (
              <div key={group.label} role="group" aria-label={group.label} className={group.heading ? 'mt-3 first:mt-1' : 'mb-1'}>
                {group.heading && (
                  <h2 className="px-2.5 pb-1 text-caption font-semibold text-muted-foreground">{group.label}</h2>
                )}
                <ul className="space-y-px">
                  {group.items.map((c) => (
                    <Row
                      key={c.id}
                      conversation={c}
                      active={c.id === activeId}
                      menuOpen={menuFor === c.id}
                      onMenu={(open) => setMenuFor(open ? c.id : null)}
                      statusOf={statusOf}
                      personOf={personOf}
                      onOpen={onOpen}
                      onHide={onHide}
                      isHiding={() => isHiding(c.id)}
                    />
                  ))}
                </ul>
              </div>
            )
          )
        )}
      </nav>
    </div>
  );
}

function Row({
  conversation: c,
  active,
  menuOpen,
  onMenu,
  statusOf,
  personOf,
  onOpen,
  onHide,
  isHiding,
}: {
  conversation: Conversation;
  active: boolean;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
  statusOf: (userId: string) => PresenceStatus;
  personOf: (userId: string) => { note?: string } | undefined;
  onOpen: (id: string) => void;
  onHide: (conversation: Conversation) => void;
  isHiding: () => boolean;
}) {
  const hideable = canHide(c);
  const unread = c.unreadCount > 0 && !active;
  return (
    <li
      className={cn(
        'group/row flex min-h-9 items-center rounded-md text-small transition-colors duration-fast',
        active
          ? 'bg-primary-subtle text-primary-subtle-foreground'
          : cn('text-foreground hover:bg-accent', menuOpen && 'bg-accent')
      )}
      // Right-click, or a long press on a phone, opens the same menu as the one beside it.
      onContextMenu={
        hideable
          ? (e) => {
              e.preventDefault();
              onMenu(true);
            }
          : undefined
      }
    >
      <Button
        type="button"
        variant="ghost"
        data-conversation={c.id}
        aria-current={active ? 'true' : undefined}
        onClick={() => onOpen(c.id)}
        className={cn(
          'h-9 min-w-0 flex-1 justify-start gap-2.5 rounded-md px-2.5 text-small font-normal coarse:h-11 hover:bg-transparent hover:text-current focus-visible:ring-inset focus-visible:ring-offset-0',
          hideable && 'pr-1'
        )}
      >
        <Icon conversation={c} statusOf={statusOf} personOf={personOf} />
        <span data-name className={cn('min-w-0 flex-1 truncate text-left', (unread || active) && 'font-semibold', unread && 'text-foreground')}>
          {c.name || 'Unnamed'}
        </span>
        {unread && (
          <span
            data-unread-count
            aria-label={`${c.unreadCount} unread`}
            className="flex h-5 min-w-5 items-center justify-center rounded-full bg-primary px-1.5 text-caption font-semibold tabular-nums text-primary-foreground"
          >
            {c.unreadCount > 9 ? '9+' : c.unreadCount}
          </span>
        )}
      </Button>
      {hideable && (
        <DropdownMenu modal={false} open={menuOpen} onOpenChange={onMenu}>
          <DropdownMenuTrigger asChild>
            {/* Always in its place, shown on hover or focus, so nothing moves when
                it appears; always shown where there is no hover. */}
            <IconButton
              label="Conversation actions"
              size="sm"
              className="mr-0.5 opacity-0 focus-visible:opacity-100 group-hover/row:opacity-100 data-[state=open]:opacity-100 coarse:opacity-100"
            >
              <Ellipsis />
            </IconButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent
            align="end"
            // Focus moves on to the next conversation instead of back to a row that is going away.
            onCloseAutoFocus={(e) => {
              if (isHiding()) e.preventDefault();
            }}
          >
            <DropdownMenuItem onSelect={() => onHide(c)}>
              <EyeOff className="mr-2 size-4" aria-hidden="true" />
              Hide conversation
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </li>
  );
}

function Icon({
  conversation: c,
  statusOf,
  personOf,
}: {
  conversation: Conversation;
  statusOf: (userId: string) => PresenceStatus;
  personOf: (userId: string) => { note?: string } | undefined;
}) {
  if (c.type === 'dm') {
    return (
      <span className="relative flex shrink-0">
        <PersonAvatar userId={c.counterpartId} name={c.name} className="size-6" fallbackClassName="text-tiny text-foreground" />
        <PresenceDot
          status={statusOf(c.counterpartId)}
          note={personOf(c.counterpartId)?.note}
          className="absolute -bottom-0.5 -right-0.5 size-2.5"
        />
      </span>
    );
  }
  if (c.type === 'self') {
    return (
      <span className="flex shrink-0">
        <PersonAvatar userId={c.counterpartId} name={c.name} className="size-6" fallbackClassName="text-tiny text-foreground" />
      </span>
    );
  }
  const Glyph = c.type === 'feed' ? Bot : c.type === 'announcement' ? Megaphone : Hash;
  return (
    <span className="flex size-6 shrink-0 items-center justify-center text-muted-foreground">
      <Glyph className="size-4" aria-hidden="true" />
    </span>
  );
}
