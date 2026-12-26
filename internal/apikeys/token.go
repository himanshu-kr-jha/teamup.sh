package apikeys

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"github.com/teamup/teamup/internal/auth"
)

// A key is tuk_ and 32 random bytes in unpadded base64url, the shape of a feed
// token (internal/feeds/token.go), so both are recognised by the same rules.
const (
	secretBytes = 32
	// keyLength is the prefix and 32 bytes in unpadded base64url.
	keyLength  = len(auth.APIKeyPrefix) + 43
	hintLength = 4
)

// NewKey is a new key, shown once and kept only as its hash.
func NewKey() string {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		panic("apikeys: no randomness: " + err.Error())
	}
	return auth.APIKeyPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// LooksLikeKey says whether s has a key's shape, so a malformed one is answered
// without asking the database.
func LooksLikeKey(s string) bool {
	if len(s) != keyLength || !strings.HasPrefix(s, auth.APIKeyPrefix) {
		return false
	}
	for _, r := range s[len(auth.APIKeyPrefix):] {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

// Hash is what is kept of a key: its SHA-256. A key is 256 bits of CSPRNG
// output, so stretching it would buy nothing, and an unsalted hash can be
// found by index.
func Hash(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

// Hint is a key's last four characters, shown so a person can tell keys apart.
func Hint(key string) string {
	if len(key) < hintLength {
		return key
	}
	return key[len(key)-hintLength:]
}
