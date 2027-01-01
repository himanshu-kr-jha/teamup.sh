// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { byText, cleanup, click, render, settle } from '../feeds/testing';

const api = vi.hoisted(() => ({
  get: vi.fn(),
  update: vi.fn(),
  saveBranding: vi.fn(),
}));

vi.mock('@/shared/api/client', () => ({ orgApi: api }));
// One object, as the query cache keeps it: a new one on every render would read as new branding.
const branding = vi.hoisted(() => ({ color: '', logoUrl: '', name: 'Acme' }));
vi.mock('@/features/branding/useBranding', () => ({
  BRANDING_QUERY_KEY: ['branding'],
  useBranding: () => branding,
}));
// The call pictures save on their own, as soon as one is added; they are not part of this.
vi.mock('./CallPicturesCard', () => ({ CallPicturesCard: () => null }));
vi.mock('./CallBackgroundsCard', () => ({ CallBackgroundsCard: () => null }));

import { AppearanceTab } from './AppearanceTab';

async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await settle();
}

const nameInput = () => document.getElementById('organizationName') as HTMLInputElement;
const bars = () => document.querySelectorAll('[role="region"][aria-label="Unsaved changes"]');
const bar = () => bars()[0] ?? null;
const buttonsNamed = (name: string) =>
  Array.from(document.querySelectorAll('button')).filter((b) => b.textContent?.trim() === name);

beforeEach(() => {
  api.get.mockResolvedValue({ data: { name: 'Acme', subdomain: 'acme' } });
  api.update.mockResolvedValue({ data: {} });
  api.saveBranding.mockResolvedValue({ data: { color: '#4f46e5', logoUrl: '', name: 'Acme' } });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('Appearance and logo', () => {
  it('has one way to save: the name has no Save button of its own, and a new name brings up the Save bar', async () => {
    await render(<AppearanceTab />);
    expect(nameInput().value).toBe('Acme');
    expect(buttonsNamed('Save')).toHaveLength(0);
    expect(bar()).toBeNull();

    await type(nameInput(), 'Acme Works');
    expect(bars()).toHaveLength(1);
    expect(bar()!.textContent).toContain('Changes to Name are not saved yet.');

    await click(byText('button', 'Save changes', bar()!));
    expect(api.update).toHaveBeenCalledWith({ name: 'Acme Works' });
    expect(api.saveBranding).not.toHaveBeenCalled();
  });

  it('saves the name and the colour together from the one bar', async () => {
    await render(<AppearanceTab />);
    await type(nameInput(), 'Acme Works');
    await click(document.querySelector('[role="radio"][aria-label="Indigo"]'));
    expect(bars()).toHaveLength(1);
    expect(bar()!.textContent).toContain('Changes to Name and Colour are not saved yet.');

    await click(byText('button', 'Save changes', bar()!));
    expect(api.update).toHaveBeenCalledWith({ name: 'Acme Works' });
    expect(api.saveBranding).toHaveBeenCalledWith({ color: '#4f46e5' });
  });

  it('holds Save back, saying why, while the name is empty, and Discard puts the name back', async () => {
    await render(<AppearanceTab />);
    await type(nameInput(), '   ');
    const save = byText('button', 'Save changes', bar()!) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    expect(bar()!.textContent).toContain('Give the organization a name.');

    await click(byText('button', 'Discard', bar()!));
    expect(nameInput().value).toBe('Acme');
    expect(bar()).toBeNull();
  });
});
