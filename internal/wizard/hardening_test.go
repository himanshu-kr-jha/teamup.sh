package wizard

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/auth"
)

// Backend hardening, December 2026 (.scratch/backend-hardening-dec/spec.md).

// dbHandler is testHandler backed by a real database and a stand-in object
// store, so step 5 can actually finalize.
func dbHandler(t *testing.T) (*Handler, *memoryStore) {
	t.Helper()
	pool := testDB(t)
	store := newMemoryStore()
	objects := newFakeObjectStore()
	svc := &Service{db: pool, newStore: objects.factory(), sessions: store, logger: zerolog.Nop()}
	return NewHandler(svc), store
}

func walkSteps(t *testing.T, h *Handler, subdomain string, withStep3 bool) *http.Cookie {
	t.Helper()
	r := testRouter(h)
	w := postJSON(t, r, "/api/wizard/step1", map[string]any{"orgName": "Acme Inc", "orgSubdomain": subdomain}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("step1: %d %s", w.Code, w.Body.String())
	}
	cookie := sessionCookie(t, w)
	if w := postJSON(t, r, "/api/wizard/step2", map[string]any{
		"adminName": "Ada Lovelace", "adminEmail": "ada@acme.test", "adminPassword": "correct-horse-battery",
	}, cookie); w.Code != http.StatusOK {
		t.Fatalf("step2: %d %s", w.Code, w.Body.String())
	}
	if withStep3 {
		if w := postJSON(t, r, "/api/wizard/step3", map[string]any{
			"oidcProvider": "custom", "customIssuer": "https://id.acme.test",
			"customClientId": "cid", "customClientSecret": "csecret-from-an-old-script",
		}, cookie); w.Code != http.StatusOK {
			t.Fatalf("step3 from an old client: want 200, got %d %s", w.Code, w.Body.String())
		}
	}
	if w := postJSON(t, r, "/api/wizard/step4", map[string]any{
		"minioEndpoint": "localhost:9000", "minioAccessKey": "minioadmin",
		"minioSecretKey": "minioadmin", "minioBucket": "teamup-files",
		"livekitUrl": "http://localhost:7880", "livekitApiKey": "devkey", "livekitApiSecret": "devsecret",
	}, cookie); w.Code != http.StatusOK {
		t.Fatalf("step4: %d %s", w.Code, w.Body.String())
	}
	return cookie
}

// Section 6, criterion 2: the authentication step is gone. Skipping it
// entirely still completes setup, and no oidc row is written.
func TestSetupCompletesWithoutTheAuthenticationStep(t *testing.T) {
	h, _ := dbHandler(t)
	cookie := walkSteps(t, h, "no-step3", false)

	w := postJSON(t, testRouter(h), "/api/wizard/step5", map[string]any{}, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("step 5 without step 3: want 200, got %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := h.service.db.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM org_configs WHERE key = 'oidc'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("an oidc row was stored; nothing reads it")
	}
}

// Section 6, criterion 2: an old provisioning script still posts step 3. It
// is answered 200 and nothing it sent is stored.
func TestAnOldClientPostingStep3StoresNothing(t *testing.T) {
	h, _ := dbHandler(t)
	cookie := walkSteps(t, h, "old-step3", true)

	if w := postJSON(t, testRouter(h), "/api/wizard/step3", map[string]any{"anything": "at all"}, cookie); w.Code != http.StatusOK {
		t.Errorf("step 3 with any body: want 200, got %d %s", w.Code, w.Body.String())
	}
	w := postJSON(t, testRouter(h), "/api/wizard/step5", map[string]any{}, cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("step5: want 200, got %d %s", w.Code, w.Body.String())
	}
	rows, err := h.service.db.Query(context.Background(), `SELECT key, value::text FROM org_configs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		if key == "oidc" || strings.Contains(value, "csecret-from-an-old-script") || strings.Contains(value, "id.acme.test") {
			t.Errorf("what an old client posted to step 3 was stored under %q: %s", key, value)
		}
	}
}

// Section 6, criterion 1 at the wizard's level: data with no identity
// provider is complete.
func TestSetupDataNeedsNoIdentityProvider(t *testing.T) {
	d := completeData()
	d.OIDCProvider = ""
	d.CustomIssuer, d.CustomClientID, d.CustomClientSecret = "", "", ""
	if err := d.Validate(); err != nil {
		t.Fatalf("setup data without an identity provider should be valid, got: %v", err)
	}
	st := NewState()
	st.ApplyOrganization(OrganizationStep{OrgName: d.OrgName, OrgSubdomain: d.OrgSubdomain})
	st.ApplyAdmin(AdminStep{AdminName: d.AdminName, AdminEmail: d.AdminEmail, AdminPassword: d.AdminPassword})
	st.ApplyServices(ServicesStep{
		MinIOEndpoint: d.MinIOEndpoint, MinIOAccessKey: d.MinIOAccessKey, MinIOSecretKey: d.MinIOSecretKey, MinIOBucket: d.MinIOBucket,
		LiveKitURL: d.LiveKitURL, LiveKitAPIKey: d.LiveKitAPIKey, LiveKitAPISecret: d.LiveKitAPISecret,
	})
	if missing := st.MissingSteps(); len(missing) != 0 {
		t.Errorf("with steps 1, 2 and 4 done nothing should be missing, got %v", missing)
	}
}

// Section 4, criterion 5: with TEAMUP_AUTH_SECRET set (the wizard has it as
// auth.Config.SigningKeySecret), the credentials the wizard stores are sealed.
func TestFinalizeSealsTheSecretRowsWhenASecretIsSet(t *testing.T) {
	pool := testDB(t)
	svc, _ := serviceWithFakeStorage(pool)
	svc.cfg = &auth.Config{SigningKeySecret: strings.Repeat("a1b2c3d4", 8)}
	ctx := context.Background()

	data := completeData()
	data.OrgSubdomain = "sealed-setup"
	data.MinIOSecretKey = "minio-secret-plain-value"
	data.LiveKitAPISecret = "livekit-secret-plain-value"
	data.SMTPHost, data.SMTPPort, data.SMTPUser, data.SMTPPass, data.SMTPFrom =
		"smtp.example.test", 587, "mailer", "smtp-password-plain-value", "TeamUp <noreply@example.test>"
	if err := svc.FinalizeSetup(ctx, data); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	plain := map[string]string{
		"minio":   "minio-secret-plain-value",
		"livekit": "livekit-secret-plain-value",
		"smtp":    "smtp-password-plain-value",
		"vapid":   "private_key",
	}
	for key, secret := range plain {
		var raw string
		var isSecret bool
		if err := pool.QueryRow(ctx, `SELECT value::text, is_secret FROM org_configs WHERE key = $1`, key).Scan(&raw, &isSecret); err != nil {
			t.Errorf("config %q: %v", key, err)
			continue
		}
		if !isSecret {
			t.Errorf("config %q is not marked secret", key)
		}
		if strings.Contains(raw, secret) {
			t.Errorf("config %q is stored in the clear: %s", key, raw)
		}
		if !strings.Contains(raw, `"sealed"`) {
			t.Errorf("config %q should be stored as {\"sealed\": ...}, got %s", key, raw)
		}
	}
}
