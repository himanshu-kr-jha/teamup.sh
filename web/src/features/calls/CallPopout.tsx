import { useCallback, useEffect, useRef, useState } from 'react';
import { PictureInPicture2 } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { cn } from '@/shared/utils/cn';
import { dressLike, keepPopoutSize, popoutSupported, savedPopoutSize } from './popout';

// The call floating over other tabs and apps, in a window of its own that the
// browser keeps on top (popout.ts). It opens by itself when you leave the tab in
// a call, as when you start presenting another tab, and from a button any time.
// The browser closes it when you come back to the tab; the call is then back here.

/**
 * The call's floating window while it is open, and the ways to open and close it.
 * Mounted once per call: leaving the call closes the window with it.
 */
export function useCallPopout(title: string) {
  const [supported] = useState(() => popoutSupported());
  const [win, setWin] = useState<Window | null>(null);
  const opening = useRef(false);

  const popOut = useCallback(async () => {
    const pip = window.documentPictureInPicture;
    if (!pip || opening.current) return;
    if (pip.window) return;
    opening.current = true;
    try {
      const next = await pip.requestWindow(savedPopoutSize());
      const undress = dressLike(document, next.document);
      next.document.body.style.margin = '0';
      next.addEventListener(
        'pagehide',
        () => {
          keepPopoutSize({ width: next.innerWidth, height: next.innerHeight });
          undress();
          setWin(null);
        },
        { once: true }
      );
      setWin(next);
    } catch {
      // Refused: no click to open it with, or another one already open. The
      // call stays in the tab, as it was.
    } finally {
      opening.current = false;
    }
  }, []);

  const bringBack = useCallback(() => {
    win?.close();
  }, [win]);

  // Named in the browser's own bar on the window, as the tab would be.
  useEffect(() => {
    if (win) win.document.title = title || 'TeamUp call';
  }, [win, title]);

  // Leaving the call closes its window.
  useEffect(() => () => win?.close(), [win]);

  // Leaving the tab in a call opens it by itself: Chrome asks a page that is
  // using the camera or microphone, through this handler, when you switch tabs.
  useEffect(() => {
    if (!supported || !('mediaSession' in navigator)) return;
    const session = navigator.mediaSession as MediaSession & {
      setActionHandler(action: string, handler: (() => void) | null): void;
    };
    try {
      session.setActionHandler('enterpictureinpicture', () => void popOut());
    } catch {
      // A browser without the action: only the button opens it.
      return;
    }
    return () => {
      try {
        session.setActionHandler('enterpictureinpicture', null);
      } catch {
        // Nothing was set.
      }
    };
  }, [supported, popOut]);

  return { supported, popped: win, popOut, bringBack };
}

/** The button that floats the call over other tabs and apps, where the browser can. */
export function PopOutButton({ onClick, className }: { onClick: () => void; className?: string }) {
  return (
    <Button
      variant="ghost"
      size="icon"
      className={cn('h-7 w-7', className)}
      aria-label="Pop out the call"
      title="Pop out: the call stays on top of your other tabs and apps"
      onClick={onClick}
    >
      <PictureInPicture2 className="h-4 w-4" />
    </Button>
  );
}

/** What the tab shows while the call is in its own window. */
export function PoppedOutNote({ expanded, onBringBack }: { expanded: boolean; onBringBack: () => void }) {
  const button = (
    <Button size="sm" variant={expanded ? 'default' : 'outline'} onClick={onBringBack}>
      Bring the call back here
    </Button>
  );
  if (!expanded) {
    return (
      <div
        role="status"
        data-testid="popped-out-note"
        // Where the corner window was: above the bottom navigation on a phone.
        className="fixed bottom-[72px] right-2 z-50 flex items-center gap-3 rounded-xl border border-border bg-background px-3 py-2 text-sm text-foreground shadow-2xl lg:bottom-6"
      >
        <PictureInPicture2 className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span>The call is in its own window</span>
        {button}
      </div>
    );
  }
  return (
    <div role="status" data-testid="popped-out-note" className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
      <span className="flex h-12 w-12 items-center justify-center rounded-full bg-muted text-muted-foreground" aria-hidden="true">
        <PictureInPicture2 className="h-6 w-6" />
      </span>
      <p className="text-base font-medium">The call is in its own window</p>
      <p className="max-w-sm text-sm text-muted-foreground">It stays on top of your other tabs and apps, so you can present and still see everybody.</p>
      {button}
    </div>
  );
}
