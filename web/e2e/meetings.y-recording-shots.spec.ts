import { expect, test } from './support/fixtures';
import { apiAs, createCall, idOf, joinCall, leaveCall, sql } from './support/meetings';

// QA screenshots of every screen call recording changes, at desktop and 375px, light and dark.
// Not a regression test: it only runs with QA_SHOTS=1 and writes to .scratch/call-recording-live/screens.
test.skip(!process.env.QA_SHOTS, 'screenshots for QA only');

const OUT = '../.scratch/call-recording-live/screens';
const sizes = { desktop: { width: 1280, height: 800 }, phone: { width: 375, height: 812 } } as const;

function seed(callId: string, startedBy: string, status: string, error: string | null = null) {
  const ended = status === 'ready' || status === 'failed' ? "now() - interval '1 minute'" : 'NULL';
  sql(`INSERT INTO call_recordings (org_id, call_id, egress_id, object_key, status, started_by, started_at, ended_at, duration_ms, size_bytes, error, expires_at)
    SELECT c.org_id, c.id, NULL, 'org-' || c.org_id || '/recordings/' || c.id || '/seed-' || gen_random_uuid() || '.mp4', '${status}', '${startedBy}',
      now() - interval '10 minutes', ${ended}, ${status === 'ready' ? 3725000 : 'NULL'}, ${status === 'ready' ? 523456789 : 'NULL'},
      ${error ? `'${error}'` : 'NULL'}, ${status === 'ready' ? "now() + interval '90 days'" : 'NULL'} FROM calls c WHERE c.id = '${callId}'`);
}

for (const [size, dims] of Object.entries(sizes)) {
  for (const theme of ['light', 'dark'] as const) {
    test(`recording screens: ${size} ${theme}`, async ({ as }) => {
      test.setTimeout(240_000);
      const tag = `${size}-${theme}`;
      const shot = async (page: import('@playwright/test').Page, name: string) => {
        await page.waitForTimeout(800); // let a dialog finish opening or closing
        await page.screenshot({ path: `${OUT}/${name}-${tag}.png` });
      };
      const owner = await apiAs('owner');
      await owner.put('/recording-settings', { enabled: true, retentionDays: 90 });

      // Organization settings.
      const olivia = await as('owner', { ...dims, theme });
      await olivia.page.goto('/organization?tab=calls');
      await expect(olivia.page.getByRole('region', { name: 'Call recording' })).toBeVisible();
      await shot(olivia.page, 'settings');

      // Start recording confirmation, and the button states.
      const idle = await createCall(owner, `Idle call ${tag}`, [idOf('mia')]);
      sql(`UPDATE calls SET started_at = now() - interval '5 minutes' WHERE id = '${idle.id}'`);
      const mia0 = await as('mia', { ...dims, theme });
      await joinCall(mia0.page, idle.id);
      await mia0.page.getByRole('button', { name: 'Start recording' }).click();
      await expect(mia0.page.getByRole('dialog', { name: 'Start recording?' })).toBeVisible();
      await shot(mia0.page, 'confirm');
      await mia0.page.getByRole('button', { name: 'Cancel' }).click();
      await shot(mia0.page, 'call-idle');
      if (size === 'desktop') {
        await mia0.page.getByRole('button', { name: 'Minimise the call' }).click();
        await expect(mia0.page.getByTestId('call-window')).toBeVisible();
        await shot(mia0.page, 'corner-idle');
        await mia0.page.getByRole('button', { name: 'Expand the call' }).click();
      }
      await leaveCall(mia0.page);

      // A recorded call: pre-join, prompt, notice, log, delete, corner window.
      const call = await createCall(owner, `Recorded call ${tag}`, [idOf('mia')]);
      sql(`UPDATE calls SET started_at = now() - interval '5 minutes' WHERE id = '${call.id}'`);
      seed(call.id, idOf('mia'), 'ready');
      seed(call.id, idOf('mia'), 'finalising');
      seed(call.id, idOf('mia'), 'failed', 'The recorder lost this recording.');
      seed(call.id, idOf('mia'), 'recording');
      const mia = await as('mia', { ...dims, theme });
      await mia.page.goto(`/calls/${call.id}`);
      await expect(mia.page.getByText('By joining you agree to be recorded.')).toBeVisible({ timeout: 30_000 });
      await shot(mia.page, 'prejoin');
      await mia.page.getByRole('button', { name: /^Join( now)?$/ }).click();
      const prompt = mia.page.getByRole('dialog', { name: 'This call is now being recorded' });
      await expect(prompt).toBeVisible({ timeout: 30_000 });
      await shot(mia.page, 'prompt');
      await prompt.getByRole('button', { name: 'OK' }).click();
      await shot(mia.page, 'in-call');
      await mia.page.getByRole('button', { name: 'Show the call log' }).click();
      await expect(mia.page.getByTestId('call-recordings')).toBeVisible();
      await shot(mia.page, 'log');
      const log = mia.page.getByRole('dialog', { name: 'Call log' });
      await log.getByRole('button', { name: 'Delete' }).first().click();
      await expect(mia.page.getByRole('alertdialog', { name: 'Delete this recording?' })).toBeVisible();
      await shot(mia.page, 'delete');
      await mia.page.getByRole('alertdialog', { name: 'Delete this recording?' }).getByRole('button', { name: 'Cancel' }).click();
      await expect(log.getByRole('button', { name: 'Delete' }).first()).toBeVisible();
      await mia.page.keyboard.press('Escape');
      await expect(log).toBeHidden();
      if (size === 'desktop') {
        await mia.page.getByRole('button', { name: 'Minimise the call' }).click();
        await expect(mia.page.getByTestId('call-window')).toBeVisible();
        await shot(mia.page, 'corner');
      }
      await mia.page.goto('/calls');
      await shot(mia.page, 'history');

      // A guest on the meeting's link.
      const link = await owner.put(`/calls/${call.id}/guest-link`, { enabled: true });
      const guest = await as('sam', { signedOut: true, ...dims, theme });
      await guest.page.goto(link.directPath as string);
      await guest.page.getByLabel('Your name').fill('Pat Partner');
      await expect(guest.page.getByText('By joining you agree that this meeting is recorded.')).toBeVisible({ timeout: 30_000 });
      await shot(guest.page, 'guest');

      // Off for the organization: what a member sees, and a guest on the link.
      sql(`UPDATE call_recordings SET status = 'failed', error = 'qa', ended_at = now() WHERE status IN ('starting','recording')`);
      await owner.put('/recording-settings', { enabled: false, retentionDays: 90 });
      await owner.dispose();
    });
  }
}
