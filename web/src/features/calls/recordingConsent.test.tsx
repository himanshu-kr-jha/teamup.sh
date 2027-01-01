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
    // Red from the tokens, so it follows dark mode by itself.
    expect(note.className).toMatch(/\bbg-destructive-subtle\b/);
    expect(note.className).toMatch(/\btext-destructive-subtle-foreground\b/);
    expect(note.querySelector('.bg-destructive')).not.toBeNull();
  });

  it('is the same red note for a guest', () => {
    const member = render(<RecordingConsent>x</RecordingConsent>);
    const guest = render(<GuestConsent notes={false} recording />);
    expect(guest.getAttribute('data-testid')).toBe('guest-consent');
    expect(guest.textContent).toBe('By joining you agree that this meeting is recorded.');
    for (const c of ['bg-destructive-subtle', 'text-destructive-subtle-foreground', 'border-destructive/30']) {
      expect(member.className).toContain(c);
      expect(guest.className).toContain(c);
    }
    expect(render(<GuestConsent notes recording />).className).toMatch(/bg-destructive-subtle/);
  });

  it('stays a quiet note for a meeting that is only transcribed', () => {
    const notes = render(<GuestConsent notes recording={false} />);
    expect(notes.className).not.toMatch(/red|destructive/);
    expect(notes.textContent).toMatch(/transcribed/);
  });

  it('says nothing for a meeting that is neither', () => {
    expect(renderToStaticMarkup(<GuestConsent notes={false} recording={false} />)).toBe('');
  });
});
