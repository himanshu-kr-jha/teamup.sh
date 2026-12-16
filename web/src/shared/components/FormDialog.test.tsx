// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it } from 'vitest';
import { FormDialog } from './FormDialog';
import { FormField } from './FormField';

// product-gaps-dec section 2, criterion 14: a message the server ties to a
// field shows under that field, and the banner shows only what no field on
// the form claimed.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function axiosError(status: number, data: unknown) {
  return { isAxiosError: true, message: 'failed', response: { status, data } };
}

/** Renders a New channel dialog whose submit fails with the given error. */
async function submitFailing(failure: unknown) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <FormDialog
        open
        onOpenChange={() => undefined}
        title="New channel"
        submitLabel="Create channel"
        onSubmit={() => Promise.reject(failure)}
      >
        <FormField name="name" label="Name">
          <input id="channel-name" defaultValue="design" />
        </FormField>
        <FormField name="description" label="Description">
          <input id="channel-description" defaultValue="" />
        </FormField>
      </FormDialog>
    );
  });
  const submit = [...document.querySelectorAll('button')].find((b) => b.textContent?.includes('Create channel'));
  expect(submit, 'the submit button').toBeTruthy();
  await act(async () => {
    submit!.click();
  });
  // Let the rejected promise settle and React render what follows.
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

const banner = () => document.querySelector('[role="alert"]');
const nameInput = () => document.getElementById('channel-name') as HTMLInputElement;
const describedText = (el: HTMLElement) =>
  (el.getAttribute('aria-describedby') ?? '')
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => document.getElementById(id)?.textContent ?? '')
    .join(' ');

describe('FormDialog with field errors', () => {
  it('shows a field message under its field, and no banner repeats it', async () => {
    const taken = 'There is already a channel called “design”.';
    await submitFailing(axiosError(409, { error: taken, fields: { name: taken } }));

    const input = nameInput();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(describedText(input)).toContain(taken);
    // Every message found its field, so there is no banner.
    expect(banner()?.textContent ?? '').not.toContain(taken);
    // The other field is not marked.
    expect(document.getElementById('channel-description')?.getAttribute('aria-invalid')).not.toBe('true');
  });

  it('puts a message no field claimed in the banner', async () => {
    await submitFailing(
      axiosError(400, {
        error: 'Some fields need attention.',
        fields: { name: 'Give it a name.', teamId: 'Choose a team you belong to.' },
      })
    );

    expect(describedText(nameInput())).toContain('Give it a name.');
    expect(banner()?.textContent ?? '').toContain('Choose a team you belong to.');
    expect(banner()?.textContent ?? '').not.toContain('Give it a name.');
  });

  it('keeps a server failure a form-level message and marks no field', async () => {
    await submitFailing(axiosError(500, { error: 'pq: something internal', fields: { name: 'internal' } }));

    expect(banner()?.textContent ?? '').toContain('Could not create channel.');
    expect(nameInput().getAttribute('aria-invalid')).not.toBe('true');
    expect(describedText(nameInput())).not.toContain('internal');
  });
});
