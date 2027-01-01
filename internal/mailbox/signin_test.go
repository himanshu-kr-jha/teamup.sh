package mailbox

// Mail stage 9: signing in with the work address (.scratch/mail/spec.md,
// section 9, and .scratch/mail/stage-9-test-contract.md), with the real
// engine, the real organization routes and the real auth routes. What TeamUp
// sends (welcomes, notices) is recorded by a mailer that builds its messages
// as the real one does, so a test reads what went to whom.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// recordingMailer is TeamUp's own mail, keeping every message instead of
// sending it; the messages themselves are the real ones.
type recordingMailer struct {
	*mail.Service
	mu   sync.Mutex
	sent []mail.Message
}

func (m *recordingMailer) Send(_ context.Context, _ uuid.UUID, msg mail.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return nil
}

func (m *recordingMailer) Configured(context.Context, uuid.UUID) bool { return true }

func (m *recordingMailer) SendTest(context.Context, uuid.UUID, string) error { return nil }

// to is every message sent to address.
func (m *recordingMailer) to(address string) []mail.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []mail.Message
	for _, msg := range m.sent {
		if strings.EqualFold(msg.To, address) {
			out = append(out, msg)
		}
	}
	return out
}

// waitFor waits for a message to address whose subject is subject.
func (m *recordingMailer) waitFor(t *testing.T, address, subject string) mail.Message {
	t.Helper()
	var got mail.Message
	mailtest.Eventually(t, 10*time.Second, "a message to "+address+": "+subject, func() bool {
		for _, msg := range m.to(address) {
			if msg.Subject == subject {
				got = msg
				return true
			}
		}
		return false
	})
	return got
}

var (
	signInKeyOnce sync.Once
	signInKey     *rsa.PrivateKey
)

// signInWorld is the mailbox world with sign-in and the members screen.
type signInWorld struct {
	*world
	auth   *auth.Service
	mailer *recordingMailer
}

func newSignInWorld(t *testing.T) *signInWorld {
	t.Helper()
	w := &signInWorld{world: newWorld(t)}
	signInKeyOnce.Do(func() {
		var err error
		if signInKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	a, err := auth.NewService(w.pool, nil, auth.Config{PrivateKey: signInKey, AccessTokenTTL: 15 * time.Minute, InsecureCookies: true})
	if err != nil {
		t.Fatal(err)
	}
	w.auth = a
	w.mailer = &recordingMailer{Service: mail.NewService(nil, "https://teamup.example.test", zerolog.Nop())}
	a.SetPasswordResets(w.mailer, nil)
	w.svc.SetNotices(w.mailer)
	return w
}

// members is the members screen and the mail routes, signed in as user.
func (w *signInWorld) members(user uuid.UUID) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		roles := []string{"member"}
		if user == w.org.OwnerID {
			roles = []string{"owner"}
		}
		c.Set("user_roles", roles)
		c.Set("user_permissions", w.session(user))
		c.Next()
	})
	RegisterRoutes(api, w.svc)
	org.RegisterRoutes(api, w.orgs, func(h *org.Handler) {
		h.SetMailer(w.mailer)
		h.SetPasswordLinks(w.auth)
	})
	return r
}

func (w *signInWorld) as(user uuid.UUID, method, path string, body any) (int, map[string]any) {
	w.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.members(user).ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// signIn posts the login form.
func (w *signInWorld) signIn(email, password string) (int, map[string]any) {
	w.t.Helper()
	r := gin.New()
	auth.RegisterRoutes(r.Group("/api/auth"), w.auth)
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// mustSignIn says that email and the seeded password sign in.
func (w *signInWorld) mustSignIn(email string) {
	w.t.Helper()
	if code, out := w.signIn(email, testsupport.SeedPassword); code != http.StatusOK {
		w.t.Fatalf("sign in with %s: %d %v", email, code, out)
	}
}

// mustBeToldToUse says that email and the seeded password are told to use instead.
func (w *signInWorld) mustBeToldToUse(email, instead string) {
	w.t.Helper()
	code, out := w.signIn(email, testsupport.SeedPassword)
	if code != http.StatusUnauthorized || out["error"] != "Sign in with "+instead+"." || out["signInWith"] != instead {
		w.t.Fatalf("sign in with %s is told %s: %d %v", email, instead, code, out)
	}
}

func (w *signInWorld) email(user uuid.UUID) string {
	w.t.Helper()
	var e string
	if err := w.pool.QueryRow(w.ctx(), `SELECT email FROM users WHERE id = $1`, user).Scan(&e); err != nil {
		w.t.Fatal(err)
	}
	return e
}

func (w *signInWorld) setEmail(user uuid.UUID, email string) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET email = $2 WHERE id = $1`, user, email); err != nil {
		w.t.Fatal(err)
	}
}

// switches counts a person's user.sign_in_changed rows with this reason,
// from and to these addresses.
func (w *signInWorld) switches(user uuid.UUID, reason, from, to string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT COUNT(*) FROM audit_logs
		WHERE action = 'user.sign_in_changed' AND resource_type = 'user' AND resource_id = $1
		  AND new_value->>'reason' = $2 AND old_value->>'address' = $3 AND new_value->>'address' = $4`,
		user, reason, from, to).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func fieldOf(body map[string]any, name string) string {
	fields, _ := body["fields"].(map[string]any)
	s, _ := fields[name].(string)
	return s
}

const orgName = "Test Org"

// MI-1: the proposal for a new member, and adding them with it edited.
func TestNewMemberGetsTheProposedAddress(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()

	code, out := w.as(w.org.OwnerID, http.MethodPost, "/api/mail/new-member-address", map[string]string{"name": "Zoë Ñúñez"})
	if code != http.StatusOK || out["on"] != false {
		t.Fatalf("with mailboxes off there is no proposal: %d %v", code, out)
	}
	w.turnOn()

	code, out = w.as(w.org.OwnerID, http.MethodPost, "/api/mail/new-member-address", map[string]string{"name": "Zoë Ñúñez"})
	if code != http.StatusOK || out["on"] != true || out["localPart"] != "zoe.nunez" || out["address"] != "zoe.nunez@"+w.domainName {
		t.Fatalf("the pattern's address on the primary domain: %d %v", code, out)
	}
	if d, _ := out["domain"].(map[string]any); d["name"] != w.domainName || d["id"] != w.domainID.String() {
		t.Errorf("the domain: %v", out["domain"])
	}
	if code, _ := w.as(w.sam, http.MethodPost, "/api/mail/new-member-address", map[string]string{"name": "Zoë Ñúñez"}); code != http.StatusForbidden {
		t.Errorf("only those who add members: %d", code)
	}

	personal := "zoe-" + uuid.NewString()[:6] + "@personal.test"
	code, out = w.as(w.org.OwnerID, http.MethodPost, "/api/users", map[string]string{"name": "Zoë Ñúñez", "email": personal, "workLocalPart": "Zoe"})
	if code != http.StatusCreated || out["workAddress"] != "zoe@"+w.domainName {
		t.Fatalf("added with the edited address: %d %v", code, out)
	}
	zoe := uuid.MustParse(out["user"].(map[string]any)["id"].(string))
	if got := w.address(zoe); got != "zoe@"+w.domainName {
		t.Errorf("their mailbox has it: %s", got)
	}
	if got := out["user"].(map[string]any)["email"]; got != personal {
		t.Errorf("their email is the personal one: %v", got)
	}

	// Without an edit, the pattern's.
	code, out = w.as(w.org.OwnerID, http.MethodPost, "/api/users", map[string]string{"name": "Nina Nash", "email": "nina-" + uuid.NewString()[:6] + "@personal.test"})
	if code != http.StatusCreated || out["workAddress"] != "nina.nash@"+w.domainName {
		t.Fatalf("added with the pattern's address: %d %v", code, out)
	}

	_, list := w.as(w.org.OwnerID, http.MethodGet, "/api/users", nil)
	found := false
	for _, raw := range list["users"].([]any) {
		u := raw.(map[string]any)
		if u["id"] == zoe.String() {
			found = u["workAddress"] == "zoe@"+w.domainName
		}
	}
	if !found {
		t.Errorf("the members list shows the work address: %v", list)
	}
	w.jobs()
	if acc := w.account(zoe); acc == nil {
		t.Errorf("the engine has their account")
	}
}

// MI-1: an address taken refuses the account too.
func TestNewMemberAddressClashRefusesTheAccount(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	samAddress := w.address(w.sam)
	local := strings.Split(samAddress, "@")[0]

	personal := "nina-" + uuid.NewString()[:6] + "@personal.test"
	code, out := w.as(w.org.OwnerID, http.MethodPost, "/api/users", map[string]string{"name": "Nina Nash", "email": personal, "workLocalPart": local})
	if code != http.StatusConflict || fieldOf(out, "workLocalPart") != samAddress+" is taken by Sam Staff." {
		t.Fatalf("a taken address: %d %v", code, out)
	}
	code, out = w.as(w.org.OwnerID, http.MethodPost, "/api/users", map[string]string{"name": "Nina Nash", "email": personal, "workLocalPart": "postmaster"})
	if code != http.StatusBadRequest || fieldOf(out, "workLocalPart") == "" {
		t.Fatalf("a role name: %d %v", code, out)
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM users WHERE email = $1`, personal).Scan(&n); err != nil || n != 0 {
		t.Errorf("no account is made: %d %v", n, err)
	}
	if got := w.mailer.to(personal); len(got) != 0 {
		t.Errorf("nobody is welcomed: %+v", got)
	}
}

// MI-2: the welcome goes to the personal email, names the work address and
// carries a set-password link that works once.
func TestWelcomeGoesToThePersonalEmailWithALink(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()

	personal := "nina-" + uuid.NewString()[:6] + "@personal.test"
	code, out := w.as(w.org.OwnerID, http.MethodPost, "/api/users", map[string]string{"name": "Nina Nash", "email": personal})
	if code != http.StatusCreated || out["emailed"] != true {
		t.Fatalf("add: %d %v", code, out)
	}
	work := out["workAddress"].(string)
	temporary := out["temporaryPassword"].(string)
	if got := w.mailer.to(work); len(got) != 0 {
		t.Errorf("nothing goes to the new mailbox: %+v", got)
	}
	msg := w.mailer.waitFor(t, personal, "Your "+orgName+" account on TeamUp")
	if !strings.Contains(msg.Body, "Sign in to TeamUp with "+work) {
		t.Errorf("the welcome names the work address:\n%s", msg.Body)
	}
	if strings.Contains(msg.Body, temporary) {
		t.Errorf("the welcome carries no password:\n%s", msg.Body)
	}
	_, after, ok := strings.Cut(msg.Body, "https://teamup.example.test/reset-password#token=")
	if !ok || !strings.Contains(msg.Body, "7 days") {
		t.Fatalf("the welcome carries a set-password link for 7 days:\n%s", msg.Body)
	}
	token := strings.Fields(after)[0]
	if got, err := w.auth.CheckPasswordReset(w.ctx(), token); err != nil || got != work {
		t.Errorf("the link names the work address: %q %v", got, err)
	}
	if err := w.auth.ResetPassword(w.ctx(), token, "Nina-own-password-1"); err != nil {
		t.Fatalf("the link sets a password: %v", err)
	}
	if err := w.auth.ResetPassword(w.ctx(), token, "Nina-other-password-1"); err == nil {
		t.Errorf("once")
	}
	if code, out := w.signIn(work, "Nina-own-password-1"); code != http.StatusOK {
		t.Errorf("Nina signs in with her work address and her password: %d %v", code, out)
	}
}

// MI-6: turning on switches everybody, the owner included, with a notice each
// and an audit row each.
func TestTurningOnSwitchesEverybody(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	people := []uuid.UUID{w.org.OwnerID, w.mia, w.sam}
	for _, p := range people {
		w.mustSignIn(w.email(p))
	}
	w.turnOn()
	for _, p := range people {
		personal, work := w.email(p), w.address(p)
		w.mustBeToldToUse(personal, work)
		w.mustSignIn(work)
		msg := w.mailer.waitFor(t, personal, "Sign in to "+orgName+" on TeamUp with "+work)
		if !strings.Contains(msg.Body, work) || !strings.Contains(msg.Body, personal) {
			t.Errorf("the notice says which address to use and where reset links go:\n%s", msg.Body)
		}
		if n := w.switches(p, "mailboxes_on", personal, work); n != 1 {
			t.Errorf("one audit row for %s: %d", personal, n)
		}
		if got := w.mailer.to(work); len(got) != 0 {
			t.Errorf("nothing about signing in goes to the work mailbox: %+v", got)
		}
	}
}

// MI-7: turning off moves sign-in back, with a notice.
func TestTurningOffMovesSignInBack(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	work := map[uuid.UUID]string{}
	for _, p := range []uuid.UUID{w.org.OwnerID, w.sam} {
		work[p] = w.address(p)
	}
	w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-off", nil)
	for p, was := range work {
		personal := w.email(p)
		w.mustSignIn(personal)
		if code, out := w.signIn(was, testsupport.SeedPassword); code != http.StatusUnauthorized || out["signInWith"] != nil {
			t.Errorf("the work address no longer signs in: %d %v", code, out)
		}
		w.mailer.waitFor(t, personal, "Sign in to "+orgName+" on TeamUp with "+personal)
		if n := w.switches(p, "mailboxes_off", was, personal); n != 1 {
			t.Errorf("one audit row for %s: %d", personal, n)
		}
	}
}

// MI-7: a new main address moves sign-in, and the old one names the new.
func TestRenamingMovesSignIn(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	old := w.address(w.sam)
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+w.sam.String()+"/address",
		map[string]any{"localPart": "s.staff", "domainId": w.domainID})
	fresh := "s.staff@" + w.domainName
	w.mustSignIn(fresh)
	w.mustBeToldToUse(old, fresh)
	w.mustBeToldToUse(w.email(w.sam), fresh)
	msg := w.mailer.waitFor(t, w.email(w.sam), "Sign in to "+orgName+" on TeamUp with "+fresh)
	if !strings.Contains(msg.Body, old) {
		t.Errorf("the notice says the old address still delivers:\n%s", msg.Body)
	}
	if n := w.switches(w.sam, "address_changed", old, fresh); n != 1 {
		t.Errorf("one audit row: %d", n)
	}
}

// MI-9: a new member's personal email is never an address on TeamUp Mail.
func TestPersonalEmailMayNotBeATeamUpMailAddress(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	refused := "Enter their personal email, not an address on TeamUp Mail."
	for _, email := range []string{"nina@" + w.domainName, w.address(w.sam)} {
		code, out := w.as(w.org.OwnerID, http.MethodPost, "/api/users", map[string]string{"name": "Nina Nash", "email": email})
		if code != http.StatusBadRequest || fieldOf(out, "email") != refused {
			t.Errorf("%s: %d %v", email, code, out)
		}
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM users WHERE name = 'Nina Nash' AND org_id = $1`, w.org.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("no account is made: %d %v", n, err)
	}
}

// MI-9: a work address is never another person's email, in this organization
// or any other on the server.
func TestWorkAddressNeverAnotherPersonsEmail(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	// Sam already had nina.nash@ on the domain, before TeamUp Mail: he keeps
	// it, and Nina, whose name makes it, is numbered past it.
	nina := w.person("Nina Nash")
	w.setEmail(w.sam, "nina.nash@"+w.domainName)
	// Somebody in another organization on this server signs in with zed.zero@.
	far := testsupport.SeedOrg(t, w.pool)
	testsupport.SeedUser(t, w.pool, far, "zed.zero@"+w.domainName, "member")

	proposed := func() (map[string]string, map[string]bool, []any) {
		preview := w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/preview", nil)
		got, needs := map[string]string{}, map[string]bool{}
		for _, raw := range preview["people"].([]any) {
			p := raw.(map[string]any)
			got[p["userId"].(string)] = p["localPart"].(string)
			needs[p["userId"].(string)] = p["needsRecovery"] == true
		}
		list, _ := preview["needs"].([]any)
		return got, needs, list
	}
	got, needs, list := proposed()
	if got[w.sam.String()] != "nina.nash" || got[nina.String()] != "nina.nash2" {
		t.Fatalf("Sam keeps his own address, Nina is numbered past it: %v", got)
	}
	// His email is on TeamUp Mail, so it is no way back in: turning on waits
	// for an outside one (owner decision, 27 December 2026).
	found := false
	for _, n := range list {
		found = found || n == NeedRecovery("Sam Staff")
	}
	if !needs[w.sam.String()] || needs[nina.String()] || !found {
		t.Errorf("Sam needs an outside recovery email, and only he: %v %v", needs, list)
	}
	code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{"overrides": []any{}})
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), NeedRecovery("Sam Staff")) {
		t.Fatalf("turning on waits for Sam: %d %v", code, out)
	}
	// Sam gives an outside one, as confirming its link leaves it: his old
	// email is kept, naming the new one, and he still keeps nina.nash.
	w.setEmail(w.sam, "sam-"+uuid.NewString()[:6]+"@personal.test")
	if _, err := w.pool.Exec(w.ctx(), `INSERT INTO previous_sign_in_emails (user_id, email, until) VALUES ($1, $2, NOW() + INTERVAL '30 days')`,
		w.sam, "nina.nash@"+w.domainName); err != nil {
		t.Fatal(err)
	}
	if got, _, _ = proposed(); got[w.sam.String()] != "nina.nash" || got[nina.String()] != "nina.nash2" {
		t.Fatalf("Sam still keeps it once his email is outside: %v", got)
	}
	w.turnOn()
	if a := w.address(w.sam); a != "nina.nash@"+w.domainName {
		t.Errorf("Sam's work address: %s", a)
	}
	w.mustSignIn("nina.nash@" + w.domainName)

	code, out = w.as(w.org.OwnerID, http.MethodPost, "/api/mail/new-member-address", map[string]string{"name": "Zed Zero"})
	if code != http.StatusOK || out["localPart"] != "zed.zero2" {
		t.Errorf("the other organization's person's email is never proposed: %d %v", code, out)
	}
	code, out = w.call(w.mia, http.MethodPut, "/api/mail/admin/people/"+nina.String()+"/address", map[string]any{"localPart": "zed.zero", "domainId": w.domainID})
	if code != http.StatusConflict || fieldOf(out, "localPart") != "zed.zero@"+w.domainName+" is taken." {
		t.Errorf("nor given when typed, and the other organization's name is not told: %d %v", code, out)
	}
}

// MI-9: turning on waits for the owner's recovery email to be outside TeamUp Mail.
func TestOwnerRecoveryOnTheMailDomainBlocksTurningOn(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	personal := w.email(w.org.OwnerID)
	w.setEmail(w.org.OwnerID, "olivia@"+w.domainName)
	need := "a personal email for the owner outside " + w.domainName

	preview := w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/preview", nil)
	needs, _ := preview["needs"].([]any)
	found := false
	for _, n := range needs {
		found = found || n == need
	}
	if !found {
		t.Errorf("the preview names it: %v", preview["needs"])
	}
	code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{"overrides": []any{}})
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), need) {
		t.Fatalf("turning on is refused: %d %v", code, out)
	}
	var on bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT COALESCE((SELECT mailboxes_on FROM org_mail_settings WHERE org_id = $1), FALSE)`, w.org.ID).Scan(&on); err != nil || on {
		t.Fatalf("mailboxes stay off: %v %v", on, err)
	}

	w.setEmail(w.org.OwnerID, personal)
	w.turnOn()
	w.mustSignIn(w.address(w.org.OwnerID))
}
