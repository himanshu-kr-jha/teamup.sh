import { useEffect, useId, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { BadgeCheck, LoaderCircle, Trash, Upload } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/shared/components/ui/dialog';
import { Input } from '@/shared/components/ui/input';
import { Label } from '@/shared/components/ui/label';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { MAIL_DOMAINS_KEY, mailAdminApi, type MailDomain } from './api';
import { BIMI_WHO_SHOWS, certificateProblem, logoSizeWords, svgFileProblem } from './bimi';
import { CheckRow, DnsValueBox } from './dnsParts';

/**
 * Organization, Mail, "Brand logo in inboxes (BIMI)" (.scratch/mail/spec.md,
 * "Sender pictures and BIMI"): the organization's logo beside its mail in
 * other people's inboxes. The administrator uploads an SVG Tiny PS logo for
 * the primary domain, TeamUp serves it at a public address and shows the TXT
 * record to publish, and the record is checked with the domain's others.
 * Optional: nothing about sending or receiving depends on it.
 */
export function BimiCard() {
  const domains = useQuery({ queryKey: MAIL_DOMAINS_KEY, queryFn: async () => (await mailAdminApi.domains()).data.domains });
  // Every proved domain: an organization with several brands gives each its own logo.
  const shown = (domains.data ?? []).filter((d) => d.verified);
  return (
    <Card data-testid="mail-bimi">
      <CardHeader className="space-y-3 p-4 sm:p-6">
        <CardTitle className="flex items-start gap-2 text-xl leading-snug">
          <BadgeCheck className="mt-[0.2em] h-5 w-5 shrink-0" aria-hidden="true" />
          Brand logo in inboxes (BIMI)
        </CardTitle>
        <p className="text-sm text-muted-foreground">
          Optional. Your logo beside your organization&apos;s mail in the inboxes it reaches, through the BIMI standard. Upload it as an SVG Tiny PS
          file: square, with a title, at most 32 KB.
        </p>
        <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
          {BIMI_WHO_SHOWS.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      </CardHeader>
      <CardContent className="space-y-4 p-4 pt-0 sm:p-6 sm:pt-0">
        {domains.isPending && <LoaderCircle role="img" className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />}
        {domains.isError && <p className="text-sm text-destructive">{apiErrorMessage(domains.error, 'Could not load the mail domains.')}</p>}
        {domains.data && shown.length === 0 && <p className="text-sm text-muted-foreground">Prove a domain above first; its logo goes here.</p>}
        {shown.map((d) => (
          <BimiDomain key={d.id} domain={d} />
        ))}
      </CardContent>
    </Card>
  );
}

function BimiDomain({ domain }: { domain: MailDomain }) {
  const toast = useToast();
  const qc = useQueryClient();
  const file = useRef<HTMLInputElement>(null);
  const ids = { file: useId(), cert: useId(), certError: useId() };
  const bimi = domain.bimi ?? null;
  const saved = bimi?.certificateUrl ?? '';
  const [cert, setCert] = useState(saved);
  // What the server has, whenever that changes (a save, another administrator's).
  useEffect(() => setCert(saved), [saved]);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<null | 'upload' | 'cert' | 'check'>(null);
  const [removing, setRemoving] = useState(false);
  const certError = certificateProblem(cert);
  const refresh = () => qc.invalidateQueries({ queryKey: MAIL_DOMAINS_KEY });

  const upload = async (chosen: File) => {
    setError('');
    const problem = svgFileProblem(chosen);
    if (problem) {
      setError(problem);
      return;
    }
    setBusy('upload');
    try {
      const svg = await chosen.text();
      await mailAdminApi.setBimi(domain.id, { svg, certificateUrl: bimi ? bimi.certificateUrl : cert.trim() });
      await refresh();
      toast.success(`The logo for ${domain.name} is saved.`);
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not save the logo.'));
    } finally {
      setBusy(null);
      if (file.current) file.current.value = '';
    }
  };

  const saveCert = async () => {
    setError('');
    setBusy('cert');
    try {
      await mailAdminApi.setBimi(domain.id, { certificateUrl: cert.trim() });
      await refresh();
      toast.success('The certificate address is saved.');
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not save the certificate address.'));
    } finally {
      setBusy(null);
    }
  };

  const checkAgain = async () => {
    setError('');
    setBusy('check');
    try {
      await mailAdminApi.check(domain.id);
      await refresh();
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not check the record.'));
    } finally {
      setBusy(null);
    }
  };

  return (
    <section data-testid="mail-bimi-domain" data-domain={domain.name} aria-label={`BIMI for ${domain.name}`} className="min-w-0 space-y-4 rounded-lg border border-border p-3 sm:p-4">
      <div className="flex min-w-0 flex-wrap items-center gap-3">
        {bimi ? (
          <img
            src={bimi.previewUrl}
            alt={`BIMI logo for ${domain.name}`}
            className="h-16 w-16 shrink-0 rounded-full border border-border bg-white object-contain"
          />
        ) : (
          <span className="flex h-16 w-16 shrink-0 items-center justify-center rounded-full border border-dashed border-border bg-muted/40 text-xs text-muted-foreground" aria-hidden="true">
            No logo
          </span>
        )}
        <div className="min-w-0 flex-1 basis-40">
          <h4 className="break-all text-base font-semibold">{domain.name}</h4>
          <p className="text-sm text-muted-foreground">{bimi ? `SVG Tiny PS, ${logoSizeWords(bimi.bytes)}` : 'No logo yet.'}</p>
        </div>
        <div className="flex w-full gap-2 sm:w-auto">
          <input
            ref={file}
            id={ids.file}
            type="file"
            accept=".svg,image/svg+xml"
            className="sr-only"
            aria-label="Choose an SVG logo"
            onChange={(e) => {
              const chosen = e.target.files?.[0];
              if (chosen) void upload(chosen);
            }}
          />
          <Button
            size="sm"
            variant={bimi ? 'outline' : 'default'}
            className="flex-1 sm:flex-none"
            aria-label={bimi ? 'Replace logo' : 'Upload logo'}
            disabled={busy !== null}
            onClick={() => file.current?.click()}
          >
            {busy === 'upload' ? <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" /> : <Upload className="mr-2 h-4 w-4" aria-hidden="true" />}
            {bimi ? (
              <>
                Replace<span className="hidden sm:inline">&nbsp;logo</span>
              </>
            ) : (
              'Upload logo'
            )}
          </Button>
          {bimi && (
            <Button
              size="sm"
              variant="outline"
              className="flex-1 sm:flex-none"
              aria-label="Remove logo"
              disabled={busy !== null}
              onClick={() => setRemoving(true)}
            >
              <Trash className="mr-2 h-4 w-4" aria-hidden="true" />
              {/* On a phone the two buttons share one line: the words are short, the name stays whole. */}
              Remove<span className="hidden sm:inline">&nbsp;logo</span>
            </Button>
          )}
        </div>
      </div>

      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      {bimi && (
        <>
          <form
            className="space-y-2"
            onSubmit={(e) => {
              e.preventDefault();
              if (!certError) void saveCert();
            }}
          >
            <Label htmlFor={ids.cert}>Certificate address (VMC or CMC, optional)</Label>
            <div className="flex min-w-0 flex-wrap gap-2">
              <Input
                id={ids.cert}
                className="min-w-0 flex-1 basis-56"
                value={cert}
                inputMode="url"
                autoComplete="off"
                placeholder="https://"
                aria-invalid={certError ? true : undefined}
                aria-describedby={certError ? ids.certError : undefined}
                onChange={(e) => setCert(e.target.value)}
              />
              <Button type="submit" size="sm" variant="outline" className="h-9" disabled={busy !== null || !!certError || cert.trim() === bimi.certificateUrl}>
                {busy === 'cert' && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                Save certificate address
              </Button>
            </div>
            {certError ? (
              <p id={ids.certError} className="text-sm text-destructive">
                {certError}
              </p>
            ) : (
              <p className="text-xs text-muted-foreground">The PEM file&apos;s address your certificate authority gave you, for the record&apos;s a= tag.</p>
            )}
          </form>

          <div className="space-y-2">
            <p className="text-sm">Add this TXT record at your DNS provider:</p>
            <DnsValueBox label="BIMI" kind="name" value={bimi.recordName} />
            <DnsValueBox label="BIMI" kind="value" value={bimi.recordValue} />
          </div>

          <div className="space-y-2">
            {bimi.check ? (
              <CheckRow check={bimi.check} recordShown />
            ) : (
              <p className="text-sm text-muted-foreground">Not checked yet.</p>
            )}
            <Button size="sm" variant="outline" disabled={busy !== null} onClick={() => void checkAgain()}>
              {busy === 'check' && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              Check again
            </Button>
          </div>
        </>
      )}
      {removing && <RemoveLogoDialog domain={domain} onClose={() => setRemoving(false)} />}
    </section>
  );
}

function RemoveLogoDialog({ domain, onClose }: { domain: MailDomain; onClose: () => void }) {
  const toast = useToast();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const go = async () => {
    setBusy(true);
    setError('');
    try {
      await mailAdminApi.removeBimi(domain.id);
      await qc.invalidateQueries({ queryKey: MAIL_DOMAINS_KEY });
      toast.success(`The logo for ${domain.name} is removed.`);
      onClose();
    } catch (err) {
      setError(apiErrorMessage(err, 'Could not remove the logo.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent role="alertdialog" className="max-w-md">
        <DialogHeader>
          <DialogTitle>Remove the logo for {domain.name}?</DialogTitle>
          <DialogDescription>
            Its address stops answering, so inboxes stop showing it, and the certificate address goes with it. Remove the default._bimi TXT record at your DNS provider too.
          </DialogDescription>
        </DialogHeader>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="destructive" disabled={busy} onClick={() => void go()}>
            {busy && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
            Remove
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
