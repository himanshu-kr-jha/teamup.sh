# API keys and the TeamUp MCP server

An API key lets an AI agent, such as Claude Code or Cursor, or a script of yours, work with TeamUp tasks and projects as you.
Agents connect to TeamUp's MCP server, and scripts call the REST API.
Either way, a key does no more than you can do in the app, and everything it changes shows as yours, "via API key" and the key's name.

## Contents

1. [Make a key](#1-make-a-key)
2. [Connect Claude Code](#2-connect-claude-code)
3. [Connect Cursor and other MCP clients](#3-connect-cursor-and-other-mcp-clients)
4. [What an agent can do: the tools](#4-what-an-agent-can-do-the-tools)
5. [The REST API with curl](#5-the-rest-api-with-curl)
6. [Read-only and read-write keys](#6-read-only-and-read-write-keys)
7. [Expiry](#7-expiry)
8. [Revoking a key](#8-revoking-a-key)
9. [For administrators](#9-for-administrators)
10. [Security](#10-security)

## 1. Make a key

Open **Settings**, then the **API keys** tab, and choose **New key**.

- **Name**: where the key is used, such as "Claude Code on my laptop".
  Make one key for each agent or machine, so you can revoke one without stopping the rest.
- **Access**: **Read and write** to let the agent make, change and comment on tasks, or **Read only** to let it look and never change anything.
- **Expires after**: 30 days, 90 days (the default), 1 year, or never, if your organization allows keys that never expire.

Choose **Make key**.
The key, starting `tuk_`, is shown once, with a **Copy** button and the setup for Claude Code, Cursor, other MCP clients and curl.
TeamUp keeps only a fingerprint of it, so once you close the dialog nobody can show it to you again.
If you lose it, revoke it and make another.

Each person may have up to 20 keys that still work.

## 2. Connect Claude Code

Run this once in a terminal, with your TeamUp address and your key:

```sh
claude mcp add --transport http teamup https://teamup.example.com/api/mcp --header "Authorization: Bearer tuk_..."
```

Add `--scope user` to have TeamUp in every project, or `--scope project` to share the server with a project's `.mcp.json`.
A shared `.mcp.json` should never hold the key itself; Claude Code reads it from the environment instead:

```json
{
  "mcpServers": {
    "teamup": {
      "type": "http",
      "url": "https://teamup.example.com/api/mcp",
      "headers": { "Authorization": "Bearer ${TEAMUP_API_KEY}" }
    }
  }
}
```

Then ask Claude Code things like "what is on my plate in TeamUp", "make a TeamUp task for this bug", or "move PHO-12 to in review and say what I changed".
Run `/mcp` in Claude Code to see the connection and its tools.

## 3. Connect Cursor and other MCP clients

Cursor reads MCP servers from `~/.cursor/mcp.json`, or `.cursor/mcp.json` in a project:

```json
{
  "mcpServers": {
    "teamup": {
      "url": "https://teamup.example.com/api/mcp",
      "headers": { "Authorization": "Bearer tuk_..." }
    }
  }
}
```

Any other MCP client that speaks the Streamable HTTP transport works the same way.
The server's address is your TeamUp address followed by `/api/mcp`, and the key goes in the `Authorization` header as `Bearer tuk_...`.
The server is stateless: every request stands alone, there is no session to keep, and it supports the MCP protocol versions from 2024-11-05 to 2026-07-28.
It takes one JSON-RPC message per request; a batch is refused.
One key may have 4 tool calls running at once; one more is answered with an error saying so.
TeamUp does not offer OAuth sign-in to MCP clients; a client that asks for it should be given the key as a header instead.

## 4. What an agent can do: the tools

| Tool | Needs | What it does |
| --- | --- | --- |
| `whoami` | any key | Says whose key it is, the organization, and the key's name, access and expiry. |
| `list_projects` | any key | Lists the projects, with the key prefix of their tasks and their code repositories. |
| `list_my_tasks` | any key | Your tasks: assigned to you (the default), made by you, those you were added to, or all; optionally one status. |
| `search_tasks` | any key | Finds the organization's tasks whose title or key contains every one of the words, narrowed by status, project, assignee or label. |
| `get_task` | any key | One task in full: fields, description, what it is blocked on, labels, comments, recent history and linked code. |
| `list_labels` | any key | The task labels and their ids. |
| `list_assignable_people` | any key | The people you may give tasks to: yourself, and the people on teams you manage (everybody, for an administrator). |
| `create_task` | read-write | Makes a task: title, and optionally description, project, assignee, status, priority, type, due and start dates, labels and what it is blocked on. |
| `update_task` | read-write | Changes only the fields given, including labels, what it is blocked on, and moving it into a project. |
| `comment_on_task` | read-write | Adds a comment in Markdown. |
| `link_branch_or_pr` | any key; read-write to start a branch | Gives the branch name that links code to the task, the task's linked branches, pull requests and commits, and can start the branch on a repository you have access to. |

A task is named by its key, such as `PHO-12`, or by its id.
When TeamUp refuses something, the tool answers with TeamUp's own message, so the agent can read it and correct itself.
If `update_task` is refused partway, for example by the rate limit, its answer says exactly which changes were already applied and which were not.

Linking code works as it does in the app: a branch, pull request or commit whose name, title or message contains the task's key is linked to the task by the GitHub or Bitbucket integration.
There is no way to attach any other address to a task.

A key cannot delete a task, make a project or make a label.

## 5. The REST API with curl

A key works with the same REST API the app uses, for the task and project routes below.
Send it in the `Authorization` header; a key in an address is refused.

```sh
KEY=tuk_...
BASE=https://teamup.example.com

# Your tasks, then any task whose title has "login" in it.
curl -H "Authorization: Bearer $KEY" "$BASE/api/tasks?scope=mine"
curl -H "Authorization: Bearer $KEY" "$BASE/api/tasks?search=login&status=todo"

# One task by its key or id; its comments and history by its id.
curl -H "Authorization: Bearer $KEY" "$BASE/api/tasks/PHO-12"
curl -H "Authorization: Bearer $KEY" "$BASE/api/tasks/<id>/comments"
curl -H "Authorization: Bearer $KEY" "$BASE/api/tasks/<id>/activities"

# Make a task, change it, and comment on it.
curl -X POST -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"title": "Fix the sign-in loop", "priority": "high", "taskType": "bug"}' "$BASE/api/tasks"
curl -X PATCH -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"status": "in_review"}' "$BASE/api/tasks/<id>"
curl -X POST -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"content": "Fixed in the cookie path."}' "$BASE/api/tasks/<id>/comments"
```

What a key reaches:

| Method | Route | Needs |
| --- | --- | --- |
| GET | `/api/tasks` (filters `scope=mine`, `as`, `status`, `projectId`, `assigneeId`, `labelId`, `search`, `priority`, `due`; paging `limit`, see below) | any key |
| GET | `/api/tasks/:id` (an id or a key such as `PHO-12`) | any key |
| GET | `/api/tasks/:id/comments`, `/activities`, `/watchers`, `/code` (an id) | any key |
| GET | `/api/tasks/assignable-users`, `/api/labels`, `/api/projects` | any key |
| POST | `/api/tasks` | read-write |
| PATCH | `/api/tasks/:id` | read-write |
| POST | `/api/tasks/:id/project`, `/comments`, `/labels`, `/watchers`, `/branches` | read-write |
| DELETE | `/api/tasks/:id/labels/:labelId`, `/api/tasks/:id/watchers/:userId` | read-write |
| POST | `/api/mcp` | any key |

Anything else, such as chat, calls, files, administration, sign-in or the keys themselves, answers 403 with "API keys cannot be used for this".

The task list:

- `search` finds every word, in any order, in a task's title or key.
- `priority` is `low`, `medium`, `high` or `urgent`.
- `due` is `overdue` (past its date and not done), `none` (no due date), or `week` with `dueBy`, an RFC 3339 time: due from now until then and not done.
- Without `limit` the answer is `{"tasks": [...]}`, every matching task up to 1,000.
- With `limit=N` (1 to 1,000) it is a board: up to N tasks of each status, newest first (your own first, unless `scope=mine`), and `"totals"`, how many tasks of each status match in all.
  `limit.done=150` (or any other status) shows one status further, and `include=<id>,<id>` (up to 100) adds those tasks wherever they fall, if they match.

Errors are JSON with an `error` message, and a `fields` object when a field was wrong.
A key that does not work answers 401: not valid, revoked, expired, or its owner can no longer sign in.
Keys are limited to 300 requests a minute each, and 60 changes a minute; past that the answer is 429 with `Retry-After`.
Over MCP, each call counts as a request, and the requests a tool makes count as the reads or changes they are.

## 6. Read-only and read-write keys

A read-only key reads tasks, projects, labels, comments and history, and every change it tries answers 403 "This API key is read-only".
A read-write key can also make and change tasks and comment on them.

Either kind is limited by what you may do in the app.
Every member reads every task of the organization, so a key does too.
Giving a task to somebody follows the org chart: you may give work to yourself and to people on teams you manage, and an administrator to anybody.
If your role changes, your keys change with it at once.

A task of another organization reads as not found, exactly as a task that does not exist.

## 7. Expiry

A key stops working when it expires.
A week before, TeamUp tells you in the notification bell, and the key shows "Expires in N days" in amber in Settings.
Make a new key, switch your agent to it, and revoke the old one.
An expired key gives up its name, so the new key can have the same one.

If your organization stops allowing keys that never expire, a key of yours that never expired gets 90 days from then, and the bell tells you the date.

## 8. Revoking a key

In **Settings**, **API keys**, choose **Revoke** on the key and confirm.
Anything using it stops working at once.
Revoked keys stay in the list, greyed, so the history they wrote keeps a name.

A key also stops at once when its owner is deactivated or removed from the organization.

## 9. For administrators

An administrator, or anybody whose role has **Manage API keys**, has an **API keys** tab under **Organization**.

- **Allow API keys**: turned off, no key works and nobody can make one.
  The keys come back as they were when it is turned on again.
- **Allow keys that never expire**: turned off, every new key expires within a year, and every key that never expired is given 90 days from that moment.
  Their owners are told in the bell, and warned again a week before.
  Turning it back on does not take those dates away.
- **Everybody's keys**: every member's keys with their owner, access, expiry and last use, and **Revoke**.

Every key made, revoked or used to change something, and every change to these switches, is in the audit log with the key's id and name, never the key itself.

## 10. Security

- A key is shown once and stored only as a SHA-256 fingerprint, and it is compared in constant time.
- A key is accepted only in the `Authorization` header, never in an address, and it is never logged.
- A request with a key needs no CSRF token, because a browser never sends the header by itself; the MCP server also refuses requests from other sites' pages.
- A key cannot make, list or revoke keys, so a leaked key cannot make itself another.
- Treat a key like a password: keep it out of repositories and shared files, and revoke it if it may have leaked.
