import { useEffect, useId, useRef, useState } from 'react';
import { Download, FileText, FileX, HardDrive, ImageIcon, LoaderCircle, EllipsisVertical, Trash } from 'lucide-react';
import { useSaveToDrive, type SaveAction, type SaveSource } from '@/features/drive/SaveToDrive';
import { Button } from '@teamup/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@teamup/ui/dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { cn } from '@/shared/utils/cn';
import { ImageGallery, useGalleryImage, useInGallery } from './ImageGallery';
import { PdfViewer, type ViewedPdf } from './PdfViewer';
import { downloadAttachment, isPdf as isPdfFile } from './download';
import { useRiskyDownload } from './RiskyDownload';
import { useFileLinks } from './fileLinks';
import { humanSize } from './size';
import { VoicePlayer } from './VoicePlayer';
import { VideoNotePlayer } from './VideoNotePlayer';
import type { ScanMark } from './risky';

/**
 * A file as a conversation lists it. A file its sender removed comes back as
 * its id and `removed` alone: no name, size, type or key.
 */
export interface Attachment {
  id: string;
  objectKey?: string;
  filename?: string;
  contentType?: string;
  sizeBytes?: number;
  removed?: boolean;
  /** What the virus scanner said of it; absent for a file from before scanning began. */
  scan?: ScanMark;
}

export { humanSize };

export const REMOVED_BY_SENDER = 'File removed by the sender';

/** In its place once its sender removed it: nothing to open or save. */
export function RemovedAttachment() {
  return (
    <span
      data-testid="attachment-removed"
      className="inline-flex max-w-full items-center gap-2 rounded-lg border border-dashed border-border bg-background px-3 py-2 text-sm italic text-muted-foreground"
    >
      <FileX className="h-4 w-4 shrink-0" aria-hidden="true" />
      {REMOVED_BY_SENDER}
    </span>
  );
}

/** Who sent a file and when, shown beside it when it is open full size. */
export interface SentBy {
  name?: string;
  /** An ISO time. */
  at?: string;
  /** Sent by the person looking, so a program's warning does not tell them to trust themselves. */
  mine?: boolean;
}

/**
 * The file in its place, with its menu: Download, Save to Drive for a member
 * who can open it (`saveTo`, never a guest), and Remove file for the person
 * who sent it (`onRemove`), which asks first and cannot be undone.
 *
 * A picture opens in the viewer of the place around it (an `ImageGallery`),
 * stepping through that place's other pictures; outside one it opens alone.
 */
export function AttachmentChip({
  attachment,
  onRemove,
  saveTo,
  from,
}: {
  attachment: Attachment;
  onRemove?: () => Promise<void>;
  saveTo?: SaveSource | SaveAction;
  from?: SentBy;
}) {
  const inGallery = useInGallery();
  if (attachment.removed) return <RemovedAttachment />;
  const file: StoredFile = {
    id: attachment.id,
    objectKey: attachment.objectKey ?? attachment.id,
    filename: attachment.filename ?? '',
    contentType: attachment.contentType ?? '',
    sizeBytes: attachment.sizeBytes ?? 0,
    scan: attachment.scan ?? null,
  };
  // Where the menu sits: over a picture's top-right corner, as its Download
  // does; on a phone over the end of a file's chip, so the name keeps the
  // room; beside a voice note or a video, which have their own controls.
  const media = file.contentType.startsWith('audio/') || file.contentType.startsWith('video/');
  const placement: MenuPlacement = file.contentType.startsWith('image/') ? 'image' : media ? 'beside' : 'phone-inside';
  return (
    <span className={cn('group/chip relative inline-flex max-w-full items-start', placement === 'beside' ? 'gap-1' : 'gap-1 max-sm:gap-0', placement === 'image' && 'gap-0')}>
      <span className={cn('min-w-0 max-w-full', placement === 'phone-inside' && 'max-sm:[&>*]:pr-9')}>
        {inGallery || !file.contentType.startsWith('image/') ? (
          <StoredFileChip attachment={file} from={from} />
        ) : (
          <ImageGallery>
            <StoredFileChip attachment={file} from={from} />
          </ImageGallery>
        )}
      </span>
      <FileMenu file={file} onRemove={onRemove} saveTo={saveTo} from={from?.mine ? false : from?.name} placement={placement} />
    </span>
  );
}

/**
 * The question before a sender takes a file out of its conversation, the same
 * wherever it is asked: in the conversation or in Drive's Shared in
 * conversations.
 */
export function RemoveFileDialog({
  open,
  filename,
  busy,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  filename: string;
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog open={open} onOpenChange={(next) => !busy && !next && onCancel()}>
      <DialogContent role="alertdialog" className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">Remove {filename} from this conversation?</DialogTitle>
          <DialogDescription>
            Nobody will be able to open it, and it will no longer count towards your storage. This cannot be undone.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={onConfirm} disabled={busy}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Remove
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

interface StoredFile {
  id: string;
  objectKey: string;
  filename: string;
  contentType: string;
  sizeBytes: number;
  scan: ScanMark;
}

/** Where a file's menu button sits against the file. */
type MenuPlacement = 'beside' | 'phone-inside' | 'image';

const MENU_PLACEMENT: Record<MenuPlacement, string> = {
  beside: 'self-center',
  // Beside the chip on a laptop; over its end on a phone, inside its border.
  'phone-inside': 'self-center max-sm:absolute max-sm:right-1 max-sm:top-1/2 max-sm:-translate-y-1/2 max-sm:active:-translate-y-1/2',
  // Over the picture's top-right corner, where its Download also sits.
  image: 'absolute right-1.5 top-1.5 bg-black/60 text-white hover:bg-black/75 hover:text-white',
};

function FileMenu({
  file,
  onRemove,
  saveTo,
  from,
  placement = 'beside',
}: {
  file: StoredFile;
  onRemove?: () => Promise<void>;
  saveTo?: SaveSource | SaveAction;
  from?: string | null | false;
  placement?: MenuPlacement;
}) {
  const toast = useToast();
  const links = useFileLinks();
  const risky = useRiskyDownload();
  const [asking, setAsking] = useState(false);
  const [removing, setRemoving] = useState(false);
  const saving = useSaveToDrive(saveTo, file.filename);

  const remove = async () => {
    if (!onRemove) return;
    setRemoving(true);
    try {
      await onRemove();
      setAsking(false);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove that file.'));
    } finally {
      setRemoving(false);
    }
  };

  return (
    <>
      {/* Not modal: a confirmation opened from it must not inherit a page that ignores the pointer. */}
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            aria-label={`More actions for ${file.filename}`}
            title="More actions"
            className={cn(
              'size-7 px-0 opacity-70 transition-opacity hover:opacity-100 focus-visible:opacity-100 group-hover/chip:opacity-100 data-[state=open]:opacity-100 [@media(hover:none)]:opacity-100',
              placement === 'image' ? '' : 'bg-background/80 text-muted-foreground hover:bg-accent hover:text-foreground',
              MENU_PLACEMENT[placement]
            )}
          >
            <EllipsisVertical aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            onSelect={() => {
              risky.guard(
                file.filename,
                () =>
                  downloadAttachment(file.objectKey, file.filename, links).catch((err) =>
                    toast.error(apiErrorMessage(err, 'Could not download that file.'))
                  ),
                from,
                file.scan
              );
            }}
          >
            <Download className="mr-2 h-4 w-4" aria-hidden="true" />
            Download
          </DropdownMenuItem>
          {saveTo && (
            <DropdownMenuItem onSelect={saving.start}>
              <HardDrive className="mr-2 h-4 w-4" aria-hidden="true" />
              Save to Drive
            </DropdownMenuItem>
          )}
          {onRemove && (
            <DropdownMenuItem className="text-destructive focus:text-destructive" onSelect={() => setAsking(true)}>
              <Trash className="mr-2 h-4 w-4" aria-hidden="true" />
              Remove file
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {onRemove && (
        <RemoveFileDialog
          open={asking}
          filename={file.filename}
          busy={removing}
          onCancel={() => setAsking(false)}
          onConfirm={() => void remove()}
        />
      )}
      {saving.element}
      {risky.element}
    </>
  );
}

/**
 * One stored file.
 *
 * A picture shows itself, because a filename tells you nothing about what is in
 * it, and opens full size when clicked. A PDF opens to be read where it was
 * sent. Anything else is a row you can download, and pictures and PDFs have a
 * download button of their own. URLs are fetched when needed rather than up front: they are
 * presigned and expire.
 */
function StoredFileChip({ attachment, from }: { attachment: StoredFile; from?: SentBy }) {
  const risky = useRiskyDownload();
  return (
    <>
      <StoredFileBody attachment={attachment} from={from} guard={risky.guard} />
      {risky.element}
    </>
  );
}

function StoredFileBody({
  attachment,
  from,
  guard,
}: {
  attachment: StoredFile;
  from?: SentBy;
  guard: ReturnType<typeof useRiskyDownload>['guard'];
}) {
  const toast = useToast();
  const links = useFileLinks();
  const [busy, setBusy] = useState(false);
  const [thumbnail, setThumbnail] = useState('');
  const [reading, setReading] = useState<ViewedPdf | null>(null);
  const galleryId = useId();
  const anchor = useRef<HTMLButtonElement>(null);

  const isImage = attachment.contentType.startsWith('image/');
  const isAudio = attachment.contentType.startsWith('audio/');
  const isVideo = attachment.contentType.startsWith('video/');
  // Played where it was sent, like a picture is shown: voice and video messages
  // are the point, not a file to fetch.
  const playable = isAudio || isVideo;
  const isPdf = !isImage && !playable && isPdfFile(attachment);
  // Among the pictures of the place around it, where it stands on the screen.
  const enlarge = useGalleryImage(
    isImage
      ? {
          id: galleryId,
          objectKey: attachment.objectKey,
          filename: attachment.filename,
          url: thumbnail || undefined,
          sender: from?.name,
          sentAt: from?.at,
          downloadFrom: from?.mine ? false : from?.name,
          scan: attachment.scan,
        }
      : null,
    anchor
  );

  // The type a file was sent with is the sender's word, so even a "picture"
  // asks first when its name says it is a program.
  const download = () =>
    guard(
      attachment.filename,
      () =>
        downloadAttachment(attachment.objectKey, attachment.filename, links).catch((err) =>
          toast.error(apiErrorMessage(err, 'Could not download that file.'))
        ),
      from?.mine ? false : from?.name,
      attachment.scan
    );

  // A picture is fetched as soon as it is on screen: showing a button that
  // says "image.png" and making somebody click it to find out what it is
  // wastes the one thing a picture is good at.
  useEffect(() => {
    if (!(isImage || playable) || thumbnail) return;
    let cancelled = false;
    (async () => {
      try {
        const url = await links({ objectKey: attachment.objectKey, filename: attachment.filename }, true);
        if (!cancelled) setThumbnail(url);
      } catch {
        // Falls back to the row below, which can still be downloaded.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [isImage, playable, thumbnail, attachment.objectKey, attachment.filename, links]);

  const open = async () => {
    // Read where it was sent, rather than downloaded to be read somewhere else.
    if (isPdf) {
      setReading({ objectKey: attachment.objectKey, filename: attachment.filename, scan: attachment.scan });
      return;
    }
    // A picture opens at once and fetches what it needs inside the viewer.
    if (isImage && enlarge) {
      enlarge();
      return;
    }
    // A program or a script is saved only once its warning has been read.
    guard(attachment.filename, () => void saveWithSpinner(), from?.mine ? false : from?.name, attachment.scan);
  };

  const saveWithSpinner = async () => {
    setBusy(true);
    try {
      // Saved where you are rather than opened in a new tab: a tab opened
      // once the address has come back is no longer the click's, and
      // browsers, phones and the installed app above all, block it as a
      // popup without a word, so the file simply never arrived.
      await downloadAttachment(attachment.objectKey, attachment.filename, links);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not download that file.'));
    } finally {
      setBusy(false);
    }
  };

  if (playable && thumbnail) {
    return isAudio ? (
      <VoicePlayer src={thumbnail} id={attachment.objectKey} filename={attachment.filename} onDownload={download} />
    ) : (
      <VideoNotePlayer src={thumbnail} filename={attachment.filename} onDownload={download} />
    );
  }

  // Waiting for its address, a voice or video message keeps its shape.
  if (playable && !thumbnail) {
    return isAudio ? (
      <span className="flex h-[3.25rem] w-[17rem] max-w-full items-center gap-2.5 rounded-2xl border border-border/70 bg-background px-2 shadow-sm" aria-hidden="true">
        <span className="h-9 w-9 shrink-0 animate-pulse rounded-full bg-muted" />
        <span className="h-3 flex-1 animate-pulse rounded-full bg-muted" />
      </span>
    ) : (
      <span className="block aspect-square w-60 max-w-full animate-pulse rounded-2xl border border-border/70 bg-muted" aria-hidden="true" />
    );
  }

  if (isImage && thumbnail) {
    return (
      <span className="group/attachment relative inline-block max-w-full">
        <Button
          ref={anchor}
          variant="ghost"
          onClick={open}
          className="group/image h-auto overflow-hidden rounded-lg border border-border p-0 hover:bg-transparent"
          aria-label={`Open ${attachment.filename}`}
        >
          <img
            src={thumbnail}
            alt={attachment.filename}
            className="max-h-48 min-h-24 min-w-24 max-w-full bg-muted object-contain"
          />
          <span className="pointer-events-none absolute inset-0 flex items-center justify-center bg-black/0 transition-colors group-hover/image:bg-black/20" />
        </Button>
        {/* Saving it without opening it first, as for any other file. */}
        <Button
          type="button"
          variant="ghost"
          onClick={download}
          aria-label={`Download ${attachment.filename}`}
          title="Download"
          className="absolute right-10 top-1.5 size-7 bg-black/60 px-0 text-white opacity-0 transition-opacity hover:bg-black/75 hover:text-white focus:opacity-100 group-hover/attachment:opacity-100 group-hover/chip:opacity-100 [@media(hover:none)]:opacity-100 [&_svg]:size-3.5"
        >
          <Download aria-hidden="true" />
        </Button>
      </span>
    );
  }

  const row = (
    <Button
      ref={isImage ? anchor : undefined}
      variant="ghost"
      onClick={open}
      disabled={busy}
      className={cn(
        'h-auto min-w-0 justify-start font-normal disabled:opacity-100',
        isPdf
          ? 'rounded-none py-2 pl-3 pr-2 text-left text-sm hover:bg-accent'
          : 'max-w-full rounded-lg border border-border bg-background px-3 py-2 text-left text-sm text-foreground hover:bg-accent'
      )}
      aria-label={isPdf ? `Open ${attachment.filename}` : undefined}
    >
      {busy ? (
        <LoaderCircle className="h-4 w-4 shrink-0 animate-spin" aria-hidden="true" />
      ) : isImage ? (
        <ImageIcon className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      ) : (
        <FileText className={isPdf ? 'h-4 w-4 shrink-0 text-destructive' : 'h-4 w-4 shrink-0 text-muted-foreground'} aria-hidden="true" />
      )}
      <span className="max-w-40 truncate max-sm:line-clamp-2 max-sm:whitespace-normal max-sm:break-anywhere">{attachment.filename}</span>
      <span className="shrink-0 text-xs text-muted-foreground max-sm:hidden">{humanSize(attachment.sizeBytes)}</span>
      {/* A hint that a click saves it; on a phone the name needs the room more. */}
      {!isPdf && <Download className="!size-3.5 shrink-0 text-muted-foreground max-sm:hidden" aria-hidden="true" />}
    </Button>
  );

  if (isPdf) {
    return (
      <>
        <span className="flex max-w-full items-stretch overflow-hidden rounded-lg border border-border bg-background text-foreground">
          {row}
          <Button
            type="button"
            variant="ghost"
            onClick={download}
            aria-label={`Download ${attachment.filename}`}
            title="Download"
            className="h-auto rounded-none border-l border-border px-2.5 text-muted-foreground hover:bg-accent hover:text-foreground max-sm:hidden [&_svg]:size-3.5"
          >
            <Download aria-hidden="true" />
          </Button>
        </span>
        <PdfViewer file={reading} onClose={() => setReading(null)} />
      </>
    );
  }

  return row;
}
