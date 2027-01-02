import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';

// The "New messages" line goes above the oldest message that was unread when
// the conversation was opened, the first time and when coming back to it.

test('coming back to a conversation shows New messages above what came while you were away', async ({ as }) => {
  const olivia = await as('owner');
  const owner = await apiAs('owner');
  const alice = await apiAs('alice');
  const tag = Date.now();
  const make = async (name: string) => {
    const id = (await owner.post('/channels', { type: 'group', name })).id as string;
    await owner.post(`/channels/${id}/members`, { userId: idOf('alice') });
    return id;
  };
  const a = await make(`newline-a-${tag}`);
  const b = await make(`newline-b-${tag}`);
  await owner.post(`/channels/${a}/messages`, { content: `before ${tag}`, tempId: `n1-${tag}` });

  const page = olivia.page;
  await page.goto(`/chat/${a}`);
  await expect(page.getByText(`before ${tag}`)).toBeVisible();
  await expect(page.getByTestId('new-messages')).toHaveCount(0);

  // Away in another conversation while Alice writes here.
  await page.locator(`[data-conversation="${b}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/chat/${b}$`));
  await alice.post(`/channels/${a}/messages`, { content: `while away ${tag}`, tempId: `n2-${tag}` });
  await expect(page.locator(`[data-conversation="${a}"]`)).toContainText('1');

  await page.locator(`[data-conversation="${a}"]`).click();
  const away = page.locator('[data-message-id]', { hasText: `while away ${tag}` });
  await expect(away).toBeVisible();
  const line = page.getByTestId('new-messages');
  await expect(line).toBeVisible();
  // Right above Alice's message, below the one that had been read.
  const lineBox = (await line.boundingBox())!;
  const awayBox = (await away.boundingBox())!;
  const beforeBox = (await page.locator('[data-message-id]', { hasText: `before ${tag}` }).boundingBox())!;
  expect(lineBox.y).toBeGreaterThan(beforeBox.y);
  expect(lineBox.y).toBeLessThan(awayBox.y);
  await Promise.all([owner.dispose(), alice.dispose()]);
});
