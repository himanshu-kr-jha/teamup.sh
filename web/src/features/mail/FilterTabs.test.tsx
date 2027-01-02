// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FilterTabs } from './MailPage';
import { cleanup, click, render } from '../feeds/testing';

afterEach(cleanup);

// The list's filters (MailMain board). They change what the list shows, with
// no panel of their own, so they are a group of pressed buttons, each reached
// by Tab, not tabs that promise arrow keys and a tab panel.
describe('the list filters', () => {
  it('are a named group of buttons, the chosen one pressed', async () => {
    const onFilter = vi.fn();
    const host = await render(<FilterTabs filter="unread" onFilter={onFilter} />);
    const group = host.querySelector('[role="group"][aria-label="Show"]')!;
    expect(group).not.toBeNull();
    expect(host.querySelector('[role="tab"], [role="tablist"]')).toBeNull();
    const buttons = Array.from(group.querySelectorAll('button'));
    expect(buttons.map((b) => b.textContent)).toEqual(['All', 'Unread', 'From people', 'Attachments']);
    expect(buttons.map((b) => b.getAttribute('aria-pressed'))).toEqual(['false', 'true', 'false', 'false']);
    await click(buttons[2]);
    expect(onFilter).toHaveBeenCalledWith('people');
  });
});
