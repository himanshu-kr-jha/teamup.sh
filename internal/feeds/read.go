package feeds

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ErrBatch refuses a CloudEvents batch: one event per request, so each has
// its own answer and its own delivery id.
var ErrBatch = errors.New("send one event per request")

// maxDeliveryID is the longest delivery id kept as it is.
const maxDeliveryID = 200

func invalid(message string) error { return apperrors.New(apperrors.CodeValidation, message) }

var errNoEvent = invalid("say which event this is: a CloudEvents type, or an event field")

// Read makes one card and its delivery id from a request to a feed's hook.
//
// It tells the payload's kind from the request: a Ce-Specversion header is a
// binary-mode CloudEvent; a CloudEvents batch is refused; a structured-mode
// CloudEvent is its content type, or a JSON object with a specversion;
// anything else must be the simple JSON, an object with an event.
func Read(header http.Header, body []byte, f *Feed) (Card, string, error) {
	if header == nil {
		header = http.Header{}
	}
	if header.Get("X-Gitlab-Event") != "" {
		return readGitLab(header, body, f)
	}
	if header.Get("Ce-Specversion") != "" {
		ev := cloudEvent{
			ID:      header.Get("Ce-Id"),
			Source:  header.Get("Ce-Source"),
			Type:    header.Get("Ce-Type"),
			Subject: header.Get("Ce-Subject"),
			Time:    header.Get("Ce-Time"),
			Data:    body,
		}
		return readCloudEvent(ev, f)
	}
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if mediaType == "application/cloudevents-batch+json" {
		return Card{}, "", ErrBatch
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return Card{}, "", errNoEvent
	}
	if !json.Valid(trimmed) {
		return Card{}, "", invalid("the body is not JSON")
	}
	if trimmed[0] != '{' {
		return Card{}, "", errNoEvent
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return Card{}, "", invalid("the body is not JSON")
	}
	if _, structured := probe["specversion"]; structured || mediaType == "application/cloudevents+json" {
		ev, err := structuredEvent(probe)
		if err != nil {
			return Card{}, "", err
		}
		return readCloudEvent(ev, f)
	}
	if _, ok := probe["event"]; ok {
		return readSimple(header, trimmed, f)
	}
	if _, ok := probe["event_data"]; ok && probe["type"] != nil {
		return readHarborDefault(probe, trimmed, f)
	}
	return Card{}, "", errNoEvent
}

// longID keeps a delivery id that is too long as a hash of it, so two long
// ids that share a beginning are never taken for the same delivery.
func longID(prefix, id string) string {
	if len(id) <= maxDeliveryID {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return prefix + hex.EncodeToString(sum[:])
}

// randomID is the delivery id of a request that named none: each one posts.
func randomID() string { return uuid.NewString() }

// eventName is a name made safe to be one: lower case, and anything outside
// a-z, 0-9, dot, dash and underscore made a dash, at most 100 characters.
func eventName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
	return cut(s, maxEvent)
}

// validEventName says whether a simple JSON's event is a name already.
func validEventName(s string) bool {
	if s == "" || len(s) > maxEvent {
		return false
	}
	return eventName(s) == s
}
