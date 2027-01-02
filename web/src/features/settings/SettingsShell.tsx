import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Link } from 'react-router-dom';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { cn } from '@teamup/ui/cn';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { UserAvatar } from '@/shared/components/UserAvatar';
import { useAuth } from '@/features/auth/AuthProvider';
import { useOrganizationAccess } from '@/features/layout/useOrganizationAccess';
import { useMailMe } from '@/features/mail/api';
import { useMailOn } from '@/features/mail/useMailOn';
import { PERMS, can } from '@/shared/permissions';
import { findSection, settingsGroups, type SettingsAccess, type SettingsPageId } from './sections';

/** What the signed-in person may open across Settings and Organization. */
export function useSettingsAccess(): SettingsAccess {
  const { user } = useAuth();
  const { allowed } = useOrganizationAccess();
  const mailOn = useMailOn();
  const mailMe = useMailMe();
  return {
    mailbox: !!mailMe.data?.on,
    organization: allowed,
    settings: can(user, PERMS.orgSettings),
    members: can(user, PERMS.members),
    leave: can(user, PERMS.leaveApprove),
    storage: can(user, PERMS.storage),
    // Mail is there only on a server that runs it; Email is outgoing mail and stays.
    mail: mailOn && (can(user, PERMS.mail) || can(user, PERMS.mailAccess)),
    notes: can(user, PERMS.notesSettings),
    feeds: can(user, PERMS.channelsAll),
    apiKeys: can(user, PERMS.apiKeys),
  };
}

const ActionsSlot = createContext<HTMLElement | null>(null);
const SubNavSlot = createContext<HTMLElement | null>(null);

/**
 * A section's own pages (Mail's Domains, Mailboxes, ...), listed in the
 * settings list under the open section on a laptop (MailAdmin board), though
 * the section renders them. Null where there is no room for them: the caller
 * then shows its own way between the pages.
 */
export function useSettingsSubNav(): HTMLElement | null {
  return useContext(SubNavSlot);
}

/**
 * A section's own buttons (Add member, New team), shown in the page header
 * beside the section's title, though the section renders them.
 */
export function SettingsActions({ children }: { children: ReactNode }) {
  const slot = useContext(ActionsSlot);
  return slot ? createPortal(children, slot) : null;
}

/** Each section's solid tile on a phone, in the PhoneSettings board's colours. */
const TILES: Record<string, string> = {
  'settings:notifications': 'bg-tile-red',
  'settings:security': 'bg-tile-blue',
  'settings:appearance': 'bg-tile-slate',
  'settings:storage': 'bg-tile-amber',
  'settings:mail': 'bg-tile-sky',
  'settings:api-keys': 'bg-tile-ink',
  'organization:members': 'bg-tile-teal',
  'organization:roles': 'bg-tile-orange',
  'organization:teams': 'bg-tile-orange',
  'organization:projects': 'bg-tile-sky',
  'organization:leave': 'bg-tile-sky',
  'organization:calls': 'bg-tile-green',
  'organization:notes': 'bg-tile-violet',
  'organization:appearance': 'bg-tile-slate',
  'organization:email': 'bg-tile-blue',
  'organization:storage': 'bg-tile-amber',
  'organization:mail': 'bg-tile-sky',
  'organization:integrations': 'bg-tile-indigo',
  'organization:feeds': 'bg-tile-indigo',
  'organization:api-keys': 'bg-tile-ink',
  'organization:health': 'bg-tile-red',
  'organization:system': 'bg-tile-pine',
};

/**
 * Settings and Organization: a grouped list on the left and one section on
 * the right. On a phone the list is a page of its own, and a chosen section
 * fills the screen with a way back to the list.
 */
export function SettingsShell({
  page,
  tab,
  access,
  user,
  description,
  values,
  children,
}: {
  /** What a section is set to, by its link, said on its row of the phone list (PhoneSettings board). */
  values?: Partial<Record<string, string>>;
  page: SettingsPageId;
  /** The ?tab= asked for, or null for none. */
  tab: string | null;
  access: SettingsAccess;
  /** Who is looking, for the card at the top of the phone list. */
  user?: { name?: string; avatarUrl?: string | null } | null;
  /** In place of the section's own line under the title. */
  description?: ReactNode;
  children: ReactNode;
}) {
  const groups = settingsGroups(access);
  const chosen = findSection(groups, page, tab);
  const current = chosen ?? groups.flatMap((g) => g.items).find((s) => s.page === page)!;
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const [subSlot, setSubSlot] = useState<HTMLElement | null>(null);
  // On a phone with the list showing, the section is out of sight: it is not drawn, so it asks the server nothing.
  const wide = useMediaQuery('(min-width: 768px)');
  const drawSection = !!chosen || wide;
  const titleId = useId();
  // The chosen section's link stays in sight in a long list, as when a link lands on System health.
  const currentLink = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    currentLink.current?.scrollIntoView?.({ block: 'nearest' });
  }, [current.to]);
  // On a phone the list goes away once a section is open, and the focus with
  // it, back to the page itself. It goes to the section's title instead, so a
  // keyboard or a screen reader carries on from there. A computer keeps the
  // list beside the section, and the focus stays where it was.
  const list = useRef<HTMLElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const shown = useRef(current.to);
  useEffect(() => {
    if (shown.current === current.to) return;
    shown.current = current.to;
    const aside = list.current;
    const focused = document.activeElement;
    const lost = !focused || focused === document.body || !!aside?.contains(focused);
    if (aside && lost && getComputedStyle(aside).display === 'none') title.current?.focus();
  }, [current.to]);

  return (
    <div data-settings-shell="" data-chosen={String(!!chosen)} className="flex h-full min-h-0 bg-background">
      <aside
        ref={list}
        className={cn(
          'min-h-0 w-full shrink-0 overflow-y-auto bg-muted/50 px-4 pb-8 pt-4 md:block md:w-64 md:border-r md:border-border md:px-3 md:pt-6',
          chosen ? 'hidden' : 'block'
        )}
      >
        <p className="mb-4 px-1 text-title font-semibold md:hidden" role="heading" aria-level={1}>
          Settings
        </p>
        {user && (
          <Link
            to="/settings?tab=profile"
            className="mb-5 flex items-center gap-3 rounded-xl border border-border bg-card p-3 shadow-raised focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring md:hidden"
          >
            <UserAvatar name={user.name} src={user.avatarUrl} className="size-11" decorative />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-body font-semibold">{user.name}</span>
              <span className="block truncate text-small text-muted-foreground">Profile, picture and company role</span>
            </span>
            <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          </Link>
        )}
        <nav aria-label="Settings sections" className="space-y-5 md:space-y-4">
          {groups.map((group, i) => {
            const headingId = `settings-group-${page}-${i}`;
            return (
              <div key={group.label || `group-${i}`} role="group" aria-labelledby={group.label ? headingId : undefined}>
                {group.label && (
                  <h2 id={headingId} className="mb-1.5 px-1 text-caption font-semibold text-muted-foreground md:px-3">
                    {group.label}
                  </h2>
                )}
                <ul
                  className={cn(
                    'overflow-hidden rounded-xl border border-border bg-card',
                    'divide-y divide-border md:divide-y-0 md:overflow-visible md:rounded-none md:border-0 md:bg-transparent',
                    !group.label && 'md:border-t md:border-border md:pt-3'
                  )}
                >
                  {group.items.map((item) => {
                    const on = item.page === current.page && item.tab === current.tab;
                    const Icon = item.icon;
                    return (
                      <li key={item.to} className={cn(item.page === 'settings' && item.tab === 'profile' && user && 'hidden md:block')}>
                        <Link
                          ref={on ? currentLink : undefined}
                          to={item.to}
                          aria-current={on ? 'page' : undefined}
                          className={cn(
                            'flex min-h-12 items-center gap-3 px-3 text-body transition-colors duration-fast md:min-h-9 md:rounded-md md:text-small',
                            'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                            'hover:bg-accent hover:text-accent-foreground',
                            on && 'md:bg-primary-subtle md:font-semibold md:text-primary-subtle-foreground'
                          )}
                        >
                          <span
                            className={cn(
                              'grid size-8 shrink-0 place-items-center rounded-lg text-white',
                              TILES[`${item.page}:${item.tab}`] ?? 'bg-primary',
                              'md:size-4 md:rounded-none md:bg-transparent md:text-current',
                              !on && 'md:text-muted-foreground'
                            )}
                          >
                            <Icon className="size-4" aria-hidden="true" />
                          </span>
                          <span className="min-w-0 flex-1 truncate">{item.label}</span>
                          {values?.[item.to] && (
                            <span data-testid="settings-value" className="max-w-[45%] truncate text-small text-muted-foreground md:hidden">
                              {values[item.to]}
                            </span>
                          )}
                          <ChevronRight className="size-4 shrink-0 text-muted-foreground md:hidden" aria-hidden="true" />
                        </Link>
                        {on && <div ref={setSubSlot} data-testid="settings-subnav" className="hidden empty:hidden md:block" />}
                      </li>
                    );
                  })}
                </ul>
              </div>
            );
          })}
        </nav>
      </aside>

      <div
        className={cn('min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden md:block', chosen ? 'block' : 'hidden')}
      >
        <section aria-labelledby={titleId} className="mx-auto w-full max-w-5xl px-4 pb-10 pt-4 md:px-10 md:pt-8">
          <Link
            to="/settings"
            className="-ml-1 mb-3 inline-flex min-h-11 items-center gap-1 rounded-md px-1 text-small font-medium text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring md:hidden"
          >
            <ChevronLeft className="size-4" aria-hidden="true" />
            All settings
          </Link>
          {/* A section that draws its own page heading under a sub-list here (Mail for everyone) keeps this one for screen readers only. */}
          <header className="mb-6 flex flex-wrap items-start justify-between gap-x-4 gap-y-3 md:[&:has(~*_[data-own-heading])]:sr-only">
            <div className="min-w-0 flex-1 basis-64">
              <h1 ref={title} id={titleId} tabIndex={-1} className="break-words text-page font-semibold focus:outline-none">{current.label}</h1>
              <p className="mt-1 max-w-prose text-small text-muted-foreground">{description ?? current.description}</p>
            </div>
            <div ref={setSlot} className="flex flex-wrap items-center gap-2 empty:hidden" />
          </header>
          <ActionsSlot.Provider value={slot}>
            <SubNavSlot.Provider value={subSlot}>{drawSection && children}</SubNavSlot.Provider>
          </ActionsSlot.Provider>
        </section>
      </div>
    </div>
  );
}
