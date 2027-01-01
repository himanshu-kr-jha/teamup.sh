package mailhost

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// Event is one thing the engine tells TeamUp about, posted by its webhook:
//
//	{"events": [{"id": "...", "createdAt": "...", "type": "delivery.delivered", "data": {...}}]}
//
// The body is signed: the X-Signature header is the base64 HMAC-SHA256 of
// the raw body under the webhook's key.
type Event struct {
	ID        string          `json:"id"`
	CreatedAt time.Time       `json:"createdAt"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
}

// EventData is the fields of an event's data TeamUp reads. A message-ingest
// event names the receiving account by the engine's internal number, and the
// addresses it was delivered to in To; a delivery event names the sender in
// From and the recipient in To (a string there, a list on ingest).
type EventData struct {
	AccountID *int64          `json:"accountId"`
	From      string          `json:"from"`
	To        json.RawMessage `json:"to"`
	MessageID string          `json:"messageId"`
	Size      int64           `json:"size"`
	Details   string          `json:"details"`
}

// Recipients is To, whether the engine wrote one address or a list.
func (d EventData) Recipients() []string {
	var one string
	if json.Unmarshal(d.To, &one) == nil && one != "" {
		return []string{one}
	}
	var many []string
	_ = json.Unmarshal(d.To, &many)
	return many
}

// Fields reads an event's data.
func (e Event) Fields() EventData {
	var d EventData
	_ = json.Unmarshal(e.Data, &d)
	return d
}

// SignatureHeader carries the signature of an event body.
const SignatureHeader = "X-Signature"

// Sign is the signature the engine puts on body with secret.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// Verify says whether signature is secret's signature of body.
func Verify(secret string, body []byte, signature string) bool {
	if secret == "" || signature == "" {
		return false
	}
	got, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// maxEventBody bounds one post; the engine batches, but never this much.
const maxEventBody = 4 << 20

// EventHandler receives the engine's signed posts and hands their events to
// handle. A body whose signature does not match is refused with 401 and
// never read further.
func EventHandler(secret string, handle func(context.Context, []Event)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxEventBody+1))
		if err != nil || len(body) > maxEventBody {
			http.Error(w, "the body could not be read", http.StatusBadRequest)
			return
		}
		if !Verify(secret, body, r.Header.Get(SignatureHeader)) {
			http.Error(w, "the signature does not match", http.StatusUnauthorized)
			return
		}
		var batch struct {
			Events []Event `json:"events"`
		}
		if err := json.Unmarshal(body, &batch); err != nil {
			http.Error(w, "the body is not a batch of events", http.StatusBadRequest)
			return
		}
		if handle != nil && len(batch.Events) > 0 {
			handle(r.Context(), batch.Events)
		}
		w.WriteHeader(http.StatusOK)
	})
}
