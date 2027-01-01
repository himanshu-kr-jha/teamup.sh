import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { useFieldErrorsContext } from '@/shared/components/FieldErrors';
import { api } from '@/shared/api/client';

/** POST /mail/new-member-address: the work address a member added now would get (mail stage 9). */
export interface NewMemberAddress {
  on: boolean;
  localPart?: string;
  address?: string;
  domain?: { id: string; name: string };
}

/**
 * The work address TeamUp Mail proposes for a new member called name, from
 * the organization's address pattern; `on` is false while mailboxes are off
 * (or on a server without TeamUp Mail), when the dialog asks for nothing more.
 */
export function useNewMemberAddress(name: string, enabled: boolean) {
  const [settled, setSettled] = useState(name);
  // Asked once typing pauses, not on every key.
  useEffect(() => {
    const t = window.setTimeout(() => setSettled(name.trim()), 250);
    return () => window.clearTimeout(t);
  }, [name]);
  const query = useQuery({
    queryKey: ['new-member-address', settled],
    queryFn: async () => (await api.post<NewMemberAddress>('/mail/new-member-address', { name: settled })).data,
    enabled,
    placeholderData: (previous) => previous,
    retry: false,
  });
  // settled is the name the answer is for: until it is the name as typed,
  // the address shown may be for a name half typed.
  return { ...query, settled };
}

/**
 * The Add member dialog's work address: the local part, editable, beside its
 * domain. The server's word about it (taken, a role name) shows under it.
 */
export function WorkAddressField({
  domain,
  named,
  value,
  onChange,
}: {
  domain: string;
  /** Whether a name is typed yet, from which the address is proposed. */
  named: boolean;
  value: string;
  onChange: (value: string) => void;
}) {
  const fieldErrors = useFieldErrorsContext();
  const register = fieldErrors?.register;
  useEffect(() => (register ? register('workLocalPart') : undefined), [register]);
  const message = fieldErrors?.errors.workLocalPart ?? '';

  return (
    <div className="space-y-2">
      <Label htmlFor="memberWorkAddress">Work address</Label>
      {/* The domain goes under the box on a phone, so the box keeps its width. */}
      <div className="flex min-w-0 flex-col gap-1 sm:flex-row sm:items-center sm:gap-2">
        <Input
          id="memberWorkAddress"
          className="min-w-0 flex-1"
          value={value}
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          aria-invalid={message ? true : undefined}
          aria-describedby={['memberWorkAddress-hint', message ? 'memberWorkAddress-error' : ''].filter(Boolean).join(' ')}
          onChange={(e) => {
            fieldErrors?.clear('workLocalPart');
            onChange(e.target.value);
          }}
        />
        <span data-testid="work-address-domain" className="min-w-0 text-sm text-muted-foreground [overflow-wrap:anywhere]">
          @{domain}
        </span>
      </div>
      <p id="memberWorkAddress-hint" className="text-xs text-muted-foreground">
        {named
          ? 'They sign in with this. Their welcome goes to their personal email.'
          : 'A work address is proposed from the name.'}
      </p>
      {message && (
        <p id="memberWorkAddress-error" className="break-words text-sm text-destructive">
          {message}
        </p>
      )}
    </div>
  );
}
