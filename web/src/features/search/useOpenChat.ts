import { useCallback } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { channelsApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { directChatWith, type FindableConversation } from './find';

/**
 * Finds the chat with a person: the one you have, or one the server makes.
 * Resolves to its id, or to null after saying why it could not.
 */
export function useOpenChat() {
  const queryClient = useQueryClient();
  const toast = useToast();
  return useCallback(
    async (personId: string): Promise<string | null> => {
      const cached = queryClient.getQueryData<{ data?: FindableConversation[] }>(['channels']);
      const existing = directChatWith(cached?.data ?? [], personId);
      if (existing) return existing.id;
      try {
        const { data } = await channelsApi.openDirect(personId);
        return data.id;
      } catch (err) {
        toast.error(apiErrorMessage(err, 'Could not open that conversation.'));
        return null;
      }
    },
    [queryClient, toast]
  );
}
