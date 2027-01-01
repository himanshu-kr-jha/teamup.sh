package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/testsupport"
)

// BI-16 (.scratch/mail/spec.md, "Sender pictures and BIMI"): the BIMI logo,
// an SVG of this origin served to anybody, keeps its own sandboxing policy
// behind the security headers every answer gets, mounted as main mounts them.
func TestTheBIMILogoKeepsItsSandboxBehindTheSecurityHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	name := "headers-" + uuid.NewString()[:8] + ".example.test"
	var domainID uuid.UUID
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO mail_domains (org_id, name, is_primary, verify_token, verified_at) VALUES ($1, $2, TRUE, 'tok', NOW()) RETURNING id`,
		org.ID, name).Scan(&domainID); err != nil {
		t.Fatal(err)
	}
	logo := `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>X</title><rect width="10" height="10" fill="#000"/></svg>`
	if _, err := pool.Exec(t.Context(), `INSERT INTO mail_bimi (domain_id, org_id, svg) VALUES ($1, $2, $3)`, domainID, org.ID, []byte(logo)); err != nil {
		t.Fatal(err)
	}
	svc, err := mailsetup.NewService(pool, mailhost.New("http://127.0.0.1:1", "nobody"), mailsetup.Config{SiteURL: "https://teamup.example.test"},
		"bimi-headers-test-secret-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(securityHeaders("default-src 'self'; script-src 'self'"))
	mailsetup.RegisterPublic(r, svc)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/bimi/"+name+".svg", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != logo {
		t.Fatalf("the logo is served: %d %q", rec.Code, rec.Body.String())
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src 'self'") {
		t.Errorf("the logo's own policy wins over the page's: %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("served as SVG, never sniffed: %v", rec.Header())
	}
}
