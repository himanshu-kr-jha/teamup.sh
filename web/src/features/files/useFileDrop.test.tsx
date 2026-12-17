// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useFileDrop, type FileDropOptions } from './useFileDrop';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;

afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
  document.body.innerHTML = '';
});

function Zone(props: FileDropOptions) {
  const drop = useFileDrop(props);
  return (
    <div data-testid="zone" {...drop.zoneProps}>
      <p data-testid="inner">Messages</p>
      <textarea data-testid="box" />
      {drop.dragging && <span data-testid="overlay">Drop here</span>}
      {drop.message && <span data-testid="message" data-tone={drop.message.tone}>{drop.message.text}</span>}
    </div>
  );
}

async function render(props: FileDropOptions) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root!.render(<Zone {...props} />));
  return {
    get: (id: string) => document.querySelector(`[data-testid="${id}"]`),
    rerender: (next: FileDropOptions) => act(async () => root!.render(<Zone {...next} />)),
  };
}

/** What a browser hands a page when files are dragged in from a folder. */
function transfer(files: File[], types = ['Files']) {
  return {
    types,
    dropEffect: 'none',
    files,
    items: files.map((f) => ({ kind: 'file', type: f.type, getAsFile: () => f })),
    getData: () => '',
  };
}

async function fire(type: 'dragenter' | 'dragover' | 'dragleave' | 'drop', target: Element | null, data: ReturnType<typeof transfer>) {
  const event = new Event(type, { bubbles: true, cancelable: true });
  Object.defineProperty(event, 'dataTransfer', { value: data });
  await act(async () => {
    target!.dispatchEvent(event);
  });
  return event;
}

const png = new File(['png'], 'roof.png', { type: 'image/png' });
const notes = new File(['words'], 'notes.txt', { type: 'text/plain' });

describe('useFileDrop', () => {
  it('shows where to let go while files are over the zone, steady across the elements inside it', async () => {
    const z = await render({ onFiles: () => {} });
    const data = transfer([png]);
    const enter = await fire('dragenter', z.get('zone'), data);
    expect(enter.defaultPrevented).toBe(true);
    expect(z.get('overlay')).not.toBeNull();

    // Onto the paragraph inside: it is entered before the zone is said to be left.
    await fire('dragenter', z.get('inner'), data);
    await fire('dragleave', z.get('zone'), data);
    expect(z.get('overlay')).not.toBeNull();

    // On to the box, then out of the paragraph.
    await fire('dragenter', z.get('box'), data);
    await fire('dragleave', z.get('inner'), data);
    expect(z.get('overlay')).not.toBeNull();

    // Out of the box and off the zone altogether.
    await fire('dragleave', z.get('box'), data);
    expect(z.get('overlay')).toBeNull();
  });

  it('says it takes the drag, so the browser shows a copy and lets it go here', async () => {
    const z = await render({ onFiles: () => {} });
    const data = transfer([png]);
    const over = await fire('dragover', z.get('zone'), data);
    expect(over.defaultPrevented).toBe(true);
    expect(data.dropEffect).toBe('copy');
  });

  it('hands over the dropped files and puts the overlay away', async () => {
    const onFiles = vi.fn();
    const z = await render({ onFiles });
    const data = transfer([png, notes]);
    await fire('dragenter', z.get('inner'), data);
    const drop = await fire('drop', z.get('inner'), data);
    expect(drop.defaultPrevented).toBe(true);
    expect(onFiles).toHaveBeenCalledWith([png, notes]);
    expect(z.get('overlay')).toBeNull();
  });

  it('leaves words being dragged alone', async () => {
    const onFiles = vi.fn();
    const z = await render({ onFiles });
    const words = transfer([], ['text/plain']);
    const enter = await fire('dragenter', z.get('box'), words);
    expect(enter.defaultPrevented).toBe(false);
    expect(z.get('overlay')).toBeNull();
    const drop = await fire('drop', z.get('box'), words);
    expect(drop.defaultPrevented).toBe(false);
    expect(onFiles).not.toHaveBeenCalled();
  });

  it('takes nothing while it is off', async () => {
    const onFiles = vi.fn();
    const z = await render({ onFiles, enabled: false });
    const data = transfer([png]);
    expect((await fire('dragenter', z.get('zone'), data)).defaultPrevented).toBe(false);
    expect(z.get('overlay')).toBeNull();
    expect((await fire('drop', z.get('zone'), data)).defaultPrevented).toBe(false);
    expect(onFiles).not.toHaveBeenCalled();
  });

  it('names a file of the wrong kind instead of taking it, and a new drag puts the message away', async () => {
    const onFiles = vi.fn();
    const z = await render({ onFiles, accept: 'image/*', multiple: false, what: 'a picture, such as a photo' });
    const data = transfer([notes]);
    await fire('dragenter', z.get('zone'), data);
    await fire('drop', z.get('zone'), data);
    expect(onFiles).not.toHaveBeenCalled();
    expect(z.get('message')?.textContent).toBe('"notes.txt" cannot be used here: drop a picture, such as a photo.');
    expect(z.get('message')?.getAttribute('data-tone')).toBe('error');

    await fire('dragenter', z.get('zone'), transfer([png]));
    expect(z.get('message')).toBeNull();
  });

  it('names a file that is too large', async () => {
    const onFiles = vi.fn();
    const z = await render({ onFiles, maxBytes: 4 });
    const data = transfer([png, notes]);
    await fire('drop', z.get('zone'), data);
    // roof.png is 3 bytes and goes; notes.txt is 5 and is named.
    expect(onFiles).toHaveBeenCalledWith([png]);
    expect(z.get('message')?.textContent).toBe('"notes.txt" is 5 B, and the most this takes is 4 B.');
  });

  it('uses the first of several where only one goes, and says so', async () => {
    const onFiles = vi.fn();
    const second = new File(['b'], 'b.png', { type: 'image/png' });
    const z = await render({ onFiles, accept: 'image/*', multiple: false });
    await fire('drop', z.get('zone'), transfer([png, second]));
    expect(onFiles).toHaveBeenCalledWith([png]);
    expect(z.get('message')?.getAttribute('data-tone')).toBe('info');
    expect(z.get('message')?.textContent).toBe('"roof.png" was used. Only one file goes here, so the other one was left out.');
  });

  it('calls the latest onFiles after a re-render', async () => {
    const first = vi.fn();
    const latest = vi.fn();
    const z = await render({ onFiles: first });
    await z.rerender({ onFiles: latest });
    await fire('drop', z.get('zone'), transfer([png]));
    expect(first).not.toHaveBeenCalled();
    expect(latest).toHaveBeenCalledWith([png]);
  });

  it('puts the overlay away when the drag is let go somewhere else', async () => {
    const z = await render({ onFiles: () => {} });
    const data = transfer([png]);
    await fire('dragenter', z.get('zone'), data);
    expect(z.get('overlay')).not.toBeNull();
    await act(async () => {
      window.dispatchEvent(new Event('drop'));
    });
    expect(z.get('overlay')).toBeNull();
  });
});
