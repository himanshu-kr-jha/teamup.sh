// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import { FolderNav, PhoneFolderPicker } from './FolderNav';
import { byText, cleanup, click, render } from '../feeds/testing';
import type { MailBox, MailFolder } from './readApi';

const folders = (unread = 0): MailFolder[] =>
  (['inbox', 'sent', 'drafts', 'archive', 'junk', 'trash'] as const).map((role) => ({ role, unread: role === 'inbox' ? unread : 0 }) as MailFolder);

const mine: MailBox = { id: 'me', kind: 'personal', address: 'asha@example.com', folders: folders(12) };
const orders: MailBox = { id: 'orders', kind: 'shared', name: 'Orders', address: 'orders@example.com', folders: folders(4) };
const pat: MailBox = { id: 'pat', kind: 'access', name: 'Pat Lee', address: 'pat@example.com', until: '2099-01-01T18:40:00Z', folders: folders(0) };

let where = '';
function Where() {
  where = useLocation().pathname;
  return null;
}

function at(path: string, node: React.ReactNode) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/mail/:box/:folder" element={node} />
      </Routes>
      <Where />
    </MemoryRouter>
  );
}

const column = () => document.querySelector('nav[aria-label="Mail folders"]')!;
const links = (scope: ParentNode) => Array.from(scope.querySelectorAll('a')).map((a) => a.getAttribute('aria-label') ?? a.textContent?.trim());

afterEach(cleanup);

describe('the folder column', () => {
  it('starts with New email, then the address, then the six folders in order', async () => {
    const compose = vi.fn();
    await at('/mail/me/inbox', <FolderNav box="me" boxes={[mine]} q="" onCompose={compose} />);
    const first = column().querySelector('button');
    expect(first?.textContent).toContain('New email');
    await click(first);
    expect(compose).toHaveBeenCalled();
    expect(column().textContent).toContain('asha@example.com');
    expect(links(column()).slice(0, 6)).toEqual(['Inbox', 'Sent', 'Drafts', 'Archive', 'Spam', 'Trash']);
  });

  it('draws Spam as the warning sign the boards use', async () => {
    await at('/mail/me/inbox', <FolderNav box="me" boxes={[mine]} q="" onCompose={vi.fn()} />);
    const spam = Array.from(column().querySelectorAll('a')).find((a) => (a.getAttribute('aria-label') ?? a.textContent?.trim())?.startsWith('Spam'))!;
    expect(spam.querySelector('svg')?.getAttribute('class')).toContain('lucide-octagon-alert');
  });

  it('marks the open folder as the current page', async () => {
    await at('/mail/me/sent', <FolderNav box="me" boxes={[mine]} q="" onCompose={() => undefined} />);
    const current = column().querySelectorAll('[aria-current="page"]');
    expect(current).toHaveLength(1);
    expect(current[0].getAttribute('aria-label')).toBe('Sent');
  });

  it('counts unread mail in the Inbox as a plain number, said in words', async () => {
    await at('/mail/me/inbox', <FolderNav box="me" boxes={[mine]} q="" onCompose={() => undefined} />);
    const inbox = column().querySelector('a[aria-label="Inbox"]')!;
    expect(inbox.textContent).toContain('12');
    expect(inbox.textContent).toContain('12 unread');
  });

  it('lists shared inboxes under Shared with you', async () => {
    await at('/mail/me/inbox', <FolderNav box="me" boxes={[mine, orders]} q="" onCompose={() => undefined} />);
    const heading = byText('h2', 'Shared with you', column());
    expect(heading).not.toBeNull();
    expect(column().querySelector('[data-testid="shared-box"]')?.textContent).toContain('Orders');
  });

  it('ends with the way to Mail settings', async () => {
    await at('/mail/me/inbox', <FolderNav box="me" boxes={[mine]} q="" onCompose={() => undefined} />);
    const settings = byText('a', 'Mail settings', column());
    expect(settings?.getAttribute('href')).toBe('/settings?tab=mail');
  });
});

describe("somebody else's mailbox is a view of its own", () => {
  it("shows only their folders, under a switcher that names them and says read-only", async () => {
    await at('/mail/pat/inbox', <FolderNav box="pat" boxes={[mine, orders, pat]} q="" onCompose={() => undefined} />);
    const switcher = column().querySelector('[data-testid="box-switcher"]')!;
    expect(switcher.textContent).toContain('Pat Lee');
    expect(switcher.textContent).toContain('Read-only');
    // No New email, and none of the person's own folders or the shared inboxes beside Pat's.
    expect(byText('button', 'New email', column())).toBeNull();
    expect(column().querySelector('[data-testid="shared-box"]')).toBeNull();
    expect(links(column()).filter((l) => l !== 'Mail settings')).toEqual(['Inbox of Pat Lee (read-only)', 'Sent of Pat Lee (read-only)', 'Drafts of Pat Lee (read-only)', 'Archive of Pat Lee (read-only)', 'Trash of Pat Lee (read-only)']);
  });

  it('the switcher leads back to My mail and to the other mailboxes', async () => {
    await at('/mail/pat/inbox', <FolderNav box="pat" boxes={[mine, orders, pat]} q="" onCompose={() => undefined} />);
    const switcher = column().querySelector('[data-testid="box-switcher"]') as HTMLElement;
    await act(async () => {
      switcher.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' }));
    });
    const items = Array.from(document.querySelectorAll('[role="menuitem"], [role="menuitemradio"]')).map((i) => i.textContent);
    expect(items.some((t) => t?.includes('My mail'))).toBe(true);
    expect(items.some((t) => t?.includes('Orders'))).toBe(true);
    await click(Array.from(document.querySelectorAll('[role="menuitem"], [role="menuitemradio"]')).find((i) => i.textContent?.includes('My mail'))!);
    expect(where).toBe('/mail/me/inbox');
  });
});

describe('the phone folder picker', () => {
  it('names the open folder under the title, and opens the folders and mailboxes under it', async () => {
    await at('/mail/me/inbox', <PhoneFolderPicker box="me" boxes={[mine, orders]} folder="inbox" q="" />);
    const button = document.querySelector('[data-testid="phone-folders"]') as HTMLElement;
    expect(button.textContent).toContain('Inbox');
    expect(button.getAttribute('aria-expanded')).toBe('false');
    await act(async () => {
      button.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' }));
    });
    await click(button);
    const panel = document.querySelector('nav[aria-label="Mail folders"]')!;
    expect(panel).not.toBeNull();
    // The list behind it is dimmed while it is open.
    expect(document.querySelector('[data-testid="phone-folders-dim"]')).not.toBeNull();
    expect(byText('a', 'My mail', panel)?.textContent).toContain('12');
    expect(byText('a', 'Orders', panel)?.textContent).toContain('4');
    expect(links(panel)).toContain('Sent');
    await click(panel.querySelector('a[aria-label="Sent"]'));
    expect(where).toBe('/mail/me/sent');
  });
});
