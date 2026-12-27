import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { CircleCheck, LinkHorizontalOff, LoaderCircle } from 'lucide-react';
import { BrandMark } from '@/features/branding/BrandMark';
import { Button } from '@/shared/components/ui/button';
import { Card, CardDescription, CardFooter, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { authApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';

/** The token arrives after # in the emailed link, which browsers never send to a server. */
function readToken(): string {
  return new URLSearchParams(window.location.hash.slice(1)).get('token') ?? '';
}

// A link works once, so it is opened once per page, even when React runs the
// effect twice.
const opened = new Map<string, Promise<string>>();
function open(token: string): Promise<string> {
  let p = opened.get(token);
  if (!p) {
    p = authApi.confirmRecoveryEmail(token).then((res) => res.data.email);
    opened.set(token, p);
  }
  return p;
}

type State = { kind: 'opening' } | { kind: 'done'; email: string } | { kind: 'failed'; message: string };

/**
 * Opening the link that makes a new recovery email (mail stage 9). It needs
 * no session: the link may be opened on another device, as the email it came
 * to may be read anywhere.
 */
export function ConfirmEmailPage() {
  const [token] = useState(readToken);
  const [state, setState] = useState<State>(() =>
    token ? { kind: 'opening' } : { kind: 'failed', message: 'This page needs the link from your email.' },
  );

  useEffect(() => {
    if (window.location.hash) {
      window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search);
    }
    if (!token) return;
    let live = true;
    open(token)
      .then((email) => live && setState({ kind: 'done', email }))
      .catch((err) => live && setState({ kind: 'failed', message: apiErrorMessage(err, 'Could not open your link. Try again.') }));
    return () => {
      live = false;
    };
  }, [token]);

  return (
    <div className="flex min-h-viewport items-center justify-center bg-background p-4">
      <Card className="w-full max-w-md">
        <CardHeader className="text-center">
          <Link to="/" className="mb-4 inline-flex justify-center">
            <BrandMark size="lg" />
          </Link>
          {state.kind === 'opening' && (
            <>
              <LoaderCircle className="mx-auto mb-2 h-6 w-6 animate-spin text-muted-foreground" aria-hidden="true" />
              <CardTitle>Opening your link</CardTitle>
            </>
          )}
          {state.kind === 'done' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-primary/10">
                <CircleCheck className="h-5 w-5 text-primary" aria-hidden="true" />
              </div>
              <CardTitle>Recovery email changed</CardTitle>
              <CardDescription>Password reset links now go to {state.email}.</CardDescription>
            </>
          )}
          {state.kind === 'failed' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-destructive/10">
                <LinkHorizontalOff className="h-5 w-5 text-destructive" aria-hidden="true" />
              </div>
              <CardTitle>This link does not work</CardTitle>
              <CardDescription>{state.message}</CardDescription>
            </>
          )}
        </CardHeader>
        <CardFooter className="justify-center">
          <Button variant="outline" asChild>
            <Link to="/">Open TeamUp</Link>
          </Button>
        </CardFooter>
      </Card>
    </div>
  );
}
