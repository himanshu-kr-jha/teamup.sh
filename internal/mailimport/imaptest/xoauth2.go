package imaptest

import (
	"encoding/base64"
	"strings"
)

// XOAUTH2 for the organization's Google Workspace connection (slice 10d):
// the fake takes a token handed out for an address by googletest, answers a
// refused one with Gmail's base64 JSON challenge and then NO, and records
// the SASL string it was given.

// AcceptToken makes the fake take token for address over XOAUTH2.
func (g *Gmail) AcceptToken(address, token string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tokens == nil {
		g.tokens = map[string]string{}
	}
	g.tokens[token] = address
}

// Revoke ends token: a connection signed in with it is dropped at its next
// command, and it is refused from then on.
func (g *Gmail) Revoke(token string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.revoked == nil {
		g.revoked = map[string]bool{}
	}
	g.revoked[token] = true
}

// SASL is every XOAUTH2 string it was given, decoded, in order.
func (g *Gmail) SASL() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.sasl...)
}

func (g *Gmail) isRevoked(token string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revoked[token]
}

// xoauth2 checks one initial response: user=<address>^Aauth=Bearer <token>^A^A.
func (g *Gmail) xoauth2(b64 string) (string, bool) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		g.loginFails++
		return "", false
	}
	g.sasl = append(g.sasl, string(raw))
	s, ok := strings.CutSuffix(string(raw), "\x01\x01")
	if !ok {
		g.loginFails++
		return "", false
	}
	user, auth, ok := strings.Cut(s, "\x01")
	user, ok1 := strings.CutPrefix(user, "user=")
	token, ok2 := strings.CutPrefix(auth, "auth=Bearer ")
	if !ok || !ok1 || !ok2 || g.tokens[token] != user || g.revoked[token] {
		g.loginFails++
		return "", false
	}
	g.logins++
	return token, true
}
