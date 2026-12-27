import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { CircleCheck, LinkHorizontalOff, LoaderCircle, MailCheck, ShieldX } from 'lucide-react';
import { BrandMark } from '@/features/branding/BrandMark';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { EmailAddress } from '@/shared/components/EmailAddress';
import { authApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';

/**
 * The link's token arrives after # in the email, which browsers never send to
 * a server: #token=... confirms a new recovery email, #cancel=... stops one
 * the old email was told of.
 */
function readLink(): { kind: 'confirm' | 'cancel'; token: string } | null {
  const params = new URLSearchParams(window.location.hash.slice(1));
  const cancel = params.get('cancel');
  if (cancel) return { kind: 'cancel', token: cancel };
  const token = params.get('token');
  return token ? { kind: 'confirm', token } : null;
}

type State =
  | { kind: 'ready' }
  | { kind: 'working' }
  | { kind: 'confirmed'; email: string; signInChanged: boolean }
  | { kind: 'cancelled'; message: string }
  | { kind: 'failed'; message: string };

/**
 * Opening a recovery email link (mail stage 9). Nothing happens until the
 * button is pressed, as on the reset page: mail scanners open links on
 * their own, and must not make or stop a change. It needs no session, as
 * the email may be read on any device.
 */
export function ConfirmEmailPage() {
  const [link] = useState(readLink);
  const [state, setState] = useState<State>(() =>
    link ? { kind: 'ready' } : { kind: 'failed', message: 'This page needs the link from your email.' },
  );

  // Out of the address bar, so it is not left in the history or on screen.
  useEffect(() => {
    if (window.location.hash) {
      window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search);
    }
  }, []);

  const go = async () => {
    if (!link) return;
    setState({ kind: 'working' });
    try {
      if (link.kind === 'confirm') {
        const res = await authApi.confirmRecoveryEmail(link.token);
        setState({ kind: 'confirmed', email: res.data.email, signInChanged: !!res.data.signInChanged });
      } else {
        const res = await authApi.cancelRecoveryEmail(link.token);
        setState({ kind: 'cancelled', message: res.data.message });
      }
    } catch (err) {
      setState({ kind: 'failed', message: apiErrorMessage(err, 'Could not open your link. Try again.') });
    }
  };

  const busy = state.kind === 'working';
  const asking = state.kind === 'ready' || busy;

  return (
    <div className="flex min-h-viewport items-center justify-center bg-background p-4">
      <Card className="w-full max-w-md">
        <CardHeader className="text-center">
          <Link to="/" className="mb-4 inline-flex justify-center">
            <BrandMark size="lg" />
          </Link>
          {asking && link?.kind === 'confirm' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-primary/10">
                <MailCheck className="h-5 w-5 text-primary" aria-hidden="true" />
              </div>
              <CardTitle className="leading-snug">Confirm your new email</CardTitle>
              <CardDescription>
                Make this the email password reset links go to. Every other device you are signed in on is signed out.
              </CardDescription>
            </>
          )}
          {asking && link?.kind === 'cancel' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-destructive/10">
                <ShieldX className="h-5 w-5 text-destructive" aria-hidden="true" />
              </div>
              <CardTitle className="leading-snug">Stop the change?</CardTitle>
              <CardDescription>Your recovery email stays as it was, and the link sent to the new one stops working.</CardDescription>
            </>
          )}
          {state.kind === 'confirmed' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-primary/10">
                <CircleCheck className="h-5 w-5 text-primary" aria-hidden="true" />
              </div>
              <CardTitle className="leading-snug">{state.signInChanged ? 'Email changed' : 'Recovery email changed'}</CardTitle>
              <CardDescription>
                {state.signInChanged ? 'You now sign in with ' : 'Password reset links now go to '}
                <EmailAddress value={state.email} className="font-medium text-foreground" />
                {state.signInChanged ? ', and password reset links go there.' : '.'}
              </CardDescription>
            </>
          )}
          {state.kind === 'cancelled' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-primary/10">
                <CircleCheck className="h-5 w-5 text-primary" aria-hidden="true" />
              </div>
              <CardTitle className="leading-snug">Change stopped</CardTitle>
              <CardDescription>{state.message} Tell whoever runs your organization if you did not ask for it.</CardDescription>
            </>
          )}
          {state.kind === 'failed' && (
            <>
              <div className="mx-auto mb-2 flex h-10 w-10 items-center justify-center rounded-full bg-destructive/10">
                <LinkHorizontalOff className="h-5 w-5 text-destructive" aria-hidden="true" />
              </div>
              <CardTitle className="leading-snug">This link does not work</CardTitle>
              <CardDescription>{state.message}</CardDescription>
            </>
          )}
        </CardHeader>
        {asking && (
          <CardContent>
            <Button
              className="w-full"
              variant={link?.kind === 'cancel' ? 'destructive' : 'default'}
              disabled={busy}
              onClick={() => void go()}
            >
              {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              {link?.kind === 'cancel' ? 'Stop the change' : 'Confirm'}
            </Button>
          </CardContent>
        )}
        <CardFooter className="justify-center">
          <Button variant="ghost" asChild>
            <Link to="/">Open TeamUp</Link>
          </Button>
        </CardFooter>
      </Card>
    </div>
  );
}
