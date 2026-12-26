import { useState } from 'react';
import { Folder, LoaderCircle } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { formatBytes } from '@/features/storage/storage';
import { quotaRefusal } from '@/features/storage/api';
import { UploadRefusal } from '@/features/storage/UploadRefusal';
import { type DriveItem } from './api';
import { FolderSteps, PickerPlaces, useDrivePicker } from './SaveToDrive';

/** The most files sent from Drive at once, as a chat message carries; the server says the same. */
export const MAX_SEND_FILES = 10;

/** What a copy sent from Drive costs, said before it is sent. */
export function copyNote(bytes: number, verb: 'Sends' | 'Attaches' = 'Sends'): string {
  return `${verb} a copy (${formatBytes(bytes)}). It counts towards your storage.`;
}

/**
 * Choosing files in Drive to send into a conversation or attach to a task:
 * My files, the team folders, the organization folder and what is shared with
 * the person to go through, each file a box to tick (up to ten), and what the
 * copies will cost the person's storage. Anything the person may open can be
 * sent: a copy goes, so being a viewer is enough.
 */
export function DriveFilePicker({
  title,
  actionLabel,
  verb,
  onPick,
  onClose,
}: {
  title: string;
  actionLabel: string;
  verb: 'Sends' | 'Attaches';
  /** Sends or attaches the files; a refusal is said in the dialog. */
  onPick: (items: DriveItem[]) => Promise<void>;
  onClose: () => void;
}) {
  const picker = useDrivePicker({ organization: 'viewer' });
  const { folder: data, isLoading, isError } = picker;
  const [chosen, setChosen] = useState<DriveItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [refusal, setRefusal] = useState('');

  const folders = (picker.items ?? []).filter((i) => i.kind === 'folder');
  const files = (picker.items ?? []).filter((i) => i.kind === 'file');
  const total = chosen.reduce((n, f) => n + f.sizeBytes, 0);
  const full = chosen.length >= MAX_SEND_FILES;

  const toggle = (item: DriveItem) =>
    setChosen((now) => (now.some((f) => f.id === item.id) ? now.filter((f) => f.id !== item.id) : full ? now : [...now, item]));

  const go = async () => {
    if (chosen.length === 0) return;
    setBusy(true);
    setError('');
    setRefusal('');
    try {
      await onPick(chosen);
    } catch (err) {
      const quota = quotaRefusal(err);
      if (quota) setRefusal(quota);
      else setError(apiErrorMessage(err, `Could not ${actionLabel.toLowerCase()} that.`));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>Choose up to {MAX_SEND_FILES} files.</DialogDescription>
        </DialogHeader>
        <PickerPlaces places={picker.places} here={picker.here} onChoose={picker.choosePlace} />
        <div data-testid="drive-file-picker" className="min-w-0 space-y-2">
          {data && <FolderSteps data={data} onGo={picker.goTo} label="Folder in Drive" />}
          {picker.listingShared && <p className="text-sm font-medium">Shared with you</p>}
          <ul className="max-h-72 min-h-[6rem] divide-y divide-border overflow-y-auto rounded-md border border-border">
            {isLoading && !isError && (
              <li className="flex items-center gap-2 px-3 py-3 text-sm text-muted-foreground">
                <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
                Loading…
              </li>
            )}
            {isError && <li className="px-3 py-3 text-sm text-muted-foreground">Could not load this folder.</li>}
            {picker.items && !isLoading && folders.length + files.length === 0 && (
              <li className="px-3 py-3 text-sm text-muted-foreground">Nothing in here.</li>
            )}
            {folders.map((f) => (
              <li key={f.id}>
                <button
                  type="button"
                  onClick={() => picker.goTo(f.id)}
                  className="flex min-h-10 w-full min-w-0 items-center gap-2 px-3 py-2 text-left text-sm hover:bg-accent"
                >
                  <Folder className="h-4 w-4 shrink-0 fill-primary/15 text-primary" aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate">{f.name}</span>
                </button>
              </li>
            ))}
            {files.map((f) => {
              const on = chosen.some((c) => c.id === f.id);
              return (
                <li key={f.id}>
                  <label className="flex min-h-10 w-full min-w-0 cursor-pointer items-center gap-2 px-3 py-2 text-sm hover:bg-accent has-[:disabled]:cursor-default has-[:disabled]:opacity-50">
                    <input
                      type="checkbox"
                      aria-label={`Select ${f.name}`}
                      checked={on}
                      disabled={!on && full}
                      onChange={() => toggle(f)}
                      className="h-4 w-4 shrink-0 accent-primary"
                    />
                    <span className="min-w-0 flex-1 truncate" title={f.name}>
                      {f.name}
                    </span>
                    <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{formatBytes(f.sizeBytes)}</span>
                  </label>
                </li>
              );
            })}
          </ul>
        </div>
        {chosen.length > 0 && (
          <p data-testid="drive-send-note" className="text-sm text-muted-foreground">
            {copyNote(total, verb)}
          </p>
        )}
        {refusal && <UploadRefusal text={refusal} />}
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter className="gap-2 sm:items-center">
          <span className="order-last mr-auto text-xs text-muted-foreground sm:order-none">
            {chosen.length === 0 ? 'None chosen' : full ? `${MAX_SEND_FILES} at most` : `${chosen.length} chosen`}
          </span>
          <Button variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={() => void go()} disabled={busy || chosen.length === 0}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            {actionLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
