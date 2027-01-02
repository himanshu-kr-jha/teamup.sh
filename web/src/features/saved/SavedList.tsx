import { useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Bell, BellOff, Bookmark, FileText, Mail, MessageSquare, SquareCheckBig, X, type LucideIcon } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { EmptyState } from '@teamup/ui/empty-state';
import { ListRow } from '@teamup/ui/list-row';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { useToast } from '@teamup/ui/use-toast';
import { savedApi, type SavedItem } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { previewText } from '@/shared/richText/format';
import { cn } from '@/shared/utils/cn';
import { remindChoices, remindText, savedPath } from './saved';
import { SAVED_KEY, useSavedItems } from './useSaved';

const ICONS: Record<SavedItem['kind'], LucideIcon> = {
  message: MessageSquare,
  task: SquareCheckBig,
  file: FileText,
  email: Mail,
};

/** "Remind me" for one saved thing: a few times from now, or none. */
function RemindMenu({ item }: { item: SavedItem }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const set = async (at: Date | null) => {
    try {
      const updated = await savedApi.remind(item.id, at ? at.toISOString() : null);
      queryClient.setQueryData<SavedItem[]>(SAVED_KEY, (old) => old?.map((s) => (s.id === item.id ? { ...s, remindAt: updated.remindAt } : s)));
      toast.success(at ? `We will remind you ${remindText(at.toISOString()).toLowerCase()}.` : 'Reminder off.');
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not set the reminder.'));
    } finally {
      void queryClient.invalidateQueries({ queryKey: SAVED_KEY });
    }
  };
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <IconButton label={`Remind me: ${item.label}`} title="Remind me" size="sm" className={cn(item.remindAt ? 'text-primary' : 'text-muted-foreground')}>
          <Bell aria-hidden="true" />
        </IconButton>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuLabel className="text-caption font-medium text-muted-foreground">Remind me</DropdownMenuLabel>
        {remindChoices().map((c) => (
          <DropdownMenuItem key={c.id} onSelect={() => void set(c.at)}>
            <span className="flex-1">{c.label}</span>
            <span className="text-caption text-muted-foreground tabular-nums">{remindText(c.at.toISOString())}</span>
          </DropdownMenuItem>
        ))}
        {item.remindAt && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => void set(null)}>
              <BellOff aria-hidden="true" />
              Don’t remind me
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/**
 * Activity's Saved: what the person saved for later, newest first, each with
 * its reminder and a way to take it off. Only theirs; nobody else sees it.
 */
export function SavedList({ wide }: { wide: boolean }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const toast = useToast();
  const saved = useSavedItems();

  if (saved.isPending) return <SkeletonRows rows={4} label="Loading what you saved" />;
  if (saved.isError) {
    return (
      <EmptyState
        icon={<Bookmark />}
        title="Could not load what you saved"
        actions={
          <Button variant="outline" onClick={() => saved.refetch()}>
            Retry
          </Button>
        }
      >
        {apiErrorMessage(saved.error, 'Check your connection, then try again.')}
      </EmptyState>
    );
  }
  const items = saved.data ?? [];
  if (items.length === 0) {
    return (
      <EmptyState icon={<Bookmark />} title="Nothing saved">
        Save a message, a task, a file or an email for later and it waits here, with a reminder if you want one. Only you see what you save.
      </EmptyState>
    );
  }

  const remove = async (item: SavedItem) => {
    try {
      await savedApi.remove(item.id);
      queryClient.setQueryData<SavedItem[]>(SAVED_KEY, (old) => old?.filter((s) => s.id !== item.id));
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove that from Saved.'));
    } finally {
      void queryClient.invalidateQueries({ queryKey: SAVED_KEY });
    }
  };

  return (
    <ul aria-label="Saved for later" className="pb-6">
      {items.map((item) => {
        const Icon = ICONS[item.kind] ?? Bookmark;
        const to = savedPath(item);
        return (
          <li key={item.id} data-saved-item className={cn('group relative', wide && 'border-b border-border')}>
            <ListRow
              asChild
              leading={
                <span
                  className={cn('flex items-center justify-center bg-muted text-muted-foreground [&_svg]:size-[1.125rem]', wide ? 'size-9 rounded-[0.625rem]' : 'size-10 rounded-xl')}
                  aria-hidden="true"
                >
                  <Icon />
                </span>
              }
              title={<span className="line-clamp-2 whitespace-normal break-words font-medium">{previewText(item.label) || 'Saved item'}</span>}
              subtitle={item.remindAt ? <span className="text-primary">Reminder {remindText(item.remindAt)}</span> : undefined}
              meta={item.where}
              className="min-h-[4.75rem] items-start gap-3 py-3 pl-4 pr-24"
            >
              <Button
                variant="ghost"
                onClick={() => to && navigate(to)}
                disabled={!to}
                className="h-auto justify-start whitespace-normal rounded-none font-normal active:translate-y-0 focus-visible:ring-inset focus-visible:ring-offset-0 hover:bg-accent/60"
              />
            </ListRow>
            <span className="absolute right-2.5 top-3 flex items-center gap-0.5">
              <RemindMenu item={item} />
              <IconButton label={`Remove from Saved: ${item.label}`} title="Remove from Saved" size="sm" className="text-muted-foreground" onClick={() => void remove(item)}>
                <X aria-hidden="true" />
              </IconButton>
            </span>
          </li>
        );
      })}
    </ul>
  );
}
