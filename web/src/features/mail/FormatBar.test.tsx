// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { createRef } from 'react';
import { FormatBar, type BodyEditorHandle } from './BodyEditor';
import { cleanup, render } from '../feeds/testing';

afterEach(cleanup);

describe("compose's formatting bar", () => {
  it('names every button by what it does, Bold first', async () => {
    const host = await render(<FormatBar editor={createRef<BodyEditorHandle>()} />);
    const names = Array.from(host.querySelectorAll('[role="toolbar"] button')).map((b) => b.getAttribute('aria-label'));
    expect(names).toEqual(['Bold', 'Italic', 'Bulleted list', 'Numbered list', 'Add a link', 'Quote']);
  });

  it("keeps a phone's bar to Bold, Italic, the list and a link, as the PhoneMailWrite board does, so no button is cut at the edge", async () => {
    const host = await render(<FormatBar editor={createRef<BodyEditorHandle>()} few />);
    const names = Array.from(host.querySelectorAll('[role="toolbar"] button')).map((b) => b.getAttribute('aria-label'));
    expect(names).toEqual(['Bold', 'Italic', 'Bulleted list', 'Add a link']);
  });
});
