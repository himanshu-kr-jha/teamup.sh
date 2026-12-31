import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import type { PersonKey } from './support/people';
import { layoutProblems } from './support/layout';
import { expect, openTasks, test } from './support/fixtures';
import { apiAs } from './support/meetings';

/**
 * Every dashboard tab, per role, at desktop and phone width, light and dark.
 * Runs after dashboard.spec.ts (file order), so History has a saved scrum.
 * Each shot also has to pass the cheap layout checks below; the images are for
 * the human who reads them.
 */
const OUT = process.env.E2E_SHOTS_DIR ?? path.resolve('e2e-shots');
mkdirSync(OUT, { recursive: true });

const TABS: Record<'self' | 'manager', [string, string][]> = {
  self: [
    ['overview', 'Overview'],
    ['board', 'Board'],
  ],
  manager: [
    ['overview', 'Overview'],
    ['person', 'By person'],
    ['scrum', 'Scrum'],
    ['history', 'History'],
    ['contribution', 'Contribution'],
    ['board', 'Board'],
  ],
};

const ROLES: { who: PersonKey; label: string; tabs: [string, string][] }[] = [
  { who: 'alice', label: 'employee-alice', tabs: TABS.self },
  { who: 'mia', label: 'manager-mia', tabs: TABS.manager },
  { who: 'owner', label: 'owner', tabs: TABS.manager },
];
const VIEWPORTS = [
  { name: '1280', width: 1280, height: 800 },
  { name: '375', width: 375, height: 812 },
] as const;
const THEMES = ['light', 'dark'] as const;

/** The session saved this theme, and the app restores it on every load. */
async function settleTheme(page: Page, theme: 'light' | 'dark') {
  await expect(page.locator('html')).toHaveClass(theme === 'dark' ? /dark/ : /^(?!.*\bdark\b)/);
  // Colours can still be fading when a page has just been drawn; a shot taken then is a blend.
  await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))));
}

for (const role of ROLES) {
  for (const viewport of VIEWPORTS) {
    for (const theme of THEMES) {
      test(`${role.label} at ${viewport.name} wide, ${theme}`, async ({ as }, info) => {
        const { page } = await as(role.who, { width: viewport.width, height: viewport.height, theme });
        const found: string[] = [];
        const notes: string[] = [];
        for (const [id, label] of role.tabs) {
          await openTasks(page, `?tab=${id}`);
          await settleTheme(page, theme);
          // The board has its own row of views; a report its row of tabs, unless it is the only one.
          if (id === 'board') await expect(page.getByRole('tablist', { name: 'Views' })).toBeVisible();
          else if (role.tabs.filter(([t]) => t !== 'board').length > 1) await expect(page.getByRole('tab', { name: label })).toHaveAttribute('aria-selected', 'true');
          else await expect(page.getByRole('heading', { name: 'Reports' })).toBeVisible();
          // The view has finished loading when its spinner is gone. Not every
          // status: the board keeps one for what a screen reader hears while dragging.
          await expect(page.getByTestId('view-loading')).toHaveCount(0);
          await page.screenshot({ path: path.join(OUT, `${role.label}__${id}__${viewport.name}__${theme}.png`) });
          const layout = await layoutProblems(page, { phone: viewport.width < 768 });
          found.push(...layout.problems.map((p) => `${id}: ${p}`));
          notes.push(...layout.notes.map((p) => `${id}: ${p}`));
        }
        writeFileSync(
          path.join(OUT, `layout__${role.label}__${viewport.name}__${theme}.txt`),
          `PROBLEMS\n${found.join('\n') || 'none'}\nNOTES (clipped text)\n${notes.join('\n') || 'none'}\n`
        );
        await info.attach('layout problems', { body: found.join('\n') || 'none', contentType: 'text/plain' });
        expect(found, 'layout problems').toEqual([]);
      });
    }
  }
}

// The saved scrum these shots open is Mia's own, made here when there is none,
// so the file does not lean on another spec having saved one first. In CI the
// specs are split across machines, each with its own database.
async function aSavedScrum() {
  const mia = await apiAs('mia');
  const { scrums } = (await mia.get('/scrums')) as { scrums: unknown[] };
  if (scrums.length === 0) await mia.post('/scrums', { notes: 'Weekly stand-up' });
  await mia.dispose();
}

for (const viewport of VIEWPORTS) {
  for (const theme of THEMES) {
    test(`manager dialogs and saved scrum at ${viewport.name} wide, ${theme}`, async ({ as }) => {
      await aSavedScrum();
      const { page } = await as('mia', { width: viewport.width, height: viewport.height, theme });
      const shot = (name: string) => page.screenshot({ path: path.join(OUT, `manager-mia__${name}__${viewport.name}__${theme}.png`) });

      await openTasks(page, '?tab=scrum');
      await settleTheme(page, theme);
      await page.getByRole('button', { name: 'Complete scrum' }).first().click();
      await expect(page.getByRole('dialog')).toBeVisible();
      await shot('complete-scrum-dialog');
      await page.keyboard.press('Escape');

      await openTasks(page, '?tab=history');
      await settleTheme(page, theme);
      await page.getByRole('link', { name: /held by/ }).first().click();
      await expect(page.getByText('Saved, read-only')).toBeVisible();
      await shot('saved-scrum');

      await openTasks(page, '?tab=contribution');
      await settleTheme(page, theme);
      await page.getByRole('button', { name: 'Alice Archer' }).click();
      await expect(page.getByRole('dialog')).toBeVisible();
      await expect(page.getByTestId('view-loading')).toHaveCount(0);
      await shot('contribution-detail');
    });
  }
}
