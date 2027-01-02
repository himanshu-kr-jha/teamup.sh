import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarPlus, Hash, Mail, MessageSquarePlus, Plus, SquareCheckBig } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { Kbd } from '@teamup/ui/kbd';
import { useShortcut } from '@/shared/shortcuts/ShortcutsProvider';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { orgApi } from '@/shared/api/client';
import { useUIStore } from '@/shared/store';
import { NewDirectMessageDialog } from '@/features/chat/NewDirectMessageDialog';
import { CreateChannelDialog } from '@/features/chat/CreateChannelDialog';
import { CreateTaskDialog } from '@/features/tasks/CreateTaskDialog';
import { ScheduleDialog } from '@/features/calendar/ScheduleDialog';
import { defaultSlot } from '@/features/calendar/layout';
import { useHasMailbox } from '@/features/mail/readApi';
import { useOpenCompose } from '@/features/mail/composeOpen';
import { cn } from '@/shared/utils/cn';

type Making = 'message' | 'channel' | 'task' | 'meeting' | null;

/** A new email, from the person's own address; the compose window is Mail's own. */
function useNewEmail() {
  // A new message is written in the person's own box: the compose opener picks it when given none.
  return useOpenCompose('').compose;
}

/**
 * New: the things the app can already start, from anywhere. Each opens the
 * same dialog its own page opens (a direct message, a channel, an email, a
 * task, a meeting), so nothing here is new but the way to it.
 */
export function NewMenu({ collapsed = false }: { collapsed?: boolean }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const setActiveChannelId = useUIStore((s) => s.setActiveChannelId);
  const hasMailbox = useHasMailbox();
  const newEmail = useNewEmail();
  const [making, setMaking] = useState<Making>(null);
  const [open, setOpen] = useState(false);
  // C opens it from anywhere; a page with a C of its own (a new task, a new email) keeps it.
  useShortcut('new', () => setOpen(true), { priority: -1 });
  const close = (open: boolean) => !open && setMaking(null);

  // Scheduling asks who to invite from everybody, as the calendar does; only once asked for.
  const { data: usersResponse } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers(), enabled: making === 'meeting' });
  const people = useMemo(
    () => [...((usersResponse?.data ?? []) as { id: string; name: string }[])].sort((a, b) => (a.name ?? '').localeCompare(b.name ?? '')),
    [usersResponse]
  );
  const openChat = (id: string) => {
    queryClient.invalidateQueries({ queryKey: ['channels'] });
    setActiveChannelId(id);
    navigate(`/chat/${id}`);
  };

  return (
    <>
      <DropdownMenu open={open} onOpenChange={setOpen}>
        <DropdownMenuTrigger asChild>
          {collapsed ? (
            <Button size="icon" className="size-10 rounded-xl" aria-label="New" {...shortcutHint('new', 'New')}>
              <Plus aria-hidden="true" />
            </Button>
          ) : (
            <Button className={cn('h-9 w-full justify-start gap-2 rounded-lg px-3 font-semibold')} {...shortcutHint('new', 'New')}>
              <Plus aria-hidden="true" />
              New
              <Kbd className="ml-auto h-auto min-w-0 border-0 bg-transparent p-0 text-caption text-primary-foreground/80" aria-hidden="true">
                C
              </Kbd>
            </Button>
          )}
        </DropdownMenuTrigger>
        <DropdownMenuContent side={collapsed ? 'right' : 'bottom'} align="start" className="w-56">
          <DropdownMenuItem onSelect={() => setMaking('message')}>
            <MessageSquarePlus className="mr-2 size-4" aria-hidden="true" />
            Message
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => setMaking('channel')}>
            <Hash className="mr-2 size-4" aria-hidden="true" />
            Channel
          </DropdownMenuItem>
          {hasMailbox && (
            <DropdownMenuItem onSelect={() => void newEmail()}>
              <Mail className="mr-2 size-4" aria-hidden="true" />
              Email
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onSelect={() => setMaking('task')}>
            <SquareCheckBig className="mr-2 size-4" aria-hidden="true" />
            Task
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => setMaking('meeting')}>
            <CalendarPlus className="mr-2 size-4" aria-hidden="true" />
            Meeting
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      {/* Mounted only while open, so the frame does not carry five idle forms. */}
      {making === 'message' && <NewDirectMessageDialog open onOpenChange={close} onOpened={openChat} />}
      {making === 'channel' && <CreateChannelDialog open onOpenChange={close} onCreated={openChat} />}
      {making === 'task' && <CreateTaskDialog open onOpenChange={close} onCreated={(id) => navigate(`/tasks/${id}`)} />}
      {making === 'meeting' && (
        <ScheduleDialog open item={null} slot={defaultSlot(new Date())} people={people} startWith={[]} onOpenChange={close} />
      )}
    </>
  );
}
