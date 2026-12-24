import { FeedManager } from './FeedManager';

/** The Feeds tab in a channel's settings: the feeds that post into this channel. */
export function FeedsTab({ channel }: { channel: { id: string; name?: string } }) {
  return <FeedManager channel={channel} />;
}
