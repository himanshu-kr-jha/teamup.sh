import { Link, useLocation, useNavigate } from 'react-router-dom';
import { Compass } from 'lucide-react';
import { Button } from '@teamup/ui/button';

/**
 * An address the app does not have, inside the app's own frame so the way
 * back is right there. Without it React Router had nothing to draw and the
 * page was simply blank.
 */
export function NotFoundPage() {
  const { pathname, key } = useLocation();
  const navigate = useNavigate();
  // The first page of a visit has nothing before it to go back to.
  const canGoBack = key !== 'default';
  return (
    <div className="flex h-full items-center justify-center overflow-y-auto p-6">
      {/* Drawn as the library's empty screen, with the page's own level-one heading. */}
      <div className="mx-auto flex max-w-sm flex-col items-center gap-3 text-center">
        <div className="flex size-12 items-center justify-center rounded-xl bg-primary-subtle text-primary-subtle-foreground" aria-hidden="true">
          <Compass className="size-6" />
        </div>
        <h1 className="text-section font-semibold">Page not found</h1>
        <p className="break-anywhere text-small text-muted-foreground">
          There is nothing at <span className="font-mono text-foreground">{pathname}</span>. It may have moved, or the link may be mistyped.
        </p>
        <div className="mt-1 flex flex-wrap items-center justify-center gap-2">
          <Button asChild>
            <Link to="/chat">Go to TeamUp home</Link>
          </Button>
          {canGoBack && (
            <Button variant="ghost" onClick={() => navigate(-1)}>
              Go back
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
