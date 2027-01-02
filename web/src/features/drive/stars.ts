import { useQueryClient } from '@tanstack/react-query';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { driveApi, refreshDrive, type DriveItem } from './api';

/** Star or Remove star, for a row's menu. */
export function useStarToggle() {
  const client = useQueryClient();
  const toast = useToast();
  return async (item: DriveItem) => {
    const on = !item.starred;
    try {
      await driveApi.setStar(item.id, on);
      toast.status(on ? `Starred ${item.name}` : `Removed the star from ${item.name}`);
      await refreshDrive(client);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not change the star.'));
    }
  };
}
