import { useEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from 'react';
import { useSearchParams, useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AtSign,
  Bell,
  Bookmark,
  Calendar,
  CalendarCheck,
  CalendarDays,
  Check,
  CheckCheck,
  FileText,
  FolderOpen,
  GitPullRequest,
  KeyRound,
  Mail,
  MessageSquare,
  MousePointerClick,
  PhoneMissed,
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
import { leaveApi, notificationsApi, savedApi, type LeaveRequest, type SavedItem } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useDesktopNotifications } from '@/shared/hooks/useDesktopNotifications';
import { previewText } from '@/shared/richText/format';
import { cn } from '@/shared/utils/cn';
import { useIsWide } from '@/features/layout/useIsWide';
import { useOpenChat } from '@/features/search/useOpenChat';
import { daysText } from '@/features/leave/leave';
import { SavedList } from '@/features/saved/SavedList';
import { SAVED_KEY } from '@/features/saved/useSaved';
import { ACTIVITY_TABS, ALL_TABS, PHONE_TABS, byDay, destination, detailOf, inTab, saveTargetOf, tabOf, whereOf, type ActivityItem, type ActivityTab } from './activity';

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
  if (type === 'saved.reminder') return { icon: Bookmark, tone: tone.primary };
  if (type === 'call.missed') return { icon: PhoneMissed, tone: tone.danger };
  // Leave, asked for or decided, is a calendar, as drawn.
  if (type.startsWith('leave.')) return { icon: Calendar, tone: tone.success };
  if (tabOf(type) === 'approvals') return { icon: UserCheck, tone: tone.success };
  if (type.startsWith('task.')) return { icon: SquareCheckBig, tone: tone.warning };
  if (type.startsWith('call.') || type.startsWith('recording.')) return { icon: Video, tone: tone.danger };
  if (type.startsWith('meeting.')) return { icon: CalendarDays, tone: tone.info };
  if (type.startsWith('minutes.')) return { icon: FileText, tone: tone.info };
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
  tasks: { title: 'No task news', text: 'Tasks given to you, comments on them and changes to their status show here.' },
  calls: { title: 'No calls', text: 'Missed calls and recordings that are ready show here.' },
  feeds: { title: 'No feed alerts', text: 'Alerts from the feeds you get and news about your pull requests show here.' },
  saved: { title: 'Nothing saved', text: 'What you save for later shows here.' },
};

function timeOf(iso: string) {
  return new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
}

/** The time of one from today; the day of an older one, for a list with no day headings. */
function whenOf(iso: string, now = new Date()) {
  const d = new Date(iso);
  if (d.toDateString() === now.toDateString()) return timeOf(iso);
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', ...(d.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) });
}

/** How far a finger has to go for a row to be marked done (left) or saved for later (right). */
const SWIPE_DONE_PX = 96;

/**
 * A swipe to the left on a phone marks a row done (it is dismissed), and one
 * to the right saves it for later, as drawn. The row follows the finger; a
 * short or mostly up-and-down move is a scroll, not a swipe, and puts it back.
 */
function useSwipe(onDone: () => void, onSave: (() => void) | undefined, enabled: boolean) {
  const start = useRef<{ x: number; y: number } | null>(null);
  // A sideways move is not a tap: the click that follows it does not open the row.
  const moved = useRef(false);
  const [offset, setOffset] = useState(0);
  if (!enabled) return { offset: 0, handlers: {} };
  const reset = () => {
    start.current = null;
    setOffset(0);
  };
  return {
    offset,
    handlers: {
      onPointerDown: (e: ReactPointerEvent) => {
        moved.current = false;
        if (e.pointerType === 'touch') start.current = { x: e.clientX, y: e.clientY };
      },
      onPointerMove: (e: ReactPointerEvent) => {
        if (!start.current) return;
        const dx = e.clientX - start.current.x;
        const dy = e.clientY - start.current.y;
        if (Math.abs(dy) > Math.abs(dx)) return setOffset(0);
        if (Math.abs(dx) > 10) moved.current = true;
        setOffset(onSave ? dx : Math.min(0, dx));
      },
      onPointerUp: (e: ReactPointerEvent) => {
        if (!start.current) return;
        const dx = e.clientX - start.current.x;
        const dy = e.clientY - start.current.y;
        reset();
        if (Math.abs(dx) <= Math.abs(dy) * 2) return;
        if (dx <= -SWIPE_DONE_PX) onDone();
        else if (dx >= SWIPE_DONE_PX && onSave) onSave();
      },
      onPointerCancel: reset,
      onClickCapture: (e: ReactMouseEvent) => {
        if (!moved.current) return;
        moved.current = false;
        e.preventDefault();
        e.stopPropagation();
      },
    },
  };
}

function ActivityRow({
  item,
  selected,
  wide,
  onOpen,
  onDismiss,
  onSave,
}: {
  item: ActivityItem;
  selected: boolean;
  wide: boolean;
  onOpen: () => void;
  onDismiss: () => Promise<void>;
  /** Saves what the item is about for later; absent when it is about no one thing. */
  onSave?: () => Promise<void>;
}) {
  const { icon: Icon, tone } = lookOf(item.type);
  const unread = !item.readAt;
  const place = whereOf(item, wide);
  const body = previewText(detailOf(item));
  const swipe = useSwipe(() => void onDismiss(), onSave ? () => void onSave() : undefined, !wide);
  return (
    // A phone tints what is unread, as drawn; a computer tints only the one open beside the list.
    // A computer draws a line between rows; a phone only space.
    <li
      className={cn('group relative touch-pan-y', wide ? 'border-b border-border' : unread && 'bg-primary-subtle/30')}
      style={swipe.offset ? { transform: `translateX(${swipe.offset}px)` } : undefined}
      {...swipe.handlers}
    >
      {/* The dot sits in the margin, as drawn, so every icon starts at the row's edge. */}
      {unread && (
        <span data-unread-dot className={cn('pointer-events-none absolute left-1.5 z-10 size-1.5 rounded-full bg-primary', wide ? 'top-[1.625rem]' : 'top-7')} aria-hidden="true" />
      )}
      <ListRow
        asChild
        selected={selected}
        leading={
          <span
            className={cn('flex items-center justify-center [&_svg]:size-[1.125rem]', wide ? 'size-9 rounded-[0.625rem]' : 'size-10 rounded-xl', tone)}
            aria-hidden="true"
          >
            <Icon />
          </span>
        }
        title={
          <span className={cn(unread ? 'font-bold' : 'font-medium', !wide && 'text-body')}>
            {unread && <span className="sr-only">Unread: </span>}
            {/* Up to two lines, so a long name or title still says what happened on a phone. */}
            <span data-activity-title className="line-clamp-2 whitespace-normal break-words">
              {item.title}
            </span>
          </span>
        }
        // Its own block, cut at the row's edge: an inline span would run past it under the cut.
        subtitle={body ? <span className="block truncate text-foreground/80">{body}</span> : undefined}
        meta={place ?? undefined}
        trailing={
          <time dateTime={item.createdAt} title={new Date(item.createdAt).toLocaleString()} className="tabular-nums">
            {wide ? whenOf(item.createdAt) : timeOf(item.createdAt)}
          </time>
        }
        // Dismiss sits under the time, in the time's column, so the words keep the row's width on a phone.
        // The least height keeps it clear of the time when a row has only a title.
        className="min-h-[4.75rem] items-start gap-3 px-4 py-3"
      >
        <Button
          variant="ghost"
          data-activity-item
          onClick={onOpen}
          // The library's button made into a whole row: its height, words and icon size are the row's.
          className={cn(
            'h-auto justify-start whitespace-normal rounded-none font-normal active:translate-y-0 focus-visible:ring-inset focus-visible:ring-offset-0 [&_svg]:size-[1.125rem]',
            selected ? 'hover:bg-primary-subtle/80' : 'hover:bg-accent/60'
          )}
        />
      </ListRow>
      <IconButton
        label={`Dismiss: ${item.title}`}
        title="Dismiss"
        size="sm"
        onClick={onDismiss}
        // On a mouse it shows on hover or focus; on a touch screen, where there is no hover, always.
        className="absolute bottom-2 right-2.5 text-muted-foreground opacity-0 focus-visible:opacity-100 group-hover:opacity-100 coarse:opacity-100"
      >
        <X aria-hidden="true" />
      </IconButton>
      {wide && onSave && (
        <IconButton
          label={`Save for later: ${item.title}`}
          title="Save for later"
          size="sm"
          onClick={onSave}
          className="absolute bottom-2 right-10 text-muted-foreground opacity-0 focus-visible:opacity-100 group-hover:opacity-100 coarse:opacity-100"
        >
          <Bookmark aria-hidden="true" />
        </IconButton>
      )}
    </li>
  );
}

function ActivityList({
  items,
  tab,
  selectedId,
  wide,
  onOpen,
  onDismiss,
  onSave,
}: {
  items: ActivityItem[];
  tab: ActivityTab;
  selectedId: string | null;
  wide: boolean;
  onOpen: (n: ActivityItem) => void;
  onDismiss: (n: ActivityItem) => Promise<void>;
  onSave: (n: ActivityItem) => Promise<void>;
}) {
  const shown = items.filter((n) => inTab(n, tab));
  if (shown.length === 0) {
    const empty = EMPTY[tab];
    return (
      <EmptyState icon={<Bell />} title={empty.title}>
        {empty.text}
      </EmptyState>
    );
  }
  // A computer lists them with no day headings, as drawn; an older one carries its day in the time column.
  const days = wide ? [{ label: '', items: byDay(shown).flatMap((d) => d.items) }] : byDay(shown);
  return (
    <div className="pb-6">
      {days.map((day, i) => {
        const id = `activity-day-${tab}-${i}`;
        return (
          <section key={day.label || 'all'} aria-labelledby={day.label ? id : undefined} aria-label={day.label ? undefined : 'Activity'}>
            {day.label && (
              <h2 id={id} className="px-4 pb-1 pt-3 text-caption font-semibold text-muted-foreground">
                {day.label}
              </h2>
            )}
            <ul>
              {day.items.map((n) => (
                <ActivityRow
                  key={n.id}
                  item={n}
                  selected={n.id === selectedId}
                  wide={wide}
                  onOpen={() => onOpen(n)}
                  onDismiss={() => onDismiss(n)}
                  onSave={saveTargetOf(n) ? () => onSave(n) : undefined}
                />
              ))}
            </ul>
          </section>
        );
      })}
      {!wide && <p className="px-4 pt-4 text-center text-caption text-muted-foreground">Swipe left to mark done, right to save for later</p>}
      {items.length >= ACTIVITY_LIMIT && (
        <p className="px-4 pt-4 text-caption text-muted-foreground">Showing the latest {ACTIVITY_LIMIT}. Dismiss old ones to see earlier activity.</p>
      )}
    </div>
  );
}

/** Opens beside the list on a computer: a leave request to decide there and then. */
const OPENS_BESIDE = new Set(['leave.asked']);

const dayOf = (ymd: string) =>
  new Date(`${ymd}T12:00:00`).toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' });

function leaveDates(r: LeaveRequest): string {
  if (r.part !== 'full') return `${dayOf(r.startsOn)}, ${r.part === 'morning' ? 'morning' : 'afternoon'}`;
  if (!r.endsOn) return `From ${dayOf(r.startsOn)}`;
  if (r.endsOn === r.startsOn) return dayOf(r.startsOn);
  return `${dayOf(r.startsOn)} – ${dayOf(r.endsOn)}`;
}

const STATE_WORDS: Record<string, string> = {
  pending: 'needs your approval',
  approved: 'approved',
  rejected: 'turned down',
  withdrawn: 'withdrawn',
};

/**
 * A leave request, beside the list: who, which days, the type and what it
 * leaves them, their note, and Approve, Decline or a message to them. Once it
 * is decided, what was decided, with nothing left to press.
 */
function LeaveDetails({ item }: { item: ActivityItem }) {
  const toast = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const openChat = useOpenChat();
  const [busy, setBusy] = useState<'approve' | 'reject' | null>(null);
  const leaveId = typeof item.data?.leaveId === 'string' ? item.data.leaveId : null;
  const requests = useQuery({ queryKey: ['leave', 'requests'], queryFn: () => leaveApi.requests() });
  const request = requests.data ? [...requests.data.pending, ...requests.data.recent].find((r) => r.id === leaveId) : undefined;

  if (requests.isPending) return <SkeletonRows rows={4} label="Loading the request" />;
  if (requests.isError) {
    return (
      <EmptyState
        icon={<CalendarCheck />}
        title="Could not load the request"
        actions={
          <Button variant="outline" onClick={() => requests.refetch()}>
            Retry
          </Button>
        }
      >
        {apiErrorMessage(requests.error, 'Check your connection, then try again.')}
      </EmptyState>
    );
  }
  if (!request) {
    return (
      <EmptyState icon={<CalendarCheck />} title="This request is no longer here">
        It was decided more than 30 days ago, withdrawn, or it is not yours to decide.
      </EmptyState>
    );
  }

  const first = request.userName.split(' ')[0] || request.userName;
  const waiting = request.status === 'pending';
  const decide = async (approve: boolean) => {
    setBusy(approve ? 'approve' : 'reject');
    try {
      await (approve ? leaveApi.approve(request.id, '') : leaveApi.reject(request.id, ''));
      toast.success(approve ? `Approved. ${first} is told.` : `Declined. ${first} is told.`);
    } catch (err) {
      toast.error(apiErrorMessage(err, approve ? 'Could not approve that request.' : 'Could not decline that request.'));
    } finally {
      setBusy(null);
      void queryClient.invalidateQueries({ queryKey: ['leave'] });
    }
  };
  const message = async () => {
    const id = await openChat(request.userId);
    if (id) navigate(`/chat/${id}`);
  };
  const leftWords =
    waiting && request.left !== null && request.overBy === 0
      ? request.allowance
        ? `${request.left} of ${request.allowance} left after this`
        : `${daysText(request.left)} left after this`
      : '';
  const type = [request.typeName ? `${request.typeName} leave` : '', leftWords].filter(Boolean).join(' · ');
  // Others away on the same days, among people whose leave you may see.
  const overlaps = (request.overlaps ?? []).map((o) => `${o.userName} is away ${leaveDates({ ...request, startsOn: o.startsOn, endsOn: o.endsOn, part: o.part as LeaveRequest['part'] })}`);
  const rows: [string, string][] = [
    ['Dates', leaveDates(request)],
    ...(type ? ([['Type', type]] as [string, string][]) : []),
    ...(waiting && overlaps.length ? ([['Overlaps', overlaps.join('; ')]] as [string, string][]) : []),
    ...(request.note ? ([['Note', request.note]] as [string, string][]) : []),
  ];

  return (
    <div className="flex max-w-2xl flex-col gap-4">
      <p className="text-caption font-semibold text-muted-foreground">Leave request · {STATE_WORDS[request.status] ?? request.status}</p>
      <h2 className="text-section font-bold break-words">
        {request.userName} asked for {request.days !== undefined ? daysText(request.days) : 'time'} off
      </h2>
      <dl className="grid max-w-[32.5rem] grid-cols-[6.875rem_1fr] gap-2.5 text-small">
        {rows.map(([name, value]) => (
          <div key={name} className="contents">
            <dt className="text-muted-foreground">{name}</dt>
            <dd className="min-w-0 break-words">{value}</dd>
          </div>
        ))}
      </dl>
      {waiting && request.overBy > 0 && (
        <p className="text-small font-medium text-warning-subtle-foreground">Over the allowance by {daysText(request.overBy)}</p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {waiting && (
          <>
            <Button className="bg-success text-success-foreground hover:bg-success/90" disabled={busy !== null} onClick={() => void decide(true)}>
              <Check aria-hidden="true" />
              Approve
            </Button>
            <Button variant="outline" disabled={busy !== null} onClick={() => void decide(false)}>
              <X aria-hidden="true" />
              Decline
            </Button>
          </>
        )}
        <Button variant="ghost" onClick={() => void message()}>
          <MessageSquare aria-hidden="true" />
          Message {first}
        </Button>
      </div>
    </div>
  );
}

/** The right-hand side on a computer: the item open beside the list, or what opens there. */
function DetailsPane({ item, tab }: { item: ActivityItem | undefined; tab: ActivityTab }) {
  return (
    <section aria-label="Details" className="hidden min-w-0 flex-1 overflow-y-auto px-9 py-7 lg:block">
      {item ? (
        <LeaveDetails key={item.id} item={item} />
      ) : tab === 'saved' ? (
        <EmptyState icon={<Bookmark />} title="Saved things open where they are">
          Pick one to go back to it. Set a reminder with the bell and it comes back in Activity when it is due.
        </EmptyState>
      ) : (
        <EmptyState icon={<MousePointerClick />} title="Approvals open here">
          Pick a leave request to approve or decline it without leaving Activity. Everything else opens where it happened.
        </EmptyState>
      )}
    </section>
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
  return ALL_TABS.some((t) => t === value);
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
  const wide = useIsWide();
  const [params, setParams] = useSearchParams();
  const asked = params.get('tab');
  const tabs = wide ? ACTIVITY_TABS : PHONE_TABS;
  const tab: ActivityTab = isTab(asked) ? asked : 'all';
  // A tab the address names that this screen does not draw still shows, at the end.
  const shownTabs = tabs.some((t) => t.id === tab) ? tabs : [...tabs, ...ACTIVITY_TABS.filter((t) => t.id === tab)];
  const selectedId = wide ? params.get('item') : null;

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
  const selected = items.find((n) => n.id === selectedId && OPENS_BESIDE.has(n.type));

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
    // On a computer a leave request opens beside the list, to decide there.
    if (wide && OPENS_BESIDE.has(n.type)) {
      const next = new URLSearchParams(params);
      next.set('item', n.id);
      setParams(next, { replace: true });
      return;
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

  /** Swiping an item right, or its bookmark on a computer: what it is about goes on Saved. */
  const saveForLater = async (n: ActivityItem) => {
    const target = saveTargetOf(n);
    if (!target) return;
    try {
      const made = await savedApi.save(target);
      queryClient.setQueryData<SavedItem[]>(SAVED_KEY, (old) => [made, ...(old ?? []).filter((s) => s.id !== made.id)]);
      toast.success('Saved for later. Find it under Saved.');
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not save that for later.'));
    }
    void queryClient.invalidateQueries({ queryKey: SAVED_KEY });
  };

  // A phone's chips scroll sideways: the chosen one, Saved opened from a link say, is brought into view.
  const tabsRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    tabsRef.current?.querySelector<HTMLElement>('[role="tab"][data-state="active"]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
  }, [tab]);

  const choose = (value: string) => {
    const next = new URLSearchParams(params);
    if (value === 'all') next.delete('tab');
    else next.set('tab', value);
    setParams(next, { replace: true });
  };

  return (
    <div className="flex h-full overflow-hidden bg-background">
      <Tabs
        value={tab}
        onValueChange={choose}
        // As drawn: the list a column of its own beside the details on a computer, the whole screen on a phone.
        className={cn('flex min-h-0 min-w-0 flex-1 flex-col', wide && 'max-w-[27.5rem] border-r border-border')}
      >
        <div className="shrink-0">
          <div className={cn('flex items-center gap-2 px-4', wide ? 'h-14 border-b border-border' : 'min-h-9 pt-4')}>
            <h1 className={cn('flex min-w-0 flex-1 items-baseline gap-2 font-bold', wide ? 'text-large' : 'text-page')}>
              Activity
              {/* A phone has the heading alone, as drawn. */}
              {wide && unread > 0 && <span className="text-small font-normal text-muted-foreground tabular-nums">{unread > 99 ? '99+' : unread} new</span>}
            </h1>
            {unread > 0 && (
              <IconButton label="Mark all read" title="Mark all read" onClick={markAll} className={wide ? 'text-muted-foreground' : 'text-primary'}>
                <CheckCheck aria-hidden="true" />
              </IconButton>
            )}
          </div>
          <TabsList ref={tabsRef} aria-label="Show" className="h-auto w-full flex-nowrap justify-start gap-1.5 overflow-x-auto bg-transparent px-4 py-3 [scrollbar-width:none]">
            {shownTabs.map((t) => {
              const count = t.id === 'approvals' ? waiting : 0;
              return (
                <TabsTrigger
                  key={t.id}
                  value={t.id}
                  aria-label={count ? `${t.label}, ${count} unread` : undefined}
                  className={cn(
                    // As drawn: 30 px chips on a computer, 34 px and bolder on a phone.
                    'relative shrink-0 gap-1.5 rounded-full border border-border text-small text-foreground hover:bg-accent',
                    wide ? 'h-[1.875rem] px-3 font-normal' : 'h-[2.125rem] px-3.5 font-semibold',
                    'data-[state=active]:border-foreground data-[state=active]:bg-foreground data-[state=active]:font-semibold data-[state=active]:text-background data-[state=active]:shadow-none',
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
          <DesktopNotificationsBanner />
          {shownTabs.map((t) => (
            <TabsContent key={t.id} value={t.id} className="mt-0 focus-visible:ring-inset focus-visible:ring-offset-0">
              {t.id === 'saved' ? (
                <SavedList wide={wide} />
              ) : list.isPending ? (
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
                <ActivityList items={items} tab={t.id} selectedId={selected?.id ?? null} wide={wide} onOpen={open} onDismiss={dismiss} onSave={saveForLater} />
              )}
            </TabsContent>
          ))}
          <DesktopNotificationsBlocked />
        </div>
      </Tabs>
      {wide && <DetailsPane item={selected} tab={tab} />}
    </div>
  );
}
