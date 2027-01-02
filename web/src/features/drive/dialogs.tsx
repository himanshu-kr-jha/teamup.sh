import { useState } from 'react';
import { ChevronRight, Folder, LoaderCircle } from 'lucide-react';
import { useQueryClient } from '@tanstack/react-query';
import { FormDialog, KeepOpen } from '@/shared/components/FormDialog';
import { Button } from '@teamup/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@teamup/ui/dialog';
import { Input } from '@teamup/ui/input';
import { Label } from '@teamup/ui/label';
import { apiErrorMessage } from '@/shared/api/errors';
import { driveApi, refreshDrive, useFolder, type DriveItem } from './api';
import { nameProblem } from './drive';

/**
 * A name to give: a new folder's, or an item's new one. A name the rules
 * refuse is said beside the field and nothing is sent; what the server
 * refuses (a name already taken) is said at the top of the dialog.
 */
export function NameDialog({
  open,
  onOpenChange,
  title,
  submitLabel,
  initial,
  onSave,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  submitLabel: string;
  initial: string;
  onSave: (name: string) => Promise<void>;
}) {
  const [name, setName] = useState(initial);
  const [problem, setProblem] = useState<string | null>(null);

  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      submitLabel={submitLabel}
      onSubmit={async () => {
        const wrong = nameProblem(name);
        setProblem(wrong);
        if (wrong) throw new KeepOpen();
        await onSave(name.trim());
      }}
    >
      <div className="space-y-2">
        <Label htmlFor="drive-name">Name</Label>
        <Input
          id="drive-name"
          value={name}
          autoComplete="off"
          aria-invalid={problem ? 'true' : undefined}
          aria-describedby={problem ? 'drive-name-error' : undefined}
          onChange={(e) => {
            setName(e.target.value);
            if (problem) setProblem(null);
          }}
          onFocus={(e) => {
            // The name without its extension is selected, ready to type over.
            const dot = e.target.value.lastIndexOf('.');
            if (dot > 0) e.target.setSelectionRange(0, dot);
          }}
        />
        {problem && (
          <p id="drive-name-error" data-testid="name-error" role="alert" className="text-sm text-destructive">
            {problem}
          </p>
        )}
      </div>
    </FormDialog>
  );
}

/** A question about something that cannot be taken back. */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  body,
  confirmLabel,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  body: string;
  confirmLabel: string;
  onConfirm: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const confirm = async () => {
    setBusy(true);
    setError('');
    try {
      await onConfirm();
      onOpenChange(false);
    } catch (err) {
      setError(apiErrorMessage(err, `Could not ${confirmLabel.toLowerCase()}.`));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent role="alertdialog" className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">{title}</DialogTitle>
          <DialogDescription>{body}</DialogDescription>
        </DialogHeader>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={() => void confirm()} disabled={busy}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Where to move things: the folders the person can put things in, starting at
 * the root of the space they are in. A folder's button goes into it, the path
 * above goes back, and Move here moves them there.
 */
export function MoveDialog({
  open,
  onOpenChange,
  items,
  rootId,
  onMoved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  items: DriveItem[];
  rootId: string;
  onMoved?: () => void;
}) {
  const client = useQueryClient();
  const [at, setAt] = useState(rootId);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const { data, isLoading, isError } = useFolder(open ? at : undefined);
  const moving = new Set(items.map((i) => i.id));
  const title = items.length === 1 ? `Move ${items[0].name}` : `Move ${items.length} items`;
  const folders = (data?.items ?? []).filter((i) => i.kind === 'folder' && i.role !== 'viewer' && !moving.has(i.id));
  const canPut = !!data && data.role !== 'viewer';

  const move = async () => {
    setBusy(true);
    setError('');
    try {
      await driveApi.move(
        items.map((i) => i.id),
        at
      );
      void refreshDrive(client);
      onMoved?.();
      onOpenChange(false);
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not move that.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">{title}</DialogTitle>
          <DialogDescription>Choose the folder to move {items.length === 1 ? 'it' : 'them'} into.</DialogDescription>
        </DialogHeader>
        <div data-testid="folder-picker" className="min-w-0 space-y-2">
          {data && (
            <nav aria-label="Folder to move to" className="flex min-w-0 flex-wrap items-center gap-1 text-sm">
              {data.path.map((crumb, i) => {
                const last = i === data.path.length - 1;
                return (
                  <span key={crumb.id} className="flex min-w-0 items-center gap-1">
                    {i > 0 && <ChevronRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />}
                    {last ? (
                      <span aria-current="page" className="break-anywhere font-medium">
                        {crumb.name}
                      </span>
                    ) : (
                      <Button type="button" variant="link" className="break-anywhere whitespace-normal text-left font-normal" onClick={() => setAt(crumb.id)}>
                        {crumb.name}
                      </Button>
                    )}
                  </span>
                );
              })}
            </nav>
          )}
          <ul className="max-h-64 min-h-[6rem] divide-y divide-border overflow-y-auto rounded-md border border-border">
            {isLoading && (
              <li className="flex items-center gap-2 px-3 py-3 text-sm text-muted-foreground">
                <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
                Loading…
              </li>
            )}
            {isError && <li className="px-3 py-3 text-sm text-muted-foreground">Could not load this folder.</li>}
            {data && folders.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground">No folders in here.</li>}
            {folders.map((f) => (
              <li key={f.id}>
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setAt(f.id)}
                  className="h-auto min-h-11 w-full min-w-0 justify-start rounded-none px-3 py-2 text-left font-normal"
                >
                  <Folder className="shrink-0 text-muted-foreground" aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate">{f.name}</span>
                </Button>
              </li>
            ))}
          </ul>
        </div>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            Cancel
          </Button>
          <Button onClick={() => void move()} disabled={busy || !canPut}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Move here
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
