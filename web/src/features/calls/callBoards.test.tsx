// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it } from 'vitest';
import { LeaveCallButton, PhoneMoreControls } from './CallBar';
import { HandBadge, HandsContext } from './Hands';
import { CALL_SURFACE, avatarTint, callElapsed, tileFrameClass } from './controlLook';
import { MAX_TILES_PHONE, MAX_TILES_PER_PAGE } from './tileLayout';
import { MeetingInfo, personNote } from './PeoplePanel';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The call as the boards draw it (.scratch/ui-revamp/mockups/Call, CallGrid,
// PhoneCall, PhoneCallGrid): its own dark for everything it opens, a wide red
// Leave, a hand's badge at the top right of its tile, the time since the call
// started beside its name, and six tiles a page on a phone.

let root: Root | null = null;
function render(node: React.ReactNode) {
  const host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}
afterEach(() => {
  act(() => root?.unmount());
  root = null;
  document.body.innerHTML = '';
});

const hands = {
  queue: [{ identity: 'alice', device: 'alice', name: 'Alice Archer', position: 1, at: 0 }],
  mine: null,
  canRaise: true,
  canLowerOthers: false,
  pending: false,
  toggle: () => undefined,
  lower: () => undefined,
  lowerAll: () => undefined,
};

describe('the call, as drawn', () => {
  it('opens More on a phone in the call\'s own dark, not the app\'s theme', () => {
    const host = render(
      <PhoneMoreControls>
        <button type="button">Background effects</button>
      </PhoneMoreControls>
    );
    act(() => (host.querySelector('button[aria-label^="More"]') as HTMLButtonElement).click());
    const sheet = document.querySelector('[role="dialog"]') as HTMLElement;
    for (const name of CALL_SURFACE.split(' ')) expect(sheet.className.split(' ')).toContain(name);
  });

  it('has a Leave 72 px wide and 48 high, red', () => {
    const host = render(<LeaveCallButton onLeave={() => undefined} />);
    const leave = host.querySelector('button[aria-label="Leave the call"]') as HTMLElement;
    expect(leave.className).toMatch(/\bw-\[72px\]/);
    expect(leave.className).toMatch(/\bh-12\b/);
  });

  it('puts a raised hand at the top right of a big tile, in words', () => {
    const host = render(
      <HandsContext.Provider value={hands as never}>
        <HandBadge identity="alice" small={false} />
      </HandsContext.Provider>
    );
    const badge = host.querySelector('[data-testid="hand-badge"]') as HTMLElement;
    expect(badge.textContent).toBe('Hand raised \u00b7 1st');
    expect(badge.className).toMatch(/\bright-3\b/);
    expect(badge.className).toMatch(/\btop-3\b/);
    expect(badge.className).not.toMatch(/\bleft-/);
  });

  it('outlines whoever talks in a 3 px Pine ring on a 14 px tile', () => {
    expect(tileFrameClass({ speaking: true, presenting: false })).toMatch(/ring-\[3px\] ring-primary/);
    expect(tileFrameClass({ speaking: false, presenting: false })).toMatch(/rounded-\[14px\]/);
    expect(tileFrameClass({ speaking: false, presenting: false })).not.toMatch(/ring-primary/);
  });

  it('gives each person the same soft colour every time', () => {
    expect(avatarTint('Mia Kapoor')).toBe(avatarTint('Mia Kapoor'));
    expect(avatarTint('Mia Kapoor')).toMatch(/^hsl\(var\(--call-tint-[0-7]\)\)$/);
  });

  it('counts the call\'s time as minutes and seconds, and hours once it runs long', () => {
    const start = '2027-01-02T10:00:00Z';
    expect(callElapsed(start, Date.parse('2027-01-02T10:24:18Z'))).toBe('24:18');
    expect(callElapsed(start, Date.parse('2027-01-02T10:00:05Z'))).toBe('0:05');
    expect(callElapsed(start, Date.parse('2027-01-02T11:02:10Z'))).toBe('1:02:10');
    expect(callElapsed(undefined, Date.now())).toBe('');
    // A clock a little behind the server's is not a call from the future.
    expect(callElapsed(start, Date.parse('2027-01-02T09:59:58Z'))).toBe('0:00');
  });

  it('shows 16 tiles a page on a laptop and 6 on a phone', () => {
    expect(MAX_TILES_PER_PAGE).toBe(16);
    expect(MAX_TILES_PHONE).toBe(6);
  });
});

describe('the People panel (Call board)', () => {
  const base = { notetaker: false, presenting: false, hand: false, host: false, guest: false, jobTitle: 'Engineer' };
  it('says what each person is doing, the host marked as Host', () => {
    expect(personNote({ ...base, host: true })).toBe('Host');
    expect(personNote({ ...base, host: true, presenting: true })).toBe('Presenting');
    expect(personNote({ ...base, hand: true, host: true })).toBe('Hand raised');
    expect(personNote({ ...base, notetaker: true })).toBe('Writing the minutes');
    expect(personNote({ ...base, guest: true })).toBe('Guest');
    expect(personNote(base)).toBe('Engineer');
  });
});

describe('the Meeting info tab (Call board)', () => {
  it('names the call, says when it started, and holds the link, the guests and the log', () => {
    const done: string[] = [];
    const host = render(
      <MeetingInfo
        title="Release 2.14 check"
        startedAt="2027-01-02T10:05:00"
        onCopyLink={() => done.push('link')}
        onGuests={() => done.push('guests')}
        onLog={() => done.push('log')}
      />
    );
    expect(host.querySelector('h3')!.textContent).toBe('Release 2.14 check');
    expect(host.textContent).toMatch(/Started at 10:05/);
    const buttons = [...host.querySelectorAll('button')];
    expect(buttons.map((b) => b.textContent)).toEqual(['Copy the link to this call', 'Guests from outside the organization', 'Show the call log']);
    buttons.forEach((b) => act(() => b.click()));
    expect(done).toEqual(['link', 'guests', 'log']);
  });

  it('has no log button for somebody who may not read it', () => {
    const host = render(<MeetingInfo title="Standup" startedAt={undefined} onCopyLink={() => undefined} onGuests={() => undefined} />);
    expect(host.querySelectorAll('button')).toHaveLength(2);
    expect(host.textContent).not.toMatch(/Started/);
  });
});
