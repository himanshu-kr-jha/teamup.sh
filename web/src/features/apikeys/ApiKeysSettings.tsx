import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { TriangleExclamationPoint, KeyRound, Plus } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Button } from '@/shared/components/ui/button';
import { Input } from '@/shared/components/ui/input';
import { FormDialog } from '@/shared/components/FormDialog';
import { FormField } from '@/shared/components/FormField';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { limitProblem } from '@/shared/utils/nameLimit';
import { cn } from '@/shared/utils/cn';
import { apiKeysApi, type ApiKey, type KeyScope } from './api';
import { DEFAULT_LIFETIME, LIFETIMES, liveKeys } from './keys';
import { KeyList } from './KeyList';
import { KeyRevealDialog, type Reveal } from './KeyRevealDialog';

export const NAME_MAX = 60;

/** A row of choices that reads as one control: native radios, so the keyboard and labels just work. */
export function Choice<T extends string | number>({
  name,
  value,
  onChange,
  options,
}: {
  name: string;
  value: T;
  onChange: (value: T) => void;
  options: { value: T; label: string; hint?: string; disabled?: string }[];
}) {
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-flow-col sm:auto-cols-fr sm:grid-cols-none">
      {options.map((o) => (
        <label
          key={String(o.value)}
          title={o.disabled}
          className={cn(
            'flex cursor-pointer items-start gap-2 rounded-md border border-border p-2.5 text-sm transition-colors has-[:checked]:border-primary has-[:checked]:bg-primary/5 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring',
            o.disabled && 'cursor-not-allowed opacity-50',
          )}
        >
          <input
            type="radio"
            name={name}
            className="mt-0.5 accent-[hsl(var(--primary))]"
            checked={value === o.value}
            disabled={!!o.disabled}
            onChange={() => onChange(o.value)}
          />
          <span className="min-w-0">
            <span className="block font-medium">{o.label}</span>
            {o.hint && <span className="block text-xs text-muted-foreground">{o.hint}</span>}
          </span>
        </label>
      ))}
    </div>
  );
}

/** Settings, API keys: keys for the signed-in person's own AI agents and scripts. */
export function ApiKeysSettings() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data, isLoading, error, refetch } = useQuery({ queryKey: ['api-keys'], queryFn: () => apiKeysApi.mine() });
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<ApiKey | null>(null);
  const [reveal, setReveal] = useState<Reveal | null>(null);
  const [name, setName] = useState('');
  const [scope, setScope] = useState<KeyScope>('write');
  const [days, setDays] = useState<number>(DEFAULT_LIFETIME);

  const keys = data?.data.keys ?? [];
  const settings = data?.data.settings;
  const max = data?.data.max ?? 20;
  const live = liveKeys(keys);
  const soon = live.filter((k) => k.expiringSoon);
  const full = live.length >= max;
  const off = settings && !settings.enabled;

  const open = () => {
    setName('');
    setScope('write');
    setDays(DEFAULT_LIFETIME);
    setCreating(true);
  };
  const nameProblem = limitProblem(name, NAME_MAX);

  return (
    <Card data-testid="api-keys">
      <CardHeader className="space-y-1.5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <CardTitle>API keys</CardTitle>
          {keys.length > 0 && !off && (
            <Button size="sm" onClick={open} disabled={full} title={full ? `You have ${max} keys, the most one person may have. Revoke one to make another.` : undefined}>
              <Plus className="mr-1.5 h-4 w-4" aria-hidden="true" />
              New key
            </Button>
          )}
        </div>
        <p className="text-sm text-muted-foreground">
          Let an AI agent such as Claude Code or Cursor, or a script, work with TeamUp tasks and projects as you.
          A key does no more than you can, and what it changes shows as yours, via the key.
        </p>
      </CardHeader>
      <CardContent className="space-y-3">
        {off && (
          <div role="status" data-testid="api-keys-off" className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-800 dark:text-amber-300">
            <TriangleExclamationPoint className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            API keys are turned off for your organization, so your keys do not work for now. An administrator can turn them back on.
          </div>
        )}
        {soon.length > 0 && !off && (
          <div role="status" data-testid="api-keys-expiring" className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-800 dark:text-amber-300">
            <TriangleExclamationPoint className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <span className="break-anywhere">
              {soon.length === 1 ? `${soon[0].name} expires within a week.` : `${soon.length} of your keys expire within a week.`} Make a new one and
              switch your agent to it before then.
            </span>
          </div>
        )}

        {isLoading ? (
          <ul className="space-y-2" aria-label="Loading API keys">
            {[0, 1].map((i) => (
              <li key={i} className="h-16 animate-pulse rounded-lg border border-border bg-muted/50" />
            ))}
          </ul>
        ) : error ? (
          <div role="alert" className="flex flex-col items-start gap-2 rounded-lg border border-destructive/20 bg-destructive/10 p-3 text-sm text-destructive">
            <p>{apiErrorMessage(error, 'Could not load your API keys.')}</p>
            <Button size="sm" variant="outline" onClick={() => void refetch()}>Retry</Button>
          </div>
        ) : keys.length === 0 ? (
          <div className="flex flex-col items-center gap-3 rounded-lg border border-dashed border-border p-6 text-center" data-testid="api-keys-empty">
            <KeyRound className="h-8 w-8 text-muted-foreground" aria-hidden="true" />
            <p className="max-w-sm text-sm text-muted-foreground">
              {off ? 'API keys are turned off for your organization.' : 'No keys yet. Make one for each agent or machine, so you can revoke one without stopping the rest.'}
            </p>
            {!off && (
              <Button onClick={open}>
                <Plus className="mr-2 h-4 w-4" aria-hidden="true" />
                New key
              </Button>
            )}
          </div>
        ) : (
          <KeyList keys={keys} onRevoke={setRevoking} />
        )}
      </CardContent>

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title="New API key"
        description="The key is shown once, after you make it."
        submitLabel="Make key"
        disabledReason={!name.trim() ? 'Give the key a name.' : nameProblem || undefined}
        onSubmit={async () => {
          const { data: made } = await apiKeysApi.create({ name: name.trim(), scope, expiresInDays: days });
          await queryClient.invalidateQueries({ queryKey: ['api-keys'] });
          setReveal({ name: made.key.name, secret: made.secret });
        }}
      >
        <FormField name="name" label="Name" hint="Where it is used, such as Claude Code on my laptop." error={nameProblem || undefined}>
          <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={NAME_MAX + 20} autoFocus autoComplete="off" />
        </FormField>
        <fieldset className="space-y-2">
          <legend className="text-sm font-medium">Access</legend>
          <Choice<KeyScope>
            name="scope"
            value={scope}
            onChange={setScope}
            options={[
              { value: 'write', label: 'Read and write', hint: 'Make, change and comment on tasks.' },
              { value: 'read', label: 'Read only', hint: 'Look, never change anything.' },
            ]}
          />
        </fieldset>
        <fieldset className="space-y-2">
          <legend className="text-sm font-medium">Expires after</legend>
          <Choice<number>
            name="expiresInDays"
            value={days}
            onChange={setDays}
            options={LIFETIMES.map((l) => ({
              value: l.days,
              label: l.label,
              disabled: l.days === 0 && settings && !settings.allowNever ? 'Your organization asks every key to expire.' : undefined,
            }))}
          />
        </fieldset>
      </FormDialog>

      <FormDialog
        open={!!revoking}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={`Revoke ${revoking?.name ?? 'this key'}?`}
        description="Anything using it stops working at once. This cannot be undone."
        submitLabel="Revoke"
        destructive
        onSubmit={async () => {
          if (!revoking) return;
          await apiKeysApi.revoke(revoking.id);
          await queryClient.invalidateQueries({ queryKey: ['api-keys'] });
          toast.success(`${revoking.name} is revoked.`);
        }}
      />

      <KeyRevealDialog reveal={reveal} onClose={() => setReveal(null)} />
    </Card>
  );
}
