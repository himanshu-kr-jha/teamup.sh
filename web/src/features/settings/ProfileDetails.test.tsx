// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { byText, cleanup, click, render, settle } from '../feeds/testing';
import { ProfileDetails } from './ProfileDetails';

async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await settle();
}

const nameInput = () => document.getElementById('profileName') as HTMLInputElement;
const roleInput = () => document.getElementById('profileJobTitle') as HTMLInputElement;
const bar = () => document.querySelector('[role="region"][aria-label="Unsaved changes"]');

afterEach(cleanup);

describe('ProfileDetails', () => {
  it('shows what is saved, and no Save bar while nothing changed', async () => {
    await render(<ProfileDetails saved={{ name: 'Ada', jobTitle: 'Engineer' }} onSave={vi.fn()} />);
    expect(nameInput().value).toBe('Ada');
    expect(roleInput().value).toBe('Engineer');
    expect(bar()).toBeNull();
  });

  it('brings up the Save bar naming what changed, and Discard puts it back', async () => {
    await render(<ProfileDetails saved={{ name: 'Ada', jobTitle: '' }} onSave={vi.fn()} />);
    await type(nameInput(), 'Ada Lovelace');
    expect(bar()!.textContent).toContain('Changes to Display name are not saved yet.');
    await type(roleInput(), 'Mathematician');
    expect(bar()!.textContent).toContain('Display name and Company role');
    await click(byText('button', 'Discard', bar()!));
    expect(nameInput().value).toBe('Ada');
    expect(roleInput().value).toBe('');
    expect(bar()).toBeNull();
  });

  it('saves the trimmed values with Save changes', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    await render(<ProfileDetails saved={{ name: 'Ada', jobTitle: '' }} onSave={onSave} />);
    await type(nameInput(), '  Ada Lovelace ');
    await click(byText('button', 'Save changes', bar()!));
    expect(onSave).toHaveBeenCalledWith({ name: 'Ada Lovelace', jobTitle: '' });
  });

  it('holds Save back with the reason while the name is empty', async () => {
    await render(<ProfileDetails saved={{ name: 'Ada', jobTitle: '' }} onSave={vi.fn()} />);
    await type(nameInput(), '   ');
    const save = byText('button', 'Save changes', bar()!) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    expect(bar()!.textContent).toContain('Your display name cannot be empty.');
  });

  it('takes up the saved values when they arrive late, as on a hard refresh', async () => {
    const onSave = vi.fn();
    const host = await render(<ProfileDetails saved={{ name: '', jobTitle: '' }} onSave={onSave} />);
    expect(host).toBeTruthy();
    cleanup();
    await render(<ProfileDetails saved={{ name: 'Ada', jobTitle: 'Engineer' }} onSave={onSave} />);
    expect(nameInput().value).toBe('Ada');
    expect(bar()).toBeNull();
  });
});
