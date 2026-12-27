package org

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/testsupport"
)

// Backend hardening, December 2026 (.scratch/backend-hardening-dec/spec.md).

const (
	sealSecretA = "a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4a1b2c3d4"
	sealSecretB = "f00dcafef00dcafef00dcafef00dcafef00dcafef00dcafef00dcafef00dcafe"
)

func sealedService(t *testing.T, pool *pgxpool.Pool, secret string) *Service {
	t.Helper()
	svc := NewService(pool)
	if err := svc.SetConfigSecret(secret); err != nil {
		t.Fatalf("SetConfigSecret: %v", err)
	}
	return svc
}

func rawConfig(t *testing.T, pool *pgxpool.Pool, orgID uuid.UUID, key string) string {
	t.Helper()
	var raw string
	if err := pool.QueryRow(context.Background(),
		`SELECT value::text FROM org_configs WHERE org_id = $1 AND key = $2`, orgID, key).Scan(&raw); err != nil {
		t.Fatalf("read raw %s: %v", key, err)
	}
	return raw
}

type smtpSecret struct {
	Host string `json:"host"`
	Pass string `json:"pass"`
}

// Section 4, criterion 1 at the store's level: a secret value is not stored in
// the clear once a secret is configured, and still reads back.
func TestASecretConfigIsSealedAtRest(t *testing.T) {
	pool := testsupport.DB(t)
	o := testsupport.SeedOrg(t, pool)
	svc := sealedService(t, pool, sealSecretA)
	ctx := context.Background()

	if err := svc.SetConfig(ctx, o.ID, "smtp", smtpSecret{Host: "smtp.example.test", Pass: "hunter2-smtp-password"}, true); err != nil {
		t.Fatalf("set: %v", err)
	}
	raw := rawConfig(t, pool, o.ID, "smtp")
	if strings.Contains(raw, "hunter2-smtp-password") {
		t.Errorf("the SMTP password is stored in the clear: %s", raw)
	}
	if !strings.Contains(raw, `"sealed"`) {
		t.Errorf(`a sealed value is stored as {"sealed": "<base64>"}, got %s`, raw)
	}
	var got smtpSecret
	if err := svc.GetConfigInto(ctx, o.ID, "smtp", &got); err != nil {
		t.Fatalf("GetConfigInto: %v", err)
	}
	if got.Pass != "hunter2-smtp-password" || got.Host != "smtp.example.test" {
		t.Errorf("sealed value did not open to what was stored: %+v", got)
	}
	value, err := svc.GetConfig(ctx, o.ID, "smtp")
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if m, _ := value.(map[string]interface{}); m == nil || m["pass"] != "hunter2-smtp-password" {
		t.Errorf("GetConfig did not open the sealed value: %#v", value)
	}

	// Not every value is secret: a public one stays readable as it is.
	if err := svc.SetConfig(ctx, o.ID, "branding", map[string]string{"color": "#123456"}, false); err != nil {
		t.Fatalf("set public: %v", err)
	}
	if raw := rawConfig(t, pool, o.ID, "branding"); !strings.Contains(raw, "#123456") {
		t.Errorf("a value not marked secret should stay plain, got %s", raw)
	}
}

// Section 4, criterion 2.
func TestGetConfigIntoReadsALegacyPlainSecret(t *testing.T) {
	pool := testsupport.DB(t)
	o := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO org_configs (org_id, key, value, is_secret, created_at, updated_at)
		VALUES ($1, 'smtp', '{"host":"smtp.legacy.test","pass":"legacy-pass"}', true, NOW(), NOW())`, o.ID); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	svc := sealedService(t, pool, sealSecretA)
	var got smtpSecret
	if err := svc.GetConfigInto(ctx, o.ID, "smtp", &got); err != nil {
		t.Fatalf("a legacy plain secret should still read: %v", err)
	}
	if got.Pass != "legacy-pass" || got.Host != "smtp.legacy.test" {
		t.Errorf("legacy value decoded as %+v", got)
	}
}

// Section 4, criterion 3.
func TestResealingSecretConfigIsIdempotent(t *testing.T) {
	pool := testsupport.DB(t)
	o := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	legacy := map[string]string{
		"smtp":      `{"host":"smtp.legacy.test","pass":"legacy-smtp-pass"}`,
		"vapid":     `{"public_key":"pub-legacy","private_key":"priv-legacy-value"}`,
		"notetaker": `{"enabled":true,"sttKey":"legacy-stt-key","llmKey":"legacy-llm-key"}`,
	}
	for key, value := range legacy {
		if _, err := pool.Exec(ctx, `
			INSERT INTO org_configs (org_id, key, value, is_secret, created_at, updated_at)
			VALUES ($1, $2, $3, true, NOW(), NOW())`, o.ID, key, value); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO org_configs (org_id, key, value, is_secret, created_at, updated_at)
		VALUES ($1, 'public_thing', '{"shown":"to everybody"}', false, NOW(), NOW())`, o.ID); err != nil {
		t.Fatalf("seed public: %v", err)
	}

	svc := sealedService(t, pool, sealSecretA)
	first, err := svc.ResealSecretConfigs(ctx)
	if err != nil {
		t.Fatalf("first reseal: %v", err)
	}
	if first < len(legacy) {
		t.Errorf("first reseal sealed %d rows, want at least the %d plain secret rows", first, len(legacy))
	}
	for key, value := range legacy {
		raw := rawConfig(t, pool, o.ID, key)
		if !strings.Contains(raw, `"sealed"`) {
			t.Errorf("after the reseal %q is still plain: %s", key, raw)
		}
		var want, got map[string]interface{}
		_ = json.Unmarshal([]byte(value), &want)
		if err := svc.GetConfigInto(ctx, o.ID, key, &got); err != nil {
			t.Errorf("after the reseal %q does not open: %v", key, err)
			continue
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("after the reseal %q opens to %v, want %v", key, got, want)
		}
	}
	if raw := rawConfig(t, pool, o.ID, "public_thing"); !strings.Contains(raw, "to everybody") {
		t.Errorf("a row not marked secret was sealed: %s", raw)
	}

	second, err := svc.ResealSecretConfigs(ctx)
	if err != nil {
		t.Fatalf("second reseal: %v", err)
	}
	if second != 0 {
		t.Errorf("the second reseal sealed %d rows, want 0", second)
	}
}

// Section 4, criterion 4.
func TestASealedConfigNamesTheSecretWhenItCannotOpen(t *testing.T) {
	pool := testsupport.DB(t)
	o := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	if err := sealedService(t, pool, sealSecretA).SetConfig(ctx, o.ID, "smtp",
		smtpSecret{Host: "smtp.example.test", Pass: "sealed-under-a"}, true); err != nil {
		t.Fatalf("set: %v", err)
	}

	var got smtpSecret
	err := sealedService(t, pool, sealSecretB).GetConfigInto(ctx, o.ID, "smtp", &got)
	if err == nil {
		t.Fatalf("a value sealed under one secret opened under another (got %+v)", got)
	}
	if !strings.Contains(err.Error(), "TEAMUP_AUTH_SECRET") {
		t.Errorf("the error should name TEAMUP_AUTH_SECRET, got: %v", err)
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) {
		t.Errorf("the error is a JSON decode error, not one about the secret: %v", err)
	}
}

// Section 9, criterion 1: after concurrent opposing moves every live team still
// reaches a root within as many steps as there are teams.
func TestEveryTeamStillReachesARootAfterConcurrentMoves(t *testing.T) {
	pool := testsupport.DB(t)
	svc := NewService(pool)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	var ids []uuid.UUID
	for i := range 4 {
		team, err := svc.CreateTeam(ctx, org.ID, adminActor, fmt.Sprintf("reach-%d", i), "", nil, nil)
		if err != nil {
			t.Fatalf("create team %d: %v", i, err)
		}
		ids = append(ids, team.ID)
	}

	const rounds = 25
	for round := 0; round < rounds; round++ {
		var wg sync.WaitGroup
		for i := range ids {
			child, parent := ids[i], ids[(i+1)%len(ids)]
			if round%2 == 1 {
				child, parent = parent, child
			}
			p := &parent
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = svc.UpdateTeam(ctx, org.ID, child, adminActor, nil, nil, nil, &p)
			}()
		}
		wg.Wait()

		parents := map[uuid.UUID]*uuid.UUID{}
		rows, err := pool.Query(ctx, `SELECT id, parent_id FROM teams WHERE org_id = $1 AND deleted_at IS NULL`, org.ID)
		if err != nil {
			t.Fatalf("round %d read teams: %v", round, err)
		}
		for rows.Next() {
			var id uuid.UUID
			var parent *uuid.UUID
			if err := rows.Scan(&id, &parent); err != nil {
				t.Fatal(err)
			}
			parents[id] = parent
		}
		rows.Close()

		for id := range parents {
			at, steps := id, 0
			for parents[at] != nil {
				at = *parents[at]
				steps++
				if steps > len(parents) {
					t.Fatalf("round %d: team %s never reaches a root (walked %d steps through %d teams)", round, id, steps, len(parents))
				}
			}
		}
	}
}

// ── Bulk import (section 8) ────────────────────────────────────────────────

func importFile(n int, domain string) (string, []string) {
	var b strings.Builder
	b.WriteString("name,email,role\n")
	var emails []string
	for i := 1; i <= n; i++ {
		email := fmt.Sprintf("person%02d@%s", i, domain)
		emails = append(emails, email)
		fmt.Fprintf(&b, "Person %02d,%s,member\n", i, email)
	}
	return b.String(), emails
}

func passwordHashOf(t *testing.T, pool *pgxpool.Pool, orgID uuid.UUID, email string) string {
	t.Helper()
	var hash string
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(password_hash, '') FROM users WHERE org_id = $1 AND email = $2`, orgID, email).Scan(&hash); err != nil {
		t.Fatalf("read %s: %v", email, err)
	}
	return hash
}

func signsIn(hash, password string) bool {
	return hash != "" && password != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// Section 8, criterion 1. WriteTimeout in cmd/teamup is 30s; the rows must fit
// half of it.
func TestAFullSizeImportFitsHalfTheWriteTimeout(t *testing.T) {
	const writeTimeout = 30 * time.Second
	svc, _ := newService(t)
	ctx := context.Background()
	org, err := svc.CreateOrganization(ctx, "Full Co", "full-co", nil)
	if err != nil {
		t.Fatal(err)
	}
	seedDefaultRoles(t, svc, org.ID)

	file, _ := importFile(maxImportRows, "full.test")
	started := time.Now()
	outcomes, err := svc.ImportMembers(ctx, org.ID, []string{"owner"}, file)
	took := time.Since(started)
	t.Logf("%d rows imported in %s (%.0f%% of the %s WriteTimeout)", maxImportRows, took.Round(time.Millisecond),
		100*took.Seconds()/writeTimeout.Seconds(), writeTimeout)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	// The race detector makes bcrypt many times slower, so the budget is a
	// production figure only a plain build can measure.
	if took > writeTimeout/2 && !raceDetector {
		t.Errorf("a full import took %s, over half the WriteTimeout", took)
	}
	for _, o := range outcomes {
		if o.Status != ImportCreated {
			t.Errorf("row %d: %s (%s), want created", o.Row, o.Status, o.Message)
		}
	}
}

// afterAccountsCtx is a row budget that runs out once a given number of the
// file's accounts exist: "a deadline that expires after the third row" without
// a clock. The contract it encodes is that ImportMembers asks ctx.Err() before
// it starts each row; Err looks at what is committed at the moment it is
// asked. Done closes only once Err has said the budget is spent, so the
// queries of a row already under way are not cut off half way.
type afterAccountsCtx struct {
	context.Context
	pool   *pgxpool.Pool
	orgID  uuid.UUID
	emails []string
	limit  int

	once sync.Once
	done chan struct{}
}

func newAfterAccountsCtx(pool *pgxpool.Pool, orgID uuid.UUID, emails []string, limit int) *afterAccountsCtx {
	return &afterAccountsCtx{Context: context.Background(), pool: pool, orgID: orgID, emails: emails, limit: limit, done: make(chan struct{})}
}

func (c *afterAccountsCtx) spent() bool {
	var n int
	if err := c.pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM users WHERE org_id = $1 AND email = ANY($2)`, c.orgID, c.emails).Scan(&n); err != nil {
		return false
	}
	if n >= c.limit {
		c.once.Do(func() { close(c.done) })
		return true
	}
	return false
}

func (c *afterAccountsCtx) Deadline() (time.Time, bool) { return time.Now().Add(time.Hour), true }

func (c *afterAccountsCtx) Done() <-chan struct{} { return c.done }

func (c *afterAccountsCtx) Err() error {
	if c.spent() {
		return context.DeadlineExceeded
	}
	return nil
}

// Section 8, criterion 2.
func TestAnImportStopsCleanlyAtItsDeadline(t *testing.T) {
	svc, pool := newService(t)
	org, err := svc.CreateOrganization(context.Background(), "Cut Co", "cut-co", nil)
	if err != nil {
		t.Fatal(err)
	}
	seedDefaultRoles(t, svc, org.ID)

	file, emails := importFile(10, "cut.test")
	ctx := newAfterAccountsCtx(pool, org.ID, emails, 3)
	outcomes, err := svc.ImportMembers(ctx, org.ID, []string{"owner"}, file)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(outcomes) != 10 {
		t.Fatalf("want an outcome for each of the 10 rows, got %d", len(outcomes))
	}
	for i, o := range outcomes {
		if i < 3 {
			if o.Status != ImportCreated || o.TemporaryPassword == "" {
				t.Errorf("row %d: %s, password set %v; want created with a password", i+1, o.Status, o.TemporaryPassword != "")
			}
			continue
		}
		if o.Status != "not_attempted" {
			t.Errorf("row %d: %s, want not_attempted", i+1, o.Status)
		}
		if !strings.Contains(o.Message, "import the file again") {
			t.Errorf("row %d message %q should tell the admin to import the file again", i+1, o.Message)
		}
		if o.TemporaryPassword != "" {
			t.Errorf("row %d was not attempted but carries a password", i+1)
		}
	}
	var made int
	if err := pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM users WHERE org_id = $1 AND email = ANY($2)`, org.ID, emails[3:]).Scan(&made); err != nil {
		t.Fatal(err)
	}
	if made != 0 {
		t.Errorf("%d accounts exist for rows that were not attempted", made)
	}
}

// Section 8, criteria 3, 4 and 5.
func TestReimportingRecoversAccountsNobodyHasUsed(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org, err := svc.CreateOrganization(ctx, "Again Co", "again-co", nil)
	if err != nil {
		t.Fatal(err)
	}
	seedDefaultRoles(t, svc, org.ID)

	file := "name,email,role\n" +
		"Ada,ada@again.test,member\n" +
		"Bo,bo@again.test,member\n" +
		"Cy,cy@again.test,member\n" +
		"Olive,olive@again.test,member\n"
	first, err := svc.ImportMembers(ctx, org.ID, []string{"owner"}, file)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	oldPassword := map[string]string{}
	for _, o := range first {
		if o.Status != ImportCreated {
			t.Fatalf("first import row %s: %s %s", o.Email, o.Status, o.Message)
		}
		oldPassword[o.Email] = o.TemporaryPassword
	}

	// Olive has since been made an owner, which an admin may not act on.
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_roles (user_id, role_id)
		SELECT u.id, r.id FROM users u JOIN roles r ON r.org_id = u.org_id AND r.name = 'owner'
		WHERE u.org_id = $1 AND u.email = 'olive@again.test'`, org.ID); err != nil {
		t.Fatalf("make olive an owner: %v", err)
	}

	// Cy has signed in since and chosen a password of their own.
	if _, err := pool.Exec(ctx, `UPDATE users SET must_change_password = false WHERE org_id = $1 AND email = 'cy@again.test'`, org.ID); err != nil {
		t.Fatal(err)
	}
	cyHash := passwordHashOf(t, pool, org.ID, "cy@again.test")
	oliveHash := passwordHashOf(t, pool, org.ID, "olive@again.test")

	// The response to the first import was lost. An admin (not the owner)
	// imports the same file again.
	again, err := svc.ImportMembers(ctx, org.ID, []string{"admin"}, file)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	byEmail := map[string]ImportOutcome{}
	for _, o := range again {
		byEmail[o.Email] = o
	}

	t.Run("accounts nobody has used are reissued", func(t *testing.T) {
		for _, email := range []string{"ada@again.test", "bo@again.test"} {
			o := byEmail[email]
			if o.Status != "reissued" || o.TemporaryPassword == "" {
				t.Errorf("%s: %s, password set %v; want reissued with a new password", email, o.Status, o.TemporaryPassword != "")
				continue
			}
			hash := passwordHashOf(t, pool, org.ID, email)
			if !signsIn(hash, o.TemporaryPassword) {
				t.Errorf("%s: the reissued password does not sign in", email)
			}
			if signsIn(hash, oldPassword[email]) {
				t.Errorf("%s: the lost password still signs in", email)
			}
		}
	})
	t.Run("an account somebody has used is a plain duplicate", func(t *testing.T) {
		o := byEmail["cy@again.test"]
		if o.Status != ImportDuplicate || o.TemporaryPassword != "" {
			t.Errorf("cy: %s, password set %v; want duplicate and no password", o.Status, o.TemporaryPassword != "")
		}
		if passwordHashOf(t, pool, org.ID, "cy@again.test") != cyHash {
			t.Error("cy's own password was changed")
		}
	})
	t.Run("an account the admin may not act on is left alone", func(t *testing.T) {
		o := byEmail["olive@again.test"]
		if o.Status != ImportDuplicate || o.TemporaryPassword != "" {
			t.Errorf("olive (owner): %s, password set %v; want duplicate and no password", o.Status, o.TemporaryPassword != "")
		}
		if passwordHashOf(t, pool, org.ID, "olive@again.test") != oliveHash {
			t.Error("an admin's re-import changed the owner's password")
		}
	})
}

// hungMailer accepts a message and never answers, like an SMTP server that
// takes the connection and goes quiet.
type hungMailer struct{}

func (hungMailer) Send(ctx context.Context, _ uuid.UUID, _ mail.Message) error {
	<-ctx.Done()
	return ctx.Err()
}
func (hungMailer) WelcomeMessage(orgName, name, email, signIn, password string) mail.Message {
	return mail.Message{}
}
func (hungMailer) Configured(context.Context, uuid.UUID) bool { return true }
func (hungMailer) SendTest(ctx context.Context, _ uuid.UUID, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

// Section 8, criterion 6. Without a write-timeout option the handler assumes
// the server's default, 30s.
func TestImportAnswersInTimeWhenMailIsDown(t *testing.T) {
	const writeTimeout = 30 * time.Second
	svc, _ := newService(t)
	ctx := context.Background()
	org, err := svc.CreateOrganization(ctx, "Quiet Mail Co", "quiet-mail-co", nil)
	if err != nil {
		t.Fatal(err)
	}
	seedDefaultRoles(t, svc, org.ID)

	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", org.ID.String())
		c.Set("user_id", "00000000-0000-0000-0000-000000000001")
		c.Set("user_roles", []string{"owner"})
		c.Next()
	})
	RegisterRoutes(api, svc, func(h *Handler) { h.SetMailer(hungMailer{}) })

	file, _ := importFile(maxImportRows, "quiet.test")
	raw, _ := json.Marshal(map[string]string{"csv": file})
	reqCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req := httptest.NewRequest(http.MethodPost, "/api/users/import", bytes.NewReader(raw)).WithContext(reqCtx)
	req.Header.Set("Content-Type", "application/json")

	answered := make(chan *httptest.ResponseRecorder, 1)
	started := time.Now()
	go func() {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		answered <- w
	}()
	select {
	case w := <-answered:
		t.Logf("answered in %s", time.Since(started).Round(time.Millisecond))
		if w.Code != http.StatusOK {
			t.Errorf("want 200, got %d: %s", w.Code, w.Body.String())
		}
	case <-time.After(writeTimeout):
		cancel()
		t.Fatalf("with mail hanging, the import had not answered after %s", writeTimeout)
	}
}
