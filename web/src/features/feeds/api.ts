import { api } from '@/shared/api/client';
import type {
  CatalogueGroup,
  CodeSource,
  CreateFeedRequest,
  DestinationChoices,
  DestinationRequest,
  Feed,
  FeedDestination,
  FeedEvent,
  FeedFilters,
  FeedSource,
  UpdateFeedRequest,
} from './types';

/** The Feeds management API (design section 3.2). The hook itself is public and is not called from here. */
export const feedsApi = {
  catalogue: () => api.get<{ groups: CatalogueGroup[] }>('/feed-catalogue'),
  list: (channelId?: string) =>
    api.get<{ feeds: Feed[] }>('/feeds', { params: channelId ? { channelId } : {} }),
  /** The signed-in person's own personal feeds. */
  mine: () => api.get<{ feeds: Feed[] }>('/feeds', { params: { mine: true } }),
  get: (id: string) => api.get<{ feed: Feed }>(`/feeds/${id}`),
  create: (body: CreateFeedRequest) =>
    api.post<{ feed: Feed; url: string; secret?: string }>('/feeds', body),
  update: (id: string, body: UpdateFeedRequest) =>
    api.patch<{ feed: Feed; secret?: string }>(`/feeds/${id}`, body),
  remove: (id: string) => api.delete(`/feeds/${id}`),
  replaceToken: (id: string) => api.post<{ feed: Feed; url: string }>(`/feeds/${id}/token`),
  sendTest: (id: string) => api.post<{ event: FeedEvent }>(`/feeds/${id}/test`),
  events: (id: string, limit = 50) =>
    api.get<{ events: FeedEvent[] }>(`/feeds/${id}/events`, { params: { limit } }),
  /** Where the asker may send a feed: what the destination pickers list. */
  destinationChoices: () => api.get<DestinationChoices>('/feed-destinations'),
  addDestination: (id: string, body: DestinationRequest) =>
    api.post<{ feed: Feed; destination: FeedDestination }>(`/feeds/${id}/destinations`, body),
  updateDestination: (id: string, destinationId: string, filters: FeedFilters) =>
    api.patch<{ feed: Feed; destination: FeedDestination }>(`/feeds/${id}/destinations/${destinationId}`, { filters }),
  removeDestination: (id: string, destinationId: string) => api.delete(`/feeds/${id}/destinations/${destinationId}`),
  /** The repositories a GitHub or Bitbucket feed can read: every one for a channel's admins or organization admins, else those the asker's own feed may follow. */
  repositories: (source: FeedSource, channelId?: string) =>
    api.get<CodeSource>('/feed-repositories', { params: channelId ? { source, channelId } : { source } }),
};
