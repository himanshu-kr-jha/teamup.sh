import { create } from 'zustand';

interface UIState {
  /** The sidebar at full width; collapsed, it is a column of icons. Remembered. */
  sidebarOpen: boolean;
  toggleSidebar: () => void;
  setSidebarOpen: (open: boolean) => void;
  /** Focus view: no sidebar at all, only the page. Not remembered. */
  focusView: boolean;
  toggleFocusView: () => void;
  setFocusView: (on: boolean) => void;
  /** In focus view, the page's own list (Chat's conversations) brought back for now. */
  focusListShown: boolean;
  setFocusListShown: (shown: boolean) => void;
  /** What the browser tab says in place of the page's own title: the call you are in. */
  tabTitle: string | null;
  setTabTitle: (title: string | null) => void;
  activeChannelId: string | null;
  setActiveChannelId: (id: string | null) => void;
  /** A page that takes the whole phone screen, as an open conversation does: no top bar, no tabs. */
  fullScreenPage: boolean;
  setFullScreenPage: (on: boolean) => void;
}

const SIDEBAR_KEY = 'teamup.sidebar';

function rememberedSidebar(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_KEY) !== 'collapsed';
  } catch {
    return true;
  }
}

function rememberSidebar(open: boolean) {
  try {
    localStorage.setItem(SIDEBAR_KEY, open ? 'open' : 'collapsed');
  } catch {
    // Private mode: forgotten on reload, which is harmless.
  }
}

export const useUIStore = create<UIState>((set) => ({
  // The sidebar exists on a large screen only (a phone has tabs along the
  // bottom), so whether it is collapsed is only ever the person's own choice.
  sidebarOpen: typeof window === 'undefined' ? true : rememberedSidebar(),
  toggleSidebar: () =>
    set((state) => {
      rememberSidebar(!state.sidebarOpen);
      return { sidebarOpen: !state.sidebarOpen };
    }),
  setSidebarOpen: (open) => {
    rememberSidebar(open);
    set({ sidebarOpen: open });
  },
  focusView: false,
  toggleFocusView: () => set((state) => ({ focusView: !state.focusView, focusListShown: false })),
  setFocusView: (on) => set({ focusView: on, focusListShown: false }),
  focusListShown: false,
  setFocusListShown: (shown) => set({ focusListShown: shown }),
  tabTitle: null,
  setTabTitle: (title) => set({ tabTitle: title }),
  activeChannelId: null,
  setActiveChannelId: (id) => set({ activeChannelId: id }),
  fullScreenPage: false,
  setFullScreenPage: (on) => set({ fullScreenPage: on }),
}));

/**
 * Where the page starts on a large screen, to the right of the sidebar: for
 * anything fixed over the page, such as a call, that must not cover it.
 */
export function frameLeft({ sidebarOpen, focusView }: { sidebarOpen: boolean; focusView: boolean }): string {
  if (focusView) return 'lg:left-0';
  return sidebarOpen ? 'lg:left-[14.5rem]' : 'lg:left-16';
}

interface Notification {
  id: string;
  type: string;
  title: string;
  body: string;
  data?: Record<string, any>;
  readAt?: string;
  createdAt: string;
}

interface NotificationState {
  notifications: Notification[];
  unreadCount: number;
  addNotification: (notification: Notification) => void;
  markRead: (id: string) => void;
  markAllRead: () => void;
  setNotifications: (notifications: Notification[]) => void;
}

export const useNotificationStore = create<NotificationState>((set) => ({
  notifications: [],
  unreadCount: 0,
  addNotification: (notification) => set((state) => ({
    notifications: [notification, ...state.notifications],
    unreadCount: state.unreadCount + 1,
  })),
  markRead: (id) => set((state) => ({
    notifications: state.notifications.map((n) => n.id === id ? { ...n, readAt: new Date().toISOString() } : n),
    unreadCount: Math.max(0, state.unreadCount - 1),
  })),
  markAllRead: () => set((state) => ({
    notifications: state.notifications.map((n) => ({ ...n, readAt: new Date().toISOString() })),
    unreadCount: 0,
  })),
  setNotifications: (notifications) => set({ notifications, unreadCount: notifications.filter((n) => !n.readAt).length }),
}));
