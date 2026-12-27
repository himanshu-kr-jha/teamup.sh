import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { EmailAddress } from '@/shared/components/EmailAddress';
import { authApi } from '@/shared/api/client';

/**
 * Where somebody signs in, and where their password reset links go.
 *
 * Without a mailbox of their own these are one address, their email, which
 * comes from their account. With one (mail stage 9) they sign in with their
 * work address, and their personal email is only their recovery email, which
 * they can change by a link sent to the new one. The owner may change their
 * email before mailboxes go on, and so may anybody whose email is on TeamUp
 * Mail, so that theirs is outside it by then; for them it is their sign-in
 * address too, and changing it moves that.
 *
 * Shown as text rather than as disabled boxes, so the addresses can be read
 * at full contrast, selected and copied, and wrap rather than being cut off.
 */
export function SignInFields({
  email,
  signInEmail,
  recoveryEditable,
  isOwner,
}: {
  email: string;
  signInEmail?: string;
  recoveryEditable?: boolean;
  isOwner?: boolean;
}) {
  const [changing, setChanging] = useState(false);
  const [sent, setSent] = useState('');
  const work = !!signInEmail && signInEmail.toLowerCase() !== email.toLowerCase();
  // The link's message is no longer news once the email it named has changed.
  useEffect(() => setSent(''), [email]);

  if (!work && !recoveryEditable) {
    return (
      <div className="space-y-1">
        <p className="text-sm font-medium">Email</p>
        <p data-testid="profile-email" className="text-sm">
          <EmailAddress value={email} />
        </p>
        <p className="text-xs text-muted-foreground">You sign in with it, and password reset links come here.</p>
      </div>
    );
  }

  return (
    <>
      {work && (
        <div className="space-y-1">
          <p className="text-sm font-medium">Sign-in address</p>
          <p data-testid="sign-in-address" className="text-sm">
            <EmailAddress value={signInEmail!} />
          </p>
          <p className="text-xs text-muted-foreground">
            {isOwner ? (
              <>
                Your work address. It can be changed under{' '}
                <Link to="/organization?tab=mail" className="underline underline-offset-2 hover:text-foreground">
                  Organization, Mail
                </Link>
                .
              </>
            ) : (
              'Your work address. Whoever manages mail in your organization can change it.'
            )}
          </p>
        </div>
      )}
      <div className="space-y-2">
        <div className="space-y-1">
          <p className="text-sm font-medium">{work ? 'Recovery email' : 'Email'}</p>
          <p data-testid="recovery-email" className="text-sm">
            <EmailAddress value={email} />
          </p>
          <p className="text-xs text-muted-foreground">
            {work
              ? 'Password reset links come here, so you can get back in even when your work mail cannot be reached.'
              : 'You sign in with it, and password reset links come here. Keep it outside TeamUp Mail.'}
          </p>
        </div>
        {recoveryEditable && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setSent('');
              setChanging(true);
            }}
          >
            {work ? 'Change recovery email' : 'Change email'}
          </Button>
        )}
        {sent && (
          <p role="status" className="text-sm text-emerald-700 dark:text-emerald-400 [overflow-wrap:anywhere]">
            {sent}
          </p>
        )}
      </div>
      <RecoveryEmailDialog open={changing} signInToo={!work} onOpenChange={setChanging} onSent={setSent} />
    </>
  );
}

function RecoveryEmailDialog({
  open,
  signInToo,
  onOpenChange,
  onSent,
}: {
  open: boolean;
  signInToo: boolean;
  onOpenChange: (open: boolean) => void;
  onSent: (message: string) => void;
}) {
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const reset = () => {
    setEmail('');
    setPassword('');
  };
  return (
    <FormDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) reset();
        onOpenChange(o);
      }}
      title={signInToo ? 'Change email' : 'Change recovery email'}
      description={
        signInToo
          ? 'You sign in with your email, so once you open the link we send to the new one, you sign in with that, and every other device you are signed in on is signed out. Your current email is told.'
          : 'We send a link to the new email. Nothing changes until you open it; then every other device you are signed in on is signed out. Your current recovery email is told.'
      }
      submitLabel="Send link"
      disabledReason={!email.trim() || !password ? 'Enter the new email and your current password.' : undefined}
      onSubmit={async () => {
        const res = await authApi.changeRecoveryEmail({ email: email.trim(), password });
        onSent(res.data.message);
        reset();
      }}
    >
      <FormField
        name="email"
        label={signInToo ? 'New email' : 'New recovery email'}
        hint="A personal email, not an address on TeamUp Mail."
      >
        <Input id="recoveryNew" type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
      </FormField>
      <FormField name="password" label="Current password">
        <Input
          id="recoveryPassword"
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </FormField>
    </FormDialog>
  );
}
