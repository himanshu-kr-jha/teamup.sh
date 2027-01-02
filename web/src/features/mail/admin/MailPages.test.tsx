// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { MemoryRouter } from 'react-router-dom';
import { cleanup, render } from '../../feeds/testing';
import { MailPages, chosenPage } from './MailPages';

afterEach(cleanup);

const show = (at: string) =>
  render(
    <MemoryRouter initialEntries={[at]}>
      <MailPages
        pages={[
          { key: 'domains', content: <p>domain list</p> },
          { key: 'mailboxes', content: <p>mailbox list</p> },
          false,
          { key: 'export', content: <p>export</p> },
        ]}
      />
    </MemoryRouter>
  );

describe('MailPages', () => {
  it('opens the page the address names, else the first', () => {
    expect(chosenPage('export', ['domains', 'export'])).toBe('export');
    expect(chosenPage('nonsense', ['domains', 'export'])).toBe('domains');
  });

  it('ends Domains with "The rest of Mail": a card for every other page there is, linking to it (MailAdmin board)', async () => {
    const host = await show('/organization?tab=mail');
    const rest = host.querySelector('section[aria-label="The rest of Mail"]')!;
    expect(rest).not.toBeNull();
    const links = Array.from(rest.querySelectorAll('a'));
    expect(links.map((a) => a.querySelector('h3')?.textContent)).toEqual(['Mailboxes', 'Export']);
    expect(links[0].getAttribute('href')).toContain('mail=mailboxes');
  });

  it('has no such cards on the other pages', async () => {
    const host = await show('/organization?tab=mail&mail=export');
    expect(host.querySelector('section[aria-label="The rest of Mail"]')).toBeNull();
  });
});
