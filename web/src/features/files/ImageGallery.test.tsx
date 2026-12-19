// @vitest-environment happy-dom
import { act, useRef } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FileLinksContext, type FileLinks } from './fileLinks';
import { ImageGallery, useGalleryImage } from './ImageGallery';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The image carousel (19 Dec): pictures put themselves into the gallery of the
// place they are in, and the one viewer steps through them in screen order.

let root: Root | null = null;

afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
  document.body.innerHTML = '';
});

function Picture({ id, name }: { id: string; name: string }) {
  const anchor = useRef<HTMLButtonElement>(null);
  const open = useGalleryImage({ id, objectKey: `key-${id}`, filename: name, sender: 'Sam' }, anchor);
  return (
    <button ref={anchor} type="button" onClick={() => open?.()}>
      Open {name}
    </button>
  );
}

function Place({ pictures, links }: { pictures: { id: string; name: string }[]; links: FileLinks }) {
  return (
    <FileLinksContext.Provider value={links}>
      <ImageGallery>
        <ol>
          {pictures.map((p) => (
            <li key={p.id}>
              <Picture id={p.id} name={p.name} />
            </li>
          ))}
        </ol>
      </ImageGallery>
    </FileLinksContext.Provider>
  );
}

async function render(pictures: { id: string; name: string }[], links: FileLinks) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root!.render(<Place pictures={pictures} links={links} />));
  return {
    rerender: (next: { id: string; name: string }[]) => act(async () => root!.render(<Place pictures={next} links={links} />)),
  };
}

const button = (name: string) =>
  [...document.querySelectorAll('button')].find((b) => b.textContent === name || b.getAttribute('aria-label') === name) ?? null;
const dialog = () => document.querySelector('[role="dialog"]');
const position = () => document.querySelector('[data-testid="lightbox-position"]')?.textContent ?? null;
const press = (key: string) => act(async () => void document.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true })));
const click = async (el: Element | null) => {
  await act(async () => void (el as HTMLElement).click());
  // The addresses it asked for come back.
  await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
};

const three = [
  { id: 'a', name: 'one.png' },
  { id: 'b', name: 'two.png' },
  { id: 'c', name: 'three.png' },
];

describe('ImageGallery: one viewer for the pictures of a place', () => {
  it('opens on the picture clicked, at its place among the others', async () => {
    await render(three, async (f) => `https://files.test/${f.objectKey}`);
    await click(button('Open two.png'));
    expect(dialog()?.getAttribute('aria-label')).toBe('two.png');
    expect(position()).toBe('2 of 3');
    expect(button('Previous image')).not.toBeNull();
    expect(button('Next image')).not.toBeNull();
    expect(document.querySelector('[data-testid="lightbox-sent"]')?.textContent).toContain('Sam');
  });

  it('steps with the arrows and the arrow keys, and loses the arrow at each end', async () => {
    await render(three, async (f) => `https://files.test/${f.objectKey}`);
    await click(button('Open two.png'));
    await click(button('Next image'));
    expect(dialog()?.getAttribute('aria-label')).toBe('three.png');
    expect(position()).toBe('3 of 3');
    expect(button('Next image')).toBeNull();
    // At the end the right arrow key does nothing: it does not wrap round.
    await press('ArrowRight');
    expect(position()).toBe('3 of 3');
    await press('ArrowLeft');
    await press('ArrowLeft');
    expect(dialog()?.getAttribute('aria-label')).toBe('one.png');
    expect(button('Previous image')).toBeNull();
    await press('Escape');
    expect(dialog()).toBeNull();
  });

  it('asks for the address of the picture shown and its neighbours only', async () => {
    const many = Array.from({ length: 30 }, (_, i) => ({ id: `p${i}`, name: `pic-${i}.png` }));
    const links = vi.fn<FileLinks>(async (f) => `https://files.test/${f.objectKey}`);
    await render(many, links);
    await click(button('Open pic-10.png'));
    const asked = links.mock.calls.map(([f]) => f.objectKey).sort();
    expect(asked).toEqual(['key-p10', 'key-p11', 'key-p9']);
    expect(links.mock.calls.every(([, inline]) => inline)).toBe(true);
  });

  it('keeps the picture on screen when more arrive above it, and counts them', async () => {
    const view = await render(three.slice(1), async (f) => `https://files.test/${f.objectKey}`);
    await click(button('Open two.png'));
    expect(position()).toBe('1 of 2');
    await view.rerender(three);
    expect(dialog()?.getAttribute('aria-label')).toBe('two.png');
    expect(position()).toBe('2 of 3');
    expect(button('Previous image')).not.toBeNull();
  });

  it('shows that a picture could not be opened, and still steps past it', async () => {
    await render(three, async (f) => {
      if (f.objectKey === 'key-b') throw new Error('gone');
      return `https://files.test/${f.objectKey}`;
    });
    await click(button('Open two.png'));
    expect(document.querySelector('[data-testid="lightbox-error"]')).not.toBeNull();
    await click(button('Next image'));
    expect(dialog()?.getAttribute('aria-label')).toBe('three.png');
    expect(document.querySelector('[data-testid="lightbox-error"]')).toBeNull();
  });

  it('keeps one viewer open at a time', async () => {
    await render(three, async (f) => `https://files.test/${f.objectKey}`);
    await click(button('Open one.png'));
    await click(button('Open three.png'));
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    expect(dialog()?.getAttribute('aria-label')).toBe('three.png');
  });
});
