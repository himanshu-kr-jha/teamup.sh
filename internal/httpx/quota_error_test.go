package httpx

// The body of a quota refusal. Written before the build, from
// .scratch/drive/spec.md "The quota rule": 413 with code QUOTA_EXCEEDED, the
// person's usedBytes and quotaBytes, and words a person can read. The exact
// shape is in .scratch/drive/stage-1-test-contract.md.

import (
	"net/http"
	"testing"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

func TestQ8AQuotaRefusalCarriesItsCodeAndNumbers(t *testing.T) {
	words := "You have used all 1000 bytes of your storage, so new files cannot be uploaded. Delete files in Drive or empty its trash, or ask an administrator for more space."
	err := &apperrors.AppError{
		Code:    apperrors.CodeQuotaExceeded,
		Message: words,
		Details: map[string]any{"usedBytes": int64(1000), "quotaBytes": int64(1000), "scope": "person"},
	}
	status, body, raw := writeError(t, err, "fallback")
	if status != http.StatusRequestEntityTooLarge {
		t.Errorf("Q-8: 413, got %d", status)
	}
	if body.Error != words {
		t.Errorf("Q-8: the words: %q", body.Error)
	}
	if raw["code"] != "QUOTA_EXCEEDED" {
		t.Errorf("Q-8: code QUOTA_EXCEEDED: %v", raw)
	}
	if raw["usedBytes"] != float64(1000) || raw["quotaBytes"] != float64(1000) || raw["scope"] != "person" {
		t.Errorf("Q-8: usedBytes and quotaBytes 1,000, scope person: %v", raw)
	}
}

// No limit of their own (refused by the organization's total) is still a number for the organization.
func TestQ16AnOrganizationRefusalSaysSo(t *testing.T) {
	err := &apperrors.AppError{
		Code:    apperrors.CodeQuotaExceeded,
		Message: "Your organization has used all of its 9.8 KB of storage, so new files cannot be uploaded. Ask an administrator.",
		Details: map[string]any{"usedBytes": int64(10000), "quotaBytes": int64(10000), "scope": "organization"},
	}
	status, _, raw := writeError(t, err, "fallback")
	if status != http.StatusRequestEntityTooLarge || raw["scope"] != "organization" || raw["code"] != "QUOTA_EXCEEDED" {
		t.Errorf("Q-16: %d %v", status, raw)
	}
}

// Other errors keep the shape they had: no code, no details.
func TestOtherErrorsCarryNoCode(t *testing.T) {
	err := &apperrors.AppError{Code: apperrors.CodeNotFound, Message: "File removed by the sender", Details: map[string]any{"secret": "x"}}
	status, body, raw := writeError(t, err, "fallback")
	if status != http.StatusNotFound || body.Error != "File removed by the sender" {
		t.Errorf("404 with its words: %d %q", status, body.Error)
	}
	if _, ok := raw["code"]; ok {
		t.Errorf("no code on other errors: %v", raw)
	}
	if _, ok := raw["secret"]; ok {
		t.Errorf("details of other errors stay on the server: %v", raw)
	}
}
