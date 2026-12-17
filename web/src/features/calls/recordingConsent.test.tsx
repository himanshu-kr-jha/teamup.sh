// @vitest-environment happy-dom
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { GuestConsent } from './GuestPreJoin';
import { RecordingConsent } from './Recording';

// QA finding 5: a guest was told a meeting is recorded in a muted grey box,
// where a member is told in a red one. Both are told the same way now.

function render(node: React.ReactElement) {
  const el = document.createElement('div');
  el.innerHTML = renderToStaticMarkup(node);
  return el.firstElementChild as HTMLElement;
}

describe('agreeing to be recorded', () => {
  it('is a red note for a member', () => {
    const note = render(<RecordingConsent>This call is being recorded. By joining you agree to be recorded.</RecordingConsent>);
    expect(note.getAttribute('role')).toBe('note');
    expect(note.className).toMatch(/bg-red-50/);
    expect(note.className).toMatch(/dark:bg-red-950/);
    expect(note.querySelector('.bg-red-600')).not.toBeNull();
  });

  it('is the same red note for a guest', () => {
    const member = render(<RecordingConsent>x</RecordingConsent>);
    const guest = render(<GuestConsent notes={false} recording />);
    expect(guest.getAttribute('data-testid')).toBe('guest-consent');
    expect(guest.textContent).toBe('By joining you agree that this meeting is recorded.');
    for (const c of ['bg-red-50', 'text-red-800', 'border-red-200', 'dark:bg-red-950', 'dark:text-red-100']) {
      expect(member.className).toContain(c);
      expect(guest.className).toContain(c);
    }
    expect(render(<GuestConsent notes recording />).className).toMatch(/bg-red-50/);
  });

  it('stays a quiet note for a meeting that is only transcribed', () => {
    const notes = render(<GuestConsent notes recording={false} />);
    expect(notes.className).not.toMatch(/red/);
    expect(notes.textContent).toMatch(/transcribed/);
  });

  it('says nothing for a meeting that is neither', () => {
    expect(renderToStaticMarkup(<GuestConsent notes={false} recording={false} />)).toBe('');
  });
});
