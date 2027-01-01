package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamup/teamup/internal/testsupport"
)

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testsupport.DB(t)
}

// seedUser creates an org + owner user the way the setup wizard does, with the
// given email and password.
func seedUser(t *testing.T, pool *pgxpool.Pool, email, password string) (orgID, userID uuid.UUID) {
	t.Helper()

	org := testsupport.SeedOrg(t, pool)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `
		UPDATE users SET email = $2, password_hash = $3 WHERE id = $1
	`, org.OwnerID, email, hash); err != nil {
		t.Fatalf("set credentials: %v", err)
	}
	return org.ID, org.OwnerID
}

// testService builds a service against the test database, which is where the
// signing key now lives. Without a database there is nowhere to keep one, so
// the few tests that need no storage bring their own key.
func testService(t *testing.T, pool *pgxpool.Pool) *Service {
	t.Helper()
	cfg := Config{
		Issuer:          "teamup",
		Audience:        "teamup-api",
		AccessTokenTTL:  15 * time.Minute,
		RefreshTokenTTL: 24 * time.Hour,
	}
	if pool == nil {
		cfg.PrivateKey = keylessTestKey(t)
	}
	svc, err := NewService(pool, nil, cfg)
	if err != nil {
		t.Fatalf("build auth service: %v", err)
	}
	return svc
}

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
)

func keylessTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		var err error
		testKey, err = rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatalf("generate test key: %v", err)
		}
	})
	return testKey
}

// GetUserByEmail was a stub returning ErrNotFound, so password login could
// never find the account the wizard had just created.
func TestGetUserByEmailFindsTheWizardCreatedAdmin(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "owner-" + uuid.New().String()[:8] + "@acme.test"
	orgID, userID := seedUser(t, pool, email, "correct-horse-battery")

	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if user.ID != userID || user.OrgID != orgID {
		t.Errorf("wrong user: got id=%s org=%s", user.ID, user.OrgID)
	}
	if user.Email != email {
		t.Errorf("email: got %q want %q", user.Email, email)
	}
	if !user.IsActive {
		t.Error("seeded user should be active")
	}
	if len(user.Roles) == 0 || user.Roles[0] != "owner" {
		t.Errorf("roles should include owner, got %v", user.Roles)
	}
	if user.PasswordHash == "" {
		t.Error("password hash must be loaded or VerifyPassword cannot work")
	}
}

func TestGetUserByEmailIsCaseInsensitive(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "mixed-" + uuid.New().String()[:8] + "@acme.test"
	seedUser(t, pool, email, "correct-horse-battery")

	// Browsers happily send whatever the user typed.
	if _, err := svc.GetUserByEmail(ctx, upper(email)); err != nil {
		t.Errorf("login should not depend on email casing: %v", err)
	}
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func TestGetUserByEmailUnknownReturnsNotFound(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)

	if _, err := svc.GetUserByEmail(context.Background(), "nobody@nowhere.test"); err == nil {
		t.Fatal("unknown email must not resolve to a user")
	}
}

func TestVerifyPassword(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "verify-" + uuid.New().String()[:8] + "@acme.test"
	seedUser(t, pool, email, "correct-horse-battery")

	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if err := svc.VerifyPassword(user, "correct-horse-battery"); err != nil {
		t.Errorf("correct password must be accepted, got: %v", err)
	}
	if err := svc.VerifyPassword(user, "wrong-password-here"); err == nil {
		t.Error("wrong password must be rejected")
	}
}

func TestVerifyPasswordRejectsAccountWithoutPassword(t *testing.T) {
	svc := testService(t, nil)
	// OIDC-only accounts have no password_hash; they must not be loggable
	// with an empty password.
	if err := svc.VerifyPassword(&User{}, ""); err == nil {
		t.Fatal("an account with no password hash must not authenticate")
	}
}

// The refresh token is a 256-bit random string. It was hashed with bcrypt,
// which is salted, so "find the row by its hash" was impossible and the whole
// refresh path was stubbed out.
func TestRefreshTokenCanBeFoundByItsHash(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "rt-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")
	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}

	sessionID := uuid.New().String()
	rt, raw, err := svc.GenerateRefreshToken(ctx, user, sessionID, "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("GenerateRefreshToken: %v", err)
	}
	if rt.SessionID != sessionID {
		t.Errorf("refresh token should carry the session id it was issued for")
	}

	found, err := svc.findRefreshTokenByHash(ctx, raw)
	if err != nil {
		t.Fatalf("findRefreshTokenByHash: %v", err)
	}
	if found.ID != rt.ID || found.UserID != userID {
		t.Errorf("found the wrong token: %+v", found)
	}
	if found.RevokedAt != nil {
		t.Error("a fresh token should not be revoked")
	}
}

// The access token and its refresh token must share a session id, otherwise
// every access token references a session that has no row and is treated as
// revoked on the very next request.
func TestAccessAndRefreshTokensShareASession(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "sess-" + uuid.New().String()[:8] + "@acme.test"
	seedUser(t, pool, email, "correct-horse-battery")
	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}

	sessionID := uuid.New().String()
	if _, err := svc.generateAndStoreRefreshToken(ctx, user, sessionID, "ua", "127.0.0.1"); err != nil {
		t.Fatalf("generateAndStoreRefreshToken: %v", err)
	}

	revoked, err := svc.isSessionRevoked(ctx, sessionID)
	if err != nil {
		t.Fatalf("isSessionRevoked: %v", err)
	}
	if revoked {
		t.Error("a session that was just issued must not read as revoked")
	}
}

func TestRevokeSessionMakesItRevoked(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "revoke-" + uuid.New().String()[:8] + "@acme.test"
	seedUser(t, pool, email, "correct-horse-battery")
	user, _ := svc.GetUserByEmail(ctx, email)

	sessionID := uuid.New().String()
	if _, err := svc.generateAndStoreRefreshToken(ctx, user, sessionID, "ua", "127.0.0.1"); err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := svc.RevokeSession(ctx, sessionID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}

	revoked, err := svc.isSessionRevoked(ctx, sessionID)
	if err != nil {
		t.Fatalf("isSessionRevoked: %v", err)
	}
	if !revoked {
		t.Error("session must read as revoked after RevokeSession")
	}
}

// An unknown session id has no row at all. Treating that as "not revoked"
// would let a forged or long-expired token through.
func TestUnknownSessionIsTreatedAsRevoked(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)

	revoked, err := svc.isSessionRevoked(context.Background(), uuid.New().String())
	if err != nil {
		t.Fatalf("isSessionRevoked: %v", err)
	}
	if !revoked {
		t.Error("a session with no stored token must be treated as revoked")
	}
}

func TestRefreshAccessTokenRotatesAndInvalidatesTheOldToken(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "rotate-" + uuid.New().String()[:8] + "@acme.test"
	seedUser(t, pool, email, "correct-horse-battery")
	user, _ := svc.GetUserByEmail(ctx, email)

	sessionID := uuid.New().String()
	raw, err := svc.generateAndStoreRefreshToken(ctx, user, sessionID, "ua", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	pair, err := svc.RefreshAccessToken(ctx, raw, "ua", "127.0.0.1")
	if err != nil {
		t.Fatalf("RefreshAccessToken: %v", err)
	}
	if pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("refresh must return a new token pair")
	}
	if pair.RefreshToken == raw {
		t.Error("refresh token must be rotated, not reused")
	}

	// Replaying the consumed token never yields a second refresh token. For a
	// short window it still answers with an access token, because the callers
	// that arrive together with the one that rotated are the same user's own
	// requests — see refreshRotationGrace and
	// TestARotatedTokenIsDeadOnceTheGraceWindowPasses, which covers the point
	// where it stops working altogether.
	replay, err := svc.RefreshAccessToken(ctx, raw, "ua", "127.0.0.1")
	if err == nil && replay.RefreshToken != "" {
		t.Error("a rotated-away refresh token must not mint another refresh token")
	}

	// The session it belonged to is finished with, whatever happens to the
	// token itself.
	revoked, err := svc.isSessionRevoked(ctx, sessionID)
	if err != nil {
		t.Fatalf("isSessionRevoked: %v", err)
	}
	if !revoked {
		t.Error("the rotated session must not still be usable")
	}
}

func TestRevokeAllUserTokens(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "revokeall-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")
	user, _ := svc.GetUserByEmail(ctx, email)

	s1, s2 := uuid.New().String(), uuid.New().String()
	if _, err := svc.generateAndStoreRefreshToken(ctx, user, s1, "ua", "127.0.0.1"); err != nil {
		t.Fatalf("issue 1: %v", err)
	}
	if _, err := svc.generateAndStoreRefreshToken(ctx, user, s2, "ua", "127.0.0.1"); err != nil {
		t.Fatalf("issue 2: %v", err)
	}

	if err := svc.RevokeAllUserTokens(ctx, userID); err != nil {
		t.Fatalf("RevokeAllUserTokens: %v", err)
	}
	for _, s := range []string{s1, s2} {
		revoked, err := svc.isSessionRevoked(ctx, s)
		if err != nil {
			t.Fatalf("isSessionRevoked: %v", err)
		}
		if !revoked {
			t.Errorf("session %s should be revoked", s)
		}
	}
}

func TestGetUserByIDLoadsRoles(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "byid-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")

	user, err := svc.getUser(ctx, userID)
	if err != nil {
		t.Fatalf("getUser: %v", err)
	}
	if user.Email != email {
		t.Errorf("email: got %q want %q", user.Email, email)
	}
	if len(user.Roles) == 0 {
		t.Error("roles should be loaded so permission checks work after a refresh")
	}
}

func TestLinkedIdentityRoundTrip(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "linked-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")

	li := &LinkedIdentity{
		UserID:     userID,
		Provider:   "google",
		ProviderID: "google-subject-123",
		Email:      email,
	}
	if err := svc.upsertLinkedIdentity(ctx, li); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	found, err := svc.getLinkedIdentity(ctx, "google", "google-subject-123")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if found.UserID != userID {
		t.Errorf("linked identity resolved to the wrong user: %s", found.UserID)
	}

	// Re-linking the same provider must update, not duplicate.
	li.Email = "relinked-" + email
	if err := svc.upsertLinkedIdentity(ctx, li); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}
	found, err = svc.getLinkedIdentity(ctx, "google", "google-subject-123")
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if found.Email != li.Email {
		t.Errorf("upsert should update the stored address, got %q", found.Email)
	}

	if err := svc.deleteLinkedIdentity(ctx, userID, "google"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.getLinkedIdentity(ctx, "google", "google-subject-123"); err == nil {
		t.Error("identity should be gone after unlink")
	}
}

// Changing a password is the one credential operation a self-hosted admin
// genuinely needs: the wizard sets the initial password and there was no way
// to rotate it.
func TestChangePassword(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "rotate-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")

	if err := svc.ChangePassword(ctx, userID, "wrong-current-one", "brand-new-password"); err == nil {
		t.Fatal("the current password must be verified before changing it")
	}

	if err := svc.ChangePassword(ctx, userID, "correct-horse-battery", "brand-new-password"); err != nil {
		t.Fatalf("change password: %v", err)
	}

	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := svc.VerifyPassword(user, "brand-new-password"); err != nil {
		t.Errorf("the new password should authenticate: %v", err)
	}
	if err := svc.VerifyPassword(user, "correct-horse-battery"); err == nil {
		t.Error("the old password must stop working")
	}
}

func TestChangePasswordEnforcesLength(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "short-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")

	if err := svc.ChangePassword(ctx, userID, "correct-horse-battery", "short"); err == nil {
		t.Fatal("a password under the minimum length must be rejected")
	}
}

// Rotating the password must not leave old sessions usable.
func TestChangePasswordRevokesOtherSessions(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "revoke-pw-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")
	user, _ := svc.GetUserByEmail(ctx, email)

	sessionID := uuid.New().String()
	if _, err := svc.generateAndStoreRefreshToken(ctx, user, sessionID, "ua", "127.0.0.1"); err != nil {
		t.Fatalf("issue session: %v", err)
	}

	if err := svc.ChangePassword(ctx, userID, "correct-horse-battery", "brand-new-password"); err != nil {
		t.Fatalf("change: %v", err)
	}

	revoked, err := svc.isSessionRevoked(ctx, sessionID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !revoked {
		t.Error("existing sessions must be revoked when the password changes")
	}
}

func TestListSessionsReturnsActiveOnes(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "sessions-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "correct-horse-battery")
	user, _ := svc.GetUserByEmail(ctx, email)

	s1 := uuid.New().String()
	if _, err := svc.generateAndStoreRefreshToken(ctx, user, s1, "Firefox on Linux", "127.0.0.1"); err != nil {
		t.Fatalf("issue: %v", err)
	}

	sessions, err := svc.ListSessions(ctx, userID)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected one active session, got %d", len(sessions))
	}
	if sessions[0].UserAgent != "Firefox on Linux" {
		t.Errorf("session should carry the device it was issued to: %+v", sessions[0])
	}

	if err := svc.RevokeSession(ctx, s1); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	sessions, _ = svc.ListSessions(ctx, userID)
	if len(sessions) != 0 {
		t.Errorf("a revoked session should not be listed, got %d", len(sessions))
	}
}

// ── Forced password change ────────────────────────────────────────────────

// mustChangeRouter wires the real middleware in front of two routes: one that
// stands for the rest of the API, and the password endpoint that has to stay
// reachable.
func mustChangeRouter(svc *Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(svc.AuthMiddleware())
	api.GET("/tasks", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	api.GET("/auth/me", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	api.POST("/auth/password", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	return r
}

// signIn mints a live session — an access token whose session has a refresh
// token behind it, which is what ValidateAccessToken insists on.
func signIn(t *testing.T, svc *Service, user *User) string {
	t.Helper()
	ctx := context.Background()
	sessionID := uuid.New().String()
	if _, _, err := svc.GenerateRefreshToken(ctx, user, sessionID, "test", "127.0.0.1"); err != nil {
		t.Fatalf("refresh token: %v", err)
	}
	token, err := svc.GenerateAccessToken(ctx, user, sessionID)
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	return token
}

func getAs(r *gin.Engine, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// The ticket is explicit that this has to hold against the API and not only
// the screen, so the check lives in the middleware rather than the frontend.
func TestATemporaryPasswordLocksTheAPIUntilItIsChanged(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "temp-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "generated-for-them")
	if _, err := pool.Exec(ctx, `UPDATE users SET must_change_password = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatalf("flag user: %v", err)
	}

	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if !user.MustChangePassword {
		t.Fatal("the flag did not survive being read back")
	}
	token := signIn(t, svc, user)

	r := mustChangeRouter(svc)

	if w := getAs(r, http.MethodGet, "/api/tasks", token); w.Code != http.StatusForbidden {
		t.Errorf("the rest of the API should be shut: want 403, got %d", w.Code)
	}
	if w := getAs(r, http.MethodGet, "/api/auth/me", token); w.Code != http.StatusOK {
		t.Errorf("/auth/me has to stay reachable: got %d", w.Code)
	}
	if w := getAs(r, http.MethodPost, "/api/auth/password", token); w.Code != http.StatusOK {
		t.Errorf("the password endpoint has to stay reachable: got %d", w.Code)
	}
}

// Once changed, the requirement must not come back.
func TestChangingThePasswordClearsTheRequirement(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "cleared-" + uuid.New().String()[:8] + "@acme.test"
	_, userID := seedUser(t, pool, email, "generated-for-them")
	if _, err := pool.Exec(ctx, `UPDATE users SET must_change_password = TRUE WHERE id = $1`, userID); err != nil {
		t.Fatalf("flag user: %v", err)
	}

	if err := svc.ChangePassword(ctx, userID, "generated-for-them", "one-they-chose-themselves"); err != nil {
		t.Fatalf("change password: %v", err)
	}

	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user.MustChangePassword {
		t.Error("still being asked to change a password they have already changed")
	}

	token := signIn(t, svc, user)
	if w := getAs(mustChangeRouter(svc), http.MethodGet, "/api/tasks", token); w.Code != http.StatusOK {
		t.Errorf("the API should be open again: got %d — %s", w.Code, w.Body.String())
	}
}

// The screen keys off user.id and user.name; /auth/me used to return neither,
// so a page reload quietly replaced the signed-in user with a stub.
func TestCurrentUserAnswersWithTheWholeUser(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "whole-" + uuid.New().String()[:8] + "@acme.test"
	orgID, userID := seedUser(t, pool, email, "their-password")

	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	token := signIn(t, svc, user)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r.Group("/api/auth"), svc)

	w := getAs(r, http.MethodGet, "/api/auth/me", token)
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}

	var got struct {
		User struct {
			ID                 string `json:"id"`
			OrgID              string `json:"orgId"`
			Name               string `json:"name"`
			Email              string `json:"email"`
			MustChangePassword bool   `json:"mustChangePassword"`
		} `json:"user"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.User.ID != userID.String() {
		t.Errorf("id missing or wrong: %q", got.User.ID)
	}
	if got.User.OrgID != orgID.String() {
		t.Errorf("orgId missing or wrong: %q", got.User.OrgID)
	}
	if got.User.Name == "" {
		t.Error("name missing")
	}
	if got.User.Email != email {
		t.Errorf("email: got %q want %q", got.User.Email, email)
	}
}

// The web app shows Mail only where the server runs it, so /auth/me (and the
// sign-in answer) say whether Mail is on. It is off until the server says so.
func TestCurrentUserSaysWhetherMailIsOn(t *testing.T) {
	pool := testDB(t)
	svc := testService(t, pool)
	ctx := context.Background()

	email := "mailflag-" + uuid.New().String()[:8] + "@acme.test"
	seedUser(t, pool, email, "their-password")
	user, err := svc.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	token := signIn(t, svc, user)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r.Group("/api/auth"), svc)

	mailOn := func() bool {
		w := getAs(r, http.MethodGet, "/api/auth/me", token)
		if w.Code != http.StatusOK {
			t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
		}
		var got struct {
			Features *struct {
				Mail bool `json:"mail"`
			} `json:"features"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got.Features == nil {
			t.Fatalf("/auth/me has no features object: %s", w.Body.String())
		}
		return got.Features.Mail
	}
	if mailOn() {
		t.Error("Mail is on for a server that was never told it runs Mail")
	}
	svc.SetFeatures(Features{Mail: true})
	if !mailOn() {
		t.Error("Mail is off for a server that runs it")
	}
}

// A browser discards a Secure cookie that arrives over plain HTTP, so a sign-in
// from another machine on a local network succeeds server-side and then fails
// silently in the browser. The flag has to be able to come off — and has to be
// on unless somebody deliberately turns it off.
func TestCookiesAreSecureUnlessDeliberatelyRelaxed(t *testing.T) {
	pool := testDB(t)

	secure := testService(t, pool)
	if !secure.cookieSecure() {
		t.Error("cookies should be Secure by default")
	}

	relaxed, err := NewService(pool, nil, Config{
		Issuer: "teamup", Audience: "teamup-api",
		AccessTokenTTL: time.Minute, RefreshTokenTTL: time.Hour,
		InsecureCookies: true,
	})
	if err != nil {
		t.Fatalf("build auth service: %v", err)
	}
	if relaxed.cookieSecure() {
		t.Error("the flag should come off when asked")
	}

	// And it reaches the cookies themselves.
	w := httptest.NewRecorder()
	relaxed.SetAuthCookies(w, &TokenPair{AccessToken: "a", RefreshToken: "r", ExpiresIn: 60})
	for _, cookie := range w.Result().Cookies() {
		if cookie.Secure {
			t.Errorf("%s is still marked Secure", cookie.Name)
		}
		// HttpOnly is not negotiable: it is what keeps the token out of reach
		// of anything running on the page.
		if !cookie.HttpOnly {
			t.Errorf("%s must stay HttpOnly", cookie.Name)
		}
	}

	w = httptest.NewRecorder()
	secure.SetAuthCookies(w, &TokenPair{AccessToken: "a", RefreshToken: "r", ExpiresIn: 60})
	for _, cookie := range w.Result().Cookies() {
		if !cookie.Secure {
			t.Errorf("%s should be Secure by default", cookie.Name)
		}
	}
}
