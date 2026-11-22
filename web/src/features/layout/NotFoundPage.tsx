import { Link, useLocation } from 'react-router-dom';
import { Compass } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';

/**
 * An address the app does not have, inside the app's own frame so the way
 * back is right there. Without it React Router had nothing to draw and the
 * page was simply blank.
 */
export function NotFoundPage() {
  const { pathname } = useLocation();
  return (
    <div className="flex h-full items-center justify-center overflow-y-auto p-6">
      <div className="max-w-sm text-center">
        <Compass className="mx-auto h-10 w-10 text-muted-foreground" aria-hidden="true" />
        <h1 className="mt-4 text-2xl font-semibold">Page not found</h1>
        <p className="mt-2 break-anywhere text-sm text-muted-foreground">
          There is nothing at <span className="font-mono text-foreground">{pathname}</span>. It may have moved, or the link may be mistyped.
        </p>
        <Button asChild className="mt-6">
          <Link to="/chat">Go to TeamUp home</Link>
        </Button>
      </div>
    </div>
  );
}
