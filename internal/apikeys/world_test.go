package apikeys

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// world is one database with two organizations, the keys service, and the API
// as TeamUp serves it: keys signed in by the real auth middleware, reaching the
// real task routes.
type world struct {
	t    *testing.T
	db   *pgxpool.Pool
	svc  *Service
	mcp  *MCP
	api  *gin.Engine
	org  *testsupport.Org
	far  *testsupport.Org
	note *notes
	// keys counts how many times a key was looked up in the database.
	keys    *countingKeys
	authSvc *auth.Service
	// fault, when set, answers a request in its place: a test's way to make
	// one of a tool's requests fail.
	fault func(c *gin.Context) bool

	owner, admin, bea, cal uuid.UUID
	stranger               uuid.UUID
}

type note struct {
	org, user   uuid.UUID
	kind, title string
}

type notes struct {
	mu   sync.Mutex
	list []note
	// fail makes every notification fail, as when the database hiccups.
	fail bool
}

func (n *notes) Notify(_ context.Context, orgID, userID uuid.UUID, kind, title, _ string, _ map[string]any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.fail {
		return errors.New("notifications are down")
	}
	n.list = append(n.list, note{orgID, userID, kind, title})
	return nil
}

// countingKeys is the key service, counting the database lookups of keys.
type countingKeys struct {
	*Service
	lookups atomic.Int64
}

func (k *countingKeys) AuthenticateKey(ctx context.Context, token, ip string) (*auth.KeyIdentity, error) {
	k.lookups.Add(1)
	return k.Service.AuthenticateKey(ctx, token, ip)
}

var (
	signingOnce sync.Once
	signing     *rsa.PrivateKey
)

func newWorld(t *testing.T) *world {
	t.Helper()
	db := testsupport.DB(t)
	signingOnce.Do(func() {
		var err error
		if signing, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	authSvc, err := auth.NewService(db, nil, auth.Config{PrivateKey: signing})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, db: db, svc: NewService(db), note: &notes{}}
	w.svc.SetNotifier(w.note)
	w.keys = &countingKeys{Service: w.svc}
	w.authSvc = authSvc
	authSvc.SetKeyAuthenticator(w.keys)

	w.org = testsupport.SeedOrg(t, db)
	w.owner = w.org.OwnerID
	w.admin = testsupport.SeedUser(t, db, w.org, "admin-"+uuid.NewString()[:6]+"@keys.test", "admin")
	w.bea = testsupport.SeedUser(t, db, w.org, "bea-"+uuid.NewString()[:6]+"@keys.test", "member")
	w.cal = testsupport.SeedUser(t, db, w.org, "cal-"+uuid.NewString()[:6]+"@keys.test", "member")
	w.far = testsupport.SeedOrg(t, db)
	w.stranger = w.far.OwnerID

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if w.fault != nil && w.fault(c) {
			c.Abort()
			return
		}
		c.Next()
	})
	api := r.Group("/api")
	protected := api.Group("/")
	protected.Use(authSvc.AuthMiddleware())
	tasks.RegisterRoutes(protected, tasks.NewService(db))
	RegisterRoutes(protected, w.svc)
	// What the integrations package serves for a task's code, standing in.
	protected.GET("/tasks/:id/code", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"pullRequests": []any{}, "commits": []any{}, "branches": []any{}, "connected": false})
	})
	protected.POST("/tasks/:id/branches", func(c *gin.Context) {
		c.JSON(http.StatusForbidden, gin.H{"error": "you need write access to this project's repositories to start a branch"})
	})
	// Somewhere a key may never go.
	protected.GET("/channels", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"channels": []any{}}) })
	w.mcp = NewMCP("https://teamup.example", "test")
	w.mcp.Register(protected)
	w.mcp.SetAPI(r)
	if err := CheckRoutes(r); err != nil {
		t.Fatal(err)
	}
	w.api = r
	return w
}

// session is the key routes as a signed-in person reaches them.
func (w *world) session(userID uuid.UUID, perms ...string) *gin.Engine {
	r := gin.New()
	org := w.org.ID
	if userID == w.stranger {
		org = w.far.ID
	}
	g := r.Group("/api", func(c *gin.Context) {
		c.Set("user_id", userID.String())
		c.Set("org_id", org.String())
		c.Set("user_permissions", append([]string{}, perms...))
	})
	RegisterRoutes(g, w.svc)
	return r
}

type answer struct {
	code int
	body map[string]any
	raw  string
	hdr  http.Header
}

func send(t *testing.T, h http.Handler, method, url, bearer string, body any) answer {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, url, &buf)
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := answer{code: rec.Code, raw: rec.Body.String(), hdr: rec.Header()}
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &a.body)
	}
	return a
}

// newKey makes a key for userID through the route a person uses, and answers
// its id and its secret.
func (w *world) newKey(userID uuid.UUID, name, scope string, days int) (string, string) {
	w.t.Helper()
	a := send(w.t, w.session(userID), http.MethodPost, "/api/api-keys", "", map[string]any{"name": name, "scope": scope, "expiresInDays": days})
	if a.code != http.StatusCreated {
		w.t.Fatalf("make a key: %d %s", a.code, a.raw)
	}
	return a.body["key"].(map[string]any)["id"].(string), a.body["secret"].(string)
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatal(err)
	}
}
