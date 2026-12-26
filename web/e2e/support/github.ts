import { generateKeyPairSync } from 'node:crypto';
import { createServer, type IncomingMessage, type Server } from 'node:http';

// A fake GitHub for the browser tests that connect one: the specs run one at a
// time (workers: 1), so each starts it, connects, and disconnects and closes it.

const PORT = Number(process.env.E2E_GITHUB_PORT ?? 18092);
const BASE = `http://127.0.0.1:${PORT}`;
export const WEBHOOK_SECRET = 'e2e-webhook-secret';

/** Who signs in on GitHub's page, by the code it hands back. */
const ACCOUNTS: Record<string, { id: number; login: string; emails: string[] }> = {
  'alice-code': { id: 501, login: 'alice-gh', emails: ['alice.personal@example.com'] },
  'sam-code': { id: 502, login: 'sam-gh', emails: [] },
};

/**
 * GitHub, as far as TeamUp and a browser can tell: the page where an admin
 * confirms making the app, installing it, the sign-in that links an account,
 * and the API calls TeamUp makes. The server under test is pointed here by
 * TEAMUP_GITHUB_WEB_URL and TEAMUP_GITHUB_API_URL (run.sh).
 */
export async function fakeGitHub() {
  const { privateKey } = generateKeyPairSync('rsa', {
    modulusLength: 2048,
    privateKeyEncoding: { type: 'pkcs1', format: 'pem' },
    publicKeyEncoding: { type: 'spki', format: 'pem' },
  });
  const app: { manifest?: any } = {};
  const collaborators: string[] = [];
  // What people may do with every repository already, by GitHub login.
  const holds: Record<string, string> = {};
  let nextUser = 'alice-code';
  let personalCode = 'made';
  const read = (req: IncomingMessage) =>
    new Promise<string>((done) => {
      let body = '';
      req.on('data', (c) => (body += c));
      req.on('end', () => done(body));
    });

  const server: Server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', BASE);
    const body = await read(req);
    const json = (value: unknown) => res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(value));
    const go = (to: string) => res.writeHead(302, { Location: to }).end();

    // What somebody may do with a repository already.
    const permission = url.pathname.match(/^\/repos\/[^/]+\/[^/]+\/collaborators\/([^/]+)\/permission$/);
    if (permission) return json({ permission: holds[permission[1]] ?? 'none' });
    // Giving and taking away a repository: somebody outside the organization is invited.
    const collab = url.pathname.match(/^\/repos\/([^/]+)\/([^/]+)\/collaborators\/([^/]+)$/);
    if (collab) {
      collaborators.push(`${req.method} ${collab[1]}/${collab[2]} ${collab[3]}${body ? ' ' + JSON.parse(body).permission : ''}`);
      if (req.method === 'PUT') return res.writeHead(201, { 'Content-Type': 'application/json' }).end(JSON.stringify({ id: 7 }));
      return res.writeHead(204).end();
    }
    // Whose name it is: an organization, or somebody's own account.
    if (url.pathname === '/users/cognecto') return json({ id: 1, login: 'cognecto', type: 'Organization' });
    if (url.pathname === '/users/solo-dev') return json({ id: 2, login: 'solo-dev', type: 'User' });
    // The admin presses Create on GitHub's page. A personal account's page
    // has been seen to come back without the state.
    if (/^\/organizations\/[^/]+\/settings\/apps\/new$/.test(url.pathname) && req.method === 'POST') {
      app.manifest = JSON.parse(new URLSearchParams(body).get('manifest') ?? '{}');
      return go(`${app.manifest.redirect_url}?code=made&state=${encodeURIComponent(url.searchParams.get('state') ?? '')}`);
    }
    if (url.pathname === '/settings/apps/new' && req.method === 'POST') {
      app.manifest = JSON.parse(new URLSearchParams(body).get('manifest') ?? '{}');
      return go(`${app.manifest.redirect_url}?code=${personalCode}`);
    }
    if (url.pathname === '/app-manifests/made/conversions') {
      return json({ id: 9001, slug: 'teamup-e2e', client_id: 'Iv1.e2e', client_secret: 'e2e-client-secret', webhook_secret: WEBHOOK_SECRET, pem: privateKey, owner: { login: 'cognecto' } });
    }
    // ...and Install, choosing its repositories.
    if (url.pathname === '/apps/teamup-e2e/installations/new') return go(`${app.manifest.setup_url}?installation_id=77&setup_action=install`);
    if (url.pathname === '/app/installations/77') return json({ id: 77, app_id: 9001, account: { login: 'cognecto' } });
    if (url.pathname === '/app/installations/77/access_tokens') return json({ token: 'installation-token', expires_at: '2099-01-01T00:00:00Z' });
    if (url.pathname === '/installation/repositories') {
      return json({
        repositories: [
          { id: 11, full_name: 'cognecto/photon-web', html_url: 'https://github.com/cognecto/photon-web', private: true },
          { id: 12, full_name: 'cognecto/photon-api', html_url: 'https://github.com/cognecto/photon-api', private: true },
        ],
      });
    }
    // Somebody signs in to link their account.
    if (url.pathname === '/login/oauth/authorize') {
      return go(`${url.searchParams.get('redirect_uri')}?code=${nextUser}&state=${encodeURIComponent(url.searchParams.get('state') ?? '')}`);
    }
    if (url.pathname === '/login/oauth/access_token') return json({ access_token: `user-${new URLSearchParams(body).get('code')}` });
    const who = ACCOUNTS[(req.headers.authorization ?? '').replace('token user-', '')];
    if (url.pathname === '/user' && who) return json({ id: who.id, login: who.login });
    if (url.pathname === '/user/emails' && who) return json(who.emails.map((email) => ({ email, verified: true })));
    res.writeHead(404).end();
  });
  await new Promise<void>((done) => server.listen(PORT, '127.0.0.1', done));
  return {
    signInAs: (code: string) => (nextUser = code),
    personalCodeIs: (code: string) => (personalCode = code),
    collaborators,
    holds,
    hookUrl: () => app.manifest?.hook_attributes?.url as string,
    close: () => new Promise((done) => server.close(done)),
  };
}
