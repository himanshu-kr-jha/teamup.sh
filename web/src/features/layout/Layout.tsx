import { Navigate, Outlet } from "react-router-dom";
import { Sidebar } from "./Sidebar";
import { BottomNav } from "./BottomNav";
import { Header } from "./Header";
import { useUIStore } from "@/shared/store";
import { useDocumentTitle } from "./useDocumentTitle";
import { FocusViewBar, FrameKeys } from "./FrameKeys";
import { useAuthStore } from "@/shared/store/authStore";
import { IncomingCallDialog } from "@/features/calls/IncomingCallDialog";
import { ActiveCallProvider } from "@/features/calls/ActiveCallProvider";
import { UpdateOffer } from "@/sw/UpdateOffer";
import { KnockCenter } from "@/features/calls/KnockCenter";
import { TaskNotifications } from '@/features/notifications/TaskNotifications';
import { SavedLive } from '@/features/saved/SavedLive';
import { ChatNotifications } from "@/features/chat/ChatNotifications";
import { MailLive } from "@/features/mail/MailLive";
import { ComposeHost } from "@/features/mail/ComposeHost";
import { usePushSubscription } from "@/features/notifications/usePushSubscription";
import { cn } from "@/shared/utils/cn";
import { OutageBanner } from "@/features/status/OutageBanner";
import { StorageBanner } from "@/features/storage/StorageBanner";
import { TopProgress } from "@/shared/components/TopProgress";
import { WelcomeTour } from "@/features/tour/WelcomeTour";
import { WhatsNewAfterUpdate } from '@/features/whatsnew/WhatsNew';
import { InstallBanner } from "@/features/install/InstallApp";
import { useKeepTimeZone } from "@/features/presence/useKeepTimeZone";
import { ShortcutsProvider } from "@/shared/shortcuts/ShortcutsProvider";
import { AppShortcuts } from "@/features/shortcuts/AppShortcuts";

export function Layout() {
  const sidebarOpen = useUIStore((s) => s.sidebarOpen);
  const focusView = useUIStore((s) => s.focusView);
  // Each page's name in the browser tab (ticket 71).
  useDocumentTitle();
  // A push subscription can be dropped by the browser at any time, and going
  // silently deaf is the worst way for notifications to fail. Somebody who has
  // already agreed to them is re-registered here on every load.
  usePushSubscription();
  const user = useAuthStore((s) => s.user);
  useKeepTimeZone(!!user && !user.mustChangePassword);

  // The API refuses every one of these pages' requests until the password is
  // replaced, so showing the app at all would only render a wall of errors.
  if (user?.mustChangePassword)
    return <Navigate to="/change-password" replace />;

  return (
    // Outside the call, so a call's own keys are bound in the same registry
    // as everything else and the cheat sheet can list them all.
    <ShortcutsProvider>
    <ActiveCallProvider>
      <TopProgress />
      {/* Installed on a phone the app reaches the screen's edges (viewport-fit in
          index.html), so it keeps clear of the status bar and, sideways, the notch.
          The bottom is the bottom navigation's to keep clear of. */}
      <div className="flex h-viewport overflow-hidden bg-background pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] pt-[env(safe-area-inset-top)]">
        <Sidebar />
        {/* The sidebar is position:fixed, so it is out of the flex flow and the
          content column has to be offset by hand - otherwise every page renders
          underneath it and its left edge is unclickable. Only on a large
          screen: below that there is no sidebar to make room for. */}
        <div
          className={cn(
            "flex min-w-0 flex-1 flex-col overflow-hidden transition-all duration-200",
            focusView ? "lg:ml-0" : sidebarOpen ? "lg:ml-[14.5rem]" : "lg:ml-16",
          )}
        >
          <Header />
          {/* While something is down, said before anybody has to ask. */}
          <OutageBanner />
          {/* Near or at the storage limit, said on every page. */}
          <StorageBanner />
          {/* Pages render their own header and padding, so main stays bare;
            padding here produced a second layer of chrome. */}
          <main className="min-h-0 flex-1 overflow-hidden">
            <Outlet />
          </main>
          {/* On a phone, a suggestion to put TeamUp on the home screen: in
              the column too, so the page ends above it rather than under it. */}
          <InstallBanner />
          {/* On a phone the five tabs sit along the bottom. It is a sibling
              of the page rather than something floating over it, so a page that
              fills the screen still ends above it. */}
          <BottomNav />
        </div>
        {/* A call has to reach you wherever you are, not only on the calls page. */}
        <IncomingCallDialog />
        {/* Somebody asking to join reaches every member, in the call or not. */}
        <KnockCenter />
      {/* A message has to reach you wherever you are too, not only on the
          page that happens to be about chat. */}
      <ChatNotifications />
      {/* And news about a task, with its sound. */}
      <TaskNotifications />
      {/* And new mail, which moves the Mail badge and the open folder. */}
      <MailLive />
      {/* Saved for later and pinned stay the same on every device. */}
      <SavedLive />
      {/* Messages being written stay open wherever you go. */}
      <ComposeHost />
        <UpdateOffer />
        {/* A look around for somebody signing in for the first time. */}
        <WelcomeTour />
        {/* Once after each update, what changed. */}
        <WhatsNewAfterUpdate />
        {/* Keys for getting around without the mouse, with ? for the list. */}
        <AppShortcuts />
        {/* Ctrl+\ and Ctrl+., and the way back out of focus view. */}
        <FrameKeys />
        <FocusViewBar />
      </div>
    </ActiveCallProvider>
    </ShortcutsProvider>
  );
}
