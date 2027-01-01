// Package googletest is a fake of Google's OAuth token endpoint for the
// stage 10 tests (slice 10d): it checks a service account's JWT assertion
// against the test key, its iss, sub, scope and aud, and hands out a token
// that the fake Gmail (imaptest.Gmail) then takes for that address.
package googletest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

// ClientEmail is the test service account.
const ClientEmail = "teamup-import@old-org.iam.gserviceaccount.com"

// Scope is the only scope the fake hands a token out for.
const Scope = "https://www.googleapis.com/auth/gmail.imap_admin"

// Audience is the aud a Google assertion must carry.
const Audience = "https://oauth2.googleapis.com/token"

// Server is a running fake token endpoint.
type Server struct {
	// URL is where tokens are asked for.
	URL string
	// Client trusts its certificate.
	Client *http.Client

	key     *rsa.PrivateKey
	issue   func(address, token string)
	mu      sync.Mutex
	n       int
	refused map[string]bool
	claims  []jwt.MapClaims
}

// Start runs a fake until the test ends; issue is told each token it hands
// out, so the fake Gmail can take it.
func Start(t testing.TB, issue func(address, token string)) *Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{key: key, issue: issue, refused: map[string]bool{}}
	srv := httptest.NewTLSServer(http.HandlerFunc(s.token))
	t.Cleanup(srv.Close)
	s.URL, s.Client = srv.URL+"/token", srv.Client()
	return s
}

// KeyJSON is the service account's JSON key file, as the Google Cloud
// console gives it.
func (s *Server) KeyJSON() []byte {
	der, _ := x509.MarshalPKCS8PrivateKey(s.key)
	b, _ := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     "old-org",
		"private_key_id": "0123456789abcdef",
		"private_key":    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email":   ClientEmail,
		"client_id":      "112233445566778899",
		"token_uri":      "https://oauth2.googleapis.com/token",
	})
	return b
}

// Refuse makes it refuse tokens for address, as Google does when the
// delegation is not set up.
func (s *Server) Refuse(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refused[address] = true
}

// Claims is every assertion it took, in order.
func (s *Server) Claims() []jwt.MapClaims {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]jwt.MapClaims(nil), s.claims...)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, e, desc string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": e, "error_description": desc})
	}
	if r.Method != http.MethodPost || r.ParseForm() != nil {
		fail(http.StatusBadRequest, "invalid_request", "POST a form")
		return
	}
	if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		fail(http.StatusBadRequest, "unsupported_grant_type", "Invalid grant_type")
		return
	}
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(r.PostForm.Get("assertion"), claims, func(tk *jwt.Token) (any, error) {
		if _, ok := tk.Method.(*jwt.SigningMethodRSA); !ok || tk.Method.Alg() != "RS256" {
			return nil, fmt.Errorf("want RS256, got %v", tk.Header["alg"])
		}
		return &s.key.PublicKey, nil
	}, jwt.WithoutClaimsValidation())
	// The importer's clock is the test's, so the times are checked as a
	// span (an hour at most, as Google allows) rather than against now.
	if err == nil {
		iss, _ := claims.GetIssuer()
		aud, _ := claims.GetAudience()
		iat, _ := claims.GetIssuedAt()
		exp, _ := claims.GetExpirationTime()
		switch {
		case iss != ClientEmail:
			err = fmt.Errorf("iss is %q", iss)
		case len(aud) != 1 || aud[0] != Audience:
			err = fmt.Errorf("aud is %v", aud)
		case iat == nil || exp == nil || exp.Sub(iat.Time) <= 0 || exp.Sub(iat.Time).Hours() > 1:
			err = fmt.Errorf("iat and exp are not an hour or less apart")
		}
	}
	if err != nil {
		fail(http.StatusBadRequest, "invalid_grant", "Invalid JWT Signature: "+err.Error())
		return
	}
	sub, _ := claims["sub"].(string)
	scope, _ := claims["scope"].(string)
	s.mu.Lock()
	s.claims = append(s.claims, claims)
	refused := s.refused[sub]
	s.n++
	token := fmt.Sprintf("ya29.test-token-%d", s.n)
	s.mu.Unlock()
	if scope != Scope || sub == "" || refused {
		fail(http.StatusUnauthorized, "unauthorized_client", "Client is unauthorized to retrieve access tokens using this method, or client not authorized for any of the scopes requested.")
		return
	}
	if s.issue != nil {
		s.issue(sub, token)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": token, "expires_in": 3599, "token_type": "Bearer"})
}
