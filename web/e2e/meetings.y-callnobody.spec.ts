import type { Page } from '@playwright/test';
import { Api } from './support/api';
import { expect, test } from './support/fixtures';
import { ensureMember } from './support/meetings';
import { OWNER, PASSWORD, type Person } from './support/people';

// Nobody can start, or end up alone in, a call with only themselves in it
// (owner, 29 Dec 2026). Your own chat already had no call button; the same
// holds for a channel with nobody else in it, a direct message with somebody
// who has since left, and the Start a call dialog with nobody chosen. Whatever
// still asks is refused by the server, and its reason is shown as it is.
//
// Each test makes its own new people, so nothing depends on the seed or on
// another test.

const SHOTS = 'test-results/callnobody';

let serial = 0;

/** A new member of the organization, with a name nobody else has. */
async function newPerson(label: string): Promise<{ person: Person & { key: string }; id: string; api: Api }> {
  const stamp = `${Date.now() % 1_000_000}${serial++}`;
  const person = { key: `nobody-${label}-${stamp}`, name: `${label} ${stamp}`, email: `nobody-${label}-${stamp}@e2e.test`, password: PASSWORD };
  const id = await ensureMember(person);
  const api = await Api.signIn(person.email, person.password);
  return { person, id, api };
}

const callButton = (page: Page) => page.getByRole('button', { name: 'Start a call', exact: true });
const header = (page: Page, name: string) => page.locator('h2').filter({ hasText: name });

async function deactivate(id: string) {
  const owner = await Api.signIn(OWNER.email, OWNER.password);
  try {
    await owner.del(`/users/${id}`);
  } finally {
    await owner.dispose();
  }
}

test.describe('a call with nobody else in it', () => {
  test('a channel with only you in it offers no call, and the server refuses one', async ({ as }) => {
    const { person, api } = await newPerson('Solo');
    const name = `alone-${Date.now() % 1_000_000}`;
    const channel = await api.post('/channels', { name, type: 'group' });

    const { page } = await as(person);
    await page.goto(`/chat/${channel.id}`);
    await expect(header(page, name)).toBeVisible();
    await expect(page.getByText('1 member', { exact: true })).toBeVisible();
    await expect(callButton(page)).toHaveCount(0);
    // The rest of the header is as it always is.
    await expect(page.getByRole('button', { name: 'Channel details' })).toBeVisible();
    await page.screenshot({ path: `${SHOTS}/channel-of-one.png` });

    const res = await page.request.post('/api/calls', { data: { channelId: channel.id, callType: 'audio' } });
    expect(res.status()).toBe(400);
    expect((await res.json()).error).toBe('Nobody else is in this conversation to call.');
    await api.dispose();
  });

  test('a direct message with somebody who has left offers no call', async ({ as }) => {
    const { person, api } = await newPerson('Caller');
    const other = await newPerson('Leaver');
    await other.api.dispose();
    const dm = await api.post('/channels/direct', { userId: other.id });
    await deactivate(other.id);

    const { page } = await as(person);
    await page.goto(`/chat/${dm.id}`);
    await expect(header(page, other.person.name)).toBeVisible();
    await expect(callButton(page)).toHaveCount(0);
    await page.screenshot({ path: `${SHOTS}/dm-with-leaver.png` });
    await api.dispose();
  });

  test('a call that is refused anyway says why, as the server said it', async ({ as }) => {
    const { person, api } = await newPerson('Stale');
    const other = await newPerson('Goner');
    await other.api.dispose();
    const dm = await api.post('/channels/direct', { userId: other.id });

    const session = await as(person);
    const { page } = session;
    await page.goto(`/chat/${dm.id}`);
    await expect(header(page, other.person.name)).toBeVisible();
    await expect(callButton(page)).toBeVisible();

    // They leave while the conversation is open: the button is still there.
    await deactivate(other.id);
    await callButton(page).click();
    await expect(page.getByText('Nobody else is in this conversation to call.', { exact: true })).toBeVisible();
    await expect(page.getByText('Could not start that call.')).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`/chat/${dm.id}$`));
    await page.screenshot({ path: `${SHOTS}/refused-toast.png` });
    // The browser reports the refusal it was sent; that 400 is the point here.
    session.problems.splice(
      0,
      session.problems.length,
      ...session.problems.filter((p) => !/status of 400 .*\/api\/calls\)$/.test(p))
    );

    // And no call was made.
    const made = await api.get('/calls');
    expect((made.calls ?? []).length).toBe(0);
    await api.dispose();
  });

  test('the Start a call dialog waits for somebody to be chosen', async ({ as }) => {
    const { person, api } = await newPerson('Dialer');
    await api.dispose();
    const { page } = await as(person);
    await page.goto('/calls');
    await page.getByRole('button', { name: 'Call now' }).click();
    const dialog = page.getByRole('dialog', { name: 'Start a call' });
    const start = dialog.getByRole('button', { name: 'Start call' });
    await expect(start).toBeDisabled();
    await expect(start).toHaveAttribute('title', 'Choose somebody to call.');
    await page.screenshot({ path: `${SHOTS}/dialog-nobody.png` });

    const alice = dialog.getByLabel('People', { exact: true }).getByText('Alice Archer', { exact: true });
    await alice.click();
    await expect(start).toBeEnabled();
    await alice.click();
    await expect(start).toBeDisabled();

    // Asked anyway, the server says the same.
    const res = await page.request.post('/api/calls', { data: { callType: 'video', invitees: [] } });
    expect(res.status()).toBe(400);
    expect((await res.json()).error).toBe('Choose somebody to call.');
  });
});
