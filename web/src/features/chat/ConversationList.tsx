import { useRef, useState } from 'react';
import { Bot, Ellipsis, EyeOff, Hash, ListFilter, Megaphone, MessagesSquare, SquarePen, X } from 'lucide-react';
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
  // Typing part of a name narrows the list to the conversations it is in.
  const [filtering, setFiltering] = useState(false);
  const [filter, setFilter] = useState('');
  const filterRef = useRef<HTMLInputElement>(null);
  const filterButtonRef = useRef<HTMLButtonElement>(null);
  const empty = !loading && groups.every((g) => g.items.length === 0);
  const words = filter.trim().toLowerCase();
  const shown = words
    ? groups.map((g) => ({ ...g, items: g.items.filter((c) => (c.name ?? '').toLowerCase().includes(words)) }))
    : groups;
  const noMatch = !empty && !!words && shown.every((g) => g.items.length === 0);
  // The box goes away, so the focus goes back to the button that opened it.
  const stopFiltering = () => {
    setFilter('');
    setFiltering(false);
    filterButtonRef.current?.focus();
  };

  return (
    <div className="flex h-full flex-col">
      <div className="flex h-[52px] shrink-0 items-center gap-0.5 border-b border-border pl-4 pr-2 max-sm:h-14">
        <h1 className="min-w-0 flex-1 truncate text-body font-bold max-sm:text-section">Chat</h1>
        <IconButton
          ref={filterButtonRef}
          label="Filter conversations"
          size="sm"
          aria-pressed={filtering}
          className="text-muted-foreground max-sm:size-11"
          onClick={() => {
            if (filtering) return stopFiltering();
            setFiltering(true);
            window.requestAnimationFrame(() => filterRef.current?.focus());
          }}
        >
          <ListFilter />
        </IconButton>
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger asChild>
            <IconButton label="New conversation" size="sm" className="text-muted-foreground max-sm:size-11">
              <SquarePen />
            </IconButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem onSelect={onNewChat}>
              <SquarePen className="mr-2 size-4" aria-hidden="true" />
              New chat
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={onNewChannel}>
              <Hash className="mr-2 size-4" aria-hidden="true" />
              New channel
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {filtering && (
        <div className="flex shrink-0 items-center gap-1 border-b border-border px-2 py-1.5">
          <input
            ref={filterRef}
            autoFocus
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                stopFiltering();
              }
            }}
            aria-label="Filter conversations"
            placeholder="Filter by name"
            className="h-8 min-w-0 flex-1 rounded-md border border-input bg-background px-2.5 text-small placeholder:text-muted-foreground focus:border-primary focus:outline-none focus:ring-2 focus:ring-primary-subtle max-sm:h-10 max-sm:text-body"
          />
          <IconButton label="Stop filtering" size="sm" onClick={stopFiltering}>
            <X />
          </IconButton>
        </div>
      )}

      <nav aria-label="Conversations" className="flex-1 overflow-y-auto px-2 pb-4 pt-2.5">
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
        ) : noMatch ? (
          <p className="px-2.5 py-6 text-center text-small text-muted-foreground" role="status">
            No conversations match "{filter.trim()}".
          </p>
        ) : (
          shown.map((group) =>
            group.items.length === 0 ? null : (
              <div key={group.label} role="group" aria-label={group.label} className={group.heading ? 'mt-2 first:mt-0' : 'mb-1'}>
                {group.heading && (
                  <h2 className="px-2.5 pb-1.5 pt-1.5 text-caption font-semibold text-muted-foreground">{group.label}</h2>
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
  const mentioned = (c.mentionCount ?? 0) > 0 && !active;
  return (
    <li
      className={cn(
        'group/row flex min-h-8 items-center rounded-[7px] text-small transition-colors duration-fast',
        active
          ? 'bg-primary-subtle text-foreground'
          : cn('hover:bg-accent', unread ? 'text-foreground' : 'text-muted-foreground', menuOpen && 'bg-accent')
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
          'h-8 min-w-0 flex-1 justify-start gap-2 rounded-[7px] px-2.5 text-small font-normal coarse:h-11 hover:bg-transparent hover:text-current focus-visible:ring-inset focus-visible:ring-offset-0',
          c.type === 'dm' && 'h-[34px]',
          hideable && 'pr-1'
        )}
      >
        <Icon conversation={c} statusOf={statusOf} personOf={personOf} />
        <span data-name className={cn('min-w-0 flex-1 truncate text-left', (unread || active) && 'font-semibold', unread && 'text-foreground')}>
          {c.name || 'Unnamed'}
        </span>
        {/* Unread messages that name you: a red count, as the board draws it,
            in place of the plain one. */}
        {mentioned ? (
          <span
            data-mention-count
            aria-label={`${c.mentionCount} ${c.mentionCount === 1 ? 'mention' : 'mentions'} of you`}
            className="grid h-[18px] min-w-[18px] shrink-0 place-items-center rounded-full bg-destructive px-[5px] text-tiny font-bold leading-none tabular-nums text-destructive-foreground"
          >
            {c.mentionCount > 9 ? '9+' : c.mentionCount}
          </span>
        ) : unread && (
          <span
            data-unread-count
            aria-label={`${c.unreadCount} unread`}
            className="shrink-0 text-caption font-semibold tabular-nums text-muted-foreground"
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
        <PersonAvatar userId={c.counterpartId} name={c.name} className="size-[22px]" fallbackClassName="text-tiny font-semibold text-foreground" />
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
        <PersonAvatar userId={c.counterpartId} name={c.name} className="size-[22px]" fallbackClassName="text-tiny font-semibold text-foreground" />
      </span>
    );
  }
  if (c.type !== 'feed' && c.type !== 'announcement') {
    // A channel is a plain #, as the board draws it.
    return (
      <span className="flex w-4 shrink-0 justify-center font-normal text-muted-foreground/80" aria-hidden="true">
        #
      </span>
    );
  }
  const Glyph = c.type === 'feed' ? Bot : Megaphone;
  return (
    <span className="flex w-4 shrink-0 items-center justify-center text-muted-foreground">
      <Glyph className="size-4" aria-hidden="true" />
    </span>
  );
}
