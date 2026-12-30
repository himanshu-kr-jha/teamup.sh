import { describe, expect, it } from 'vitest';
import { exportBusy, exportProblem, exportStateLine, foldersToSend, messageCount, type MailExport } from './exportMail';

const base: MailExport = { id: 'x', kind: 'own', state: 'ready', messages: 6, size: 2048, createdAt: '2026-12-29T09:00:00Z', expiresAt: '2027-01-05T09:00:00Z' };

describe('exportStateLine', () => {
  it('says the size, the messages and the day the file is deleted when ready', () => {
    const line = exportStateLine(base);
    expect(line).toMatch(/KB/);
    expect(line).toContain('6 messages');
    expect(line).toContain('Deleted on');
    expect(line).toContain('2027');
  });
  it('says what is happening before it is ready', () => {
    expect(exportStateLine({ ...base, state: 'queued' })).toBe('Waiting to start');
    expect(exportStateLine({ ...base, state: 'running' })).toBe('Putting your mail together');
  });
  it('says why it failed in the server words', () => {
    expect(exportStateLine({ ...base, state: 'failed', stateReason: 'Your mail could not be put together; try again.' })).toContain('try again');
  });
});

describe('the folders to send', () => {
  const all = [
    { path: 'Archive', messages: 1 },
    { path: 'Inbox', messages: 2 },
  ];
  it('sends none, meaning every folder but Spam, unless only some are chosen', () => {
    expect(foldersToSend(all, new Set(['Inbox']), false)).toEqual([]);
    expect(foldersToSend(all, new Set(['Inbox']), true)).toEqual(['Inbox']);
  });
  it('asks for at least one folder when choosing', () => {
    expect(exportProblem(true, 0)).toBe('Choose at least one folder.');
    expect(exportProblem(true, 1)).toBe('');
    expect(exportProblem(false, 0)).toBe('');
  });
});

describe('small words', () => {
  it('counts messages', () => {
    expect(messageCount(1)).toBe('1 message');
    expect(messageCount(0)).toBe('0 messages');
  });
  it('knows a download that is still being made', () => {
    expect(exportBusy({ state: 'running' })).toBe(true);
    expect(exportBusy({ state: 'ready' })).toBe(false);
    expect(exportBusy(undefined)).toBe(false);
  });
});
