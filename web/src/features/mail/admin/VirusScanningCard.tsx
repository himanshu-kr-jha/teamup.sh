import { useId } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CircleCheck, CircleX, LoaderCircle, ShieldCheck } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { mailAdminApi } from './api';
import { VIRUS_SCANNING_KEY, blockedCounts, signatureWords, staleWords, stateWords } from './virusScanning';

/**
 * Organization, Mail, "Virus scanning" (.scratch/mail/spec.md, section 11, "The admin card"), for whoever
 * holds mail.manage, also on a server without TeamUp Mail, since the scanner covers chat and Drive too:
 * whether it answers, its versions and the signatures' date, and how much it blocked in the last 30 days,
 * as counts only.
 */
export function VirusScanningCard() {
  const titleId = useId();
  const countsId = useId();
  const q = useQuery({
    queryKey: VIRUS_SCANNING_KEY,
    queryFn: async () => (await mailAdminApi.virusScanning()).data,
    // What the monitor saw is a minute old at most; the card follows it while open.
    refetchInterval: 60_000,
  });
  const v = q.data;
  const working = v?.state === 'working';
  const stale = v ? staleWords(v) : null;

  return (
    <Card role="region" aria-labelledby={titleId}>
      <CardHeader className="p-4 sm:p-6">
        <CardTitle id={titleId} className="flex items-center gap-2 text-xl">
          <ShieldCheck className="h-5 w-5" aria-hidden="true" />
          Virus scanning
        </CardTitle>
      </CardHeader>
      <CardContent className="p-4 pt-0 sm:p-6 sm:pt-0">
        {q.isPending ? (
          <LoaderCircle role="img" className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />
        ) : !v ? (
          <p className="text-sm text-destructive">{apiErrorMessage(q.error, 'Could not load virus scanning.')}</p>
        ) : (
          <div data-testid="virus-scanning" data-state={v.state} className="space-y-5">
            <div className="flex min-w-0 items-start gap-2">
              {working ? (
                <CircleCheck className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
              ) : (
                <CircleX className="mt-0.5 h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />
              )}
              <div className="min-w-0 flex-1 space-y-1 text-sm">
                <p
                  data-testid="virus-scanning-state"
                  className={cn('font-medium', working ? 'text-emerald-600 dark:text-emerald-400' : 'text-destructive')}
                >
                  {stateWords(v)}
                </p>
                {v.state !== 'off' && v.engineVersion && (
                  <>
                    <p className="text-muted-foreground">ClamAV {v.engineVersion}</p>
                    <p data-testid="virus-signatures" className="break-words text-muted-foreground">
                      {signatureWords(v)}
                    </p>
                  </>
                )}
                {v.state !== 'off' && stale && <p className="font-medium text-destructive">{stale}</p>}
                {v.state !== 'off' && !v.mailScanned && (
                  <p className="text-muted-foreground">Mail is not scanned on this server: no virus scanner is in front of the mail engine.</p>
                )}
              </div>
            </div>
            <section aria-labelledby={countsId} className="space-y-2">
              <h3 id={countsId} className="text-sm font-medium">
                Blocked in the last 30 days
              </h3>
              <dl className="grid gap-x-6 sm:grid-cols-2">
                {blockedCounts(v.blocked).map((c) => (
                  <div
                    key={c.id}
                    data-testid={`virus-blocked-${c.id}`}
                    data-count={c.count}
                    className="flex min-w-0 items-baseline justify-between gap-3 border-b border-border py-2 text-sm"
                  >
                    <dt className="min-w-0 text-muted-foreground">{c.label}</dt>
                    <dd className="font-medium tabular-nums">{c.count}</dd>
                  </div>
                ))}
              </dl>
              <p className="text-xs text-muted-foreground">Counts only: never a file&apos;s name, a subject or who it was.</p>
            </section>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
