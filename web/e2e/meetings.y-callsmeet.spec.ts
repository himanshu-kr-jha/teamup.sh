import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, at, createCall, idOf, iso, joinCall, openOnCalendar } from './support/meetings';
import type { PersonKey } from './support/people';

// The call and meeting features the revamp's boards draw (2 January 2027):
// Mute everyone for the host, reactions over a tile, the Notes tab in a call,
// and Yes / Maybe / No with "going" counts on a meeting.

const tile = (page: Page, who: PersonKey) => page.locator(`[data-testid="participant-tile"][data-person="${idOf(who)}"]`).first();

async function openPeople(page: Page) {
  const panel = page.getByTestId('people-panel');
  if (!(await panel.isVisible())) await page.getByTestId('people-button').click();
  await expect(panel).toBeVisible();
  return panel;
}

test.describe('in a call', () => {
  test('the host mutes everyone, who may speak again, and a reaction floats over its sender', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Room controls ${Date.now()}`, [idOf('alice')]);
    const olivia = await as('owner');
    await joinCall(olivia.page, call.id);
    const alice = await as('alice');
    await joinCall(alice.page, call.id);
    await expect(tile(olivia.page, 'alice')).toBeVisible({ timeout: 20_000 });

    // Alice speaks.
    await alice.page.getByRole('button', { name: 'Turn your microphone on' }).click();
    await expect(tile(olivia.page, 'alice').getByLabel('Microphone off')).toHaveCount(0, { timeout: 20_000 });

    // Only the host is offered Mute everyone, and the server refuses anybody else.
    await expect((await openPeople(alice.page)).getByTestId('mute-everyone')).toHaveCount(0);
    const aliceApi = await apiAs('alice');
    expect(await aliceApi.status('post', `/calls/${call.id}/mute-everyone`)).toBe(403);

    const panel = await openPeople(olivia.page);
    await panel.getByTestId('mute-everyone').click();
    await expect(olivia.page.getByText('Muted 1 person. They can turn their mic back on.', { exact: true })).toBeVisible();
    // Alice is told who did it, and her microphone is off.
    await expect(alice.page.getByText('Olivia Owner muted everyone. Turn your mic back on when you want to speak.', { exact: true })).toBeVisible({
      timeout: 15_000,
    });
    await expect(tile(olivia.page, 'alice').getByLabel('Microphone off')).toBeVisible({ timeout: 15_000 });
    await olivia.page.screenshot({ path: 'test-results/callsmeet-mute-everyone.png' });

    // Nothing is locked: she turns it back on herself.
    await alice.page.getByRole('button', { name: 'Turn your microphone on' }).click();
    await expect(tile(olivia.page, 'alice').getByLabel('Microphone off')).toHaveCount(0, { timeout: 20_000 });

    // A reaction from Alice rises over her tile on Olivia's screen, and on her own.
    await alice.page.getByTestId('reaction-button').click();
    await alice.page.getByRole('button', { name: 'React 🎉' }).click();
    await expect(tile(olivia.page, 'alice').getByTestId('floating-reaction')).toHaveText('🎉', { timeout: 10_000 });
    await expect(tile(alice.page, 'alice').getByTestId('floating-reaction')).toHaveText('🎉');
    await olivia.page.screenshot({ path: 'test-results/callsmeet-reaction.png' });
    // And is gone a few seconds later.
    await expect(tile(olivia.page, 'alice').getByTestId('floating-reaction')).toHaveCount(0, { timeout: 10_000 });

    // The Notes tab says where the notes stand: no note-taker is set up here.
    await olivia.page.getByTestId('notes-tab').click();
    await expect(olivia.page.getByTestId('live-notes-state')).toHaveText(/not taking notes in this call|saved so far|Nothing written down yet/);
    await olivia.page.screenshot({ path: 'test-results/callsmeet-notes-tab.png' });

    await owner.dispose();
    await aliceApi.dispose();
  });
});

test.describe('answering a meeting', () => {
  test('an invitee answers, the counts follow, and the organizer hears of a No', async ({ as }) => {
    test.setTimeout(120_000);
    const owner = await apiAs('owner');
    const title = `Answer me ${Date.now()}`;
    const day = at(1, 0);
    const created = await owner.post('/meetings', { title, startsAt: iso(at(1, 14)), endsAt: iso(at(1, 15)), inviteeIds: [idOf('alice')] });
    const meetingId: string = created.meeting.id;

    const alice = await as('alice');
    await openOnCalendar(alice.page, title, day);
    const box = alice.page.getByTestId('event-box');
    await expect(box).toBeVisible();
    // The organizer is going until they say otherwise.
    await expect(box.getByTestId('event-going')).toHaveText('· 1 going');
    const answers = box.getByTestId('meeting-answer');
    await answers.getByRole('button', { name: 'No' }).click();
    await expect(answers.getByRole('button', { name: 'No' })).toHaveAttribute('aria-pressed', 'true');
    await answers.getByRole('button', { name: 'Maybe' }).click();
    await expect(box.getByTestId('event-going')).toHaveText('· 1 going, 1 maybe');
    await expect(answers.getByRole('button', { name: 'No' })).toBeEnabled();
    await alice.page.screenshot({ path: 'test-results/callsmeet-rsvp.png' });
    // The meeting on the grid says so too, once the box is closed.
    await alice.page.keyboard.press('Escape');
    await expect(alice.page.getByRole('main').getByRole('button', { name: new RegExp(`^${title}`) }).first()).toContainText('1 going, 1 maybe');

    // The organizer's Activity has both answers that were not Yes.
    await expect
      .poll(async () => {
        const res = await owner.get<{ notifications?: { type: string; title: string }[] }>('/notifications');
        return (res.notifications ?? []).filter((n) => n.type === 'meeting.rsvp' && n.title.includes(title)).map((n) => n.title);
      })
      .toEqual(expect.arrayContaining([expect.stringContaining("can't come to"), expect.stringContaining('might come to')]));

    // The organizer sees the same counts, and has no answer buttons of their own.
    const olivia = await as('owner');
    await openOnCalendar(olivia.page, title, day);
    const own = olivia.page.getByTestId('event-box');
    await expect(own.getByTestId('event-going')).toHaveText('· 1 going, 1 maybe');
    await expect(own.getByTestId('meeting-answer')).toHaveCount(0);

    // Somebody not invited cannot answer.
    const sam = await apiAs('sam');
    expect(await sam.status('put', `/meetings/${meetingId}/rsvp`, { answer: 'yes' })).toBe(404);
    await sam.dispose();
    await owner.dispose();
  });
});
