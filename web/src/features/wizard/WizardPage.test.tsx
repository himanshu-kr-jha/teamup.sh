// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import type { InternalAxiosRequestConfig } from 'axios';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { api } from '@/shared/api/client';
import { WizardPage } from './WizardPage';

// Backend hardening, December 2026, section 6, criterion 3: sign-in through an
// identity provider was removed, so setup no longer has an authentication step.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
const realAdapter = api.defaults.adapter;

beforeEach(() => {
  sessionStorage.clear();
  // Setup is not complete, so the wizard stays on screen.
  api.defaults.adapter = async (config: InternalAxiosRequestConfig) => ({
    status: 200, statusText: 'OK', data: { complete: false }, headers: {}, config,
  });
});

afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
  document.body.innerHTML = '';
  api.defaults.adapter = realAdapter;
});

async function renderStep(step: number) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () =>
    root!.render(
      <MemoryRouter initialEntries={[`/wizard/step/${step}`]}>
        <Routes>
          <Route path="/wizard/step/:step" element={<WizardPage />} />
        </Routes>
      </MemoryRouter>,
    ),
  );
  return el;
}

describe('the setup wizard', () => {
  it('lists four steps on its welcome screen, none of them authentication', async () => {
    const el = await renderStep(1);
    const items = [...el.querySelectorAll('ul li')].map((li) => li.textContent?.trim() ?? '');
    expect(items).toHaveLength(4);
    expect(el.textContent).not.toContain('Set up authentication (OIDC)');
  });

  it('has no Authentication step in its progress', async () => {
    const el = await renderStep(2);
    expect(el.textContent).not.toContain('Authentication');
  });

  it.each([1, 2, 3, 4, 5, 6])('never mentions OIDC on step %i', async (step) => {
    const el = await renderStep(step);
    expect(el.textContent ?? '').not.toMatch(/OIDC/);
  });
});
