package feeds

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// cloudEvent is one CloudEvent's context attributes and its data, from
// either mode.
type cloudEvent struct {
	ID, Source, Type, Subject, Time string
	// Operator is Harbor's extension beside data: who did it.
	Operator string
	// Data is the event's data as sent: the body in binary mode, the data
	// member (or data_base64 decoded) in structured mode.
	Data []byte
}

// structuredEvent reads a structured-mode envelope.
func structuredEvent(env map[string]json.RawMessage) (cloudEvent, error) {
	str := func(k string) string {
		var s string
		if raw, ok := env[k]; ok {
			_ = json.Unmarshal(raw, &s)
		}
		return strings.TrimSpace(s)
	}
	ev := cloudEvent{
		ID: str("id"), Source: str("source"), Type: str("type"), Subject: str("subject"), Time: str("time"),
		Operator: str("operator"),
	}
	if raw, ok := env["data"]; ok {
		ev.Data = raw
	} else if b64 := str("data_base64"); b64 != "" {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return ev, invalid("data_base64 is not base64")
		}
		ev.Data = data
	}
	return ev, nil
}

// readCloudEvent makes a card from a CloudEvent, through the first reader
// that claims its type.
func readCloudEvent(ev cloudEvent, f *Feed) (Card, string, error) {
	if strings.TrimSpace(ev.Type) == "" {
		return Card{}, "", invalid("a CloudEvent needs a type")
	}
	if strings.TrimSpace(ev.ID) == "" || strings.TrimSpace(ev.Source) == "" {
		return Card{}, "", invalid("a CloudEvent needs an id and a source")
	}
	// The source and id together are what CloudEvents says identify one
	// event, so a sender's retry is the same delivery.
	delivery := longID("ce:", "ce:"+ev.Source+"#"+ev.ID)

	var card Card
	claimed := false
	switch {
	case strings.HasPrefix(ev.Type, "dev.tekton.event."):
		card, claimed = readTekton(ev, f)
	case strings.HasPrefix(ev.Type, "harbor."):
		card, claimed = readHarbor(ev, f)
	}
	if !claimed {
		card = readGenericCloudEvent(ev, f)
	}
	if card.OccurredAt.IsZero() {
		card.OccurredAt = parseTime(ev.Time)
	}
	Normalise(&card)
	return card, delivery, nil
}

// readGenericCloudEvent reads any CloudEvent: its type is the event, and a
// data object is read as the simple JSON is.
func readGenericCloudEvent(ev cloudEvent, f *Feed) Card {
	card := Card{Source: "cloudevents"}
	if m, ok := dataObject(ev.Data); ok {
		applyFields(&card, m)
	}
	card.Event = eventName(ev.Type)
	if card.Title == "" {
		card.Title = ev.Subject
	}
	if card.Title == "" {
		card.Title = ev.Type
	}
	if card.Project == "" {
		card.Project = feedProject(f)
	}
	// The event's own time, not one inside its data.
	card.OccurredAt = parseTime(ev.Time)
	return card
}

// dataObject is data as a JSON object, when it is one.
func dataObject(data []byte) (map[string]any, bool) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, false
	}
	return m, true
}
