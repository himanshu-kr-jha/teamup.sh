package mailimport

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// The source "Google Workspace through the organization's connection"
// (slice 10d, the spec's "Sources"): a service account of the
// organization's own Google Cloud project, authorized by a super
// administrator for gmail.imap_admin with domain-wide delegation, mints a
// token for each old address, and the Gmail reader signs in with it over
// XOAUTH2. From there it is the Gmail source: All Mail once with its labels,
// the daily limit, Trash only when ticked.

const (
	// GoogleTokenAudience is Google's token endpoint, and the audience of
	// every assertion sent to it.
	GoogleTokenAudience = "https://oauth2.googleapis.com/token"
	// GoogleIMAPScope is the scope for IMAP over domain-wide delegation.
	GoogleIMAPScope = "https://www.googleapis.com/auth/gmail.imap_admin"
)

// SentenceGoogleKey refuses an upload that is not a service account's key.
const SentenceGoogleKey = "That is not a service account's JSON key; make a key for the service account in the Google Cloud console and upload the file it gives."

// SentenceGoogleConnectionRefused is a token Google would not give, or
// Gmail would not take, for an old address.
func SentenceGoogleConnectionRefused(address string) string {
	return "Google refused the organization's connection for " + address + "; check the delegation in the Google Admin console."
}

// googleKey is the part of a service account's JSON key TeamUp uses.
type googleKey struct {
	Type         string `json:"type"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	ClientID     string `json:"client_id"`
}

// parseGoogleKey reads the uploaded key file, as a JSON object or a string
// holding one, and checks that its private key can sign.
func parseGoogleKey(raw json.RawMessage) (*googleKey, error) {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		raw = json.RawMessage(str)
	}
	var k googleKey
	if err := json.Unmarshal(raw, &k); err != nil || k.Type != "service_account" || !strings.Contains(k.ClientEmail, "@") {
		return nil, bad(SentenceGoogleKey)
	}
	if _, err := k.signer(); err != nil {
		return nil, bad(SentenceGoogleKey)
	}
	return &k, nil
}

// signer is the key's RSA private key.
func (k *googleKey) signer() (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(k.PrivateKey))
	if block == nil {
		return nil, errors.New("mailimport: no PEM block in the key")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := key.(*rsa.PrivateKey); ok {
			return rk, nil
		}
		return nil, errors.New("mailimport: the key is not RSA")
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

// googleToken mints an access token for address: a JWT signed with the key,
// naming the address as sub and gmail.imap_admin as scope, exchanged at
// Google's token endpoint. It answers when the token expires.
func (s *Service) googleToken(ctx context.Context, k *googleKey, address string) (string, time.Time, error) {
	key, err := k.signer()
	if err != nil {
		return "", time.Time{}, &sourceError{state: StateNeedsYou, sentence: SentenceGoogleConnectionRefused(address)}
	}
	now := s.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": k.ClientEmail, "sub": address, "scope": GoogleIMAPScope, "aud": GoogleTokenAudience,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	if k.PrivateKeyID != "" {
		tok.Header["kid"] = k.PrivateKeyID
	}
	assertion, err := tok.SignedString(key)
	if err != nil {
		return "", time.Time{}, err
	}
	endpoint := GoogleTokenAudience
	if s.Endpoints.GoogleTokenURL != "" {
		endpoint = s.Endpoints.GoogleTokenURL
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	code, err := s.postForm(ctx, endpoint, url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}, &out)
	switch {
	case err != nil:
		return "", time.Time{}, &dialError{sentence: "Could not reach Google to sign in for " + address + ".", err: err}
	case code == http.StatusBadRequest, code == http.StatusUnauthorized, code == http.StatusForbidden:
		return "", time.Time{}, &sourceError{state: StateNeedsYou, sentence: SentenceGoogleConnectionRefused(address)}
	case code != http.StatusOK || out.AccessToken == "":
		return "", time.Time{}, &dialError{sentence: "Could not reach Google to sign in for " + address + ".",
			err: errors.New("Google's token endpoint answered " + http.StatusText(code))}
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	return out.AccessToken, now.Add(time.Duration(out.ExpiresIn) * time.Second), nil
}

// postForm posts a form and reads the JSON answer into out, whatever its
// status, which it answers.
func (s *Service) postForm(ctx context.Context, endpoint string, form url.Values, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	return resp.StatusCode, nil
}

// dialWorkspace mints a token for address and signs in to Gmail with it.
func (s *Service) dialWorkspace(ctx context.Context, k *googleKey, address string) (*gmConn, time.Time, error) {
	token, exp, err := s.googleToken(ctx, k, address)
	if err != nil {
		return nil, time.Time{}, err
	}
	c, err := s.dialGmailWith(ctx, "AUTHENTICATE XOAUTH2 "+xoauth2(address, token),
		&sourceError{state: StateNeedsYou, sentence: SentenceGoogleConnectionRefused(address)})
	return c, exp, err
}

// runWorkspace reads one old address's Gmail through the organization's
// connection.
func (s *Service) runWorkspace(ctx context.Context, r *run) error {
	sec, err := s.connectionFor(ctx, r)
	if err != nil {
		return err
	}
	if sec.Google == nil {
		return &sourceError{state: StateNeedsYou, sentence: SentenceConnectionRemoved}
	}
	return s.runGmailWith(ctx, r, func(ctx context.Context) (*gmConn, time.Time, error) {
		return s.dialWorkspace(ctx, sec.Google, r.address)
	})
}

// checkWorkspace signs in as address and counts its All Mail, for the
// start screen and the connection's Test.
func (s *Service) checkWorkspace(ctx context.Context, k *googleKey, address string, opts Options) (*ConnectionCheck, error) {
	c, _, err := s.dialWorkspace(ctx, k, address)
	if err != nil {
		return nil, err
	}
	defer c.close()
	list, err := c.list()
	if err != nil {
		return nil, &dialError{sentence: SentenceUnreachable(GmailHost, GmailPort), err: err}
	}
	src, err := c.plan(opts)
	if err != nil {
		return nil, err
	}
	count, size, err := c.estimate(src)
	if err != nil {
		return nil, &dialError{sentence: SentenceUnreachable(GmailHost, GmailPort), err: err}
	}
	check := &ConnectionCheck{OK: true, Count: count, Bytes: size, Folders: []CheckedFolder{}}
	for _, f := range list {
		if f.has(`\Noselect`) || f.has(`\NonExistent`) || f.has(`\Junk`) {
			continue
		}
		cf := CheckedFolder{Name: f.name}
		if f.has(`\All`) {
			cf.Count = count
		}
		check.Folders = append(check.Folders, cf)
	}
	return check, nil
}
