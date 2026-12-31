import { useEffect, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Download, File as FileIcon, LoaderCircle, X } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { ImageLightbox } from '@/features/files/ImageLightbox';
import { PdfViewer } from '@/features/files/PdfViewer';
import { formatBytes } from '@/features/storage/storage';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { downloadAttachment } from '@/features/files/download';
import { useFileLinks } from '@/features/files/fileLinks';
import { useRiskyDownload } from '@/features/files/RiskyDownload';
import { VirusUnscanned } from '@/features/files/VirusUnscanned';
import type { DriveItem } from './api';
import { picturesOf, viewerFor } from './drive';

/**
 * A file's address to show it in place, fetched once and kept while it works.
 * The links come from the page around the viewer: Drive's own by item id, or
 * Shared in conversations' by the file sent.
 */
function useInlineLink(item: DriveItem, enabled: boolean) {
  const links = useFileLinks();
  return useQuery({
    queryKey: ['drive', 'link', item.id, 'inline'],
    queryFn: () => links({ objectKey: item.id, filename: item.name }, true),
    enabled,
    // The link works for an hour; a fresh one is asked for well before that.
    staleTime: 30 * 60 * 1000,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

/** Saves a file, after a warning naming its owner when it is a program or a script; render `element`. */
function useDownload() {
  const toast = useToast();
  const links = useFileLinks();
  const risky = useRiskyDownload();
  const download = (item: DriveItem) =>
    risky.guard(
      item.name,
      () => downloadAttachment(item.id, item.name, links).catch((err) => toast.error(apiErrorMessage(err, 'Could not download that file.'))),
      item.role === 'owner' ? false : item.ownerName,
      item.scan
    );
  return { download, element: risky.element };
}

/** Audio or video, played over the page. */
function MediaViewer({ item, kind, onClose }: { item: DriveItem; kind: 'audio' | 'video'; onClose: () => void }) {
  const { data: url, isError } = useInlineLink(item, true);
  const { download, element: warning } = useDownload();

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', onKey);
      document.body.style.overflow = previousOverflow;
    };
  }, [onClose]);

  return (
    <div className="fixed inset-0 z-[100] flex flex-col bg-black/90" role="dialog" aria-modal="true" aria-label={item.name}>
      <div className="flex items-center gap-2 p-3">
        <span className="min-w-0 flex-1 truncate text-sm text-white/90">{item.name}</span>
        <Button variant="secondary" size="sm" onClick={() => void download(item)}>
          <Download className="h-4 w-4 sm:mr-2" aria-hidden="true" />
          <span className="hidden sm:inline">Download</span>
          <span className="sr-only sm:hidden">Download</span>
        </Button>
        <Button variant="secondary" size="icon" onClick={onClose} aria-label="Close">
          <X className="h-4 w-4" />
        </Button>
      </div>
      <VirusUnscanned scan={item.scan} onDark className="px-3 pb-1" />
      <div className="flex min-h-0 flex-1 items-center justify-center p-4" onClick={onClose}>
        {isError ? (
          <p className="text-sm text-white/90">This file could not be opened.</p>
        ) : !url ? (
          <LoaderCircle className="h-8 w-8 animate-spin text-white/80" aria-label="Opening the file" />
        ) : kind === 'video' ? (
          <video src={url} controls playsInline className="max-h-full max-w-full rounded-md bg-black" onClick={(e) => e.stopPropagation()} />
        ) : (
          <audio src={url} controls className="w-full max-w-md" onClick={(e) => e.stopPropagation()} />
        )}
      </div>
      {warning}
    </div>
  );
}

/** Anything not shown in place: what it is, and Download. */
function FilePanel({ item, onClose }: { item: DriveItem; onClose: () => void }) {
  const { download, element: warning } = useDownload();
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="break-anywhere pr-6">{item.name}</DialogTitle>
          <DialogDescription>This kind of file is not shown here. Download it to open it.</DialogDescription>
        </DialogHeader>
        <VirusUnscanned scan={item.scan} />
        <div data-testid="drive-file-panel" className="flex min-w-0 items-start gap-3">
          <FileIcon className="mt-0.5 h-8 w-8 shrink-0 text-muted-foreground" aria-hidden="true" />
          <dl className="min-w-0 flex-1 space-y-1 text-sm">
            <div>
              <dt className="sr-only">Name</dt>
              <dd className="break-anywhere font-medium">{item.name}</dd>
            </div>
            <div className="flex gap-2">
              <dt className="text-muted-foreground">Size</dt>
              <dd>{formatBytes(item.sizeBytes)}</dd>
            </div>
            <div className="flex gap-2">
              <dt className="text-muted-foreground">Owner</dt>
              <dd className="break-anywhere">{item.ownerName}</dd>
            </div>
          </dl>
          <Button onClick={() => void download(item)} className="shrink-0">
            <Download className="mr-2 h-4 w-4" aria-hidden="true" />
            Download
          </Button>
        </div>
        {/* Inside this dialog, so the warning layers over it rather than behind its focus trap. */}
        {warning}
      </DialogContent>
    </Dialog>
  );
}

/**
 * A picture, with left and right through the other pictures of the list it was
 * opened from, in the order the list is sorted. One the list does not hold
 * (opened by its link alone) is shown on its own.
 */
function PictureViewer({
  item,
  siblings,
  onClose,
  onGo,
}: {
  item: DriveItem;
  siblings: DriveItem[];
  onClose: () => void;
  onGo: (id: string) => void;
}) {
  const images = useMemo(() => {
    const pictures = picturesOf(siblings);
    const listed = pictures.some((p) => p.id === item.id) ? pictures : picturesOf([item]);
    // Who put it there and when, under its name, as a picture in a conversation shows who sent it.
    return listed.map((p) => ({
      id: p.id,
      objectKey: p.id,
      filename: p.name,
      sender: p.updatedByName || p.ownerName,
      sentAt: p.updatedAt,
      downloadFrom: p.role === 'owner' ? (false as const) : p.ownerName,
      scan: p.scan,
    }));
  }, [siblings, item]);

  return <ImageLightbox images={images} currentId={item.id} onGo={onGo} onClose={onClose} />;
}

/** A Drive file opened where it is, in the viewer its kind needs. */
export function FileViewer({
  item,
  siblings,
  onClose,
  onGo,
}: {
  item: DriveItem;
  siblings: DriveItem[];
  onClose: () => void;
  onGo: (id: string) => void;
}) {
  const viewer = viewerFor(item.name);
  const pdf = useMemo(() => ({ objectKey: item.id, filename: item.name, scan: item.scan }), [item.id, item.name, item.scan]);
  switch (viewer) {
    case 'image':
      return <PictureViewer item={item} siblings={siblings} onClose={onClose} onGo={onGo} />;
    case 'pdf':
      return <PdfViewer file={pdf} onClose={onClose} />;
    case 'video':
    case 'audio':
      return <MediaViewer item={item} kind={viewer} onClose={onClose} />;
    default:
      return <FilePanel item={item} onClose={onClose} />;
  }
}
