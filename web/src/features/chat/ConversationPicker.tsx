import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Check, Hash, Megaphone, Search, User } from 'lucide-react';
import { Input } from '@teamup/ui/input';
import { channelsApi } from '@/shared/api/client';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import { Button } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';

/** The most a single forward reaches; the server says the same. */
export const MAX_FORWARD_TARGETS = 10;

/** One more conversation chosen, or one less; the choice stops growing at the most a forward reaches. */
export function toggleTarget(chosen: string[], id: string): string[] {
  return chosen.includes(id) ? chosen.filter((x) => x !== id) : chosen.length >= MAX_FORWARD_TARGETS ? chosen : [...chosen, id];
}

/**
 * The conversations a message can be passed on to, channels and people, to
 * pick several of: the same list for forwarding a chat message and for
 * sharing a mail into chat.
 */
export function ConversationPicker({ chosen, onToggle }: { chosen: string[]; onToggle: (id: string) => void }) {
  const { user } = useAuth();
  const [query, setQuery] = useState('');
  const isAdmin = can(user, PERMS.channelsAll);
  const { data } = useQuery({ queryKey: ['channels'], queryFn: () => channelsApi.list() });
  const term = query.trim().toLowerCase();
  const conversations = useMemo(
    () =>
      ((data?.data ?? []) as Array<{ id: string; name?: string; type: string }>)
        // Only administrators post announcements, so the others are not offered them.
        .filter((c) => c.type !== 'announcement' || isAdmin)
        // Only its feed posts in a person's conversation with a feed; the server refuses anybody else.
        .filter((c) => c.type !== 'feed')
        .filter((c) => !term || (c.name ?? '').toLowerCase().includes(term)),
    [data, term, isAdmin]
  );

  return (
    <>
      <div className="relative">
        <Search className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" aria-hidden="true" />
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Find a conversation"
          className="pl-8"
          aria-label="Find a conversation"
        />
      </div>

      <ul className="-mx-1 max-h-72 overflow-y-auto" role="listbox" aria-multiselectable="true" aria-label="Conversations">
        {conversations.length === 0 && (
          <li className="px-3 py-6 text-center text-sm text-muted-foreground">No conversations match.</li>
        )}
        {conversations.map((c) => {
          const picked = chosen.includes(c.id);
          const full = !picked && chosen.length >= MAX_FORWARD_TARGETS;
          return (
            <li key={c.id}>
              <Button
                type="button"
                variant="ghost"
                role="option"
                aria-selected={picked}
                disabled={full}
                onClick={() => onToggle(c.id)}
                className={cn(
                  'h-auto w-full justify-start gap-3 px-3 py-2 text-left font-normal',
                  picked ? 'bg-primary-subtle hover:bg-primary-subtle' : 'hover:bg-accent',
                  full && 'opacity-50'
                )}
              >
                {c.type === 'dm' || c.type === 'self' ? (
                  <User className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                ) : c.type === 'announcement' ? (
                  <Megaphone className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                ) : (
                  <Hash className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                )}
                <span className="min-w-0 flex-1 truncate">{c.name || 'Unnamed'}</span>
                <span
                  className={cn(
                    'flex h-5 w-5 shrink-0 items-center justify-center rounded border',
                    picked ? 'border-primary bg-primary text-primary-foreground' : 'border-input'
                  )}
                  aria-hidden="true"
                >
                  {picked && <Check className="h-3.5 w-3.5" />}
                </span>
              </Button>
            </li>
          );
        })}
      </ul>
    </>
  );
}
