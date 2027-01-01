import { useEffect, useState } from 'react';
import { previewText } from '@/shared/richText/format';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Bell, CheckCheck, LoaderCircle, X, BellRing } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@teamup/ui/dropdown-menu';
import { notificationsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useDesktopNotifications } from '@/shared/hooks/useDesktopNotifications';
import { useToast } from '@teamup/ui/use-toast';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { formatRelativeTime, cn } from '@/shared/utils/cn';
import { refreshTasksFor } from '@/features/tasks/liveQuery';
import { dayLabelKey } from '@/features/calendar/layout';
import { sharedNotificationPath } from '@/features/drive/sharing';
import { feedAlertPath } from '@/features/feeds/alertLink';

interface NotificationItem {
  id: string;
  type: string;
  title: string;
  body: string;
  data?: Record<string, any>;
  readAt?: string | null;
  createdAt: string;
}

/** The calendar, on the day the meeting is, when the notification says which. */
function calendarLink(startsAt?: string) {
  const date = startsAt ? new Date(startsAt) : null;
  return date && !Number.isNaN(date.getTime()) ? `/meetings?date=${dayLabelKey(date)}` : '/meetings';
}

/**
 * The bell badge was a hardcoded number and there was no notification list at
 * all, even though notifications were already being stored and pushed over the
 * socket. This connects the two.
 */
export function NotificationBell({
  variant = 'icon',
  collapsed = false,
}: {
  /** icon: a bell in a header. nav: a row of the sidebar. tab: a tab along the bottom of a phone. */
  variant?: 'icon' | 'nav' | 'tab';
  /** In the sidebar collapsed to icons: the bell alone, named on hover. */
  collapsed?: boolean;
} = {}) {
  const navigate = useNavigate();
  const toast = useToast();
  const queryClient = useQueryClient();
  const { on } = useWebSocket();

  const { data: countData } = useQuery({
    queryKey: ['notifications', 'unread-count'],
    queryFn: () => notificationsApi.unreadCount(),
    refetchInterval: 60_000,
  });
  const unread: number = countData?.data?.count ?? 0;

  const { data, isLoading } = useQuery({
    queryKey: ['notifications'],
    queryFn: () => notificationsApi.list({ limit: 30 }),
  });
  const notifications: NotificationItem[] = data?.data ?? [];

  // A notification arriving while the tab is open should appear immediately
  // rather than waiting for the next poll.
  useEffect(() => {
    return on('notification.new', (msg) => {
      queryClient.invalidateQueries({ queryKey: ['notifications'] });
      queryClient.invalidateQueries({ queryKey: ['notifications', 'unread-count'] });
      refreshTasksFor(queryClient, msg.payload as { data?: { taskId?: string } });
    });
  }, [on, queryClient]);

  const { permission, request } = useDesktopNotifications();
  const [menuOpen, setMenuOpen] = useState(false);

  const refresh = () => {
    queryClient.invalidateQueries({ queryKey: ['notifications'] });
    queryClient.invalidateQueries({ queryKey: ['notifications', 'unread-count'] });
  };

  const open = async (n: NotificationItem) => {
    // Left open, the menu covers the page it just took you to and keeps it from being
    // clicked or read until it is dismissed.
    setMenuOpen(false);
    try {
      if (!n.readAt) await notificationsApi.markRead(n.id);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not mark that as read.'));
    }
    // Link through to whatever the notification is about.
    const taskId = n.data?.taskId;
    const channelId = n.data?.channelId;
    // Something shared, or a folder handed over, opens in Drive.
    const drivePath = n.type === 'drive.shared' || n.type === 'drive.handover' ? sharedNotificationPath(n.data) : null;
    // A feed's alert from a change's thread opens there.
    const feedPath = feedAlertPath(n);
    if (taskId) navigate(`/tasks/${taskId}`);
    else if (feedPath) navigate(feedPath);
    else if (channelId) navigate(`/chat/${channelId}`);
    else if (n.type.startsWith('meeting.')) navigate(calendarLink(n.data?.startsAt));
    else if (n.type === 'call.knock' && n.data?.callId) navigate(`/calls/${n.data.callId}`);
    else if (n.type.startsWith('minutes.') && n.data?.callId) navigate(`/calls/${n.data.callId}/minutes`);
    // A recording ready, or failed: the call's log, where its recordings are.
    else if (n.type.startsWith('recording.') && n.data?.callId) navigate(`/meetings/calls?log=${n.data.callId}`);
    // Access to a project is asked for, given and taken away under Projects.
    else if (n.type.startsWith('access.')) navigate('/projects');
    // A manager or administrator wrote your leave.
    else if (n.type === 'leave.changed') navigate('/leave');
    // One of your API keys expires within a week.
    else if (n.type === 'apikey.expiring') navigate('/settings?tab=api-keys');
    // Somebody asked for leave you decide, or yours was decided.
    else if (n.type === 'leave.asked') navigate('/leave/requests');
    else if (n.type === 'leave.decided') navigate('/leave');
    // Something in Drive was shared with you: a folder opens, a file opens over its folder.
    else if (drivePath) navigate(drivePath);
    // Somebody forgot their password and there is no mail to send them a link.
    else if (n.type === 'password.reset_requested') navigate('/organization?tab=members');
    // A pull request no task names opens on GitHub.
    else if (n.type.startsWith('code.') && typeof n.data?.url === 'string' && /^https:\/\//.test(n.data.url)) {
      window.open(n.data.url, '_blank', 'noopener');
    }
  };

  const markAll = async () => {
    try {
      await notificationsApi.markAllRead();
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not mark everything as read.'));
    }
  };

  const archive = async (id: string) => {
    try {
      await notificationsApi.archive(id);
      refresh();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not dismiss that notification.'));
    }
  };

  const spoken = unread === 1 ? '1 unread notification' : `${unread} unread notifications`;
  const count = unread > 99 ? '99+' : String(unread);
  const redCount = (placement: string) =>
    unread > 0 && (
      <span
        className={cn('flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-tiny font-semibold leading-none text-destructive-foreground tabular-nums', placement)}
        data-testid="activity-unread-badge"
        aria-hidden="true"
      >
        {count}
      </span>
    );
  const label = `Activity${unread ? `, ${spoken}` : ''}`;

  return (
    <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
      <DropdownMenuTrigger asChild>
        {variant === 'nav' ? (
          // A row of the sidebar, until Activity has a page of its own.
          <Button
            variant="ghost"
            aria-label={label}
            data-tour="activity"
            title={collapsed ? 'Activity' : undefined}
            className={cn(
              'h-9 w-full justify-start gap-2.5 rounded-lg px-2.5 text-small font-medium text-foreground/80 hover:text-foreground data-[state=open]:bg-accent [&_svg]:size-[1.125rem]',
              collapsed && 'relative w-10 justify-center px-0 mx-auto'
            )}
          >
            <Bell aria-hidden="true" />
            {!collapsed && <span className="flex-1 text-left">Activity</span>}
            {redCount(collapsed ? 'absolute -right-0.5 -top-0.5' : '')}
          </Button>
        ) : variant === 'tab' ? (
          <Button
            variant="ghost"
            aria-label={label}
            data-tour="activity"
            className="h-auto min-w-0 flex-1 flex-col gap-0.5 rounded-none px-0.5 py-2 text-caption font-medium text-muted-foreground hover:bg-transparent [&_svg]:size-5"
          >
            <span className="relative flex">
              <Bell className="size-5" aria-hidden="true" />
              {redCount('absolute -right-2.5 -top-1.5')}
            </span>
            <span className="whitespace-nowrap">Activity</span>
          </Button>
        ) : (
          <Button variant="ghost" size="icon" className="relative" aria-label={label} data-tour="activity">
            <Bell className="h-5 w-5" aria-hidden="true" />
            {redCount('absolute -right-1 -top-1')}
          </Button>
        )}
      </DropdownMenuTrigger>

      <DropdownMenuContent side={variant === 'nav' ? 'right' : variant === 'tab' ? 'top' : 'bottom'} align={variant === 'icon' ? 'end' : 'start'} className="w-80 max-w-[calc(100vw-1rem)] p-0">
        <div className="flex items-center justify-between border-b border-border px-3 py-2">
          <span className="text-sm font-medium">Activity</span>
          {unread > 0 && (
            <Button variant="ghost" size="sm" onClick={markAll} className="h-7 text-xs">
              <CheckCheck className="mr-1 h-3 w-3" />
              Mark all read
            </Button>
          )}
        </div>

        {/* Browsers only grant this in response to something the user did,
            so there has to be somewhere to ask. */}
        {permission === 'default' && (
          <button
            onClick={async () => {
              const result = await request();
              if (result === 'granted') toast.success('Notifications are on.');
              else if (result === 'denied') {
                toast.error('Your browser blocked notifications for this site.');
              }
            }}
            className="flex w-full items-center gap-2 border-b border-border px-3 py-2 text-left text-sm hover:bg-accent"
          >
            <BellRing className="h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
            <span>
              <span className="block font-medium">Turn on desktop notifications</span>
              <span className="block text-xs text-muted-foreground">
                Be told about messages while TeamUp is open in another tab.
              </span>
            </span>
          </button>
        )}
        {permission === 'denied' && (
          <p className="border-b border-border px-3 py-2 text-xs text-muted-foreground">
            Desktop notifications are blocked for this site. Allow them in your
            browser's settings to be told about messages in other tabs.
          </p>
        )}

        <div className="max-h-96 overflow-y-auto">
          {isLoading && (
            <div className="flex items-center justify-center p-6 text-muted-foreground">
              <LoaderCircle className="h-4 w-4 animate-spin" />
            </div>
          )}

          {!isLoading && notifications.length === 0 && (
            <div className="p-6 text-center">
              <Bell className="mx-auto mb-2 h-6 w-6 text-muted-foreground" />
              <p className="text-sm text-muted-foreground">Nothing yet.</p>
              <p className="text-xs text-muted-foreground">
                You will hear about mentions and tasks assigned to you.
              </p>
            </div>
          )}

          {notifications.map((n) => (
            <div
              key={n.id}
              className={cn(
                'group flex items-start gap-2 border-b border-border px-3 py-2 last:border-0',
                !n.readAt && 'bg-accent/40'
              )}
            >
              <button onClick={() => open(n)} className="min-w-0 flex-1 text-left">
                <p className="truncate text-sm font-medium">{n.title}</p>
                <p className="truncate text-xs text-muted-foreground">{previewText(n.body)}</p>
                <p className="mt-0.5 text-caption text-muted-foreground">{formatRelativeTime(n.createdAt)}</p>
              </button>
              <button
                onClick={() => archive(n.id)}
                aria-label="Dismiss"
                className="mt-1 rounded p-1 text-muted-foreground opacity-0 transition-opacity hover:bg-accent group-hover:opacity-100"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          ))}
        </div>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
