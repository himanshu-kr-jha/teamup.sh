import { expect, test } from './support/fixtures';
import { apiAs, at, ensureMember, idOf } from './support/meetings';
import { PASSWORD } from './support/people';

// Screenshots of Meetings for comparing with the design boards (rv2). Not a check.
const DIR = process.env.RV2_SHOTS ?? '/private/tmp/claude-501/s/658983616863/scratchpad/rv2/shots/meetings';
const MIA = { key: 'rv2mia', name: 'Mia Kapoor', email: 'rv2mia@e2e.test', password: PASSWORD };
const VIEWS = [
  { tag: '1280-light', theme: 'light' as const, width: 1280, height: 800 },
  { tag: '1280-dark', theme: 'dark' as const, width: 1280, height: 800 },
  { tag: '768-light', theme: 'light' as const, width: 768, height: 1024 },
  { tag: '360-light', theme: 'light' as const, width: 360, height: 800, phone: 'android' as const },
  { tag: '360-dark', theme: 'dark' as const, width: 360, height: 800, phone: 'android' as const },
];

test.beforeAll(async () => {
  await ensureMember(MIA);
  const mia = await apiAs(MIA);
  try {
    const cal: any = await mia.get(`/calendar?from=${at(-1, 0).toISOString()}&to=${at(3, 0).toISOString()}`);
    // Each thing once, whatever an earlier run left behind.
    const has = (title: string, day: number) =>
      (cal.items ?? []).some((i: any) => i.title === title && new Date(i.startsAt).getDate() === at(day, 12).getDate());
    const meet = async (title: string, day: number, h: number, m: number, len: number, invitees: string[] = []) =>
      has(title, day) ||
      mia.post('/meetings', { title, startsAt: at(day, h, m).toISOString(), endsAt: new Date(at(day, h, m).getTime() + len * 60_000).toISOString(), inviteeIds: invitees });
    await meet('Daily scrum', 0, 10, 0, 30, [idOf('alice')]);
    await meet('Release 2.14 check', 0, 11, 0, 60, [idOf('alice'), idOf('pat')]);
    await meet('Design review', 1, 14, 0, 60, [idOf('pat')]);
    await meet('Daily scrum', 1, 10, 0, 30, [idOf('alice')]);
    if (!has('Focus: release notes', 0)) await mia.post('/calendar/blocks', { kind: 'focus', title: 'Focus: release notes', startsAt: at(0, 13).toISOString(), endsAt: at(0, 14, 30).toISOString() });
    await seedLive(mia);
  } finally {
    await mia.dispose();
  }
});

/** A meeting on now, for Join on its block, and a holiday tomorrow for the phone's hint. */
async function seedLive(mia: Awaited<ReturnType<typeof apiAs>>) {
  const now = Date.now();
  const cal: any = await mia.get(`/calendar?from=${new Date(now - 3_600_000).toISOString()}&to=${new Date(now + 3_600_000).toISOString()}`);
  if (!(cal.items ?? []).some((i: any) => i.title === 'Platform sync')) {
    await mia.post('/meetings', { title: 'Platform sync', startsAt: new Date(now - 20 * 60_000).toISOString(), endsAt: new Date(now + 40 * 60_000).toISOString(), inviteeIds: [idOf('alice')] });
  }
  const owner = await apiAs('owner');
  const tomorrow = at(1, 12).toISOString().slice(0, 10);
  await owner.post('/holidays', { date: tomorrow, name: 'Founders' }).catch(() => undefined);
  await owner.dispose();
}

for (const v of VIEWS) {
  test(`meetings shots ${v.tag}`, async ({ as }) => {
    const s = await as(MIA, { theme: v.theme, width: v.width, height: v.height, phone: v.phone });
    const page = s.page;
    await page.goto('/meetings');
    await expect(page.getByRole('main').getByRole('button', { name: /Release 2.14 check/ }).first()).toBeVisible();
    await page.waitForTimeout(600);
    await page.screenshot({ path: `${DIR}/app-${v.tag}-calendar.png` });
    await page.getByRole('main').getByRole('button', { name: /Release 2.14 check/ }).first().click();
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${DIR}/app-${v.tag}-event.png` });
    await page.keyboard.press('Escape');
    if (v.phone) {
      await page.goto('/meetings/today');
      await page.waitForTimeout(1200);
      await page.screenshot({ path: `${DIR}/app-${v.tag}-today.png` });
    }
    await page.goto('/meetings/calls');
    await page.waitForTimeout(1200);
    await page.screenshot({ path: `${DIR}/app-${v.tag}-calls.png` });
    await page.goto('/meetings/notes');
    await page.waitForTimeout(1200);
    await page.screenshot({ path: `${DIR}/app-${v.tag}-notes.png` });
  });
}

test('the event box of the meeting on now has Join now in sight, above the guests', async ({ as }) => {
  const s = await as(MIA, { width: 1280, height: 800 });
  await s.page.goto('/meetings');
  await s.page.getByRole('main').getByRole('button', { name: /^Platform sync/ }).first().click();
  const box = s.page.getByTestId('event-box');
  const join = box.getByRole('button', { name: 'Join now' });
  await expect(join).toBeInViewport();
  const guests = box.getByText('Guests', { exact: true });
  if (await guests.count()) expect((await join.boundingBox())!.y).toBeLessThan((await guests.first().boundingBox())!.y);
  await s.page.screenshot({ path: `${DIR}/app-1280-light-event-live.png` });
});
