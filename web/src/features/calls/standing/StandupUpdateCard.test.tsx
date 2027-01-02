// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it } from 'vitest';
import type { StandupUpdate } from '@/shared/api/client';
import { PostedStandupLine, StandupUpdateCardView, cardUserOf } from './StandupUpdateCard';

// What somebody posted, under them in the call's People panel and in the
// attendance (Idea 14).

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

function render(node: React.ReactNode) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<ul>{node}</ul>));
  return host;
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

const update = (extra: Partial<StandupUpdate> = {}): StandupUpdate => ({
  id: 'u',
  date: '2027-01-04',
  userId: 'a',
  name: 'Alice Archer',
  yesterday: '- Reconnect fix in review\n- More',
  today: 'Testing on Jio 2G after lunch.',
  blocked: 'Nothing',
  state: 'posted',
  ...extra,
});

describe('a posted stand-up update', () => {
  it('shows the first line of yesterday and today, and no blocked line when nothing is', () => {
    const el = render(<StandupUpdateCardView update={update()} />);
    expect(el.textContent).toContain('Yesterday Reconnect fix in review');
    expect(el.textContent).toContain('Today Testing on Jio 2G after lunch.');
    expect(el.textContent).not.toContain('Blocked');
    expect(el.textContent).not.toContain('More');
  });

  it('calls out what blocks them', () => {
    const el = render(<StandupUpdateCardView update={update({ blocked: 'Waiting on legal' })} />);
    expect(el.textContent).toContain('Blocked Waiting on legal');
  });

  it('is one line in the attendance, and nothing for somebody who did not post', () => {
    const el = render(
      <li>
        <PostedStandupLine update={update({ blocked: 'Waiting on legal' })} />
        <PostedStandupLine update={undefined} />
      </li>
    );
    expect(el.querySelectorAll('[data-testid="attendance-standup"]')).toHaveLength(1);
    expect(el.textContent).toBe(
      'Update: Reconnect fix in review · Testing on Jio 2G after lunch. · Blocked: Waiting on legal'
    );
  });
});

describe('whose card a row of the People panel carries', () => {
  const ann = '11111111-1111-4111-8111-111111111111';
  it('is the person, once, under the first of their devices', () => {
    const rows = [`${ann}:laptop`, 'guest-x', `${ann}:phone`];
    expect(cardUserOf(rows[0], rows)).toBe(ann);
    expect(cardUserOf(rows[2], rows)).toBeNull();
  });
  it('is nobody for a guest or the note-taker', () => {
    expect(cardUserOf('guest-x', ['guest-x'])).toBeNull();
    expect(cardUserOf('', [''])).toBeNull();
  });
});
