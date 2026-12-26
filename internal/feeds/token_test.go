package feeds

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"testing"
)

func TestATokenHasItsShapeAndIsKeptOnlyAsAHash(t *testing.T) {
	tok := NewToken()
	if len(tok) != 47 || !strings.HasPrefix(tok, "tuf_") || !LooksLikeToken(tok) {
		t.Fatalf("token %q: want tuf_ and 43 characters of base64url", tok)
	}
	if NewToken() == tok {
		t.Error("two tokens are never the same")
	}
	for _, bad := range []string{"", "tuf_", "tuf_short", "tuh_" + tok[4:], tok + "x", tok[:46] + "*", strings.Replace(tok, "tuf_", "TUF_", 1)} {
		if LooksLikeToken(bad) {
			t.Errorf("%q is not a token", bad)
		}
	}
	sum := sha256.Sum256([]byte(tok))
	if !bytes.Equal(HashToken(tok), sum[:]) {
		t.Error("the hash is sha256 of the token")
	}
	if TokenHint(tok) != tok[43:] {
		t.Errorf("hint: %q", TokenHint(tok))
	}
	if h := NewHeaderValue(); !strings.HasPrefix(h, "tuh_") || len(h) != 47 {
		t.Errorf("header value: %q", h)
	}
	if k := NewSigningKey(); !strings.HasPrefix(k, "tus_") || len(k) != 47 {
		t.Errorf("signing key: %q", k)
	}
}

func TestTheRequiredHeaderIsChecked(t *testing.T) {
	value := NewHeaderValue()
	hash := HashToken(value)
	if !CheckHeader(http.Header{"Authorization": {value}}, "Authorization", hash) {
		t.Error("the right value passes")
	}
	if !CheckHeader(http.Header{"X-Harbor-Auth": {value}}, "x-harbor-auth", hash) {
		t.Error("header names are not case sensitive")
	}
	for name, h := range map[string]http.Header{
		"missing":        {},
		"wrong":          {"Authorization": {value + "x"}},
		"empty":          {"Authorization": {""}},
		"another header": {"X-Other": {value}},
	} {
		if CheckHeader(h, "Authorization", hash) {
			t.Errorf("%s passes", name)
		}
	}
}

func TestTheSignatureIsCheckedUnderEitherName(t *testing.T) {
	key := NewSigningKey()
	body := []byte(`{"event":"deploy.done"}`)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	for _, name := range []string{"X-TeamUp-Signature", "X-Hub-Signature-256"} {
		h := http.Header{}
		h.Set(name, sig)
		if !CheckSignature(h, body, key) {
			t.Errorf("%s: the right signature passes", name)
		}
	}
	for name, h := range map[string]http.Header{
		"missing":        {},
		"other body":     {"X-Teamup-Signature": {sig}},
		"no prefix":      {"X-Teamup-Signature": {strings.TrimPrefix(sig, "sha256=")}},
		"not hex":        {"X-Teamup-Signature": {"sha256=zz"}},
		"another key":    {"X-Teamup-Signature": {"sha256=" + strings.Repeat("0", 64)}},
		"sha1 signature": {"X-Hub-Signature": {sig}},
	} {
		b := body
		if name == "other body" {
			b = append([]byte(nil), append(body, ' ')...)
		}
		if CheckSignature(h, b, key) {
			t.Errorf("%s passes", name)
		}
	}
}

// Secrets are compared in constant time, so how long a refusal takes says
// nothing about how much of a guess was right.
func TestSecretsAreComparedInConstantTime(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "token.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				calls[pkg.Name+"."+sel.Sel.Name] = true
			}
		}
		return true
	})
	if !calls["subtle.ConstantTimeCompare"] || !calls["hmac.Equal"] {
		t.Errorf("token.go compares with subtle.ConstantTimeCompare and hmac.Equal: %v", calls)
	}
	for _, unsafe := range []string{"bytes.Equal", "bytes.Compare", "strings.EqualFold"} {
		if calls[unsafe] {
			t.Errorf("token.go compares a secret with %s", unsafe)
		}
	}
}
