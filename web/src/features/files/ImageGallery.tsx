import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react';
import { ImageLightbox } from './ImageLightbox';
import { inScreenOrder, type GalleryImage } from './gallery';

interface Registered extends GalleryImage {
  element: Element | null;
}

interface Gallery {
  /** Puts a picture among the place's pictures; the returned function takes it out. */
  register: (image: Registered) => () => void;
  /** Opens the viewer on one of them. */
  open: (id: string) => void;
}

const GalleryContext = createContext<Gallery | null>(null);

/**
 * The pictures of one place, a conversation, a task's comments, a meeting's
 * chat, stepped through in one viewer.
 *
 * Each picture on the page puts itself here as it appears and takes itself out
 * as it goes, so the place never has to list them: whatever is loaded is in,
 * and a page of older messages fetched later simply joins. They are ordered as
 * they stand on the screen, read off the page itself when the viewer opens and
 * whenever a picture comes or goes while it is open; the picture being looked
 * at is followed by its id, so one arriving above it moves the count and not
 * the picture. There is one viewer for the place, open on one picture at a time.
 */
export function ImageGallery({ children }: { children: ReactNode }) {
  const entries = useRef(new Map<string, Registered>());
  const shownRef = useRef<string | null>(null);
  const [shown, setShown] = useState<string | null>(null);
  const [images, setImages] = useState<GalleryImage[]>([]);

  const snapshot = useCallback(
    () => inScreenOrder([...entries.current.values()]).map(({ element: _element, ...image }) => image),
    []
  );

  // While it is open: a picture that came or went changes the list, unless it
  // was the one on screen, which stays until somebody steps away from it.
  const refresh = useCallback(() => {
    const current = shownRef.current;
    if (!current) return;
    const next = snapshot();
    if (next.some((i) => i.id === current)) setImages(next);
  }, [snapshot]);

  const go = useCallback((id: string | null) => {
    shownRef.current = id;
    setShown(id);
  }, []);

  const gallery = useMemo<Gallery>(
    () => ({
      register: (image) => {
        entries.current.set(image.id, image);
        refresh();
        return () => {
          if (entries.current.get(image.id) === image) entries.current.delete(image.id);
          refresh();
        };
      },
      open: (id) => {
        setImages(snapshot());
        go(id);
      },
    }),
    [refresh, snapshot, go]
  );

  const close = useCallback(() => go(null), [go]);

  return (
    <GalleryContext.Provider value={gallery}>
      {children}
      {shown && <ImageLightbox images={images} currentId={shown} onGo={go} onClose={close} />}
    </GalleryContext.Provider>
  );
}

/** Whether a gallery is already around: a picture outside one brings its own. */
export function useInGallery(): boolean {
  return useContext(GalleryContext) !== null;
}

/**
 * Puts a picture into the gallery around it while it is on the page, found on
 * the screen by `element`. Returns how to open the viewer on it, or nothing
 * when there is no gallery.
 */
export function useGalleryImage(image: GalleryImage | null, element: RefObject<Element | null>): (() => void) | null {
  const gallery = useContext(GalleryContext);
  const id = image?.id;
  const objectKey = image?.objectKey;
  const filename = image?.filename;
  const url = image?.url;
  const sender = image?.sender;
  const sentAt = image?.sentAt;
  const downloadFrom = image?.downloadFrom;
  const scan = image?.scan;

  useEffect(() => {
    if (!gallery || !id || objectKey === undefined || filename === undefined) return;
    return gallery.register({ id, objectKey, filename, url, sender, sentAt, downloadFrom, scan, element: element.current });
    // The element is read as the picture is put in; it is put in again when
    // its thumbnail arrives, which is when the element changes.
  }, [gallery, id, objectKey, filename, url, sender, sentAt, downloadFrom, scan, element]);

  return useMemo(() => (gallery && id ? () => gallery.open(id) : null), [gallery, id]);
}
