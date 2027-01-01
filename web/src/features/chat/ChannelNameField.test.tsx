// @vitest-environment happy-dom
import { act, useState } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it } from 'vitest';
import { ChannelNameField } from './ChannelNameField';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function Box() {
  const [name, setName] = useState('');
  return <ChannelNameField value={name} onChange={setName} outcome="Will be created as" />;
}

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<Box />));
  return document.getElementById('channelName') as HTMLInputElement;
}

/** Puts text in the box as a browser does when somebody types or pastes it. */
async function type(input: HTMLInputElement, text: string, caret = text.length) {
  const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
  await act(async () => {
    setValue.call(input, text);
    input.setSelectionRange(caret, caret);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

const text = () => host!.textContent ?? '';

describe('the channel name box', () => {
  it('converts what is typed and says what the channel will be called', async () => {
    const input = await render();
    await type(input, 'Team Design');
    expect(input.value).toBe('team-design');
    expect(text()).toContain('Will be created as #team-design');
  });

  it('says nothing more when what is typed is a name already', async () => {
    const input = await render();
    await type(input, 'team-design');
    expect(input.value).toBe('team-design');
    expect(text()).not.toContain('Will be created as');
  });

  it('keeps a hyphen at the end while typing, and says it will go', async () => {
    const input = await render();
    await type(input, 'team');
    await type(input, 'team-');
    expect(input.value).toBe('team-');
    expect(text()).toContain('Will be created as #team');
    expect(text()).not.toContain('#team-');
  });

  it('keeps the caret where a space was typed in the middle, even when the name stays the same', async () => {
    const input = await render();
    await type(input, 'team-design');
    // A space typed after "team", beside the hyphen there.
    await type(input, 'team -design', 5);
    expect(input.value).toBe('team-design');
    expect(input.selectionStart).toBe(5);
  });

  it('says a name of more than 80 characters is too long, as the server does', async () => {
    const input = await render();
    await type(input, 'x'.repeat(81));
    expect(text()).toContain('At most 80 characters.');
    expect(input.getAttribute('aria-invalid')).toBe('true');
  });
});
