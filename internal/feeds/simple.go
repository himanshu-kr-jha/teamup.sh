package feeds

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// readSimple reads the simple JSON a script, a VM or curl sends:
//
//	{"event": "deploy.done", "project": "billing-api", "version": "1.4.2", ...}
//
// Only event is required. Unknown members are ignored.
func readSimple(header http.Header, body []byte, f *Feed) (Card, string, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return Card{}, "", invalid("the body is not JSON")
	}
	raw, ok := m["event"].(string)
	if !ok {
		return Card{}, "", errNoEvent
	}
	event := strings.ToLower(strings.TrimSpace(raw))
	if !validEventName(event) {
		return Card{}, "", invalid("event is 1 to 100 of a-z, 0-9, dot, dash and underscore")
	}
	card := Card{Source: "simple", Event: event}
	applyFields(&card, m)
	if card.Project == "" {
		card.Project = feedProject(f)
	}

	id := text(m, "deliveryId")
	for _, h := range []string{"Idempotency-Key", "X-Delivery-Id"} {
		if id == "" {
			id = strings.TrimSpace(header.Get(h))
		}
	}
	if id == "" {
		id = randomID()
	}
	Normalise(&card)
	return card, longID("sha256:", id), nil
}

// applyFields reads the simple JSON's members into a card. Generic
// CloudEvents data objects are read the same way; event is never read here.
func applyFields(c *Card, m map[string]any) {
	c.Project = text(m, "project")
	c.Status = text(m, "status")
	c.Title = text(m, "title")
	c.Text = text(m, "text")
	c.URL = text(m, "url")
	c.Version = text(m, "version")
	c.Previous = text(m, "previous")
	c.Environment = text(m, "environment")
	c.Server = text(m, "server")
	c.Commit = text(m, "commit")
	c.Branch = text(m, "branch")
	if d, ok := number(m["durationSeconds"]); ok && d >= 0 && d < math.MaxInt32 {
		n := int(d)
		c.DurationSeconds = &n
	}
	when := text(m, "occurredAt")
	if when == "" {
		when = text(m, "time")
	}
	c.OccurredAt = parseTime(when)
}

// text is a member as text: a string, or a number written out (a version of
// 2 is "2"). Anything else is nothing.
func text(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

// number is a member as a number, from a number or a string holding one.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

// parseTime reads an RFC 3339 time; anything else is zero, which Normalise
// makes the time it was received.
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func feedProject(f *Feed) string {
	if f == nil {
		return ""
	}
	return f.Project
}
