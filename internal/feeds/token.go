package feeds

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
)

// Secret prefixes: a feed's token in its URL, the value of a header it
// requires, and the key it checks signatures with.
const (
	tokenPrefix      = "tuf_"
	headerPrefix     = "tuh_"
	signingKeyPrefix = "tus_"
	secretBytes      = 32
	// secretLength is a prefix and 32 bytes in unpadded base64url.
	secretLength = 4 + 43
)

func newSecret(prefix string) string {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		panic("feeds: no randomness: " + err.Error())
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// NewToken is a feed's new token, shown once and kept only as its hash.
func NewToken() string { return newSecret(tokenPrefix) }

// NewHeaderValue is a new value for the header a feed requires.
func NewHeaderValue() string { return newSecret(headerPrefix) }

// NewSigningKey is a new key for checking a feed's signatures.
func NewSigningKey() string { return newSecret(signingKeyPrefix) }

// LooksLikeToken says whether s has a token's shape, so a hook can answer a
// malformed one without asking the database.
func LooksLikeToken(s string) bool {
	if len(s) != secretLength || !strings.HasPrefix(s, tokenPrefix) {
		return false
	}
	for _, r := range s[len(tokenPrefix):] {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

// HashToken is what is kept of a token or a header value: its SHA-256.
func HashToken(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

// TokenHint is a token's last four characters, shown so a person can tell
// which token a tool has.
func TokenHint(s string) string {
	if len(s) < 4 {
		return s
	}
	return s[len(s)-4:]
}

// CheckHeader says whether the request's header carries the value whose hash
// is kept. The hashes are compared in constant time.
func CheckHeader(h http.Header, name string, hash []byte) bool {
	value := h.Get(name)
	if value == "" || len(hash) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(HashToken(value), hash) == 1
}

// signatureHeaders are where a signature may come: ours, then GitHub's name
// for the same thing, which many tools already send.
var signatureHeaders = []string{"X-TeamUp-Signature", "X-Hub-Signature-256"}

// CheckSignature says whether the request carries "sha256=<hex>" of the
// body's HMAC-SHA256 under key, in either header.
func CheckSignature(h http.Header, body []byte, key string) bool {
	if key == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, name := range signatureHeaders {
		value, ok := strings.CutPrefix(strings.TrimSpace(h.Get(name)), "sha256=")
		if !ok {
			continue
		}
		got, err := hex.DecodeString(value)
		if err != nil {
			continue
		}
		if hmac.Equal(got, want) {
			return true
		}
	}
	return false
}
