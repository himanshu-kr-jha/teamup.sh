import { describe, expect, it } from 'vitest';
import { curlSnippet, gitlabSteps, harborSteps, notifySnippet, tektonSnippet, type SnippetInput } from './snippets';

const url = 'https://teamup.example.com/api/hooks/tuf_abc';
const none: SnippetInput = { url, verify: { mode: 'none', header: '' }, baseUrl: 'https://teamup.example.com' };

describe('snippets', () => {
  it('tekton patches the sink with the address', () => {
    expect(tektonSnippet(none)).toBe(
      `kubectl patch configmap config-events -n tekton-pipelines --type merge -p '{"data":{"sink":"${url}"}}'`
    );
  });

  it('harbor says CloudEvents, and names the auth header only when the feed asks for a header', () => {
    expect(harborSteps(none).join('\n')).toContain('Payload format: CloudEvents');
    expect(harborSteps(none).join('\n')).not.toContain('Auth Header');
    const withHeader = { ...none, verify: { mode: 'header' as const, header: 'Authorization' }, secret: 'tuh_x' };
    expect(harborSteps(withHeader)).toContain('Auth Header: tuh_x');
  });

  it('notify puts the address in the environment, and the header or key when asked for one', () => {
    expect(notifySnippet(none)).toBe(
      `TEAMUP_NOTIFY_URL='${url}' teamup-notify deploy.done --project billing-api --version 1.4.2 --from 1.4.1`
    );
    expect(notifySnippet({ ...none, verify: { mode: 'header', header: 'X-Key' }, secret: 'tuh_x' })).toContain(
      `TEAMUP_NOTIFY_HEADER='X-Key: tuh_x'`
    );
    expect(notifySnippet({ ...none, verify: { mode: 'hmac', header: '' }, secret: 'tus_x' })).toContain(`TEAMUP_NOTIFY_SECRET='tus_x'`);
  });

  it('curl posts the simple JSON, with the header or signature when asked for one', () => {
    expect(curlSnippet(none)).toContain(`"event":"deploy.done"`);
    expect(curlSnippet({ ...none, verify: { mode: 'header', header: 'Authorization' }, secret: 'tuh_x' })).toContain(
      `-H 'Authorization: tuh_x'`
    );
    expect(curlSnippet({ ...none, verify: { mode: 'hmac', header: '' }, secret: 'tus_x' })).toContain('X-TeamUp-Signature: sha256=');
  });

  it('a quote in a value cannot end the shell quoting early', () => {
    expect(notifySnippet({ ...none, url: "https://x/y'z" })).toContain(`'https://x/y'\\''z'`);
  });

  it('gitlab gives the address and the secret token, and which events to tick', () => {
    const steps = gitlabSteps({ ...none, verify: { mode: 'header', header: 'X-Gitlab-Token' }, secret: 'tuh_x' });
    expect(steps).toEqual([
      'In GitLab, open the project or group, then Settings, then Webhooks, then Add new webhook.',
      `URL: ${url}`,
      'Secret token: tuh_x',
      'Trigger: Push events (on the default branch), Merge request events and Pipeline events.',
      'Add webhook, then Test, Merge request events, to see it arrive.',
    ]);
    expect(gitlabSteps(none)[2]).toBe('Secret token: (the secret shown when the feed was made)');
  });
});
