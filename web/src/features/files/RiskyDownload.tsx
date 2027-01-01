import { useCallback, useState, type ReactNode } from 'react';
import { ShieldExclamationPoint } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { riskyWarning, type ScanMark } from './risky';
import { VirusUnscanned } from './VirusUnscanned';

interface Asking {
  filename: string;
  warning: string;
  scan?: ScanMark;
  go: () => unknown;
}

/**
 * The question before a program, a script or a document with macros is
 * downloaded. Nothing is saved until Download anyway is pressed; Cancel, Escape
 * or a click outside saves nothing.
 */
function RiskyDownloadDialog({ asking, open, onClose }: { asking: Asking | null; open: boolean; onClose: () => void }) {
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      {/* Above the picture viewer and the other full-screen viewers (z-[100]) it can be asked from. */}
      <DialogContent role="alertdialog" data-testid="risky-download" className="z-[120] max-w-md" overlayClassName="z-[120]">
        <DialogHeader>
          <DialogTitle className="flex items-start gap-2 pr-6">
            <ShieldExclamationPoint className="mt-1 h-5 w-5 shrink-0 text-amber-600 dark:text-amber-400" aria-hidden="true" />
            <span className="min-w-0 break-anywhere">Download {asking?.filename}?</span>
          </DialogTitle>
          <DialogDescription className="break-anywhere">{asking?.warning}</DialogDescription>
        </DialogHeader>
        <VirusUnscanned scan={asking?.scan} />
        <DialogFooter>
          <Button variant="outline" onClick={onClose} autoFocus>
            Cancel
          </Button>
          <Button
            variant="destructive"
            onClick={() => {
              const go = asking?.go;
              onClose();
              go?.();
            }}
          >
            Download anyway
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Downloads through a warning for risky files. `guard(filename, go, from)`
 * runs `go` at once for an ordinary file, and for a risky one only once the
 * person has read what it is and pressed Download anyway. `from` is who sent
 * or shared it, named in the warning when known, or `false` for a file of
 * your own, whose warning names nobody. `scan` is the file's scan mark: a
 * risky file TeamUp did not check for viruses says so in the warning too.
 * Render `element` once wherever the hook is used.
 */
export function useRiskyDownload(): {
  guard: (filename: string, go: () => unknown, from?: string | null | false, scan?: ScanMark) => void;
  element: ReactNode;
} {
  // The file asked about stays after the dialog closes, so its words do not
  // vanish while it fades out.
  const [asking, setAsking] = useState<Asking | null>(null);
  const [open, setOpen] = useState(false);
  const guard = useCallback((filename: string, go: () => unknown, from?: string | null | false, scan?: ScanMark) => {
    const warning = riskyWarning(filename, from);
    if (!warning) {
      go();
      return;
    }
    setAsking({ filename, warning, scan, go });
    setOpen(true);
  }, []);
  const element = <RiskyDownloadDialog asking={asking} open={open} onClose={() => setOpen(false)} />;
  return { guard, element };
}
