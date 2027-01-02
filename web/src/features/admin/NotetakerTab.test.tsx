// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { byText, cleanup, click, render, settle } from '../feeds/testing';

const api = vi.hoisted(() => ({ get: vi.fn(), save: vi.fn() }));
vi.mock('@/shared/api/client', () => ({ notetakerApi: api }));

import { NotetakerTab } from './NotetakerTab';

// Meeting notes save the way every settings section does (ticket 08): a Save bar
// once something changed, saying what, with Discard and Save changes.

const settings = {
  enabled: false,
  onlyWhenAsked: false,
  ready: false,
  sttKeySet: false,
  sttModel: '',
  sttLanguage: 'en-IN',
  sttBaseUrl: '',
  llmProvider: 'anthropic',
  llmKeySet: false,
  llmModel: '',
  llmBaseUrl: '',
};

async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await settle();
}
const bar = () => document.querySelector('[role="region"][aria-label="Unsaved changes"]');

afterEach(cleanup);

describe('NotetakerTab', () => {
  it('shows the Save bar once a key is typed, and Save changes saves it', async () => {
    api.get.mockResolvedValue({ data: settings });
    api.save.mockResolvedValue({ data: { ...settings, sttKeySet: true } });
    await render(<NotetakerTab />);
    await settle();
    expect(bar()).toBeNull();
    await type(document.getElementById('sttKey') as HTMLInputElement, 'sk-sarvam');
    expect(bar()?.textContent).toContain('Sarvam key');
    await click(byText('button', 'Save changes', bar()!));
    await settle();
    expect(api.save).toHaveBeenCalledWith(expect.objectContaining({ sttKey: 'sk-sarvam' }));
    expect(bar()).toBeNull();
  });
});
