import { useEffect, useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Input } from '@/shared/components/ui/input';
import { FieldErrorsProvider, useFieldErrors } from '@/shared/components/FieldErrors';
import { FormField } from '@/shared/components/FormField';
import { orgApi } from '@/shared/api/client';
import { useToast } from '@/shared/hooks/useToast';
import { limitProblem } from '@/shared/utils/nameLimit';
import { BRANDING_QUERY_KEY } from '@/features/branding/useBranding';

/** The longest an organization's name may be; the server holds the same number. */
const MAX_ORG_NAME = 100;

export const ORGANIZATION_QUERY_KEY = ['organization'] as const;

interface Organization {
  name: string;
  subdomain: string;
}

/**
 * The organization's name, which whoever holds org.settings may change, and
 * its subdomain, which was chosen at setup and is only shown.
 *
 * Saving changes the name beside the logo, on the sign-in page and in the tab
 * title without a reload, because everything that shows it reads the branding.
 */
export function OrganizationCard() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data } = useQuery({
    queryKey: ORGANIZATION_QUERY_KEY,
    queryFn: async () => (await orgApi.get()).data as Organization,
  });
  const fields = useFieldErrors();
  const [name, setName] = useState('');
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState('');

  const saved = data?.name;
  useEffect(() => {
    if (saved !== undefined) setName(saved);
  }, [saved]);

  const tooLong = limitProblem(name, MAX_ORG_NAME);
  const tidy = name.trim().replace(/\s+/g, ' ');
  const dirty = data !== undefined && tidy !== data.name;

  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (saving || !dirty || tooLong || !tidy) return;
    setSaving(true);
    setProblem('');
    fields.reset();
    try {
      await orgApi.update({ name: tidy });
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: BRANDING_QUERY_KEY }),
        queryClient.invalidateQueries({ queryKey: ORGANIZATION_QUERY_KEY }),
      ]);
      toast.success('Organization renamed.');
    } catch (err) {
      setProblem(fields.apply(err, 'Could not rename the organization.'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Organization</CardTitle>
        <p className="text-sm text-muted-foreground">Its name is shown beside the logo, on the sign-in page and in invitations.</p>
      </CardHeader>
      <CardContent>
        {!data ? (
          <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />
        ) : (
          <FieldErrorsProvider api={fields.api}>
            <form onSubmit={save} className="max-w-md space-y-4">
              {problem && (
                <p role="alert" className="rounded-md border border-destructive/20 bg-destructive/10 p-3 text-sm text-destructive">
                  {problem}
                </p>
              )}
              <FormField name="name" label="Name" error={tooLong}>
                <Input id="organizationName" value={name} onChange={(e) => setName(e.target.value)} autoComplete="organization" />
              </FormField>
              {data.subdomain && (
                <div className="space-y-2">
                  <p className="text-sm font-medium leading-none">Subdomain</p>
                  <p>
                    <code className="break-all rounded bg-muted px-2 py-1 font-mono text-sm">{data.subdomain}</code>
                  </p>
                  <p className="text-xs text-muted-foreground">Chosen at setup. It cannot be changed here.</p>
                </div>
              )}
              <Button
                type="submit"
                disabled={saving || !dirty || !!tooLong || !tidy}
                title={tooLong || (!tidy ? 'Give the organization a name' : undefined)}
              >
                {saving && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" />}
                Save
              </Button>
            </form>
          </FieldErrorsProvider>
        )}
      </CardContent>
    </Card>
  );
}
