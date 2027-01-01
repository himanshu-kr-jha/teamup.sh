package auth

// Mail stage 9, after review (27 December 2026): the recovery email's links
// and the sessions around them, the lock that says nothing, and the
// administrator asking on somebody's behalf. See .scratch/mail/spec.md
// section 9 and .scratch/mail/stage-9-test-contract.md.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// askRecovery asks, as b, for fresh as the recovery email, and answers the
// token of the link sent to it.
func (w *signInWorld) askRecovery(b *browser, fresh string) string {
	w.t.Helper()
	w.mailer.sent = nil
	if code, _, raw := changeRecovery(b, fresh, logoutTestPassword); code != http.StatusAccepted {
		w.t.Fatalf("asking for %s: %d %s", fresh, code, raw)
	}
	return w.mailer.confirmToken(w.t)
}

func (w *signInWorld) confirm(b *browser, token string) (int, string) {
	w.t.Helper()
	return b.send(http.MethodPost, "/api/auth/recovery-email/confirm", `{"token":"`+token+`"}`)
}

// cancelToken is the token in the newest "this was not me" link sent.
func (m *fakeMailer) cancelToken(t *testing.T) string {
	t.Helper()
	sent := m.all()
	for i := len(sent) - 1; i >= 0; i-- {
		if _, after, ok := strings.Cut(sent[i].Body, "/confirm-email#cancel="); ok {
			return strings.Fields(after)[0]
		}
	}
	t.Fatalf("no link to stop a change was sent, got %d messages", len(sent))
	return ""
}

func elsewhere(name string) string { return name + "-" + uuid.NewString()[:6] + "@elsewhere.test" }

// A reset link, the welcome's 7-day one included, dies when the recovery
// email changes: it was sent to the old one.
func TestRecoveryChangeRetiresResetLinks(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	welcome, err := w.svc.SetPasswordLink(context.Background(), w.owner, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	postLogin(w.browser, work, logoutTestPassword)
	token := w.askRecovery(w.browser, elsewhere("olivia"))
	if code, raw := w.confirm(w.browser, token); code != http.StatusOK {
		t.Fatalf("confirm: %d %s", code, raw)
	}
	if _, err := w.svc.CheckPasswordReset(context.Background(), welcome); !errors.Is(err, ErrResetLinkInvalid) {
		t.Errorf("the welcome's set-password link no longer works: %v", err)
	}
}

// A recovery link dies when the password is changed or reset.
func TestPasswordChangeRetiresRecoveryLinks(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	postLogin(w.browser, work, logoutTestPassword)

	token := w.askRecovery(w.browser, elsewhere("olivia"))
	if err := w.svc.ChangePassword(context.Background(), w.owner, logoutTestPassword, "Another-pass-12345"); err != nil {
		t.Fatal(err)
	}
	if code, raw := w.confirm(w.as(""), token); code != http.StatusBadRequest {
		t.Errorf("after a password change: %d %s", code, raw)
	}

	postLogin(w.browser, work, "Another-pass-12345")
	w.mailer.sent = nil
	if code, _, raw := changeRecovery(w.browser, elsewhere("olivia"), "Another-pass-12345"); code != http.StatusAccepted {
		t.Fatalf("asking again: %d %s", code, raw)
	}
	token = w.mailer.confirmToken(t)
	w.forgot(work)
	if err := w.svc.ResetPassword(context.Background(), w.mailer.lastToken(t), "Third-pass-123456"); err != nil {
		t.Fatal(err)
	}
	if code, raw := w.confirm(w.as(""), token); code != http.StatusBadRequest {
		t.Errorf("after a password reset: %d %s", code, raw)
	}
}

// The old email can stop a change it did not ask for, once.
func TestOldEmailCanStopTheChange(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	postLogin(w.browser, work, logoutTestPassword)
	token := w.askRecovery(w.browser, elsewhere("olivia"))
	cancel := w.mailer.cancelToken(t)

	stranger := w.as("")
	code, raw := stranger.send(http.MethodPost, "/api/auth/recovery-email/cancel", `{"token":"`+cancel+`"}`)
	if code != http.StatusOK || !strings.Contains(raw, "The change was stopped.") {
		t.Fatalf("stopping it: %d %s", code, raw)
	}
	if code, raw := w.confirm(stranger, token); code != http.StatusBadRequest {
		t.Errorf("a stopped change cannot be made: %d %s", code, raw)
	}
	if code, _ := stranger.send(http.MethodPost, "/api/auth/recovery-email/cancel", `{"token":"`+cancel+`"}`); code != http.StatusBadRequest {
		t.Errorf("the link stops it once: %d", code)
	}
	var email string
	var stopped int
	if err := w.pool.QueryRow(context.Background(), `SELECT email, (SELECT COUNT(*) FROM audit_logs WHERE action = 'user.recovery_email_change_stopped' AND user_id = $1) FROM users WHERE id = $1`, w.owner).Scan(&email, &stopped); err != nil || email != w.email || stopped != 1 {
		t.Errorf("nothing changed, and the stop is audited: %q %d %v", email, stopped, err)
	}
}

// Only the newest link works; a link out of date does not; a deactivated
// person's does not.
func TestRecoveryLinksOutOfDate(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	postLogin(w.browser, work, logoutTestPassword)

	older := w.askRecovery(w.browser, elsewhere("one"))
	newer := w.askRecovery(w.browser, elsewhere("two"))
	if code, _ := w.confirm(w.as(""), older); code != http.StatusBadRequest {
		t.Errorf("an older link after a newer one: %d", code)
	}
	if _, err := w.pool.Exec(context.Background(), `UPDATE recovery_email_changes SET expires_at = NOW() - INTERVAL '1 minute' WHERE used_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	if code, _ := w.confirm(w.as(""), newer); code != http.StatusBadRequest {
		t.Errorf("an expired link: %d", code)
	}

	sam, samEmail := w.member("Sam Staff")
	w.work(sam, "sam")
	samBrowser := w.as(samEmail)
	postLogin(samBrowser, "sam@"+w.domain, logoutTestPassword)
	token := w.askRecovery(samBrowser, elsewhere("sam"))
	if _, err := w.pool.Exec(context.Background(), `UPDATE users SET is_active = FALSE WHERE id = $1`, sam); err != nil {
		t.Fatal(err)
	}
	if code, _ := w.confirm(w.as(""), token); code != http.StatusBadRequest {
		t.Errorf("deactivated between asking and opening: %d", code)
	}
}

// Three links an hour, and the fourth says when to try again.
func TestRecoveryLinksAreLimited(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	postLogin(w.browser, work, logoutTestPassword)
	for i := range 3 {
		if code, _, raw := changeRecovery(w.browser, elsewhere("olivia"), logoutTestPassword); code != http.StatusAccepted {
			t.Fatalf("link %d: %d %s", i+1, code, raw)
		}
	}
	code, body, raw := changeRecovery(w.browser, elsewhere("olivia"), logoutTestPassword)
	if code != http.StatusTooManyRequests || !strings.Contains(body["error"].(string), "Try again in ") {
		t.Errorf("the fourth: %d %s", code, raw)
	}
}

// Another organization's person's email is nobody else's recovery email.
func TestRecoveryEmailNotAnotherOrganizationsEmail(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	far := testsupport.SeedOrg(t, w.pool)
	theirs := elsewhere("far")
	testsupport.SeedUser(t, w.pool, far, theirs, "member")
	postLogin(w.browser, work, logoutTestPassword)
	if code, body, raw := changeRecovery(w.browser, theirs, logoutTestPassword); code != http.StatusConflict || fieldOf(body, "email") != SentenceRecoveryTaken {
		t.Errorf("another organization's person's email: %d %s", code, raw)
	}
}

// Somebody without a mailbox signs in with their email: changing it moves
// their sign-in, says so, and the old one names the new one.
func TestChangingTheSignInEmailKeepsTheOldOneFor30Days(t *testing.T) {
	w := newSignInWorld(t)
	testsupport.ProveMailDomain(t, w.pool, w.orgID, w.domain)
	w.login()
	fresh := elsewhere("olivia")
	token := w.askRecovery(w.browser, fresh)
	link := w.mailer.to(fresh)
	if len(link) != 1 || !strings.Contains(link[0].Body, "sign in to TeamUp with "+fresh) {
		t.Errorf("the link says it moves their sign-in: %+v", link)
	}
	code, raw := w.confirm(w.browser, token)
	if code != http.StatusOK || !strings.Contains(raw, `"signInChanged":true`) {
		t.Fatalf("confirm: %d %s", code, raw)
	}
	if code, out, raw := postLogin(w.as(""), w.email, logoutTestPassword); code != http.StatusUnauthorized || out["signInWith"] != fresh {
		t.Errorf("the old email names the new one: %d %s", code, raw)
	}
	if code, _, raw := postLogin(w.as(""), w.email, "not-the-password-1"); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
		t.Errorf("and says nothing without the password: %d %s", code, raw)
	}
	if code, _, raw := postLogin(w.as(""), fresh, logoutTestPassword); code != http.StatusOK {
		t.Errorf("the new one signs in: %d %s", code, raw)
	}
	if _, err := w.pool.Exec(context.Background(), `UPDATE previous_sign_in_emails SET until = NOW() - INTERVAL '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := postLogin(w.as(""), w.email, logoutTestPassword); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
		t.Errorf("after 30 days the old one is nobody's: %d %s", code, raw)
	}
}

// Locked by guesses at one address, the account answers the other as a
// wrong password does: the lock links no addresses.
func TestTheLockLinksNoAddresses(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	for range 10 {
		postLogin(w.browser, work, "not-the-password-1")
	}
	// The personal email was never typed: it answers as any address with a
	// wrong password would, not "too many".
	for _, password := range []string{"not-the-password-1", logoutTestPassword} {
		if code, _, raw := postLogin(w.as(""), w.email, password); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
			t.Errorf("the personal email while the account is locked: %d %s", code, raw)
		}
	}
	unknown := "nobody-" + uuid.NewString()[:6] + "@elsewhere.test"
	if code, _, raw := postLogin(w.as(""), unknown, "not-the-password-1"); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
		t.Errorf("an unknown address: %d %s", code, raw)
	}
}

// Opening the link ends every other session of theirs; the one it was
// opened in stays.
func TestConfirmEndsOtherSessions(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	phone := w.as(work)
	postLogin(w.browser, work, logoutTestPassword)
	postLogin(phone, work, logoutTestPassword)
	token := w.askRecovery(w.browser, elsewhere("olivia"))
	if code, raw := w.confirm(w.browser, token); code != http.StatusOK {
		t.Fatalf("confirm: %d %s", code, raw)
	}
	if code, raw := w.send(http.MethodGet, "/api/auth/me", ""); code != http.StatusOK {
		t.Errorf("the session it was opened in stays: %d %s", code, raw)
	}
	if code, _ := phone.send(http.MethodGet, "/api/auth/me", ""); code != http.StatusUnauthorized {
		t.Errorf("every other session ends: %d", code)
	}
}

// memberRoutes is the administrator's route behind the real session middleware.
func (w *signInWorld) memberRoutes(b *browser, method, path, body string) (int, string) {
	w.t.Helper()
	r := gin.New()
	api := r.Group("/api")
	RegisterRoutes(api.Group("/auth"), w.svc)
	protected := api.Group("/")
	protected.Use(w.svc.AuthMiddleware())
	RegisterMemberRoutes(protected, w.svc)
	srv := httptest.NewServer(r)
	defer srv.Close()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for _, c := range b.client.Jar.Cookies(b.base) {
		req.AddCookie(c)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	raw, _ := json.Marshal(out)
	return res.StatusCode, string(raw)
}

// Somebody whose email is on TeamUp Mail needs an outside one before
// mailboxes go on (owner decision, 27 December 2026): they may change it,
// and an administrator may ask for it on their behalf; they confirm by the
// link either way.
func TestAnAdministratorAsksForAnOutsideRecoveryEmail(t *testing.T) {
	w := newSignInWorld(t)
	testsupport.ProveMailDomain(t, w.pool, w.orgID, w.domain)
	ravi, _ := w.member("Ravi Kumar")
	onMail := "ravi@" + w.domain
	if _, err := w.pool.Exec(context.Background(), `UPDATE users SET email = $2 WHERE id = $1`, ravi, onMail); err != nil {
		t.Fatal(err)
	}
	raviBrowser := w.as(onMail)
	postLogin(raviBrowser, onMail, logoutTestPassword)
	if _, raw := raviBrowser.send(http.MethodGet, "/api/auth/me", ""); !strings.Contains(raw, `"recoveryEditable":true`) {
		t.Errorf("Ravi may change his: %s", raw)
	}

	// Somebody who does not manage members may not ask for him.
	sam, samEmail := w.member("Sam Staff")
	_ = sam
	samBrowser := w.as(samEmail)
	postLogin(samBrowser, samEmail, logoutTestPassword)
	if code, raw := w.memberRoutes(samBrowser, http.MethodPost, "/api/users/"+ravi.String()+"/recovery-email", `{"email":"ravi@elsewhere.test"}`); code != http.StatusForbidden {
		t.Errorf("a member: %d %s", code, raw)
	}

	w.login()
	fresh := elsewhere("ravi")
	w.mailer.sent = nil
	code, raw := w.memberRoutes(w.browser, http.MethodPost, "/api/users/"+ravi.String()+"/recovery-email", `{"email":"`+fresh+`"}`)
	if code != http.StatusAccepted {
		t.Fatalf("the owner asks: %d %s", code, raw)
	}
	if told := w.mailer.to(onMail); len(told) != 1 || !strings.Contains(told[0].Subject, "is being changed") {
		t.Errorf("Ravi's old email is told: %+v", told)
	}
	token := w.mailer.confirmToken(t)
	if code, raw := w.confirm(w.as(""), token); code != http.StatusOK {
		t.Fatalf("Ravi confirms: %d %s", code, raw)
	}
	var email string
	if err := w.pool.QueryRow(context.Background(), `SELECT email FROM users WHERE id = $1`, ravi).Scan(&email); err != nil || email != fresh {
		t.Errorf("his email is outside TeamUp Mail now: %q %v", email, err)
	}
}

// MI-8: somebody whose only mail is a shared inbox they read signs in as before.
func TestReadingASharedInboxChangesNothing(t *testing.T) {
	w := newSignInWorld(t)
	w.work(w.owner, "olivia")
	ravi, raviEmail := w.member("Ravi Kumar")
	ctx := context.Background()
	var domainID, box uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM mail_domains WHERE org_id = $1 AND name = $2`, w.orgID, w.domain).Scan(&domainID); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(ctx, `INSERT INTO mailboxes (org_id, kind, name) VALUES ($1, 'shared', 'Orders') RETURNING id`, w.orgID).Scan(&box); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id) VALUES ($1, $2, 'orders', $3, 'main', $4)`,
		w.orgID, domainID, "orders@"+w.domain, box); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `INSERT INTO mail_inbox_grants (org_id, mailbox_id, user_id, role) VALUES ($1, $2, $3, 'reply')`, w.orgID, box, ravi); err != nil {
		t.Fatal(err)
	}
	code, body, raw := postLogin(w.as(raviEmail), raviEmail, logoutTestPassword)
	if code != http.StatusOK || userOf(t, body)["signInEmail"] != raviEmail {
		t.Errorf("Ravi signs in with his email: %d %s", code, raw)
	}
	if code, _, raw := postLogin(w.as(""), "orders@"+w.domain, logoutTestPassword); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
		t.Errorf("a shared inbox's address signs nobody in: %d %s", code, raw)
	}
}
