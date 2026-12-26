import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Switch } from '@/shared/components/ui/switch';
import { Button } from '@/shared/components/ui/button';
import { Label } from '@/shared/components/ui/label';
import { FormDialog } from '@/shared/components/FormDialog';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { apiKeysApi, type ApiKey, type KeySettings } from './api';
import { KeyList } from './KeyList';

/** Admin, API keys: the organization's switches and everybody's keys. */
export function ApiKeysAdminTab() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ['api-key-settings'], queryFn: () => apiKeysApi.settings() });
  const all = useQuery({ queryKey: ['api-keys-all'], queryFn: () => apiKeysApi.all() });
  const [saving, setSaving] = useState(false);
  const [revoking, setRevoking] = useState<ApiKey | null>(null);
  const [forbidding, setForbidding] = useState(false);
  const current = settings.data?.data;
  const keys = all.data?.data.keys ?? [];

  const neverKeys = keys.filter((k) => !k.revokedAt && !k.expiresAt).length;

  const save = async (next: KeySettings) => {
    setSaving(true);
    try {
      const { data: saved } = await apiKeysApi.setSettings(next);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['api-key-settings'] }),
        queryClient.invalidateQueries({ queryKey: ['api-keys'] }),
        queryClient.invalidateQueries({ queryKey: ['api-keys-all'] }),
      ]);
      if (next.enabled !== current?.enabled) {
        toast.success(next.enabled ? 'API keys are on.' : 'API keys are off. Every key stops working until they are on again.');
      } else if (saved.keysGivenExpiry > 0) {
        toast.success(
          saved.keysGivenExpiry === 1
            ? 'The one key that never expired now expires in 90 days. Its owner has been told.'
            : `${saved.keysGivenExpiry} keys that never expired now expire in 90 days. Their owners have been told.`,
        );
      } else {
        toast.success('Saved.');
      }
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not save.'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="max-w-3xl space-y-6" data-testid="api-keys-admin">
      <Card>
        <CardHeader>
          <CardTitle>API keys</CardTitle>
          <p className="text-sm text-muted-foreground">
            Members make keys in their own Settings for AI agents and scripts. A key reaches tasks and projects only, and never more than its owner.
          </p>
        </CardHeader>
        <CardContent className="space-y-4">
          {current && (
            <>
              <div className="flex items-start justify-between gap-4">
                <div className="space-y-0.5">
                  <Label htmlFor="api-keys-enabled">Allow API keys</Label>
                  <p className="text-xs text-muted-foreground">Turned off, no key works and nobody can make one. The keys come back when it is on again.</p>
                </div>
                <Switch
                  id="api-keys-enabled"
                  checked={current.enabled}
                  disabled={saving}
                  onCheckedChange={(enabled) => void save({ ...current, enabled })}
                />
              </div>
              <div className="flex items-start justify-between gap-4">
                <div className="space-y-0.5">
                  <Label htmlFor="api-keys-never">Allow keys that never expire</Label>
                  <p className="text-xs text-muted-foreground">Turned off, every new key expires within a year, and keys that never expired get 90 days from now. Their owners are told.</p>
                </div>
                <Switch
                  id="api-keys-never"
                  checked={current.allowNever}
                  disabled={saving}
                  onCheckedChange={(allowNever) => {
                    // Turning it off dates keys people rely on: asked first when there are any.
                    if (!allowNever && neverKeys > 0) setForbidding(true);
                    else void save({ ...current, allowNever });
                  }}
                />
              </div>
            </>
          )}
          {settings.error && <p role="alert" className="text-sm text-destructive">{apiErrorMessage(settings.error, 'Could not load the settings.')}</p>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Everybody's keys</CardTitle>
          <p className="text-sm text-muted-foreground">Revoke a key that should not be in use. Its owner sees that it was revoked.</p>
        </CardHeader>
        <CardContent>
          {all.isLoading ? (
            <div className="h-16 animate-pulse rounded-lg border border-border bg-muted/50" />
          ) : all.error ? (
            <div role="alert" className="flex flex-col items-start gap-2 text-sm text-destructive">
              <p>{apiErrorMessage(all.error, 'Could not load the keys.')}</p>
              <Button size="sm" variant="outline" onClick={() => void all.refetch()}>Retry</Button>
            </div>
          ) : keys.length === 0 ? (
            <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-border p-6 text-center text-sm text-muted-foreground">
              <KeyRound className="h-8 w-8" aria-hidden="true" />
              Nobody has made a key yet.
            </div>
          ) : (
            <KeyList keys={keys} onRevoke={setRevoking} showOwner />
          )}
        </CardContent>
      </Card>

      <FormDialog
        open={forbidding}
        onOpenChange={setForbidding}
        title="Stop allowing keys that never expire?"
        description={`${neverKeys === 1 ? 'One key never expires. It' : `${neverKeys} keys never expire. They`} will expire 90 days from now, and ${neverKeys === 1 ? 'its owner is' : 'their owners are'} told. Allowing them again later does not take the dates away.`}
        submitLabel="Stop allowing them"
        onSubmit={async () => {
          if (current) await save({ ...current, allowNever: false });
        }}
      />

      <FormDialog
        open={!!revoking}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={`Revoke ${revoking?.name ?? 'this key'}?`}
        description={`${revoking?.owner?.name ?? 'Its owner'}'s agent or script using it stops working at once. This cannot be undone.`}
        submitLabel="Revoke"
        destructive
        onSubmit={async () => {
          if (!revoking) return;
          await apiKeysApi.revoke(revoking.id);
          await queryClient.invalidateQueries({ queryKey: ['api-keys-all'] });
          toast.success(`${revoking.name} is revoked.`);
        }}
      />
    </div>
  );
}
