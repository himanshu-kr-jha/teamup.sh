import { describe, expect, it } from 'vitest';
import { claudeCodeSnippet, curlSnippet, cursorSnippet, genericSnippet, keyStatus, liveKeys, mcpUrl, scopeLabel } from './keys';
import type { ApiKey } from './api';

const now = Date.parse('2026-12-25T12:00:00Z');
const key = (over: Partial<ApiKey>): ApiKey => ({
  id: 'k',
  name: 'Laptop',
  scope: 'read',
  hint: 'abcd',
  createdAt: '2026-12-01T00:00:00Z',
  expiresAt: '2027-03-01T00:00:00Z',
  lastUsedAt: null,
  revokedAt: null,
  expired: false,
  expiringSoon: false,
  ...over,
});

describe('keyStatus', () => {
  it('says when a key expires, and warns in its last week', () => {
    expect(keyStatus(key({}), now)).toEqual({ label: expect.stringMatching(/^Expires .*2027/), tone: 'ok' });
    expect(keyStatus(key({ expiresAt: '2026-12-28T12:00:00Z', expiringSoon: true }), now)).toEqual({ label: 'Expires in 3 days', tone: 'warn' });
    expect(keyStatus(key({ expiresAt: '2026-12-25T20:00:00Z', expiringSoon: true }), now).label).toBe('Expires within a day');
  });
  it('tells a key that never expires, an expired one and a revoked one apart', () => {
    expect(keyStatus(key({ expiresAt: null }), now)).toEqual({ label: 'Never expires', tone: 'ok' });
    expect(keyStatus(key({ expiresAt: '2026-12-20T00:00:00Z', expired: true }), now).tone).toBe('off');
    expect(keyStatus(key({ expiresAt: '2026-12-25T11:00:00Z' }), now).label).toMatch(/^Expired/);
    expect(keyStatus(key({ revokedAt: '2026-12-24T00:00:00Z', expiresAt: null }), now)).toEqual({ label: expect.stringMatching(/^Revoked/), tone: 'off' });
  });
  it('counts only keys that still work', () => {
    const keys = [key({}), key({ revokedAt: '2026-12-24T00:00:00Z' }), key({ expiresAt: '2026-12-01T00:00:00Z' }), key({ expiresAt: null })];
    expect(liveKeys(keys, now)).toHaveLength(2);
  });
  it('names the two kinds plainly', () => {
    expect(scopeLabel('read')).toBe('Read only');
    expect(scopeLabel('write')).toBe('Read and write');
  });
});

describe('setup snippets', () => {
  const input = { origin: 'https://teamup.example/', secret: 'tuk_secret' };
  it('gives Claude Code its own command', () => {
    expect(mcpUrl(input.origin)).toBe('https://teamup.example/api/mcp');
    expect(claudeCodeSnippet(input)).toBe(
      'claude mcp add --transport http teamup https://teamup.example/api/mcp --header "Authorization: Bearer tuk_secret"',
    );
  });
  it('gives Cursor and other clients a config with the key as a header, never in the address', () => {
    for (const text of [cursorSnippet(input), genericSnippet(input)]) {
      const config = JSON.parse(text);
      expect(config.mcpServers.teamup.url).toBe('https://teamup.example/api/mcp');
      expect(config.mcpServers.teamup.headers).toEqual({ Authorization: 'Bearer tuk_secret' });
    }
    expect(JSON.parse(genericSnippet(input)).mcpServers.teamup.type).toBe('http');
  });
  it('shows curl reading and making a task', () => {
    const text = curlSnippet(input);
    expect(text).toContain('"https://teamup.example/api/tasks?search=login"');
    expect(text).toContain('-X POST');
    expect(text).not.toContain('?api_key');
  });
});
