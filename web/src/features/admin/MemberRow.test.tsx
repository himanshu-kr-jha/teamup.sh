// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MemberRow } from './MemberRow';
import { cleanup, render } from '../feeds/testing';

afterEach(cleanup);

// The member table (Settings board): under the name, one line with the address
// and the company role, cut at its end on a laptop rather than broken over three.
describe('MemberRow', () => {
  it('keeps the address and company role to one line on a laptop', async () => {
    const host = await render(
      <MemberRow
        member={{ id: 'u1', name: 'Alice Archer', email: 'alice.archer@a-very-long-domain.example', jobTitle: 'Backend engineer', isActive: true, createdAt: '2025-07-01T00:00:00Z' }}
        status="offline"
        roleBadges={[{ name: 'member' }]}
        actions={[]}
        onAction={vi.fn()}
      />
    );
    const line = host.querySelector('[data-testid="member-job-title"]')!.parentElement!;
    expect(line.textContent).toContain('alice.archer@a-very-long-domain.example');
    expect(line.textContent).toContain('Backend engineer');
    expect(line.className).toContain('lg:truncate');
    // No break kept at the @: a browser broke the line there even while it was told not to wrap.
    expect(line.querySelector('wbr')).toBeNull();
    expect(line.querySelector("[title]")?.getAttribute("title")).toBe('alice.archer@a-very-long-domain.example');
  });
});
