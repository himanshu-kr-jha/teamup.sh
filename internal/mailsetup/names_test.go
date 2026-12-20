package mailsetup

// MD-3 as pure functions.

import (
	"testing"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

func TestDomainNameIsCleaned(t *testing.T) {
	for raw, want := range map[string]string{
		"Example.COM.":           "example.com",
		"  example.com ":         "example.com",
		"Mail.Test.Cognecto.com": "mail.test.cognecto.com",
		"test.cognecto.com":      "test.cognecto.com",
		"xn--bcher-kva.example":  "xn--bcher-kva.example",
	} {
		got, err := CleanDomain(raw, "https://"+ownHost)
		if err != nil || got != want {
			t.Errorf("MD-3: %q is stored as %q, got %q (%v)", raw, want, got, err)
		}
	}
}

func TestDomainNameRefusals(t *testing.T) {
	for _, tc := range []struct{ why, raw string }{
		{"scheme", "https://example.com"},
		{"scheme without slashes", "http:example.com"},
		{"@", "a@b.com"},
		{"localhost", "localhost"},
		{"own host name", ownHost},
		{"own host name with a dot", "Teamup.Example.Test."},
		{"no dot", "example"},
		{"spaces", "exa mple.com"},
		{"empty", "   "},
		{"an address", "192.0.2.1"},
		{"underscore", "my_domain.com"},
		{"empty label", "example..com"},
	} {
		got, err := CleanDomain(tc.raw, "https://"+ownHost+"/")
		if err == nil {
			t.Errorf("MD-3: %s (%q) is refused, got %q", tc.why, tc.raw, got)
			continue
		}
		if apperrors.GetCode(err) != apperrors.CodeBadRequest {
			t.Errorf("MD-3: %s answers 400, got code %s", tc.why, apperrors.GetCode(err))
		}
		if msg := apperrors.GetMessage(err); len(msg) < 10 || msg[len(msg)-1] != '.' {
			t.Errorf("MD-3: %s is refused with a sentence: %q", tc.why, msg)
		}
	}
}
