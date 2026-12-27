import { useState } from 'react';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { authApi } from '@/shared/api/client';

/**
 * Where somebody signs in, and where their password reset links go.
 *
 * Without a mailbox of their own these are one address, their email, which
 * comes from their account and cannot be changed here. With one (mail stage
 * 9) they sign in with their work address, and their personal email is only
 * their recovery email, which they can change by a link sent to the new one.
 * The owner may change it too before mailboxes go on, so that theirs is
 * outside TeamUp Mail by then.
 */
export function SignInFields({
  email,
  signInEmail,
  recoveryEditable,
}: {
  email: string;
  signInEmail?: string;
  recoveryEditable?: boolean;
}) {
  const [changing, setChanging] = useState(false);
  const [sent, setSent] = useState('');
  const work = !!signInEmail && signInEmail.toLowerCase() !== email.toLowerCase();

  if (!work && !recoveryEditable) {
    return (
      <div className="space-y-2">
        <Label htmlFor="profileEmail">Email</Label>
        <Input id="profileEmail" value={email} disabled />
        <p className="text-xs text-muted-foreground">Your email comes from your sign-in account and cannot be changed here.</p>
      </div>
    );
  }

  return (
    <>
      {work && (
        <div className="space-y-2">
          <Label htmlFor="profileSignIn">Sign-in address</Label>
          <Input id="profileSignIn" value={signInEmail} disabled />
          <p className="text-xs text-muted-foreground">Your work address. Your administrator can change it.</p>
        </div>
      )}
      <div className="space-y-2">
        <Label htmlFor="profileRecovery">{work ? 'Recovery email' : 'Email'}</Label>
        <div className="flex flex-col gap-2 sm:flex-row">
          <Input id="profileRecovery" className="min-w-0 flex-1" value={email} disabled />
          {recoveryEditable && (
            <Button type="button" variant="outline" className="shrink-0" onClick={() => setChanging(true)}>
              Change recovery email
            </Button>
          )}
        </div>
        <p className="text-xs text-muted-foreground">
          {work
            ? 'Password reset links come here, so you can get back in even when your work mail cannot be reached.'
            : 'You sign in with it, and password reset links come here. Keep it outside TeamUp Mail.'}
        </p>
        {sent && (
          <p role="status" className="text-sm text-emerald-700 dark:text-emerald-400">
            {sent}
          </p>
        )}
      </div>
      <RecoveryEmailDialog open={changing} onOpenChange={setChanging} onSent={setSent} />
    </>
  );
}

function RecoveryEmailDialog({
  open,
  onOpenChange,
  onSent,
}: {
  open: boolean;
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
      title="Change recovery email"
      description="We send a link to the new email. Nothing changes until you open it, and your current recovery email is told."
      submitLabel="Send link"
      disabledReason={!email.trim() || !password ? 'Enter the new email and your current password.' : undefined}
      onSubmit={async () => {
        const res = await authApi.changeRecoveryEmail({ email: email.trim(), password });
        onSent(res.data.message);
        reset();
      }}
    >
      <FormField name="email" label="New recovery email" hint="A personal email, not an address on TeamUp Mail.">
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
