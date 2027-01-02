import { FolderPlus, FolderUp, Plus, Upload } from 'lucide-react';
import { create } from 'zustand';
import { Button } from '@teamup/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { cn } from '@/shared/utils/cn';

/** What can be added where Drive is open: a folder, files, and on a laptop a whole folder. */
export interface NewActions {
  onNewFolder: () => void;
  onUpload: () => void;
  /** Only where the browser can choose a folder. */
  onUploadFolder?: () => void;
}

interface NewState {
  actions: NewActions | null;
  set: (actions: NewActions | null) => void;
}

/**
 * Set by the open folder when the person may add to it, so New at the top of
 * Drive's column adds there. Null anywhere nothing can be added.
 */
export const useDriveNew = create<NewState>((set) => ({
  actions: null,
  set: (actions) => set({ actions }),
}));

/**
 * New: a button at the top of Drive's column on a laptop, or the round button
 * at the foot of the screen on a phone, opening today's ways to add something.
 */
export function NewMenu({ actions, fab = false, className }: { actions: NewActions; fab?: boolean; className?: string }) {
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        {fab ? (
          <Button
            data-testid="drive-new-fab"
            aria-label="New"
            title="New"
            className={cn('size-14 rounded-full p-0 shadow-menu [&_svg]:size-6', className)}
          >
            <Plus aria-hidden="true" />
          </Button>
        ) : (
          <Button variant="outline" className={cn('h-10 justify-start gap-2 px-4', className)}>
            <Plus aria-hidden="true" />
            New
          </Button>
        )}
      </DropdownMenuTrigger>
      <DropdownMenuContent align={fab ? 'end' : 'start'} side={fab ? 'top' : 'bottom'} className="min-w-52">
        <DropdownMenuItem onSelect={actions.onNewFolder}>
          <FolderPlus aria-hidden="true" />
          New folder
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={actions.onUpload}>
          <Upload aria-hidden="true" />
          Upload files
        </DropdownMenuItem>
        {actions.onUploadFolder && (
          <DropdownMenuItem onSelect={actions.onUploadFolder}>
            <FolderUp aria-hidden="true" />
            Upload a folder
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
