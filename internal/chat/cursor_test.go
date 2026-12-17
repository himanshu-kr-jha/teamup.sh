package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// Backend hardening, December 2026, section 10 (ticket 57): a history cursor
// that cannot be read is refused with 400 naming the parameter, rather than
// quietly serving the newest page as if no cursor had been sent.
func TestListMessagesRefusesAMalformedCursor(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)
	msg, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "hello", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())

	validBefore := time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	validID := msg.ID.String()

	cases := []struct {
		name   string
		query  url.Values
		status int
		names  string
	}{
		{"a before that is not a time", url.Values{"before": {"yesterday"}}, http.StatusBadRequest, "before"},
		{"a beforeId that is not an id", url.Values{"before": {validBefore}, "beforeId": {"abc"}}, http.StatusBadRequest, "beforeId"},
		{"a beforeId without a before", url.Values{"beforeId": {validID}}, http.StatusBadRequest, "before"},
		{"both valid", url.Values{"before": {validBefore}, "beforeId": {uuid.NewString()}}, http.StatusOK, ""},
		{"neither", url.Values{}, http.StatusOK, ""},
		{"only a valid before", url.Values{"before": {validBefore}}, http.StatusOK, ""},
	}
	for _, unit := range []string{"", "day"} {
		for _, tc := range cases {
			name := tc.name
			if unit != "" {
				name += " (unit=day)"
			}
			t.Run(name, func(t *testing.T) {
				q := url.Values{}
				for k, v := range tc.query {
					q[k] = v
				}
				if unit != "" {
					q.Set("unit", unit)
					q.Set("tz", "Asia/Kolkata")
				}
				req := httptest.NewRequest(http.MethodGet, "/api/channels/"+ch.String()+"/messages?"+q.Encode(), nil)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				if w.Code != tc.status {
					t.Fatalf("want %d, got %d: %s", tc.status, w.Code, w.Body.String())
				}
				if tc.names != "" && !strings.Contains(w.Body.String(), tc.names) {
					t.Errorf("the error should name %s, got %s", tc.names, w.Body.String())
				}
			})
		}
	}
}
