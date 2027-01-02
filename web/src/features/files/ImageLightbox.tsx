import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { ChevronLeft, ChevronRight, Download, ImageOff, LoaderCircle, X } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { cn } from '@/shared/utils/cn';
import { downloadAttachment } from './download';
import { useFileLinks } from './fileLinks';
import { useRiskyDownload } from './RiskyDownload';
import { VirusUnscanned } from './VirusUnscanned';
import { galleryPosition, positionLabel, swipeStep, toFetch, type GalleryImage } from './gallery';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';

export type { GalleryImage };

/** What is known of a picture's viewing address. */
type Link = { status: 'ready'; url: string } | { status: 'error' };

function sentLine(image: GalleryImage): string {
  const when = image.sentAt ? new Date(image.sentAt) : null;
  const at =
    when && !Number.isNaN(when.getTime())
      ? when.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
      : '';
  return [image.sender, at].filter(Boolean).join(' · ');
}

/**
 * A picture at full size, over the page, with the other pictures of the place
 * it was opened from either side of it.
 *
 * A thumbnail is enough to know a picture is there and not enough to read
 * anything in it, so it opens; and once it is open, the next one is a step
 * away rather than a close and another click. Stepping does not wrap round:
 * at either end its arrow is simply not there. Downloading is separate from
 * viewing because the two want different URLs: one is served inline, the other
 * with a name and a disposition that makes the browser save it.
 *
 * Addresses are presigned and fetched as they are needed: the picture shown,
 * then the ones either side of it, never every picture of a long chat at once.
 *
 * It is a dialog layer of its own, put at the end of the page rather than where
 * it was opened. Drawn in place it took a message list's spacing as a margin,
 * sitting four pixels down with the page showing above it, and inside another
 * dialog (a channel's Recent files) it filled only that dialog's box while
 * Escape closed both. As its own layer it covers the screen wherever it was
 * opened from, keeps focus inside, stops the page behind scrolling, and Escape
 * closes it alone, handing focus back to where it was. It goes on the page it
 * was opened on, which in a call popped out into a window of its own is that
 * window's, not the tab's.
 */
export function ImageLightbox({
  images,
  currentId,
  onGo,
  onClose,
}: {
  /** The place's pictures in the order they are on the screen. */
  images: readonly GalleryImage[];
  currentId: string;
  onGo: (id: string) => void;
  onClose: () => void;
}) {
  const toast = useToast();
  const links = useFileLinks();
  const risky = useRiskyDownload();
  const dialogRef = useRef<HTMLDivElement>(null);
  // The page it was opened on, found from a marker left where it was opened.
  const [page, setPage] = useState<HTMLElement | null>(null);
  const marker = useCallback((node: HTMLSpanElement | null) => {
    if (node) setPage(node.ownerDocument.body);
  }, []);
  const [fetched, setFetched] = useState<Record<string, Link>>({});
  const [broken, setBroken] = useState<Record<string, true>>({});
  const [loaded, setLoaded] = useState<Record<string, true>>({});
  const asked = useRef(new Set<string>());
  const swipe = useRef<{ x: number; y: number } | null>(null);
  const swiped = useRef(false);

  const ids = useMemo(() => images.map((i) => i.id), [images]);
  const position = galleryPosition(ids, currentId);
  const image = position.index >= 0 ? images[position.index] : null;
  const { previous, next } = position;

  // The address of the picture shown and of the ones either side, each asked
  // for once. A neighbour's picture is loaded too, so stepping to it is instant.
  useEffect(() => {
    const preload = (url: string) => {
      const img = new Image();
      img.src = url;
    };
    for (const id of toFetch(ids, currentId)) {
      const wanted = images.find((i) => i.id === id);
      if (!wanted) continue;
      if (wanted.url) {
        if (id !== currentId) preload(wanted.url);
        continue;
      }
      const key = wanted.objectKey;
      if (asked.current.has(key)) continue;
      asked.current.add(key);
      links({ objectKey: key, filename: wanted.filename }, true).then(
        (url) => {
          setFetched((all) => ({ ...all, [key]: { status: 'ready', url } }));
          if (id !== currentId) preload(url);
        },
        () => setFetched((all) => ({ ...all, [key]: { status: 'error' } }))
      );
    }
  }, [ids, images, currentId, links]);

  // The arrow keys step. Escape, keeping Tab inside and handing focus back are
  // the dialog's own. The page is listened to rather than the viewer, which
  // reaches it a moment after this first runs.
  useEffect(() => {
    const doc = page?.ownerDocument;
    if (!doc) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowRight' && next) {
        e.preventDefault();
        onGo(next);
      } else if (e.key === 'ArrowLeft' && previous) {
        e.preventDefault();
        onGo(previous);
      }
    };
    doc.addEventListener('keydown', onKey);
    return () => doc.removeEventListener('keydown', onKey);
  }, [page, next, previous, onGo]);

  // At an end its arrow goes; focus that was on it stays in the viewer.
  useEffect(() => {
    const dialog = dialogRef.current;
    if (dialog && !dialog.contains(dialog.ownerDocument.activeElement)) dialog.focus();
  }, [currentId, previous, next]);

  if (!image) return null;

  const link = image.url ? ({ status: 'ready', url: image.url } as const) : fetched[image.objectKey];
  const failed = link?.status === 'error' || !!broken[image.id];
  const url = link?.status === 'ready' ? link.url : null;
  const showing = !failed && !!url && !!loaded[image.id];
  const sent = sentLine(image);
  const many = position.total > 1;
  const where = positionLabel(position);

  // A picture's name can still say it is a program, so its download asks first
  // as any other would, naming who sent it, or nobody for your own.
  const download = () =>
    risky.guard(
      image.filename,
      () =>
        downloadAttachment(image.objectKey, image.filename, links).catch((err) =>
          toast.error(apiErrorMessage(err, 'Could not download that file.'))
        ),
      image.downloadFrom ?? image.sender,
      image.scan
    );

  const step = (to: string | null) => (e: MouseEvent) => {
    e.stopPropagation();
    if (to) onGo(to);
  };

  const arrow =
    'absolute top-1/2 z-10 -translate-y-1/2 active:-translate-y-1/2 rounded-full bg-black/45 px-0 text-white ring-1 ring-white/20 ring-offset-0 backdrop-blur-sm transition-colors hover:bg-black/70 hover:text-white focus-visible:ring-2 focus-visible:ring-white focus-visible:ring-offset-0 size-9 sm:size-11 [&_svg]:size-5 sm:[&_svg]:size-6';

  return (
    <>
      <span ref={marker} hidden />
      {page && (
        <DialogPrimitive.Root open onOpenChange={(open) => !open && onClose()}>
          <DialogPrimitive.Portal container={page}>
            <DialogPrimitive.Content
              ref={dialogRef}
              className="fixed inset-0 z-[100] flex flex-col bg-black outline-none"
              aria-label={image.filename}
              aria-describedby={undefined}
              tabIndex={-1}
              data-testid="image-lightbox"
              // The viewer takes focus rather than Download, so the arrow keys step at once.
              onOpenAutoFocus={(e) => {
                e.preventDefault();
                dialogRef.current?.focus();
              }}
            >
              <div className="flex items-center gap-2 p-3">
                <div className="min-w-0 flex-1">
                  <div className="flex min-w-0 items-baseline gap-2 text-sm">
                    <DialogPrimitive.Title asChild>
                      <span className="min-w-0 truncate text-white/90" data-testid="lightbox-filename">
                        {image.filename}
                      </span>
                    </DialogPrimitive.Title>
                    {many && (
                      <span className="shrink-0 tabular-nums text-white/60" data-testid="lightbox-position">
                        {where}
                      </span>
                    )}
                  </div>
                  {sent && (
                    <p className="truncate text-xs text-white/60" data-testid="lightbox-sent">
                      {sent}
                    </p>
                  )}
                </div>
                {/* Square on a phone, and as tall as Close beside it everywhere. */}
                <Button variant="secondary" size="sm" className="w-9 shrink-0 px-0 sm:w-auto sm:px-3" onClick={download}>
                  <Download className="h-4 w-4 sm:mr-2" aria-hidden="true" />
                  <span className="hidden sm:inline">Download</span>
                  <span className="sr-only sm:hidden">Download</span>
                </Button>
                <Button variant="secondary" size="icon" className="h-9 w-9 shrink-0" onClick={onClose} aria-label="Close">
                  <X className="h-4 w-4" />
                </Button>
              </div>

              <VirusUnscanned scan={image.scan} onDark className="px-3 pb-1" />

              {/* Said once the picture changes, without taking over from what is being read. */}
              <p className="sr-only" aria-live="polite" aria-atomic="true">
                {many ? `Image ${where}: ${image.filename}` : ''}
              </p>

              {/* Clicking the space around the picture closes it; clicking the picture
                  itself does not, so a mis-aimed tap does not dismiss what you opened.
                  A finger swiped across steps, as on any phone; up and down and
                  pinching stay the browser's. On a phone the arrows are small and sit
                  on the edges, since the picture needs every pixel of the width; on a
                  laptop they have room of their own beside it. */}
              <div
                className="relative flex min-h-0 flex-1 items-center [touch-action:pan-y_pinch-zoom] justify-center px-2 pb-4 pt-1 sm:px-16"
                data-testid="lightbox-stage"
                onPointerDown={(e) => {
                  swiped.current = false;
                  swipe.current = e.pointerType === 'mouse' ? null : { x: e.clientX, y: e.clientY };
                }}
                onPointerUp={(e) => {
                  const start = swipe.current;
                  swipe.current = null;
                  if (!start) return;
                  const way = swipeStep(e.clientX - start.x, e.clientY - start.y);
                  if (!way) return;
                  swiped.current = true;
                  const to = way === 'next' ? next : previous;
                  if (to) onGo(to);
                }}
                onPointerCancel={() => {
                  swipe.current = null;
                }}
                onClick={() => {
                  if (swiped.current) {
                    swiped.current = false;
                    return;
                  }
                  onClose();
                }}
              >
                {failed ? (
                  <div
                    className="flex max-w-[15rem] flex-col items-center gap-3 text-center text-sm text-white/90 sm:max-w-xs"
                    data-testid="lightbox-error"
                    onClick={(e) => e.stopPropagation()}
                  >
                    <ImageOff className="h-8 w-8 text-white/70" aria-hidden="true" />
                    <p>This image could not be opened. It may have been removed.</p>
                  </div>
                ) : (
                  <>
                    {url && (
                      <img
                        key={image.id}
                        src={url}
                        alt={image.filename}
                        draggable={false}
                        className={cn(
                          'max-h-full max-w-full select-none object-contain transition-opacity duration-150',
                          showing ? 'opacity-100' : 'opacity-0'
                        )}
                        onLoad={() => setLoaded((all) => ({ ...all, [image.id]: true }))}
                        onError={() => setBroken((all) => ({ ...all, [image.id]: true }))}
                        onClick={(e) => e.stopPropagation()}
                      />
                    )}
                    {!showing && (
                      <span className="pointer-events-none absolute inset-0 flex items-center justify-center">
                        <LoaderCircle
                          className="h-8 w-8 animate-spin text-white/80"
                          role="img"
                          aria-label="Loading image"
                          data-testid="lightbox-loading"
                        />
                      </span>
                    )}
                  </>
                )}

                {previous && (
                  <Button type="button" variant="ghost" aria-label="Previous image" className={cn(arrow, 'left-1.5 sm:left-3')} onClick={step(previous)}>
                    <ChevronLeft aria-hidden="true" />
                  </Button>
                )}
                {next && (
                  <Button type="button" variant="ghost" aria-label="Next image" className={cn(arrow, 'right-1.5 sm:right-3')} onClick={step(next)}>
                    <ChevronRight aria-hidden="true" />
                  </Button>
                )}
              </div>
              {/* Inside the viewer, so the warning layers over it and keeps focus there. */}
              {risky.element}
            </DialogPrimitive.Content>
          </DialogPrimitive.Portal>
        </DialogPrimitive.Root>
      )}
    </>
  );
}
