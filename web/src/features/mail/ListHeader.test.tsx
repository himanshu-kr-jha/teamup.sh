// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter } from 'react-router-dom';
import { ListHeader, searchWords } from './ListHeader';
import { cleanup, click, render } from '../feeds/testing';
import type { MailBox, MailFolder } from './readApi';

const folders = (unread = 0): MailFolder[] =>
  (['inbox', 'sent', 'drafts', 'archive', 'junk', 'trash'] as const).map((role) => ({ role, unread: role === 'inbox' ? unread : 0 }) as MailFolder);
const mine: MailBox = { id: 'me', kind: 'personal', address: 'asha@example.com', folders: folders(12) };
const orders: MailBox = { id: 'orders', kind: 'shared', name: 'Orders', address: 'orders@example.com', folders: folders(4) };
const pat: MailBox = { id: 'pat', kind: 'access', name: 'Pat Lee', address: 'pat@example.com', folders: folders(0) };

const show = (box: MailBox, folder: 'inbox' | 'sent') =>
  render(
    <MemoryRouter>
      <ListHeader box={box} boxes={[mine, orders, pat]} folder={folder} q="" />
    </MemoryRouter>
  );

const laptopTitle = () => document.querySelector('[data-testid="list-title"]');

afterEach(cleanup);

describe('the list header', () => {
  it("names the folder as the page's heading, with how many are unread", async () => {
    await show(mine, 'inbox');
    expect(laptopTitle()?.querySelector('h1')?.textContent).toBe('Inbox');
    expect(laptopTitle()?.textContent).toContain('12 unread');
  });

  it('says nothing about unread mail in a folder that has none to count', async () => {
    await show(mine, 'sent');
    expect(laptopTitle()?.querySelector('h1')?.textContent).toBe('Sent');
    expect(laptopTitle()?.textContent).not.toContain('unread');
  });

  it("says whose mail it is for a shared inbox or somebody else's mailbox", async () => {
    await show(orders, 'inbox');
    expect(laptopTitle()?.textContent).toContain('orders@example.com');
    cleanup();
    await show(pat, 'inbox');
    expect(laptopTitle()?.textContent).toContain('pat@example.com');
  });

  it('puts the folder picker in the title on a phone, with the address and unread under it', async () => {
    await show(mine, 'inbox');
    const phone = document.querySelector('[data-testid="phone-list-title"]')!;
    expect(phone.querySelector('[data-testid="phone-folders"]')?.textContent).toContain('Inbox');
    expect(phone.textContent).toContain('asha@example.com · 12 unread');
  });
});

describe('the search box', () => {
  it("says whose mail it searches when it is not the person's own", () => {
    expect(searchWords(mine)).toBe('Search mail');
    expect(searchWords(pat)).toBe("Search Pat's mail");
    expect(searchWords(orders)).toBe('Search Orders');
  });
});

describe('Mark all read (MailMain board)', () => {
  it('marks every listed conversation read, and is not offered without a way to', async () => {
    const onMarkAllRead = vi.fn();
    await render(
      <MemoryRouter>
        <ListHeader box={mine} boxes={[mine]} folder="inbox" q="" onMarkAllRead={onMarkAllRead} />
      </MemoryRouter>
    );
    const button = laptopTitle()!.querySelector('button[aria-label="Mark all read"]') as HTMLButtonElement;
    await click(button);
    expect(onMarkAllRead).toHaveBeenCalled();
    cleanup();
    await show(mine, 'inbox');
    expect(laptopTitle()!.querySelector('button[aria-label="Mark all read"]')).toBeNull();
  });
});
