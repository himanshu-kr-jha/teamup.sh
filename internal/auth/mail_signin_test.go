package auth

// Mail stage 9: signing in with the work address (.scratch/mail/spec.md,
// section 9, and .scratch/mail/stage-9-test-contract.md). The work addresses
// are written straight into TeamUp's mail tables, as the mailboxes would make
// them: signing in reads only those tables, never the mail engine.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/testsupport"
)

// signInWorld is a browser signed in as nobody yet, its owner's ids, and a
// work domain of the test's own.
type signInWorld struct {
	*browser
	mailer *fakeMailer
	orgID  uuid.UUID
	owner  uuid.UUID
	domain string
}

func newSignInWorld(t *testing.T) *signInWorld {
	t.Helper()
	b, mailer, _ := resetBrowser(t)
	w := &signInWorld{browser: b, mailer: mailer, domain: "w" + uuid.NewString()[:8] + ".test"}
	if err := b.pool.QueryRow(context.Background(), `SELECT id, org_id FROM users WHERE email = $1`, b.email).Scan(&w.owner, &w.orgID); err != nil {
		t.Fatal(err)
	}
	return w
}

// work gives a person a work address on the test's domain.
func (w *signInWorld) work(userID uuid.UUID, local string) string {
	w.t.Helper()
	address := local + "@" + w.domain
	testsupport.GiveWorkAddress(w.t, w.pool, w.orgID, userID, address)
	return address
}

// member adds somebody to the owner's organization with the test password.
func (w *signInWorld) member(name string) (uuid.UUID, string) {
	w.t.Helper()
	email := strings.ToLower(strings.ReplaceAll(name, " ", ".")) + "-" + uuid.NewString()[:6] + "@personal.test"
	hash, err := bcrypt.GenerateFromPassword([]byte(logoutTestPassword), bcrypt.MinCost)
	if err != nil {
		w.t.Fatal(err)
	}
	id := uuid.New()
	ctx := context.Background()
	if _, err := w.pool.Exec(ctx, `
		INSERT INTO users (id, org_id, name, email, password_hash, role, created_at)
		VALUES ($1, $2, $3, $4, $5, 'member', NOW())`, id, w.orgID, name, email, hash); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `
		INSERT INTO user_roles (user_id, role_id) SELECT $1, id FROM roles WHERE org_id = $2 AND name = 'member'`, id, w.orgID); err != nil {
		w.t.Fatal(err)
	}
	return id, email
}

// as is another browser on the same server, with a jar of its own.
func (w *signInWorld) as(email string) *browser {
	w.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return &browser{t: w.t, base: w.base, client: &http.Client{Jar: jar}, email: email, svc: w.svc, pool: w.pool}
}

// signIn posts the login form and answers the status and the JSON body.
func postLogin(b *browser, email, password string) (int, map[string]any, string) {
	b.t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	code, raw := b.send(http.MethodPost, "/api/auth/login", string(body))
	out := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &out)
	return code, out, raw
}

func userOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	u, ok := body["user"].(map[string]any)
	if !ok {
		t.Fatalf("no user in %v", body)
	}
	return u
}

// MI-3: the work address and the password sign in; the user object names the
// sign-in address and keeps the personal email.
func TestWorkAddressSignsIn(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")

	code, body, raw := postLogin(w.browser, strings.ToUpper(work), logoutTestPassword)
	if code != http.StatusOK {
		t.Fatalf("sign in with the work address: %d %s", code, raw)
	}
	u := userOf(t, body)
	if u["signInEmail"] != work || u["email"] != w.email {
		t.Errorf("the user names the sign-in address and keeps the personal email: %v", u)
	}
	if code, raw := w.send(http.MethodGet, "/api/auth/me", ""); code != http.StatusOK || !strings.Contains(raw, `"signInEmail":"`+work+`"`) {
		t.Errorf("/me: %d %s", code, raw)
	}
}

// MI-3: the personal email with the right password is told the work address.
func TestPersonalAddressIsToldTheWorkAddress(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")

	for _, typed := range []string{w.email, strings.ToUpper(w.email)} {
		code, body, raw := postLogin(w.browser, typed, logoutTestPassword)
		if code != http.StatusUnauthorized {
			t.Fatalf("the personal email: %d %s", code, raw)
		}
		if body["error"] != "Sign in with "+work+"." || body["signInWith"] != work {
			t.Errorf("the refusal names the work address: %s", raw)
		}
		if w.cookie("/api/auth/me", "at") != "" {
			t.Errorf("nobody is signed in by the refusal")
		}
	}
}

// MI-3: a wrong password with either address and an unknown address answer
// alike, and guesses at both addresses count against the one account.
func TestSignInRefusalsSayNothingMore(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")

	var answers []string
	for _, typed := range []string{w.email, work, "nobody-" + uuid.NewString()[:6] + "@" + w.domain, "nobody@personal.test"} {
		code, body, raw := postLogin(w.browser, typed, "not-the-password-1")
		if code != http.StatusUnauthorized || body["signInWith"] != nil {
			t.Errorf("%s with a wrong password: %d %s", typed, code, raw)
		}
		answers = append(answers, raw)
	}
	for _, a := range answers[1:] {
		if a != answers[0] {
			t.Errorf("every refusal is the same: %q against %q", a, answers[0])
		}
	}
	if answers[0] != `{"error":"invalid credentials"}` {
		t.Errorf("the refusal is the one of today: %s", answers[0])
	}

	// Two wrong guesses were made above; eight more, spread over both of the
	// account's addresses, reach the limit of ten for the account.
	for i := range 8 {
		typed := w.email
		if i%2 == 0 {
			typed = work
		}
		postLogin(w.browser, typed, "not-the-password-1")
	}
	// Locked, the account answers even the right password as a wrong one,
	// so the lock says nothing about which addresses belong together.
	if code, _, raw := postLogin(w.browser, work, logoutTestPassword); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
		t.Errorf("ten wrong guesses over two addresses lock the account: %d %s", code, raw)
	}
}

// MI-7: an old work address with the right password names the new one.
func TestOldWorkAddressIsToldTheNewOne(t *testing.T) {
	w := newSignInWorld(t)
	old := w.work(w.owner, "olivia")
	current := w.work(w.owner, "olivia.owner")

	code, body, raw := postLogin(w.browser, old, logoutTestPassword)
	if code != http.StatusUnauthorized || body["error"] != "Sign in with "+current+"." || body["signInWith"] != current {
		t.Errorf("the old address names the new one: %d %s", code, raw)
	}
	if code, _, raw := postLogin(w.browser, old, "not-the-password-1"); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
		t.Errorf("a wrong password with the old address: %d %s", code, raw)
	}
	if code, _, raw := postLogin(w.browser, current, logoutTestPassword); code != http.StatusOK {
		t.Errorf("the new address signs in: %d %s", code, raw)
	}
}

// MI-8: nothing changes without a mailbox of one's own, and a deactivated
// person signs in with neither address.
func TestWithoutAMailboxSignInIsUnchanged(t *testing.T) {
	w := newSignInWorld(t)

	// An organization without mailboxes.
	code, body, raw := postLogin(w.browser, w.email, logoutTestPassword)
	if code != http.StatusOK || userOf(t, body)["signInEmail"] != w.email {
		t.Fatalf("without mailboxes the email signs in: %d %s", code, raw)
	}

	// Mailboxes on, somebody else has one, this person does not.
	sam, samEmail := w.member("Sam Staff")
	w.work(sam, "sam")
	ravi, raviEmail := w.member("Ravi Kumar")
	code, body, raw = postLogin(w.as(raviEmail), raviEmail, logoutTestPassword)
	if code != http.StatusOK || userOf(t, body)["signInEmail"] != raviEmail {
		t.Errorf("a person without a mailbox signs in with their email: %d %s", code, raw)
	}
	w.mailer.sent = nil
	w.as(raviEmail).forgot(raviEmail)
	if sent := w.mailer.all(); len(sent) != 1 || sent[0].To != raviEmail {
		t.Errorf("their reset link goes to their email: %+v", sent)
	}
	_ = ravi

	// A mailbox closed again: back to the email.
	testsupport.CloseMailbox(t, w.pool, sam)
	if code, _, raw := postLogin(w.as(samEmail), samEmail, logoutTestPassword); code != http.StatusOK {
		t.Errorf("with the mailbox closed the email signs in again: %d %s", code, raw)
	}

	// Deactivated: neither address, and nothing said about either.
	mona, monaEmail := w.member("Mona Lisa")
	monaWork := w.work(mona, "mona")
	if _, err := w.pool.Exec(context.Background(), `UPDATE users SET is_active = FALSE WHERE id = $1`, mona); err != nil {
		t.Fatal(err)
	}
	for _, typed := range []string{monaEmail, monaWork} {
		if code, _, raw := postLogin(w.as(monaEmail), typed, logoutTestPassword); code != http.StatusUnauthorized || raw != `{"error":"invalid credentials"}` {
			t.Errorf("a deactivated person with %s: %d %s", typed, code, raw)
		}
	}
}

// MI-4: forgot password takes either address and sends the link to the
// personal email; the link's check names the work address; asking at both
// addresses counts against the one account.
func TestForgotPasswordGoesToThePersonalEmail(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")

	for _, typed := range []string{work, w.email} {
		w.mailer.sent = nil
		if code, body := w.forgot(typed); code != http.StatusAccepted {
			t.Fatalf("forgot with %s: %d %s", typed, code, body)
		}
		sent := w.mailer.all()
		if len(sent) != 1 || sent[0].To != w.email {
			t.Fatalf("forgot with %s: one link, to the personal email: %+v", typed, sent)
		}
	}
	token := w.mailer.lastToken(t)
	code, raw := w.send(http.MethodPost, "/api/auth/password/reset/check", `{"token":"`+token+`"}`)
	if code != http.StatusOK || !strings.Contains(raw, `"email":"`+work+`"`) {
		t.Errorf("the reset page names the sign-in address: %d %s", code, raw)
	}

	// Two asked above; a third is sent, a fourth at either address is not.
	w.mailer.sent = nil
	w.forgot(work)
	w.forgot(w.email)
	if sent := w.mailer.all(); len(sent) != 1 {
		t.Errorf("three links an hour for the account, whichever address asks: %d sent", len(sent))
	}
}

// MI-6: a session from before the switch keeps working, and says the new
// sign-in address.
func TestSessionsSurviveTheSwitch(t *testing.T) {
	w := newSignInWorld(t)
	w.login()
	work := w.work(w.owner, "olivia")

	code, raw := w.send(http.MethodGet, "/api/auth/me", "")
	if code != http.StatusOK || !strings.Contains(raw, `"signInEmail":"`+work+`"`) {
		t.Fatalf("the session goes on and names the work address: %d %s", code, raw)
	}
	if code, raw := w.send(http.MethodPost, "/api/auth/refresh", ""); code != http.StatusOK {
		t.Errorf("and is refreshed: %d %s", code, raw)
	}
}

func (m *fakeMailer) RecoveryConfirmMessage(orgName, name, newEmail, token string, validFor time.Duration, signInToo bool) mail.Message {
	return m.real.RecoveryConfirmMessage(orgName, name, newEmail, token, validFor, signInToo)
}

func (m *fakeMailer) RecoveryRequestedMessage(orgName, name, oldEmail, newMasked, cancel string, signInToo bool) mail.Message {
	return m.real.RecoveryRequestedMessage(orgName, name, oldEmail, newMasked, cancel, signInToo)
}

func (m *fakeMailer) RecoveryChangedMessage(orgName, name, oldEmail, newMasked string, signInToo bool) mail.Message {
	return m.real.RecoveryChangedMessage(orgName, name, oldEmail, newMasked, signInToo)
}

// to is every message sent to address.
func (m *fakeMailer) to(address string) []mail.Message {
	var out []mail.Message
	for _, msg := range m.all() {
		if strings.EqualFold(msg.To, address) {
			out = append(out, msg)
		}
	}
	return out
}

// confirmToken is the token in the newest recovery link sent.
func (m *fakeMailer) confirmToken(t *testing.T) string {
	t.Helper()
	sent := m.all()
	for i := len(sent) - 1; i >= 0; i-- {
		if _, after, ok := strings.Cut(sent[i].Body, "/confirm-email#token="); ok {
			return strings.Fields(after)[0]
		}
	}
	t.Fatalf("no recovery link was sent, got %d messages", len(sent))
	return ""
}

func changeRecovery(b *browser, email, password string) (int, map[string]any, string) {
	b.t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	code, raw := b.send(http.MethodPost, "/api/auth/recovery-email", string(body))
	out := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &out)
	return code, out, raw
}

func fieldOf(body map[string]any, name string) string {
	fields, _ := body["fields"].(map[string]any)
	s, _ := fields[name].(string)
	return s
}

// MI-10: the current password, then the link at the new email; the old one is
// told, and the change is audited.
func TestRecoveryEmailChangeNeedsPasswordAndLink(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	if code, _, raw := postLogin(w.browser, work, logoutTestPassword); code != http.StatusOK {
		t.Fatalf("sign in: %d %s", code, raw)
	}
	fresh := "olivia-" + uuid.NewString()[:6] + "@elsewhere.test"

	if code, _, raw := changeRecovery(w.browser, fresh, "not-the-password-1"); code != http.StatusUnauthorized || !strings.Contains(raw, "Your current password is not correct.") {
		t.Errorf("a wrong password: %d %s", code, raw)
	}
	w.mailer.sent = nil
	code, body, raw := changeRecovery(w.browser, fresh, logoutTestPassword)
	if code != http.StatusAccepted || body["message"] != "Open the link we sent to "+fresh+" to finish." {
		t.Fatalf("asking for the change: %d %s", code, raw)
	}
	sent := w.mailer.to(fresh)
	if len(sent) != 1 || !strings.HasPrefix(sent[0].Subject, "Confirm your recovery email for ") {
		t.Fatalf("one link, to the new email: %+v", w.mailer.all())
	}
	// The old email hears of it at once, with the new one masked and a way to stop it.
	asked := w.mailer.to(w.email)
	if len(asked) != 1 || !strings.Contains(asked[0].Subject, "is being changed") ||
		!strings.Contains(asked[0].Body, "o***@elsewhere.test") || strings.Contains(asked[0].Body, fresh) ||
		!strings.Contains(asked[0].Body, "/confirm-email#cancel=") {
		t.Errorf("the old email is told the change was asked for: %+v", asked)
	}
	var email string
	if err := w.pool.QueryRow(context.Background(), `SELECT email FROM users WHERE id = $1`, w.owner).Scan(&email); err != nil || email != w.email {
		t.Fatalf("nothing changes before the link is opened: %q %v", email, err)
	}

	token := w.mailer.confirmToken(t)
	w.mailer.sent = nil
	// The link works without a session: it may be opened on another device.
	other := w.as(fresh)
	code, raw = other.send(http.MethodPost, "/api/auth/recovery-email/confirm", `{"token":"`+token+`"}`)
	if code != http.StatusOK || !strings.Contains(raw, `"email":"`+fresh+`"`) {
		t.Fatalf("opening the link: %d %s", code, raw)
	}
	if err := w.pool.QueryRow(context.Background(), `SELECT email FROM users WHERE id = $1`, w.owner).Scan(&email); err != nil || email != fresh {
		t.Errorf("the recovery email is the new one: %q %v", email, err)
	}
	told := w.mailer.all()
	if len(told) != 1 || told[0].To != w.email || !strings.HasSuffix(told[0].Subject, "was changed") ||
		!strings.Contains(told[0].Body, "o***@elsewhere.test") || strings.Contains(told[0].Body, fresh) {
		t.Errorf("the old email is told: %+v", told)
	}
	code, raw = other.send(http.MethodPost, "/api/auth/recovery-email/confirm", `{"token":"`+token+`"}`)
	if code != http.StatusBadRequest || !strings.Contains(raw, "This link has expired or has already been used. Ask for a new one.") {
		t.Errorf("the link works once: %d %s", code, raw)
	}

	var audited int
	if err := w.pool.QueryRow(context.Background(), `
		SELECT COUNT(*) FROM audit_logs WHERE action = 'user.recovery_email_changed' AND user_id = $1
		  AND old_value->>'email' = $2 AND new_value->>'email' = $3`, w.owner, w.email, fresh).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("the change is audited: %d %v", audited, err)
	}

	// Signing in is unchanged, and reset links go to the new email.
	if code, _, raw := postLogin(w.as(work), work, logoutTestPassword); code != http.StatusOK {
		t.Errorf("the work address still signs in: %d %s", code, raw)
	}
	w.mailer.sent = nil
	w.forgot(work)
	if sent := w.mailer.all(); len(sent) != 1 || sent[0].To != fresh {
		t.Errorf("the reset link goes to the new recovery email: %+v", sent)
	}
}

// MI-10: the new email is outside TeamUp Mail and nobody else's.
func TestRecoveryEmailMustNotBeOnTeamUpMail(t *testing.T) {
	w := newSignInWorld(t)
	work := w.work(w.owner, "olivia")
	sam, samEmail := w.member("Sam Staff")
	samWork := w.work(sam, "sam")
	if code, _, raw := postLogin(w.browser, work, logoutTestPassword); code != http.StatusOK {
		t.Fatalf("sign in: %d %s", code, raw)
	}

	notMail := "Enter a personal email, not an address on TeamUp Mail."
	for _, typed := range []string{"olivia.home@" + w.domain, samWork, work} {
		code, body, raw := changeRecovery(w.browser, typed, logoutTestPassword)
		if code != http.StatusBadRequest || fieldOf(body, "email") != notMail {
			t.Errorf("%s: %d %s", typed, code, raw)
		}
	}
	if code, body, raw := changeRecovery(w.browser, samEmail, logoutTestPassword); code != http.StatusConflict || fieldOf(body, "email") != "Somebody else already uses that email." {
		t.Errorf("another person's email: %d %s", code, raw)
	}
	if code, body, raw := changeRecovery(w.browser, strings.ToUpper(w.email), logoutTestPassword); code != http.StatusBadRequest || fieldOf(body, "email") != "That is your recovery email already." {
		t.Errorf("the same email: %d %s", code, raw)
	}
	if sent := w.mailer.all(); len(sent) != 0 {
		t.Errorf("nothing is sent for a refused change: %+v", sent)
	}
}

// MI-11: who may change their recovery email.
func TestRecoveryEmailChangeOnlyForWorkAddressOrOwner(t *testing.T) {
	w := newSignInWorld(t)
	_, raviEmail := w.member("Ravi Kumar")
	ravi := w.as(raviEmail)
	postLogin(ravi, raviEmail, logoutTestPassword)
	refused := "Only people who sign in with a work address can change their recovery email."

	// No mail domain at all: neither a member nor the owner.
	if code, _, raw := changeRecovery(ravi, "ravi@elsewhere.test", logoutTestPassword); code != http.StatusForbidden || !strings.Contains(raw, refused) {
		t.Errorf("a member without a work address: %d %s", code, raw)
	}
	w.login()
	if code, _, raw := changeRecovery(w.browser, "olivia@elsewhere.test", logoutTestPassword); code != http.StatusForbidden || !strings.Contains(raw, refused) {
		t.Errorf("the owner of an organization without TeamUp Mail: %d %s", code, raw)
	}
	if _, raw := w.send(http.MethodGet, "/api/auth/me", ""); !strings.Contains(raw, `"recoveryEditable":false`) {
		t.Errorf("/me says so: %s", raw)
	}

	// A proved mail domain, mailboxes still off: the owner may, so as to meet
	// the rule turning on has; the member still may not.
	testsupport.ProveMailDomain(t, w.pool, w.orgID, w.domain)
	if _, raw := w.send(http.MethodGet, "/api/auth/me", ""); !strings.Contains(raw, `"recoveryEditable":true`) {
		t.Errorf("/me offers it to the owner: %s", raw)
	}
	if code, _, raw := changeRecovery(w.browser, "olivia-"+uuid.NewString()[:6]+"@elsewhere.test", logoutTestPassword); code != http.StatusAccepted {
		t.Errorf("the owner of an organization with a proved domain: %d %s", code, raw)
	}
	if code, _, raw := changeRecovery(ravi, "ravi@elsewhere.test", logoutTestPassword); code != http.StatusForbidden {
		t.Errorf("a member without a work address, with a domain proved: %d %s", code, raw)
	}
}
