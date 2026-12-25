import { describe, expect, it } from 'vitest';
import { feedAlertPath } from './alertLink';

describe('feedAlertPath', () => {
  it('opens a reply in its change’s thread', () => {
    expect(
      feedAlertPath({ type: 'feed.alert', data: { channelId: 'c1', messageId: 'm2', threadId: 'm1' } })
    ).toBe('/chat/c1?message=m2');
  });

  it('leaves a thread’s first message, and anything else, to the conversation', () => {
    expect(feedAlertPath({ type: 'feed.alert', data: { channelId: 'c1', messageId: 'm1' } })).toBeNull();
    expect(feedAlertPath({ type: 'chat.mention', data: { channelId: 'c1', messageId: 'm2', threadId: 'm1' } })).toBeNull();
    expect(feedAlertPath({ type: 'feed.alert' })).toBeNull();
  });

  it('never builds a path out of something that is not an id', () => {
    expect(
      feedAlertPath({ type: 'feed.alert', data: { channelId: 'c1', messageId: '../x?y', threadId: 'm1' } })
    ).toBe('/chat/c1?message=..%2Fx%3Fy');
  });
});
