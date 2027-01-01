import type { ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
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
  return (
    <Tabs value={value} onValueChange={choose} className="min-w-0">
      <ScrollTabsList value={value} aria-label="Mail sections">
        {there.map((p) => (
          <TabsTrigger key={p.key} value={p.key}>
            {MAIL_PAGES[p.key].title}
          </TabsTrigger>
        ))}
      </ScrollTabsList>
      {there.map((p) => (
        <TabsContent key={p.key} value={p.key} className="mt-4 space-y-6 focus-visible:ring-0 focus-visible:ring-offset-0">
          <header className="space-y-1">
            <p className="text-caption text-muted-foreground">
              Mail / <span className="text-foreground">{MAIL_PAGES[p.key].title}</span>
            </p>
            <h2 className="text-page font-semibold">{MAIL_PAGES[p.key].title}</h2>
            <p className="max-w-prose text-small text-muted-foreground">{MAIL_PAGES[p.key].about}</p>
          </header>
          {p.content}
        </TabsContent>
      ))}
    </Tabs>
  );
}
