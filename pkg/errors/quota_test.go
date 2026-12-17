package errors

// The quota refusal's code. Written before the build, from
// .scratch/drive/spec.md "The quota rule": "A refusal is HTTP 413 with
// code: QUOTA_EXCEEDED (a new code in pkg/errors)".

import (
	"net/http"
	"testing"
)

func TestQ8QuotaExceededIs413(t *testing.T) {
	if CodeQuotaExceeded != "QUOTA_EXCEEDED" {
		t.Fatalf("the code is QUOTA_EXCEEDED, got %q", CodeQuotaExceeded)
	}
	err := &AppError{Code: CodeQuotaExceeded, Message: "full", Details: map[string]any{"usedBytes": int64(1000), "quotaBytes": int64(1000)}}
	if got := HTTPStatus(err); got != http.StatusRequestEntityTooLarge {
		t.Errorf("Q-8: 413, got %d", got)
	}
	if got := PublicMessage(err, "fallback"); got != "full" {
		t.Errorf("Q-8: the words reach the person: %q", got)
	}
}
