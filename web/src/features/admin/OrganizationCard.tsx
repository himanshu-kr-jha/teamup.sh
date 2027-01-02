import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Banner } from '@teamup/ui/banner';
import { Card, CardContent, CardHeader, CardTitle } from '@teamup/ui/card';
import { Input } from '@teamup/ui/input';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { FieldErrorsProvider, useFieldErrors } from '@/shared/components/FieldErrors';
import { FormField } from '@/shared/components/FormField';
import { orgApi } from '@/shared/api/client';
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
 * The organization's name as it is being edited. It is saved with the rest of
 * Appearance and logo from the one Save bar, so this holds the draft and the
 * save, and the card only shows them.
 *
 * Saving changes the name beside the logo, on the sign-in page and in the tab
 * title without a reload, because everything that shows it reads the branding.
 */
export function useOrganizationName() {
  const queryClient = useQueryClient();
  const { data } = useQuery({
    queryKey: ORGANIZATION_QUERY_KEY,
    queryFn: async () => (await orgApi.get()).data as Organization,
  });
  const fields = useFieldErrors();
  /** undefined: as saved, so a name that arrives late shows without a false "not saved". */
  const [draft, setDraft] = useState<string | undefined>(undefined);
  const [problem, setProblem] = useState('');

  const name = draft ?? data?.name ?? '';
  const tooLong = limitProblem(name, MAX_ORG_NAME) || undefined;
  const tidy = name.trim().replace(/\s+/g, ' ');
  const dirty = data !== undefined && tidy !== data.name;
  const blockedReason = !dirty ? undefined : (tooLong ?? (!tidy ? 'Give the organization a name.' : undefined));

  /** Throws when the server says no, so what was typed stays on screen. */
  const save = async () => {
    setProblem('');
    fields.reset();
    try {
      await orgApi.update({ name: tidy });
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: BRANDING_QUERY_KEY }),
        queryClient.invalidateQueries({ queryKey: ORGANIZATION_QUERY_KEY }),
      ]);
      setDraft(undefined);
    } catch (err) {
      setProblem(fields.apply(err, 'Could not rename the organization.'));
      throw err;
    }
  };

  return {
    data,
    name,
    setName: (next: string) => setDraft(next),
    discard: () => {
      setDraft(undefined);
      setProblem('');
      fields.reset();
    },
    dirty,
    tooLong,
    blockedReason,
    problem,
    fields,
    save,
  };
}

export type OrganizationName = ReturnType<typeof useOrganizationName>;

/**
 * The organization's name, which whoever holds org.settings may change, and
 * its subdomain, which was chosen at setup and is only shown.
 */
export function OrganizationCard({ org }: { org: OrganizationName }) {
  const { data } = org;
  return (
    <Card>
      <CardHeader>
        <CardTitle>Organization</CardTitle>
        <p className="text-small text-muted-foreground">Its name is shown beside the logo, on the sign-in page and in invitations.</p>
      </CardHeader>
      <CardContent>
        {!data ? (
          <SkeletonRows rows={2} avatar={false} label="Loading the organization" className="px-0" />
        ) : (
          <FieldErrorsProvider api={org.fields.api}>
            <div className="max-w-md space-y-4">
              {org.problem && <Banner tone="danger">{org.problem}</Banner>}
              <FormField name="name" label="Name" error={org.tooLong}>
                <Input
                  id="organizationName"
                  value={org.name}
                  onChange={(e) => org.setName(e.target.value)}
                  autoComplete="organization"
                />
              </FormField>
              {data.subdomain && (
                <div className="space-y-2">
                  <p className="text-small font-medium leading-none">Subdomain</p>
                  <p>
                    <code className="break-all rounded bg-muted px-2 py-1 font-mono text-small">{data.subdomain}</code>
                  </p>
                  <p className="text-caption text-muted-foreground">Chosen at setup. It cannot be changed here.</p>
                </div>
              )}
            </div>
          </FieldErrorsProvider>
        )}
      </CardContent>
    </Card>
  );
}
