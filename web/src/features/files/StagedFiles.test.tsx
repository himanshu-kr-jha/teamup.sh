// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { StagedFiles, type StagedFile } from './StagedFiles';
import { cleanup, render, settle } from '@/features/feeds/testing';

afterEach(cleanup);

const file = (id: string, filename: string): StagedFile => ({
  id,
  objectKey: `k/${id}`,
  filename,
  contentType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  size: 10,
});

describe('files waiting to be sent, inside a message form', () => {
  it('removing or closing the preview does not send the message', async () => {
    const submit = vi.fn((e: React.FormEvent) => e.preventDefault());
    const onRemove = vi.fn();
    const host = await render(
      <form onSubmit={submit}>
        <StagedFiles files={[file('a', 'plan.docx'), file('b', 'notes.docx')]} onRemove={onRemove} />
      </form>
    );
    const open = () => host.querySelector<HTMLButtonElement>('button[aria-label="Preview plan.docx"]')!;
    const inPreview = (text: string) =>
      Array.from(host.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')).find(
        (b) => b.textContent?.trim() === text || b.getAttribute('aria-label') === text
      )!;

    await act(async () => open().click());
    await settle();
    await act(async () => inPreview('Close preview').click());
    await act(async () => open().click());
    await settle();
    await act(async () => inPreview('Remove').click());

    expect(onRemove).toHaveBeenCalledTimes(1);
    expect(submit).not.toHaveBeenCalled();
  });
});
