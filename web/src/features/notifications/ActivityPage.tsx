import { useSearchParams, useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AtSign,
  Bell,
  CalendarCheck,
  CalendarDays,
  CheckCheck,
  FileText,
  FolderOpen,
  GitPullRequest,
  KeyRound,
  Mail,
  MessageSquare,
  SquareCheckBig,
  UserCheck,
  Video,
  X,
  Zap,
  type LucideIcon,
} from 'lucide-react';
import { Banner } from '@teamup/ui/banner';
import { Button, IconButton } from '@teamup/ui/button';
import { EmptyState } from '@teamup/ui/empty-state';
import { ListRow } from '@teamup/ui/list-row';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@teamup/ui/tabs';
import { useToast } from '@teamup/ui/use-toast';
import { notificationsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useDesktopNotifications } from '@/shared/hooks/useDesktopNotifications';
import { previewText } from '@/shared/richText/format';
import { cn } from '@/shared/utils/cn';
import { ACTIVITY_TABS, byDay, destination, inTab, placeOf, tabOf, type ActivityItem, type ActivityTab } from './activity';

/** As many as the page asks for: the bell showed 30, a page has room for a long history. */
export const ACTIVITY_LIMIT = 100;

const LIST_KEY = ['notifications', 'list', ACTIVITY_LIMIT] as const;
const COUNT_KEY = ['notifications', 'unread-count'] as const;

/** Each kind's icon and the tint of its square, so a glance tells a mention from a build. */
function lookOf(type: string): { icon: LucideIcon; tone: string } {
  const tone = {
    primary: 'bg-primary-subtle text-primary-subtle-foreground',
    warning: 'bg-warning-subtle text-warning-subtle-foreground',
    danger: 'bg-destructive-subtle text-destructive-subtle-foreground',
    success: 'bg-success-subtle text-success-subtle-foreground',
    info: 'bg-info-subtle text-info-subtle-foreground',
    neutral: 'bg-muted text-muted-foreground',
  };
  if (type.endsWith('.mention')) return { icon: AtSign, tone: tone.primary };
  if (tabOf(type) === 'approvals') return { icon: UserCheck, tone: tone.success };
  if (type.startsWith('task.')) return { icon: SquareCheckBig, tone: tone.warning };
  if (type.startsWith('call.') || type.startsWith('recording.')) return { icon: Video, tone: tone.danger };
  if (type.startsWith('meeting.')) return { icon: CalendarDays, tone: tone.info };
  if (type.startsWith('minutes.')) return { icon: FileText, tone: tone.info };
  if (type.startsWith('leave.')) return { icon: CalendarCheck, tone: tone.success };
  if (type.startsWith('feed.')) return { icon: Zap, tone: tone.info };
  if (type.startsWith('code.')) return { icon: GitPullRequest, tone: tone.info };
  if (type.startsWith('drive.')) return { icon: FolderOpen, tone: tone.neutral };
  if (type.startsWith('chat.')) return { icon: MessageSquare, tone: tone.neutral };
  if (type.startsWith('mail.')) return { icon: Mail, tone: tone.neutral };
  if (type.startsWith('apikey.') || type.startsWith('access.')) return { icon: KeyRound, tone: tone.neutral };
  return { icon: Bell, tone: tone.neutral };
}

const EMPTY: Record<ActivityTab, { title: string; text: string }> = {
  all: {
    title: 'Nothing here yet',
    text: 'Mentions, tasks given to you, approvals, meetings and alerts from feeds will show here.',
  },
  mentions: { title: 'No mentions', text: 'When somebody @mentions you in a chat, a task or a pull request, it shows here.' },
  approvals: {
    title: 'Nothing to approve',
    text: 'Leave requests, asks for access to a project and password resets that wait for you show here.',
  },
  feeds: { title: 'No feed alerts', text: 'Alerts from the feeds you get and news about your pull requests show here.' },
};

function timeOf(iso: string) {
  return new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
}

function ActivityRow({ item, onOpen, onDismiss }: { item: ActivityItem; onOpen: () => void; onDismiss: () => Promise<void> }) {
  const { icon: Icon, tone } = lookOf(item.type);
  const unread = !item.readAt;
  const place = placeOf(item.type);
  const body = previewText(item.body ?? '');
  return (
    <li className={cn('group relative border-b border-border last:border-b-0', unread && 'bg-primary-subtle/30')}>
      <ListRow
        asChild
        unread={unread}
        leading={
          <span className={cn('flex size-9 items-center justify-center rounded-lg [&_svg]:size-[1.125rem]', tone)} aria-hidden="true">
            <Icon />
          </span>
        }
        title={
          <>
            {unread && <span className="sr-only">Unread: </span>}
            {/* Up to two lines, so a long name or title still says what happened on a phone. */}
            <span data-activity-title className="line-clamp-2 whitespace-normal break-words">
              {item.title}
            </span>
          </>
        }
        subtitle={body || undefined}
        meta={place ?? undefined}
        trailing={
          <time dateTime={item.createdAt} title={new Date(item.createdAt).toLocaleString()} className="tabular-nums">
            {timeOf(item.createdAt)}
          </time>
        }
        // Dismiss sits under the time, in the time's column, so the words keep the row's width on a phone.
        // The least height keeps it clear of the time when a row has only a title.
        className="min-h-[4.75rem] items-start py-3 pl-2 pr-3 sm:pl-3 sm:pr-4"
      >
        <Button
          variant="ghost"
          data-activity-item
          onClick={onOpen}
          // The library's button made into a whole row: its height, words and icon size are the row's.
          className="h-auto justify-start whitespace-normal rounded-none font-normal hover:bg-accent/60 active:translate-y-0 focus-visible:ring-inset focus-visible:ring-offset-0 [&_svg]:size-[1.125rem]"
        />
      </ListRow>
      <IconButton
        label={`Dismiss: ${item.title}`}
        title="Dismiss"
        size="sm"
        onClick={onDismiss}
        // On a mouse it shows on hover or focus; on a touch screen, where there is no hover, always.
        className="absolute bottom-2 right-1.5 text-muted-foreground sm:right-2.5 opacity-0 focus-visible:opacity-100 group-hover:opacity-100 coarse:opacity-100"
      >
        <X aria-hidden="true" />
      </IconButton>
    </li>
  );
}

function ActivityList({ items, tab, onOpen, onDismiss }: { items: ActivityItem[]; tab: ActivityTab; onOpen: (n: ActivityItem) => void; onDismiss: (n: ActivityItem) => Promise<void> }) {
  const shown = items.filter((n) => inTab(n, tab));
  if (shown.length === 0) {
    const empty = EMPTY[tab];
    return (
      <EmptyState icon={<Bell />} title={empty.title}>
        {empty.text}
      </EmptyState>
    );
  }
  return (
    <div className="pb-6">
      {byDay(shown).map((day, i) => {
        const id = `activity-day-${tab}-${i}`;
        return (
          <section key={day.label} aria-labelledby={id}>
            <h2 id={id} className="px-4 pb-1 pt-4 text-caption font-semibold text-muted-foreground">
              {day.label}
            </h2>
            <ul>
              {day.items.map((n) => (
                <ActivityRow key={n.id} item={n} onOpen={() => onOpen(n)} onDismiss={() => onDismiss(n)} />
              ))}
            </ul>
          </section>
        );
      })}
      {items.length >= ACTIVITY_LIMIT && (
        <p className="px-4 pt-4 text-caption text-muted-foreground">Showing the latest {ACTIVITY_LIMIT}. Dismiss old ones to see earlier activity.</p>
      )}
    </div>
  );
}

/** Asks for desktop notifications, which browsers grant only in answer to something the person did. */
function DesktopNotificationsBanner() {
  const toast = useToast();
  const { permission, request } = useDesktopNotifications();
  if (permission === 'default') {
    return (
      <Banner
        tone="info"
        title="Turn on desktop notifications"
        className="mx-4 mt-3"
        action={
          <Button
            variant="link"
            onClick={async () => {
              const result = await request();
              if (result === 'granted') toast.success('Notifications are on.');
              else if (result === 'denied') toast.error('Your browser blocked notifications for this site.');
            }}
          >
            Turn on
          </Button>
        }
      >
        Be told about messages while TeamUp is open in another tab.
      </Banner>
    );
  }
  return null;
}

/**
 * Blocked in the browser: nothing to press here, so a quiet line under the
 * list rather than a banner pushing it down on every visit.
 */
function DesktopNotificationsBlocked() {
  const { permission } = useDesktopNotifications();
  if (permission !== 'denied') return null;
  return (
    <p className="px-4 pb-6 text-caption text-muted-foreground">
      Desktop notifications are blocked for this site. Allow them in your browser’s settings to be told about messages in other tabs.
    </p>
  );
}

function isTab(value: string | null): value is ActivityTab {
  return ACTIVITY_TABS.some((t) => t.id === value);
}

/**
 * Activity: everything TeamUp told you about, on a page of its own in place
 * of the bell's dropdown, under All, Mentions, Approvals and Feeds. Opening
 * one marks it read and takes you to what it is about; an approval opens the
 * leave requests page, to approve or decline there.
 */
export function ActivityPage() {
  const navigate = useNavigate();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [params, setParams] = useSearchParams();
  const asked = params.get('tab');
  const tab: ActivityTab = isTab(asked) ? asked : 'all';

  const { data: countData } = useQuery({
    queryKey: COUNT_KEY,
    queryFn: () => notificationsApi.unreadCount(),
    refetchInterval: 60_000,
  });
  const unread: number = countData?.data?.count ?? 0;

  const list = useQuery({
    queryKey: LIST_KEY,
    queryFn: () => notificationsApi.list({ limit: ACTIVITY_LIMIT }),
  });
  const items: ActivityItem[] = (list.data?.data as ActivityItem[] | undefined) ?? [];
  const waiting = items.filter((n) => !n.readAt && tabOf(n.type) === 'approvals').length;

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['notifications'] });

  /** Changes the list at once, before the server answers, so nothing lags behind a press. */
  const patch = (change: (items: ActivityItem[]) => ActivityItem[]) =>
    queryClient.setQueryData(LIST_KEY, (old: { data: ActivityItem[] } | undefined) => (old ? { ...old, data: change(old.data) } : old));

  const open = (n: ActivityItem) => {
    if (!n.readAt) {
      patch((all) => all.map((x) => (x.id === n.id ? { ...x, readAt: new Date().toISOString() } : x)));
      notificationsApi
        .markRead(n.id)
        .catch((err) => toast.error(apiErrorMessage(err, 'Could not mark that as read.')))
        .finally(refresh);
    }
    const to = destination(n);
    if (to && 'path' in to) navigate(to.path);
    else if (to && 'url' in to) window.open(to.url, '_blank', 'noopener');
  };

  const markAll = async () => {
    try {
      await notificationsApi.markAllRead();
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not mark everything as read.'));
    }
    await refresh();
  };

  const dismiss = async (n: ActivityItem) => {
    try {
      await notificationsApi.archive(n.id);
      patch((all) => all.filter((x) => x.id !== n.id));
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not dismiss that notification.'));
    }
    void refresh();
  };

  const choose = (value: string) => {
    const next = new URLSearchParams(params);
    if (value === 'all') next.delete('tab');
    else next.set('tab', value);
    setParams(next, { replace: true });
  };

  return (
    <div className="flex h-full flex-col overflow-hidden bg-background">
      <Tabs value={tab} onValueChange={choose} className="flex min-h-0 flex-1 flex-col">
        <div className="mx-auto w-full max-w-3xl shrink-0 border-b border-border px-4 pb-3 pt-4 lg:pt-6">
          <div className="flex min-h-9 items-center gap-3">
            <h1 className="flex min-w-0 flex-1 items-baseline gap-2 text-page font-semibold">
              Activity
              {unread > 0 && <span className="text-small font-normal text-muted-foreground tabular-nums">{unread > 99 ? '99+' : unread} new</span>}
            </h1>
            {unread > 0 && (
              <IconButton label="Mark all read" onClick={markAll} className="text-muted-foreground">
                <CheckCheck aria-hidden="true" />
              </IconButton>
            )}
          </div>
          <TabsList aria-label="Show" className="mt-3 h-auto flex-wrap justify-start gap-2 bg-transparent p-0">
            {ACTIVITY_TABS.map((t) => {
              const count = t.id === 'approvals' ? waiting : 0;
              return (
                <TabsTrigger
                  key={t.id}
                  value={t.id}
                  aria-label={count ? `${t.label}, ${count} unread` : undefined}
                  className={cn(
                    'relative h-8 gap-1.5 rounded-full border border-border px-3 text-small font-medium text-foreground hover:bg-accent',
                    'data-[state=active]:border-foreground data-[state=active]:bg-foreground data-[state=active]:text-background data-[state=active]:shadow-none',
                    // A 44 px tap area on a touch screen, without a bigger chip.
                    "coarse:after:absolute coarse:after:inset-x-0 coarse:after:-inset-y-1.5 coarse:after:content-['']"
                  )}
                >
                  {t.label}
                  {count > 0 && <span className="tabular-nums">{count}</span>}
                </TabsTrigger>
              );
            })}
          </TabsList>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto w-full max-w-3xl">
            <DesktopNotificationsBanner />
            {ACTIVITY_TABS.map((t) => (
              <TabsContent key={t.id} value={t.id} className="mt-0 focus-visible:ring-inset focus-visible:ring-offset-0">
                {list.isPending ? (
                  <SkeletonRows rows={6} label="Loading activity" />
                ) : list.isError ? (
                  <EmptyState
                    icon={<Bell />}
                    title="Could not load your activity"
                    actions={
                      <Button variant="outline" onClick={() => list.refetch()}>
                        Retry
                      </Button>
                    }
                  >
                    {apiErrorMessage(list.error, 'Check your connection, then try again.')}
                  </EmptyState>
                ) : (
                  <ActivityList items={items} tab={t.id} onOpen={open} onDismiss={dismiss} />
                )}
              </TabsContent>
            ))}
            <DesktopNotificationsBlocked />
          </div>
        </div>
      </Tabs>
    </div>
  );
}
