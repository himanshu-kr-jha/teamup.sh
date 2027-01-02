import type { ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { ChevronRight } from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { useSettingsSubNav } from '@/features/settings/SettingsShell';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { cn } from '@/shared/utils/cn';
import { Tabs, TabsContent, TabsTrigger } from '@teamup/ui/tabs';
import { ScrollTabsList } from '@teamup/ui/scroll-tabs-list';

/** The sub-pages of Organization, Mail, in the order drawn (MailAdmin board). */
export const MAIL_PAGES = {
  domains: { title: 'Domains', about: "The domains your organization's addresses are on. Each needs a few DNS records before mail flows." },
  mailboxes: { title: 'Mailboxes', about: "Who has an address and a mailbox, and bringing everybody's old mail from Google or Microsoft." },
  shared: { title: 'Shared inboxes', about: 'Inboxes a team reads together, extra addresses for one person, and addresses that reach a whole team.' },
  access: { title: 'Access', about: "Reading somebody's mailbox with a reason, and the record of every time it was done." },
  sending: { title: 'Sending and limits', about: 'How mail leaves this server, your logo in inboxes, how much anybody may send, and virus scanning.' },
  export: { title: 'Export', about: 'Export mailboxes for a legal hold or for leaving TeamUp Mail.' },
} as const;

export type MailPageKey = keyof typeof MAIL_PAGES;

export interface MailPage {
  key: MailPageKey;
  content: ReactNode;
}

/** The address's sub-page when there is one by that name, else the first. */
export function chosenPage(asked: string | null, keys: MailPageKey[]): MailPageKey | undefined {
  return keys.find((k) => k === asked) ?? keys[0];
}

/**
 * The Mail tab's sub-pages as a second row of tabs, one page showing at a
 * time, the chosen one kept in the address (?mail=) so a link or Back lands
 * on it. A page that is not there for this person (false) is left out.
 */
export function MailPages({ pages }: { pages: Array<MailPage | false> }) {
  const [params, setParams] = useSearchParams();
  const subNav = useSettingsSubNav();
  // On a laptop the pages are listed under Mail in the settings list (MailAdmin board); on a phone, as tabs.
  const laptop = useMediaQuery('(min-width: 768px)') && !!subNav;
  const there = pages.filter((p): p is MailPage => !!p);
  const value = chosenPage(params.get('mail'), there.map((p) => p.key));
  if (!value) return null;
  const choose = (next: string) =>
    setParams(
      (prev) => {
        const out = new URLSearchParams(prev);
        out.set('mail', next);
        return out;
      },
      { replace: true }
    );
  const hrefOf = (key: string) => {
    const out = new URLSearchParams(params);
    out.set('mail', key);
    return `?${out.toString()}`;
  };
  return (
    <Tabs value={value} onValueChange={choose} className="min-w-0">
      {laptop &&
        subNav &&
        createPortal(
          <ul aria-label="Mail sections" className="mb-1 ml-5 mt-0.5 space-y-0.5 border-l border-border pl-2">
            {there.map((p) => (
              <li key={p.key}>
                <Link
                  to={hrefOf(p.key)}
                  replace
                  aria-current={p.key === value ? 'page' : undefined}
                  className={cn(
                    'flex min-h-8 items-center rounded-md px-3 text-small text-muted-foreground transition-colors duration-fast hover:bg-accent hover:text-accent-foreground',
                    'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                    p.key === value && 'bg-accent font-semibold text-foreground'
                  )}
                >
                  {MAIL_PAGES[p.key].title}
                </Link>
              </li>
            ))}
          </ul>,
          subNav
        )}
      <ScrollTabsList value={value} aria-label="Mail sections" wrapperClassName={laptop ? 'hidden' : undefined}>
        {there.map((p) => (
          <TabsTrigger key={p.key} value={p.key}>
            {MAIL_PAGES[p.key].title}
          </TabsTrigger>
        ))}
      </ScrollTabsList>
      {there.map((p) => (
        <TabsContent key={p.key} value={p.key} className="mt-4 space-y-6 data-[state=inactive]:hidden focus-visible:ring-0 focus-visible:ring-offset-0">
          <header className="space-y-1" data-own-heading={subNav ? '' : undefined}>
            <p className="text-caption text-muted-foreground">
              Mail / <span className="text-foreground">{MAIL_PAGES[p.key].title}</span>
            </p>
            <h2 className="text-page font-semibold">{MAIL_PAGES[p.key].title}</h2>
            <p className="max-w-prose text-small text-muted-foreground">{MAIL_PAGES[p.key].about}</p>
          </header>
          {p.content}
          {p.key === 'domains' && there.length > 1 && (
            <section aria-label="The rest of Mail" className="space-y-3 pt-2">
              <h3 className="text-small font-semibold text-muted-foreground" aria-hidden="true">
                The rest of Mail
              </h3>
              <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
                {there
                  .filter((o) => o.key !== 'domains')
                  .map((o) => (
                    <Link
                      key={o.key}
                      to={hrefOf(o.key)}
                      replace
                      className="group flex min-w-0 items-start gap-2 rounded-xl border border-border bg-card p-4 transition-colors duration-fast hover:bg-accent/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <span className="min-w-0 flex-1">
                        <h3 className="text-body font-semibold">{MAIL_PAGES[o.key].title}</h3>
                        <span className="mt-0.5 block text-small text-muted-foreground">{MAIL_PAGES[o.key].about}</span>
                      </span>
                      <ChevronRight className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                    </Link>
                  ))}
              </div>
            </section>
          )}
        </TabsContent>
      ))}
    </Tabs>
  );
}
