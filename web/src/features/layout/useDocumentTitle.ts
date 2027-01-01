import { useEffect } from 'react';
import { useLocation } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { channelsApi } from '@/shared/api/client';
import { useBranding } from '@/features/branding/useBranding';
import { hasOwnName } from '@/features/chat/channelName';
import { pageTitle } from './pageTitle';
import { useUIStore } from '@/shared/store';

interface Conversation {
  id: string;
  name?: string;
  type?: string;
}

/**
 * Keeps the browser tab's title on the page being looked at. The open
 * conversation's name is read from the list Chat already holds, so nothing
 * more is asked of the server.
 */
export function useDocumentTitle() {
  const { pathname } = useLocation();
  // The organization's name once it has a logo, as beside the logo in the sidebar.
  const branding = useBranding();
  const brand = branding?.logoUrl ? branding.name : undefined;
  const channelId = /^\/chat\/([^/]+)/.exec(pathname)?.[1];
  // Only listened to, never fetched from here: Chat asks for the list itself.
  const { data } = useQuery({ queryKey: ['channels'], queryFn: () => channelsApi.list(), enabled: false });
  const channels: Conversation[] = channelId ? ((data as { data?: Conversation[] } | undefined)?.data ?? []) : [];
  const open = channels.find((c) => c.id === channelId);
  const conversation = open?.name ? (hasOwnName(open.type) ? `#${open.name}` : open.name) : undefined;

  // A call you are in names the tab, whatever page is under it, as a phone's call screen does.
  const tabTitle = useUIStore((s) => s.tabTitle);

  useEffect(() => {
    document.title = tabTitle ?? pageTitle(pathname, { conversation, brand });
  }, [pathname, conversation, brand, tabTitle]);

  // The pages outside the frame (signing in, Service status) have no title of
  // their own: they say TeamUp rather than the last page looked at.
  useEffect(() => () => {
    document.title = 'TeamUp';
  }, []);
}
