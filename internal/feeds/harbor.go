package feeds

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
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
		JobStatus   string           `json:"job_status"`
		TriggerType string           `json:"trigger_type"`
		Source      *harborRegistry  `json:"src_resource"`
		Destination *harborRegistry  `json:"dest_resource"`
		Succeeded   []harborArtifact `json:"successful_artifact"`
		Failed      []harborArtifact `json:"failed_artifact"`
	} `json:"replication"`
	Retention *struct {
		Total    *int `json:"total"`
		Retained *int `json:"retained"`
	} `json:"retention"`
	CustomAttributes map[string]any `json:"custom_attributes"`
}

type harborRegistry struct {
	RegistryName string `json:"registry_name"`
	Endpoint     string `json:"endpoint"`
	Namespace    string `json:"namespace"`
}

// where is a registry as people know it: its host and the namespace.
func (r *harborRegistry) where() string {
	if r == nil {
		return ""
	}
	host := r.RegistryName
	if u, err := url.Parse(r.Endpoint); err == nil && u.Host != "" {
		host = u.Host
	}
	if r.Namespace == "" {
		return host
	}
	if host == "" {
		return r.Namespace
	}
	return host + "/" + r.Namespace
}

type harborArtifact struct {
	NameTag string `json:"name_tag"`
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
		if rep := d.Replication; rep != nil {
			if strings.Contains(strings.ToLower(rep.JobStatus), "fail") {
				card.Event = "replication.failed"
			}
			ok, failed := len(rep.Succeeded), len(rep.Failed)
			card.Replication = &Replication{Trigger: rep.TriggerType, Source: rep.Source.where(),
				Destination: rep.Destination.where(), Succeeded: &ok, Failed: &failed}
			switch {
			case ok > 0 && failed > 0:
				card.Text = fmt.Sprintf("%d copied, %d failed", ok, failed)
			case ok > 0:
				card.Text = fmt.Sprintf("%d copied", ok)
			case failed > 0:
				card.Text = fmt.Sprintf("%d failed", failed)
			default:
				card.Text = rep.JobStatus
			}
			// The artifact, as "billing-api:1.4.2" or "billing-api [2 item(s) in total]".
			if all := append(append([]harborArtifact(nil), rep.Succeeded...), rep.Failed...); len(all) > 0 && d.Repository == nil {
				name, _, _ := strings.Cut(all[0].NameTag, " [")
				repo, tag, _ := strings.Cut(name, ":")
				if repo != "" {
					card.Image = &Image{Repository: repo, Tag: tag}
					card.Version = tag
				}
			}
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
	if card.Project == "" && card.Image != nil {
		card.Project = card.Image.Repository[strings.LastIndex(card.Image.Repository, "/")+1:]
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

// harborDefaultTypes are Harbor's default payload format's types, as the
// CloudEvents types they are.
var harborDefaultTypes = map[string]string{
	"PUSH_ARTIFACT":      "harbor.artifact.pushed",
	"PULL_ARTIFACT":      "harbor.artifact.pulled",
	"DELETE_ARTIFACT":    "harbor.artifact.deleted",
	"SCANNING_COMPLETED": "harbor.scan.completed",
	"SCANNING_FAILED":    "harbor.scan.failed",
	"SCANNING_STOPPED":   "harbor.scan.stopped",
	"REPLICATION":        "harbor.replication.status.changed",
	"QUOTA_EXCEED":       "harbor.quota.exceeded",
	"QUOTA_WARNING":      "harbor.quota.warned",
	"TAG_RETENTION":      "harbor.tag_retention.finished",
}

// readHarborDefault reads Harbor's default payload format, {"type":
// "PUSH_ARTIFACT", "occur_at": <unix seconds>, "operator": ..., "event_data":
// {...}}, as the CloudEvent it would have sent. It carries no id: a retry
// sends the same body, so the body is its delivery id.
func readHarborDefault(probe map[string]json.RawMessage, body []byte, f *Feed) (Card, string, error) {
	var typ, operator string
	var occurred int64
	_ = json.Unmarshal(probe["type"], &typ)
	_ = json.Unmarshal(probe["operator"], &operator)
	_ = json.Unmarshal(probe["occur_at"], &occurred)
	ceType := harborDefaultTypes[strings.ToUpper(strings.TrimSpace(typ))]
	if ceType == "" {
		ceType = "harbor." + strings.ToLower(strings.TrimSpace(typ))
	}
	ev := cloudEvent{Type: ceType, Operator: strings.TrimSpace(operator), Data: probe["event_data"]}
	if occurred > 0 {
		ev.Time = time.Unix(occurred, 0).UTC().Format(time.RFC3339)
	}
	card, _ := readHarbor(ev, f)
	if card.OccurredAt.IsZero() {
		card.OccurredAt = parseTime(ev.Time)
	}
	Normalise(&card)
	sum := sha256.Sum256(body)
	return card, "harbor:sha256:" + hex.EncodeToString(sum[:]), nil
}
