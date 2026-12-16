package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/teamup/teamup/internal/observability"
)

// Backend hardening, December 2026 (.scratch/backend-hardening-dec/spec.md).

const hardeningPassword = "Hardening-pass-12345"

// signInWith builds the auth routes on a service with the given refresh
// lifetime, signs a fresh user in, and returns the response and who they are.
func signInWith(t *testing.T, refreshTTL time.Duration) (*httptest.ResponseRecorder, *pgxpool.Pool, uuid.UUID, uuid.UUID, *Service, *gin.Engine) {
	t.Helper()
	pool := testDB(t)
	svc, err := NewService(pool, nil, Config{
		Issuer: "teamup", Audience: "teamup-api",
		AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: refreshTTL,
		InsecureCookies: true,
	})
	if err != nil {
		t.Fatalf("build auth service: %v", err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r.Group("/api/auth"), svc)

	email := "hardening-" + uuid.NewString() + "@example.test"
	orgID, userID := seedUser(t, pool, email, hardeningPassword)
	body, _ := json.Marshal(map[string]string{"email": email, "password": hardeningPassword})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	return w, pool, orgID, userID, svc, r
}

func refreshCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	// Login may also clear a cookie left on an old path; the one that matters
	// is the one carrying the token.
	var found *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "rt" && c.Value != "" {
			found = c
		}
	}
	if found == nil {
		t.Fatal("login set no refresh cookie")
	}
	return found
}

// Section 11, criteria 1 and 2: the refresh lifetime is what the operator
// configured, 30 days when nothing is (cmd/teamup passes zero through only if
// TEAMUP_REFRESH_TOKEN_TTL is unset and the default is applied here).
func TestRefreshLifetimeDefaultsToThirtyDays(t *testing.T) {
	cases := []struct {
		name string
		ttl  time.Duration
		want time.Duration
	}{
		{"nothing configured", 0, 30 * 24 * time.Hour},
		{"the default written out", 720 * time.Hour, 30 * 24 * time.Hour},
		{"a week", 168 * time.Hour, 7 * 24 * time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, pool, _, userID, _, _ := signInWith(t, tc.ttl)
			if got, want := refreshCookie(t, w).MaxAge, int(tc.want.Seconds()); got != want {
				t.Errorf("refresh cookie Max-Age = %d, want %d", got, want)
			}
			var expires time.Time
			if err := pool.QueryRow(context.Background(),
				`SELECT expires_at FROM refresh_tokens WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`, userID).Scan(&expires); err != nil {
				t.Fatalf("read stored refresh token: %v", err)
			}
			if off := time.Until(expires) - tc.want; off < -time.Minute || off > time.Minute {
				t.Errorf("stored refresh token expires in %s, want %s", time.Until(expires).Round(time.Second), tc.want)
			}
		})
	}
}

// syncBuf is a log sink safe to share with the request goroutine.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Section 14, criterion 3: a line logged through observability.Logger on a
// signed-in request says who made it and in which organization.
func TestAuthenticatedRequestsLogWhoAndWhere(t *testing.T) {
	w, _, orgID, userID, svc, r := signInWith(t, time.Hour)
	var access string
	for _, c := range w.Result().Cookies() {
		if c.Name == "at" && c.Value != "" {
			access = c.Value
		}
	}
	if access == "" {
		t.Fatal("login set no access cookie")
	}

	logs := &syncBuf{}
	previous := log.Logger
	log.Logger = zerolog.New(logs)
	t.Cleanup(func() { log.Logger = previous })

	r.GET("/api/probe", svc.AuthMiddleware(), func(c *gin.Context) {
		logger := observability.Logger(c.Request.Context())
		logger.Info().Msg("probe")
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/probe", nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: access})
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("probe: %d %s", res.Code, res.Body.String())
	}

	var line map[string]any
	for _, raw := range strings.Split(logs.String(), "\n") {
		if strings.Contains(raw, `"probe"`) {
			_ = json.Unmarshal([]byte(raw), &line)
		}
	}
	if line == nil {
		t.Fatalf("the probe line was not logged:\n%s", logs.String())
	}
	if line["user_id"] != userID.String() {
		t.Errorf("user_id = %v, want %s", line["user_id"], userID)
	}
	if line["org_id"] != orgID.String() {
		t.Errorf("org_id = %v, want %s", line["org_id"], orgID)
	}
}
