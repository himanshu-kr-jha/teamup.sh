# API keys and the TeamUp MCP server

Status: built on branch `api-keys-mcp`, 25 December 2026.

People's AI agents (Claude Code, Cursor and any other MCP client or script) use TeamUp tasks as an issue tracker.
A person makes a personal API key in Settings, and the agent uses it with the plain REST API or with TeamUp's own MCP server at `/api/mcp`.
A key acts as its owner and never more: every request it makes goes through the same routes, handlers and service code as the app, so every existing permission rule applies unchanged.

## 1. Owner decisions (25 December 2026)

1. Every member may make keys for themselves.
   An org admin can turn API keys off for the whole organization; existing keys then stop working until it is turned back on.
   An org admin can see and revoke any member's key.
2. A key reaches tasks and projects only: tasks (create, read, update fields, status, assignee, due date, priority, labels, blocked on), comments, projects (list), my tasks, search, and starting a task's branch.
   Each key is read-only or read-write.
   Everything else (chat, calls, admin, auth, files, keys themselves) is refused with a clear 403.
3. Expiry is 30, 90 (the default) or 365 days, or never; an org admin can forbid "never".
   The owner is warned, by a notification and in Settings, 7 days before a key expires.
4. TeamUp serves a remote MCP server over Streamable HTTP, authenticated by the key as a Bearer token.

## 2. The key

- Format: `tuk_` followed by 32 random bytes in unpadded base64url, 47 characters in all, the same shape as a feed token (`internal/feeds/token.go`).
  The prefix lets secret scanners (GitHub's, gitleaks) recognise a leaked key, and lets the server tell a key from a session token without parsing it.
- Kept only as its SHA-256, plus a hint of its last four characters so a person can tell keys apart (`tuk_…h3Qx`).
  SHA-256 rather than bcrypt for the same reason as refresh tokens: 256 bits of CSPRNG output cannot be guessed, and an unsalted hash can be looked up by index.
  After the lookup the hashes are compared again with `subtle.ConstantTimeCompare`.
- Shown once, in the dialog that creates it, with a copy button and the setup snippets.
- Each key has a name (1 to 60 characters, unique among the owner's keys that still work; a revoked or expired key gives its name up, checked by the service with the person's row locked, since an index cannot use the time), a scope (`read` or `write`), created, expires (or never), last used (time and client address), and revoked (time and by whom).
- At most 20 live (not revoked, not expired) keys per person.

## 3. Tables (migration 0079)

PR #260 takes 0078, so this is 0079.

```sql
api_keys (
  id UUID PK, org_id UUID → organizations, user_id UUID → users,
  name VARCHAR(60), scope VARCHAR(8) CHECK IN ('read','write'),
  token_hash BYTEA UNIQUE, hint VARCHAR(4),
  created_at, expires_at NULL (never),
  last_used_at NULL, last_used_ip TEXT NULL,
  revoked_at NULL, revoked_by UUID NULL → users,
  expiry_warned_at NULL
)
UNIQUE (user_id, lower(name)) WHERE revoked_at IS NULL

api_key_settings (
  org_id UUID PK → organizations,
  enabled BOOLEAN DEFAULT TRUE, allow_never BOOLEAN DEFAULT TRUE,
  updated_by, updated_at
)                                -- no row: on, and never allowed

task_activities.api_key_id UUID NULL → api_keys ON DELETE SET NULL, api_key_name VARCHAR(60) NULL
task_comments.api_key_id   UUID NULL → api_keys ON DELETE SET NULL, api_key_name VARCHAR(60) NULL

roles.permissions of the built-in admin role gain "api_keys.manage"
```

The key's name is copied onto activity and comments, so the history still says which key did it after the key is renamed or gone.

## 4. Authenticating a request

`internal/auth.AuthMiddleware` looks at `Authorization: Bearer tuk_…` before the cookie: an explicit key wins over a browser session.
`internal/apikeys` answers it with one indexed query joining the key, its owner and the organization's settings, and refuses when:

| Case | Status | Message |
| --- | --- | --- |
| No such key | 401 | This API key is not valid. |
| Revoked | 401 | This API key was revoked. |
| Expired | 401 | This API key expired on 2027-03-25. |
| Owner deactivated or removed | 401 | The person this API key belongs to can no longer sign in. |
| Organization turned keys off | 403 | API keys are turned off for this organization. |

A 401 carries `WWW-Authenticate: Bearer realm="TeamUp"` and no `resource_metadata`, because TeamUp does not offer OAuth to MCP clients; `/.well-known/oauth-protected-resource` and `/.well-known/oauth-authorization-server` already answer 404 JSON instead of the web app (the router's NoRoute serves the app only for paths without a dot), so a client that probes them is not handed HTML.

A request with a key then carries exactly what a signed-in request carries (user, organization, roles, permissions as they are now), plus the key's id, name and scope, on the gin context and on the request's context (`auth.APIKeyFrom(ctx)`).
Permissions are read on every request, so a role taken away applies to keys at once, as it does to sessions.

The middleware leaves the sign-in (`auth.KeySession`: the token, who it is, their permissions) on the request's context.
The MCP endpoint carries it on the requests its tools make in process, and the middleware uses it instead of looking the key up again when, and only when, the request names the same token.
So a tool call costs one key lookup however many requests the tool makes, and a client cannot forge it, as nothing it sends can put a value on a context.

### 4.1 What a key may reach

A fixed list of routes, by method and route as registered (`internal/apikeys/policy.go`); anything else answers 403 "API keys cannot be used for this. They reach tasks and projects only."

| Scope | Routes |
| --- | --- |
| read | `GET /api/tasks`, `GET /api/tasks/:id`, `GET /api/tasks/:id/comments`, `GET /api/tasks/:id/activities`, `GET /api/tasks/:id/watchers`, `GET /api/tasks/:id/code`, `GET /api/tasks/assignable-users`, `GET /api/labels`, `GET /api/projects`, `POST /api/mcp` |
| write | `POST /api/tasks`, `PATCH /api/tasks/:id`, `POST /api/tasks/:id/project`, `POST /api/tasks/:id/comments`, `POST /api/tasks/:id/labels`, `DELETE /api/tasks/:id/labels/:labelId`, `POST /api/tasks/:id/watchers`, `DELETE /api/tasks/:id/watchers/:userId`, `POST /api/tasks/:id/branches` |

A read-only key on a write route answers 403 "This API key is read-only. Make a read-write key to change tasks."
A startup check fails the server when the list names a route that does not exist, as `checkLimitRoutes` does for rate limits.
The key routes themselves are not on the list, so a key can never make, list or revoke keys.
`/ws` never accepts a key: it validates a JWT, which a key is not.

### 4.2 Security

- A key is never accepted in a query string: any request whose query carries `tuk_` is answered 400 before routing, and the access log records paths only.
- A key is never logged: the access log writes the path and never headers, and the audit log writes the key's id and name only.
- CSRF does not apply: a key is a Bearer header a browser never sends by itself.
  The MCP endpoint also refuses a request whose `Origin` is not TeamUp's own, as the MCP transport requires against DNS rebinding.
- A task in another organization answers 404, exactly like a task that does not exist, because every handler reads within the caller's organization.
- Last used is written at most once a minute per key, or at once when the address changes, so a busy agent does not write a row per request.

## 5. Attribution and audit

- Anything done with a key is done by its owner: `user_id` everywhere is the owner's.
- Every task activity row written during a key's request carries the key's id and name, and the task's history shows "via API key 'Claude on my laptop'".
- A comment written with a key carries them too, and shows the same line under the author's name.
- The audit log (`audit_logs`) records:
  - `api_key.created`, `api_key.revoked` (with who revoked it, the owner or an admin), `api_key.settings_changed`;
  - `api_key.request` for every request with a key that is not a read, with `{keyId, keyName, method, route, status}` and the client address.
  Reads are not audited; they would drown the log, and last used already records them.
  The secret is never written anywhere.

## 6. Rate limits

On top of the per-person and per-address limits every request already meets:

| Rule | Limit | Counted per |
| --- | --- | --- |
| `api-key` | 300 a minute | key |
| `api-key-write` | 60 a minute | key, requests that are not reads |
| `api-key-create` | 30 an hour | person, `POST /api/api-keys` |

An MCP tool call is one `POST /api/mcp`, counted as a read whatever the tool does, plus the REST requests the tool makes, each counted as the read or write it is.

## 7. Routes for keys (sessions only)

| Route | Who | What |
| --- | --- | --- |
| `GET /api/api-keys` | anybody | My keys, newest first, with the organization's settings and whether each expires within 7 days |
| `POST /api/api-keys` | anybody | `{name, scope: "read"\|"write", expiresInDays: 30\|90\|365\|0}`, 0 is never; answers `{key, secret}` once |
| `DELETE /api/api-keys/:id` | the owner, or `api_keys.manage` | Revoke |
| `GET /api/api-keys/all` | `api_keys.manage` | Everybody's keys with their owners |
| `GET /api/api-keys/settings` | anybody | `{enabled, allowNever}` |
| `PUT /api/api-keys/settings` | `api_keys.manage` | `{enabled, allowNever}` |

Forbidding "never" gives every working key of the organization that never expires an expiry 90 days from that moment, and tells each owner (kind `apikey.expiring`, "Your API key 'x' now expires on 25 March 2027"); the usual warning follows a week before. Allowing "never" again does not take the dates away. The audit entry says how many keys were given a date.

## 8. The MCP server

- Endpoint: `POST /api/mcp`, Streamable HTTP, built on the official Go SDK `github.com/modelcontextprotocol/go-sdk` v1.9.1.
- Protocol versions: the SDK negotiates 2026-07-28 (the current one) and the handshake-based ones before it back to 2024-11-05, so Claude Code, Cursor and older clients all connect.
- Stateless: no `Mcp-Session-Id`, every POST stands alone, so it works behind any number of replicas; GET and DELETE answer 405 (they are on the key's reach list for that reason, so a client sees 405 and not a refusal it would take for a broken key).
  JSON responses rather than SSE: no tool streams.
- Authenticated by the key as a Bearer token through the same middleware; a session cookie alone is refused with 401.
- One message per request: a JSON-RPC batch (a body whose first character is `[`) is refused with 400 and JSON-RPC error -32600 before the SDK reads it.
  The SDK still takes batches from a client that names no protocol version, and would run every call in one at once off a single request.
- At most 4 tool calls run at once per key (`MaxToolCallsPerKey`); one more answers an `isError` result saying so, rather than queueing work nobody may be waiting for.
- `update_task` checks its labels exist before changing anything; it then sends the fields in one request and the project move and each label in their own, and if one is refused (the rate limit, a permission) its answer lists exactly what was already applied and what was not.
- Each tool makes its REST request in process, through the same router, with the caller's key, so a tool can do exactly what the same request with curl can do and nothing else, with the same validation, permissions, limits, attribution and audit.
- A refusal or validation error from the API comes back as a tool result with `isError: true` and the API's own message, so the agent can read and correct it; arguments that break the tool's schema are also an `isError` result naming the field, as the SDK reports them; only an unknown tool or method is a JSON-RPC error.

### 8.1 Tools

Every tool's description says what it does, its inputs and its limits, written for an agent.
Tasks are named by id (a UUID) or by key (`PHO-12`) wherever a tool takes a task.

| Tool | Scope | Inputs | Does |
| --- | --- | --- | --- |
| `whoami` | read | none | The key's owner, organization, scope and expiry |
| `list_projects` | read | none | Every project: id, key, name, description |
| `list_my_tasks` | read | `as` (assigned, created, added, all), `status` | The owner's own tasks |
| `search_tasks` | read | `query`, `status`, `projectId`, `assigneeId`, `labelId`, `limit` (1-100, 25) | Tasks whose title contains the words (the same search as the task list) |
| `get_task` | read | `task` | One task with its comments, recent history and linked code |
| `list_labels` | read | none | The organization's labels |
| `list_assignable_people` | read | none | People the owner may assign work to |
| `create_task` | write | `title`, `description`, `projectId`, `assigneeId`, `status`, `priority`, `type`, `dueDate`, `startDate`, `labelIds`, `blockedOn` | Makes a task |
| `update_task` | write | `task`, then any of `title`, `description`, `status`, `priority`, `type`, `assigneeId`, `dueDate`, `startDate`, `blockedOn`, `addLabelIds`, `removeLabelIds` | Changes a task |
| `comment_on_task` | write | `task`, `text` | Adds a comment |
| `link_branch_or_pr` | read without `repositoryId`, write with it | `task`, `repositoryId`, `base` | Gives the branch name that links code to the task, the task's linked branches, pull requests and commits, and the project's repositories; with `repositoryId`, starts the branch on that repository |

Linking is how TeamUp already works: a branch, pull request title or commit that names the task's key is linked to it when GitHub or Bitbucket reports it.
There is no linking of an arbitrary URL, because the app has none; the tool says so.
JSON schemas are generated from the Go input types in `internal/apikeys/mcp_tools.go` and are visible to any client with `tools/list`; `internal/apikeys/mcp_test.go` checks each one.

## 9. Expiry warning

A sweep every hour, on every replica, claims keys that expire within 7 days and have not been warned (`UPDATE … SET expiry_warned_at = NOW() … RETURNING`, so one replica wins each), and notifies the owner; a warning that could not be sent is given back, so the next sweep sends it: kind `apikey.expiring`, "Your API key 'x' expires on 2 January", opening Settings, API keys.
Settings marks such a key "Expires in 3 days" in amber.

## 10. UI

- Settings, a new "API keys" tab (`?tab=api-keys`):
  - the list: name, Read only or Read and write, the hint, created, expires (or Never; amber within 7 days, red once expired), last used (time and address), and Revoke;
  - "New API key": name, access (Read only, Read and write), expiry (30 days, 90 days, 1 year, Never; Never hidden when the admin forbade it);
  - once made, a dialog with the key, a copy button, "It will not be shown again", and tabs of setup snippets: Claude Code, Cursor, another MCP client, curl;
  - when the organization turned keys off, a notice instead of the button.
- Organization, a new "API keys" tab for `api_keys.manage`: the switch "Allow API keys", the switch "Allow keys that never expire", and everybody's keys with their owner and Revoke.
- A task's history and comments show "via API key 'name'".

## 11. Owner's answers (25 December 2026)

1. Admin power is a new permission, `api_keys.manage` ("Manage API keys"), given to the built-in admin role and therefore to the owner; a custom role can be given it on the Roles screen.
2. A key cannot delete a task, create a project or create a label.
3. Comments made with a key are text only; attaching files needs the files API, which keys do not reach.
4. When an admin turns off keys that never expire, every working key of the organization that never expires gets an expiry 90 days from that moment, and its owner is told; the usual 7-day warning follows. Turning it back on does not undo that.
5. Only changes are written to the audit log (and key changes), not reads; last used covers reads.
6. The MCP tool list is the same for every key; a write tool used with a read-only key answers with the API's read-only refusal.
7. Revoked and expired keys stay listed (greyed) so their history keeps a name; there is no hard delete.
8. A key's owner who must change their password (an admin reset it) is refused with the existing "set your own password" 403 until they do.
9. "Linking a task to a branch or PR" is TeamUp's existing linking: a branch, PR or commit that names the task's key is linked by the GitHub or Bitbucket integration, and `link_branch_or_pr` gives the branch name to use and can start the branch where the owner has repository access.
   There is no tool to attach an arbitrary URL to a task.
10. The MCP endpoint takes only a key; a browser session alone is refused with 401, so a page cannot drive it with a member's cookie.
