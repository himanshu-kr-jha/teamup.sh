import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Bell, BellRing, Plus, X } from 'lucide-react';
import { tasksApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { useAuth } from '@/features/auth/AuthProvider';
import { FormDialog } from '@/shared/components/FormDialog';
import { PeoplePicker, addEach, addLabel } from '@/shared/components/PeoplePicker';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { ShowMoreButton, useShowMore } from '@/shared/components/ShowMore';
import { cn } from '@/shared/utils/cn';

interface Follower {
  userId: string;
  name: string;
}

/**
 * Who follows this task, and is told of every change. Anybody can follow it
 * themselves; putting somebody else on it follows the same org chart as
 * assigning them work. Called Followers here as on the board, where a task
 * you follow says Following.
 */
export function FollowersValue({ taskId }: { taskId: string }) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { user } = useAuth();
  const [adding, setAdding] = useState(false);
  const [picked, setPicked] = useState<string[]>([]);

  const { data } = useQuery({ queryKey: ['task-watchers', taskId], queryFn: () => tasksApi.listWatchers(taskId) });
  // The same list as the assignee picker: the whole organisation included
  // people the POST would refuse.
  const { data: usersData } = useQuery({ queryKey: ['assignable-users'], queryFn: () => tasksApi.assignableUsers() });

  const followers = (data?.data ?? []) as Follower[];
  const addable = (usersData?.data ?? []) as { userId: string; name: string; email: string; avatarUrl?: string }[];
  const following = followers.some((w) => w.userId === user?.id);
  const candidates = addable.filter((u) => !followers.some((w) => w.userId === u.userId));
  const more = useShowMore(followers, 4);

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['task-watchers', taskId] });

  const toggle = async () => {
    try {
      if (following) await tasksApi.removeWatcher(taskId, user!.id);
      else await tasksApi.addWatcher(taskId, user!.id);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not change what you follow.'));
    }
  };

  const remove = async (userId: string) => {
    try {
      await tasksApi.removeWatcher(taskId, userId);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove them.'));
    }
  };

  return (
    <div className="min-w-0">
      {followers.length > 0 && (
        <ul className="pt-1" aria-label="Followers">
          {more.visible.map((w) => (
            <li key={w.userId} className="group/follower flex h-7 items-center justify-between gap-2 text-sm">
              <span className="flex min-w-0 items-center gap-2">
                <PersonAvatar userId={w.userId} name={w.name} className="h-5 w-5" fallbackClassName="text-[9px]" decorative />
                <span className="truncate">{w.userId === user?.id ? `${w.name} (you)` : w.name}</span>
              </span>
              <button
                type="button"
                onClick={() => remove(w.userId)}
                aria-label={`Remove ${w.name}`}
                title={`Remove ${w.name}`}
                className="flex h-6 w-6 shrink-0 items-center justify-center rounded text-muted-foreground opacity-0 hover:bg-accent hover:text-foreground focus-visible:opacity-100 group-hover/follower:opacity-100 [@media(hover:none)]:opacity-100"
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {more.needed && (
        <div className="-ml-2">
          <ShowMoreButton state={more} noun={['follower', 'followers']} />
        </div>
      )}
      <div className="flex flex-wrap items-center gap-x-1">
        <button
          type="button"
          onClick={() => setAdding(true)}
          className="-ml-2 inline-flex h-8 items-center gap-1 rounded-md px-2 text-sm text-muted-foreground hover:bg-accent hover:text-foreground"
        >
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          Add
        </button>
        <button
          type="button"
          onClick={toggle}
          aria-pressed={following}
          aria-label={following ? 'Stop following' : 'Follow this task'}
          title={following ? 'Stop following: you will no longer be told of changes' : 'Follow this task: be told of every change'}
          className={cn(
            'inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-sm hover:bg-accent',
            following ? 'text-foreground' : 'text-muted-foreground hover:text-foreground'
          )}
        >
          {following ? <BellRing className="h-3.5 w-3.5" aria-hidden="true" /> : <Bell className="h-3.5 w-3.5" aria-hidden="true" />}
          {following ? 'Following' : 'Follow'}
        </button>
      </div>

      <FormDialog
        open={adding}
        onOpenChange={(o) => {
          if (!o) setPicked([]);
          setAdding(o);
        }}
        title="Add followers"
        description="They will see it in their notifications and follow every change."
        submitLabel={addLabel(picked.length)}
        disabledReason={picked.length === 0 ? 'Choose somebody to add.' : undefined}
        onSubmit={async () => {
          try {
            await addEach(
              picked,
              (id) => tasksApi.addWatcher(taskId, id),
              (id) => candidates.find((u) => u.userId === id)?.name ?? 'somebody',
              setPicked
            );
            setPicked([]);
          } finally {
            refresh();
          }
        }}
      >
        <PeoplePicker
          people={candidates.map((u) => ({ id: u.userId, name: u.name, email: u.email, avatarUrl: u.avatarUrl }))}
          selected={picked}
          onChange={setPicked}
          empty="Everybody you can add already follows this task."
          autoFocus
        />
      </FormDialog>
    </div>
  );
}
