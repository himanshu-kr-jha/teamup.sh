// @vitest-environment happy-dom
import { act, type ComponentType } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it } from 'vitest';
import * as AdminPageModule from './AdminPage';

// Backend hardening, December 2026, section 8, criterion 7: an import can now
// stop at its time budget (rows "not_attempted") and recover accounts whose
// passwords were lost with a response ("reissued", with a new password). The
// results show both, with their messages and passwords.
//
// The results dialog is exported from AdminPage.tsx as ImportResultDialog for
// this test; it is looked up by name so the file compiles before it is.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Outcome = {
  row: number;
  name: string;
  email: string;
  status: string;
  message?: string;
  temporaryPassword?: string;
  emailed?: boolean;
};
type DialogProps = { outcomes: Outcome[] | null; mailProblem?: string; onClose: () => void };

let root: Root | null = null;

afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
  document.body.innerHTML = '';
});

const outcomes: Outcome[] = [
  { row: 2, name: 'Ada', email: 'ada@example.test', status: 'created', temporaryPassword: 'created-pass-1' },
  {
    row: 3, name: 'Bo', email: 'bo@example.test', status: 'reissued',
    message: 'a new temporary password; the earlier one no longer works', temporaryPassword: 'reissued-pass-2',
  },
  {
    row: 4, name: 'Cy', email: 'cy@example.test', status: 'not_attempted',
    message: 'time ran out; import the file again to add the rest',
  },
  { row: 5, name: 'Di', email: 'di@example.test', status: 'duplicate', message: 'already a member' },
];

describe('the import results', () => {
  it('shows reissued and not-attempted rows with their messages and passwords', async () => {
    const Dialog = (AdminPageModule as Record<string, unknown>).ImportResultDialog as ComponentType<DialogProps> | undefined;
    expect(Dialog, 'AdminPage.tsx exports ImportResultDialog').toBeTypeOf('function');
    if (!Dialog) return;

    const el = document.createElement('div');
    document.body.appendChild(el);
    root = createRoot(el);
    await act(async () =>
      root!.render(
        <MemoryRouter>
          <Dialog outcomes={outcomes} onClose={() => {}} />
        </MemoryRouter>,
      ),
    );
    const text = document.body.textContent ?? '';

    expect(text).toContain('reissued-pass-2');
    expect(text).toContain('a new temporary password; the earlier one no longer works');
    expect(text).toContain('time ran out; import the file again to add the rest');
    expect(text).toContain('created-pass-1');
  });
});
