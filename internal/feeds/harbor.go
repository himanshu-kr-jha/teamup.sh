package feeds

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Harbor's CloudEvents payload format is a structured-mode envelope, with
// operator beside data, of types harbor.artifact.pushed, harbor.scan.completed
// and so on.

type harborData struct {
	Resources []struct {
		Digest       string          `json:"digest"`
		Tag          string          `json:"tag"`
		ResourceURL  string          `json:"resource_url"`
		ScanOverview json.RawMessage `json:"scan_overview"`
	} `json:"resources"`
	Repository *struct {
		Name         string `json:"name"`
		Namespace    string `json:"namespace"`
		RepoFullName string `json:"repo_full_name"`
	} `json:"repository"`
	Replication *struct {
		JobStatus string `json:"job_status"`
	} `json:"replication"`
	Retention *struct {
		Total    *int `json:"total"`
		Retained *int `json:"retained"`
	} `json:"retention"`
	CustomAttributes map[string]any `json:"custom_attributes"`
}

type harborReport struct {
	ScanStatus string `json:"scan_status"`
	Severity   string `json:"severity"`
	Summary    *struct {
		Total   *int           `json:"total"`
		Fixable *int           `json:"fixable"`
		Summary map[string]int `json:"summary"`
	} `json:"summary"`
	Scanner *struct {
		Name string `json:"name"`
	} `json:"scanner"`
}

// harborEvents are the types with a meaning of their own.
var harborEvents = map[string]string{
	"harbor.artifact.pushed":        "image.pushed",
	"harbor.artifact.pulled":        "image.pulled",
	"harbor.artifact.deleted":       "image.deleted",
	"harbor.scan.completed":         "scan.done",
	"harbor.scan.failed":            "scan.failed",
	"harbor.scan.stopped":           "scan.stopped",
	"harbor.quota.exceeded":         "quota.exceeded",
	"harbor.quota.warned":           "quota.warning",
	"harbor.tag_retention.finished": "retention.done",
}

func readHarbor(ev cloudEvent, f *Feed) (Card, bool) {
	var d harborData
	_ = json.Unmarshal(ev.Data, &d)

	card := Card{Source: "harbor", OccurredAt: parseTime(ev.Time)}
	switch {
	case ev.Type == "harbor.replication.status.changed":
		card.Event = "replication.done"
		if d.Replication != nil {
			if strings.Contains(strings.ToLower(d.Replication.JobStatus), "fail") {
				card.Event = "replication.failed"
			}
			card.Text = d.Replication.JobStatus
		}
	case harborEvents[ev.Type] != "":
		card.Event = harborEvents[ev.Type]
	default:
		// Read as an unknown event: a plain card under its own name.
		card.Event = eventName(ev.Type)
	}

	if d.Repository != nil {
		card.Project = d.Repository.Name
	}
	if card.Project == "" {
		card.Project = feedProject(f)
	}
	if card.Project == "" && d.Repository != nil {
		card.Project = d.Repository.Namespace
	}

	if len(d.Resources) > 0 || d.Repository != nil {
		img := &Image{}
		if d.Repository != nil {
			img.Repository = d.Repository.RepoFullName
		}
		if len(d.Resources) > 0 {
			res := d.Resources[0]
			if !strings.HasPrefix(res.Tag, "sha256:") {
				img.Tag = res.Tag
			}
			img.Digest, img.URL = res.Digest, res.ResourceURL
			card.Scan = harborScan(res.ScanOverview)
		}
		card.Image = img
		card.Version = img.Tag
	}

	switch {
	case card.Event == "image.pushed" && ev.Operator != "":
		card.Text = "Pushed by " + ev.Operator
	case strings.HasPrefix(card.Event, "scan.") && card.Scan != nil && card.Scan.Total != nil:
		if *card.Scan.Total == 0 {
			card.Text = "No vulnerabilities"
		} else {
			fixable := 0
			if card.Scan.Fixable != nil {
				fixable = *card.Scan.Fixable
			}
			card.Text = fmt.Sprintf("%d vulnerabilities, %d fixable", *card.Scan.Total, fixable)
		}
	case strings.HasPrefix(card.Event, "quota."):
		if v, ok := d.CustomAttributes["Details"].(string); ok {
			card.Text = v
		}
	case card.Event == "retention.done" && d.Retention != nil && d.Retention.Total != nil && d.Retention.Retained != nil:
		card.Text = fmt.Sprintf("%d of %d kept", *d.Retention.Retained, *d.Retention.Total)
	}

	// A finished scan that found something serious is a warning in the
	// channel, never an alert: only a scan that failed to run notifies.
	if card.Event == "scan.done" && card.Scan != nil {
		switch strings.ToLower(card.Scan.Severity) {
		case "high", "critical":
			card.Status = StatusWarning
		}
	}
	return card, true
}

// harborScan reads the first report of a scan_overview, in the order Harbor
// wrote them: it keys reports by their media type.
func harborScan(overview json.RawMessage) *Scan {
	raw := firstValue(overview)
	if raw == nil {
		return nil
	}
	var r harborReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil
	}
	s := &Scan{Status: r.ScanStatus, Severity: r.Severity}
	if r.Summary != nil {
		s.Total, s.Fixable = r.Summary.Total, r.Summary.Fixable
		if len(r.Summary.Summary) > 0 {
			s.Counts = r.Summary.Summary
		}
	}
	if r.Scanner != nil {
		s.Scanner = r.Scanner.Name
	}
	return s
}

// firstValue is the first member's value of a JSON object, in document order.
func firstValue(obj json.RawMessage) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	if _, err := dec.Token(); err != nil { // the key
		return nil
	}
	var v json.RawMessage
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	return v
}
