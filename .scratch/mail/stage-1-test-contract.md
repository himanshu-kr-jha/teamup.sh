# Mail stage 1: the test contract

Status: tests written on branch `mail-stage-1`; they run on CI only.
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "1. The engine, mail domains and DNS checks (stage 1)", criteria MD-1 to MD-25, and "How the tests run Stalwart".

The tests are written first, on branch `mail-stage-1`, from the spec and this file.
Where the spec does not fix a name, a route's shape, a JSON field, a test id or a sentence, this file fixes it; the builder implements to it, and a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/mailhost/client_test.go` | JMAP management calls against the real Stalwart: making, reading and deleting a domain, an account, a mailing list, an app password; errors mapped to Go errors |
| `internal/mailhost/facts_test.go` | MD-18: one test per unconfirmed fact |
| `internal/mailhost/apply_test.go` | MD-16: `Apply` is idempotent and puts back a setting changed by hand |
| `internal/mailhost/events_test.go` | MD-17 (signature), and a real event from Stalwart reaching the hook port |
| `internal/mailsetup/names_test.go` | MD-3 as pure functions |
| `internal/mailsetup/dns_test.go` | MD-8, MD-9 against `dnstest` |
| `internal/mailsetup/domains_test.go` | MD-2, MD-4 to MD-7, MD-19 through the routes |
| `internal/mailsetup/recheck_test.go` | MD-10 |
| `internal/mailsetup/sending_test.go` | MD-11 to MD-13 |
| `internal/mail/noreply_test.go` | MD-14, MD-15 |
| `internal/auth/mail_permission_test.go` | MD-1 |
| `scripts/scripts_test.go` (added cases) | `nginx.conf` refuses `/internal/`; `docker-compose.prod.yml`'s `stalwart` publishes exactly 25, 465, 587, 993 and has the `mail` profile and a memory limit |
| `web/src/features/mail/admin/checks.test.ts` | Pure web logic: check row words, the "Needs:" list, wrapping |
| `web/e2e/meetings.y-mail-domains.spec.ts` | MD-20 to MD-25 |

Test support changed with the tests:

- `internal/testsupport/db.go`: `org_mail_settings`, `mail_domains`, `mail_dns_checks`, `mail_engine_jobs` join `tablesToClean`.
- `internal/testsupport/mailtest` (new): `Engine(t) *mailhost.Client` (skips when `TEAMUP_TEST_STALWART_URL` is unset), `Domain(t, c) *mailhost.Domain` (a fresh `t<random>.test`, deleted with its accounts and lists in cleanup), `WithServerSettings(t, c, fn)` (advisory lock `stalwart-settings` on the test Postgres's maintenance database, since advisory locks are per database; restores afterwards), `Mailpit(t)` (reads messages from Mailpit's API by recipient), and the helpers the facts needed: `Deliver`, `IMAPLogin`, `SubmissionLogin`, `RelayAddress`.
- `internal/mailsetup/dnstest` (new, production-free): `Start(t) *Server` with `SetTXT`, `SetTXTSplit` (one record of several strings), `SetA`, `SetMX`, `SetPTR`, `SetCNAME`, `Remove(name)`, `Drop(name)` (answers nothing, to time out), `Addr() string`.
- `scripts/test-services.sh` starts `<prefix>-stalwart` (through `scripts/stalwart/test-engine.sh`) and makes `stalwart_test`; the engine keeps its blobs in that database, so no `teamup-mail-test` bucket is made; `web/e2e/run.sh` starts `fakedns` for the length of a browser run; `web/e2e/test-services.env` gains `E2E_STALWART_*_PORT` (`+70` to `+75`), `E2E_FAKEDNS_PORT` (`+76`), `E2E_FAKEDNS_API` (`+77`), the six `TEAMUP_TEST_STALWART_*` variables and four more the build needed (`TEAMUP_TEST_STALWART_RELAY`, `TEAMUP_TEST_STALWART_ROUTE`, `TEAMUP_TEST_MAILPIT_API`, `TEAMUP_TEST_MAILPIT_SMTP`).
- `.github/workflows/ci.yml`: the Go job starts Stalwart and Mailpit after MinIO, on a docker network of their own with published ports, through `scripts/stalwart/test-engine.sh`, and sets the variables; `MIN_EXPECTED_TESTS` is raised by the number of new top-level tests (40, from 480 to 520).

## How the Go tests run

Against the test Postgres, MinIO, Mailpit and the real Stalwart; no fake of Stalwart exists, so a test cannot pass on a JMAP call Stalwart does not accept.
Every test makes its own domain and cleans it up; server-wide settings change only inside `WithServerSettings`.
DNS is `dnstest`; the port-25 probe is pointed at Mailpit's SMTP port for "open" and at a closed local port for "blocked".
Time is a `func() time.Time` on `mailsetup.Service`, set by the recheck tests.

## Test names

`internal/mailhost`:

- `TestDomainIsMadeWithDKIMKeys`, `TestAccountRoundTrip`, `TestMailingListRecipients`, `TestAppPasswordShownOnceAndWorksForIMAP`, `TestUnknownAccountIsNotFound`.
- `TestFactImpersonationReadsAnotherAccountsMail`, `TestFactLoginByAddress`, `TestFactIngestEventNamesTheAccount`, `TestFactRelayRouteAuthentication`.
- `TestApplyTwiceChangesNothing`, `TestApplyPutsBackAHandChange`.
- `TestEventWithoutSignatureIsRefused`, `TestEventWithWrongSignatureIsRefused`, `TestStalwartPostsSignedEvents`.

`internal/mailsetup`:

- `TestDomainNameIsCleaned`, `TestDomainNameRefusals` (table: scheme, `@`, `localhost`, own host name, no dot, spaces).
- `TestVerifyNeedsTheToken`, `TestVerifyReportsWhatWasFound`, `TestSecondOrganizationCannotVerifyAClaimedDomain`, `TestFirstToVerifyOwnsIt`, `TestVerifiedDomainExistsInStalwart`, `TestVerifyWhileEngineIsDown`.
- `TestChecks` (table, one case per row of MD-8), `TestDNSTimeoutIsErrorNotWrong`.
- `TestRecheckNotifiesAfterTwoFailures`, `TestRecheckDoesNotNotifyAfterOne`, `TestRecheckNotifiesOncePerFailingRun`.
- `TestPort25Open`, `TestPort25Blocked`, `TestRelaySecretIsNeverReturned`, `TestRelayTestMessageReachesTheRelay`, `TestNoreplyNeedsGreenChecks`.
- `TestAdminRoutesNeedMailManage`, `TestAdminRoutesAre404WithoutEngine`, `TestEveryChangeIsAudited`.

`internal/mail`: `TestNoreplySendsSignedFromTheDomain` (verifies the DKIM signature with `github.com/emersion/go-msgauth/dkim` against the key in `dnstest`), `TestNoreplyOffUsesWizardSettings`, `TestNoreplyFallsBackWhenEngineIsDown`.

## Fixed here

```go
package mailhost
type Client struct{ /* engine URL, engine secret, http.Client */ }
func New(url, secret string) *Client
func (c *Client) Ready(ctx context.Context) error
var ErrNotFound, ErrUnavailable error   // ErrUnavailable wraps connection refused and 5xx

package mailsetup
type CheckState string // "ok" | "missing" | "wrong" | "error"
type Check struct {
    Record   string     `json:"record"`   // verify | host | ptr | spf | dkim | dmarc | mx
    State    CheckState `json:"state"`
    Expected string     `json:"expected"`
    Found    string     `json:"found"`
    Fix      string     `json:"fix"`
    Note     string     `json:"note,omitempty"` // the DMARC p=none advice
    CheckedAt time.Time `json:"checkedAt"`
}
func CleanDomain(raw, ownHost string) (string, error)
```

Sentences the tests match exactly:

- "This domain is already in use by another organization on this server."
- "There must be only one SPF record."
- "Could not ask DNS just now"
- "This server cannot send mail directly: its provider blocks port 25 (AWS does until asked). Ask your provider to lift it, or send through a relay below."
- "TeamUp Mail is not installed on this server."
- "Not yet. Change MX only when mailboxes are ready."
- The recheck notification, word for word as the spec gives it, with the record's name ("DKIM", "SPF", "DMARC", "MX", "Ownership").

## UI: test ids, labels and words

- Organization tab `Mail` (`role=tab`), shown only with `mail.manage`.
- Cards with headings `Domains`, `Sending`, `Limits`.
- Button `Add domain` opens `dialog` "Add a mail domain" with textbox `Domain` and `Add`.
- A domain card `data-testid="mail-domain"` with `data-domain`; check rows `data-testid="mail-check"` with `data-record` and `data-state` (`ok`, `missing`, `wrong`, `error`, or `not-yet` for stage 1's MX row, which is never stored); each value in `data-testid="dns-value"` with a `Copy` button named `Copy <record> value` (`Copy DKIM value 2` for the second key; the ownership record's name is in `data-testid="dns-name"` with `Copy Ownership name`).
- Buttons `Check now` (unverified), `Check again`, `Make primary`, `Test sending`, `Send a test message`.
- Relay: `radiogroup` "Relay" with `None`, `Amazon SES`, `Postmark`, `Other`.
- Switch `Send TeamUp's own messages from noreply@<domain>`; while disabled, `data-testid="noreply-needs"` with "Needs: " and the missing items.

## The e2e spec's own people

Olivia Owner (owner), Mia Mailadmin (`mail.manage`), Sam Staff (no permissions); the domain `e2e-<run>.test`; records set through `E2E_FAKEDNS_API`.
