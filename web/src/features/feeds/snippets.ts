import type { FeedVerifyMode } from './types';

export interface SnippetInput {
  /** The full address, with its token. */
  url: string;
  verify: { mode: FeedVerifyMode; header: string };
  /** The header's value or the signing key, when there is one to show. */
  secret?: string;
  /** Where this TeamUp is served from, for the notify script's address. */
  baseUrl: string;
}

/** Quoted for a POSIX shell: inside single quotes, a quote ends and restarts. */
const sh = (value: string) => `'${value.replace(/'/g, `'\\''`)}'`;

export function tektonSnippet({ url }: SnippetInput): string {
  const patch = JSON.stringify({ data: { sink: url } });
  return `kubectl patch configmap config-events -n tekton-pipelines --type merge -p ${sh(patch)}`;
}

export function harborSteps({ url, verify, secret }: SnippetInput): string[] {
  const steps = [
    'In Harbor, open the project, then Webhooks, then New webhook.',
    'Notify type: HTTP.',
    'Payload format: CloudEvents.',
    `Endpoint URL: ${url}`,
  ];
  if (verify.mode === 'header') {
    steps.push(`Auth Header: ${secret ?? '(the secret shown when the feed was made)'}`);
  }
  return steps;
}

export function gitlabSteps({ url, secret }: SnippetInput): string[] {
  return [
    'In GitLab, open the project or group, then Settings, then Webhooks, then Add new webhook.',
    `URL: ${url}`,
    `Secret token: ${secret ?? '(the secret shown when the feed was made)'}`,
    'Trigger: Push events (on the default branch), Merge request events and Pipeline events.',
    'Add webhook, then Test, Merge request events, to see it arrive.',
  ];
}

export function notifySnippet({ url, verify, secret }: SnippetInput): string {
  const env = [`TEAMUP_NOTIFY_URL=${sh(url)}`];
  if (verify.mode === 'header') env.push(`TEAMUP_NOTIFY_HEADER=${sh(`${verify.header}: ${secret ?? '<secret>'}`)}`);
  if (verify.mode === 'hmac') env.push(`TEAMUP_NOTIFY_SECRET=${sh(secret ?? '<key>')}`);
  return `${env.join(' ')} teamup-notify deploy.done --project billing-api --version 1.4.2 --from 1.4.1`;
}

export const notifyDownload = (baseUrl: string) => `${baseUrl}/teamup-notify`;

const SAMPLE_BODY = '{"event":"deploy.done","project":"billing-api","version":"1.4.2","previous":"1.4.1"}';

export function curlSnippet({ url, verify, secret }: SnippetInput): string {
  const lines = [`curl -X POST ${sh(url)}`, `  -H 'Content-Type: application/json'`];
  if (verify.mode === 'header') lines.push(`  -H ${sh(`${verify.header}: ${secret ?? '<secret>'}`)}`);
  if (verify.mode === 'hmac') {
    lines.push(`  -H "X-TeamUp-Signature: sha256=$(printf %s ${sh(SAMPLE_BODY)} | openssl dgst -sha256 -hmac ${sh(secret ?? '<key>')} | sed 's/^.* //')"`);
  }
  lines.push(`  -d ${sh(SAMPLE_BODY)}`);
  return lines.join(' \\\n');
}
