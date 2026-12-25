package feeds

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Card is one event as cards render it, stored in feed_events.card and
// messages.card. Readers fill what their payload says; Normalise then fills
// the rest and holds every reader's output to the same rules.
type Card struct {
	V               int       `json:"v"`
	Kind            string    `json:"kind"`
	Source          string    `json:"source"`
	Event           string    `json:"event"`
	Status          string    `json:"status"`
	Alert           bool      `json:"alert"`
	Title           string    `json:"title"`
	Text            string    `json:"text,omitempty"`
	URL             string    `json:"url,omitempty"`
	Project         string    `json:"project,omitempty"`
	Version         string    `json:"version,omitempty"`
	Previous        string    `json:"previous,omitempty"`
	Environment     string    `json:"environment,omitempty"`
	Server          string    `json:"server,omitempty"`
	Commit          string    `json:"commit,omitempty"`
	Branch          string    `json:"branch,omitempty"`
	DurationSeconds *int      `json:"durationSeconds,omitempty"`
	Pipeline        *Pipeline `json:"pipeline,omitempty"`
	Image           *Image    `json:"image,omitempty"`
	Scan            *Scan     `json:"scan,omitempty"`
	// Code is the pull request or push a code host's event is about (stage 2).
	Code *Code `json:"code,omitempty"`
	// Replication is a Harbor replication's result (stage 2).
	Replication *Replication `json:"replication,omitempty"`
	OccurredAt  time.Time    `json:"occurredAt"`
	// ChangeKey is "pull:<provider>/<repository>#<number>" for a pull
	// request's events, else "commit:<sha>" when there is a commit, else
	// "version:<project>@<version>" when both, else "". Stage 3 joins
	// threads on it.
	ChangeKey string `json:"changeKey"`
	// Change is the badge of a thread's first message: where the change its
	// thread follows has got to (stage 3). Only that message's card has one.
	Change *Change `json:"change,omitempty"`
}

// Pipeline is a build's pipeline, run, failing task and step.
type Pipeline struct {
	Name string `json:"name,omitempty"`
	Run  string `json:"run,omitempty"`
	Task string `json:"task,omitempty"`
	Step string `json:"step,omitempty"`
}

// Image is a container image in a registry.
type Image struct {
	Repository string `json:"repository,omitempty"`
	Tag        string `json:"tag,omitempty"`
	Digest     string `json:"digest,omitempty"`
	// URL is the registry's address for the image, as it sends it: usually a
	// pull reference with no scheme, so it is text, not a link.
	URL string `json:"url,omitempty"`
}

// Scan is a vulnerability scan's result.
type Scan struct {
	Status   string         `json:"status,omitempty"`
	Severity string         `json:"severity,omitempty"`
	Total    *int           `json:"total,omitempty"`
	Fixable  *int           `json:"fixable,omitempty"`
	Counts   map[string]int `json:"counts,omitempty"`
	Scanner  string         `json:"scanner,omitempty"`
}

// Code is the pull request, or the push, an event from a code host is about.
type Code struct {
	Provider   string `json:"provider,omitempty"`   // github, bitbucket, gitlab
	Repository string `json:"repository,omitempty"` // owner/name
	Number     int    `json:"number,omitempty"`     // the pull request; 0 for a push
	Author     string `json:"author,omitempty"`     // who opened it, or who pushed
	Actor      string `json:"actor,omitempty"`      // who did this: approved, merged, was asked to review
	Head       string `json:"head,omitempty"`       // source branch
	Base       string `json:"base,omitempty"`       // target branch
	State      string `json:"state,omitempty"`      // open, draft, merged, closed
	Checks     string `json:"checks,omitempty"`     // passing, failing, pending
	// Reviews is who was asked to review and what they said.
	Reviews     []Review `json:"reviews,omitempty"`
	MergeCommit string   `json:"mergeCommit,omitempty"`
	// Commits is how many a push brought.
	Commits *int `json:"commits,omitempty"`
}

// Review is one reviewer of a pull request.
type Review struct {
	Name  string `json:"name"`
	State string `json:"state"` // requested, approved, changes_requested, commented
}

// Replication is a registry replication's result.
type Replication struct {
	Trigger     string `json:"trigger,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
	Succeeded   *int   `json:"succeeded,omitempty"`
	Failed      *int   `json:"failed,omitempty"`
}

// Card kinds.
const (
	KindBuild  = "build"
	KindImage  = "image"
	KindDeploy = "deploy"
	KindPull   = "pull"
	KindPush   = "push"
	KindPlain  = "plain"
)

// Statuses.
const (
	StatusPending   = "pending"
	StatusRunning   = "running"
	StatusSuccess   = "success"
	StatusFailure   = "failure"
	StatusCancelled = "cancelled"
	StatusWarning   = "warning"
	StatusInfo      = "info"
)

// EventOther, in a feed's events, chooses every event the catalogue does not
// name. EventTest is the test button's event, always posted.
const (
	EventOther = "other"
	EventTest  = "test"
	EventAll   = "*"
)

// CatalogueEvent is one event the catalogue knows.
type CatalogueEvent struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Default bool   `json:"default"`
	// Status is what it is when the payload says nothing.
	Status string `json:"-"`
}

// CatalogueGroup is how the catalogue is shown: events under a heading.
type CatalogueGroup struct {
	Name   string           `json:"name"`
	Events []CatalogueEvent `json:"events"`
	// Sources are the feeds' sources the group is offered for.
	Sources []string `json:"sources"`
}

// Sources a feed reads.
const (
	SourceWebhook   = "webhook"
	SourceGitLab    = "gitlab"
	SourceGitHub    = "github"
	SourceBitbucket = "bitbucket"
)

var (
	everySource = []string{SourceWebhook, SourceGitLab, SourceGitHub, SourceBitbucket}
	hookOnly    = []string{SourceWebhook}
	codeSources = []string{SourceGitLab, SourceGitHub, SourceBitbucket}
)

// catalogue is every event with a meaning of its own, defined once.
var catalogue = []CatalogueGroup{
	{Name: "Builds", Events: []CatalogueEvent{
		{"build.queued", "Build queued", false, StatusPending},
		{"build.started", "Build started", true, StatusRunning},
		{"build.running", "Build running", false, StatusRunning},
		{"build.done", "Build passed", true, StatusSuccess},
		{"build.failed", "Build failed", true, StatusFailure},
		{"build.cancelled", "Build cancelled", true, StatusCancelled},
	}, Sources: everySource},
	{Name: "Tasks", Events: []CatalogueEvent{
		{"task.queued", "Task queued", false, StatusPending},
		{"task.started", "Task started", false, StatusRunning},
		{"task.running", "Task running", false, StatusRunning},
		{"task.done", "Task passed", false, StatusSuccess},
		{"task.failed", "Task failed", true, StatusFailure},
		{"task.cancelled", "Task cancelled", false, StatusCancelled},
	}, Sources: hookOnly},
	{Name: "Images", Events: []CatalogueEvent{
		{"image.pushed", "Image pushed", true, StatusSuccess},
		{"image.pulled", "Image pulled", false, StatusInfo},
		{"image.deleted", "Image deleted", true, StatusInfo},
		{"scan.done", "Scan finished", true, StatusSuccess},
		{"scan.failed", "Scan failed", true, StatusFailure},
		{"scan.stopped", "Scan stopped", false, StatusCancelled},
		{"replication.done", "Replicated", false, StatusSuccess},
		{"replication.failed", "Replication failed", true, StatusFailure},
		{"quota.warning", "Storage quota nearly full", true, StatusWarning},
		{"quota.exceeded", "Storage quota full", true, StatusWarning},
		{"retention.done", "Old tags cleaned up", false, StatusInfo},
	}, Sources: hookOnly},
	{Name: "Deploys", Events: []CatalogueEvent{
		{"deploy.booked", "Deploy booked", true, StatusPending},
		{"deploy.started", "Deploy started", true, StatusRunning},
		{"deploy.done", "Deployed", true, StatusSuccess},
		{"deploy.failed", "Deploy failed", true, StatusFailure},
		{"rollback.done", "Rolled back", true, StatusSuccess},
		{"rollback.failed", "Rollback failed", true, StatusFailure},
	}, Sources: hookOnly},
	{Name: "Code", Events: []CatalogueEvent{
		{"pull.opened", "Pull request opened", true, StatusRunning},
		{"pull.ready", "Ready for review", true, StatusRunning},
		{"pull.reopened", "Pull request reopened", true, StatusRunning},
		{"pull.review_requested", "Review asked for", true, StatusPending},
		{"pull.approved", "Approved", true, StatusSuccess},
		{"pull.changes_requested", "Changes asked for", true, StatusWarning},
		{"pull.reviewed", "Reviewed", false, StatusInfo},
		{"pull.updated", "New commits", false, StatusInfo},
		{"pull.merged", "Merged", true, StatusSuccess},
		{"pull.closed", "Closed without merging", true, StatusCancelled},
		{"push.done", "Pushed to the default branch", true, StatusInfo},
	}, Sources: codeSources},
	{Name: "Other", Events: []CatalogueEvent{
		{EventOther, "Any other event", true, ""},
	}, Sources: hookOnly},
}

// CatalogueGroups is the catalogue as GET /api/feed-catalogue serves it.
func CatalogueGroups() []CatalogueGroup { return catalogue }

// catalogueEvent finds an event the catalogue names. "other" is a choice, not
// an event, so it is not found.
func catalogueEvent(name string) (CatalogueEvent, bool) {
	if name == EventOther {
		return CatalogueEvent{}, false
	}
	for _, g := range catalogue {
		for _, e := range g.Events {
			if e.Name == name {
				return e, true
			}
		}
	}
	return CatalogueEvent{}, false
}

// isChoosable says whether a name may be in a feed's events.
func isChoosable(name string) bool {
	if name == EventOther {
		return true
	}
	_, ok := catalogueEvent(name)
	return ok
}

// DefaultEvents is what a new webhook feed chooses when it is told nothing.
func DefaultEvents() []string { return DefaultEventsFor(SourceWebhook) }

// DefaultEventsFor is what a new feed of a source chooses when it is told
// nothing: the defaults of the groups offered for that source.
func DefaultEventsFor(source string) []string {
	var out []string
	for _, g := range catalogue {
		if !slices.Contains(g.Sources, source) {
			continue
		}
		for _, e := range g.Events {
			if e.Default {
				out = append(out, e.Name)
			}
		}
	}
	return out
}

// Chooses says whether a feed with these events posts this event.
func Chooses(events []string, event string) bool {
	if event == EventTest {
		return true
	}
	_, known := catalogueEvent(event)
	for _, e := range events {
		if e == EventAll || e == event || (e == EventOther && !known) {
			return true
		}
	}
	return false
}

// statusSynonyms is how payloads spell the statuses.
var statusSynonyms = map[string]string{
	"succeeded": StatusSuccess, "successful": StatusSuccess, "ok": StatusSuccess, "passed": StatusSuccess, "pass": StatusSuccess,
	"failed": StatusFailure, "fail": StatusFailure, "error": StatusFailure, "errored": StatusFailure,
	"canceled": StatusCancelled, "aborted": StatusCancelled, "stopped": StatusCancelled,
	"in_progress": StatusRunning, "in-progress": StatusRunning, "started": StatusRunning,
	"queued": StatusPending, "waiting": StatusPending, "booked": StatusPending,
}

var statuses = map[string]bool{
	StatusPending: true, StatusRunning: true, StatusSuccess: true, StatusFailure: true,
	StatusCancelled: true, StatusWarning: true, StatusInfo: true,
}

// readStatus is a payload's status as one of ours, or "" when it is none.
func readStatus(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if statuses[s] {
		return s
	}
	return statusSynonyms[s]
}

// defaultStatus is an event's status when the payload gives none.
func defaultStatus(event string) string {
	if e, ok := catalogueEvent(event); ok {
		return e.Status
	}
	last := event[strings.LastIndex(event, ".")+1:]
	switch last {
	case "failed", "failure", "error":
		return StatusFailure
	case "done", "succeeded", "success":
		return StatusSuccess
	case "started":
		return StatusRunning
	}
	return StatusInfo
}

// kindOf is the card an event is drawn as.
func kindOf(event string) string {
	family, _, ok := strings.Cut(event, ".")
	if !ok {
		return KindPlain
	}
	switch family {
	case "build", "task":
		return KindBuild
	case "image", "scan", "replication", "quota", "retention":
		return KindImage
	case "deploy", "rollback":
		return KindDeploy
	case "pull":
		return KindPull
	case "push":
		return KindPush
	}
	return KindPlain
}

// Field lengths, in characters.
const (
	maxEvent     = 100
	maxTitle     = 200
	maxText      = 2000
	maxURL       = 2000
	maxShort     = 120
	maxCommit    = 64
	maxBranch    = 200
	maxPipeline  = 200
	maxImage     = 300
	maxContent   = 4000
	maxScanField = 120
	maxReviews   = 20
)

// Normalise fills a card's kind, status, alert, title and change key, cuts
// every field to its length, drops what is not plain text and links that are
// not http or https, so every reader's output obeys the same rules.
func Normalise(c *Card) {
	c.V = 1
	c.Event = cut(clean(strings.ToLower(c.Event)), maxEvent)
	c.Source = cut(clean(c.Source), maxShort)
	c.Title = cut(clean(c.Title), maxTitle)
	c.Text = cut(clean(c.Text), maxText)
	c.URL = cut(link(c.URL), maxURL)
	c.Project = cut(clean(c.Project), maxShort)
	c.Version = cut(clean(c.Version), maxShort)
	c.Previous = cut(clean(c.Previous), maxShort)
	c.Environment = cut(clean(c.Environment), maxShort)
	c.Server = cut(clean(c.Server), maxShort)
	c.Commit = cut(clean(c.Commit), maxCommit)
	c.Branch = cut(clean(c.Branch), maxBranch)
	if c.DurationSeconds != nil && *c.DurationSeconds < 0 {
		c.DurationSeconds = nil
	}
	if p := c.Pipeline; p != nil {
		p.Name, p.Run = cut(clean(p.Name), maxPipeline), cut(clean(p.Run), maxPipeline)
		p.Task, p.Step = cut(clean(p.Task), maxPipeline), cut(clean(p.Step), maxPipeline)
		if *p == (Pipeline{}) {
			c.Pipeline = nil
		}
	}
	if i := c.Image; i != nil {
		i.Repository, i.Tag = cut(clean(i.Repository), maxImage), cut(clean(i.Tag), maxImage)
		i.Digest, i.URL = cut(clean(i.Digest), maxImage), cut(address(i.URL), maxImage)
		if *i == (Image{}) {
			c.Image = nil
		}
	}
	if sc := c.Scan; sc != nil {
		sc.Status, sc.Severity = cut(clean(sc.Status), maxScanField), cut(clean(sc.Severity), maxScanField)
		sc.Scanner = cut(clean(sc.Scanner), maxScanField)
		if len(sc.Counts) > 0 {
			counts := make(map[string]int, len(sc.Counts))
			for k, v := range sc.Counts {
				if k = cut(clean(k), maxScanField); k != "" && v >= 0 {
					counts[k] = v
				}
			}
			sc.Counts = counts
		}
	}
	c.Code = normaliseCode(c.Code)
	c.Replication = normaliseReplication(c.Replication)
	if c.OccurredAt.IsZero() {
		c.OccurredAt = time.Now()
	}
	c.OccurredAt = c.OccurredAt.UTC()

	c.Kind = kindOf(c.Event)
	if s := readStatus(c.Status); s != "" {
		c.Status = s
	} else {
		c.Status = defaultStatus(c.Event)
	}
	c.Alert = c.Status == StatusFailure || strings.HasPrefix(c.Event, "rollback.")
	if c.Title == "" {
		c.Title = cut(defaultTitle(c), maxTitle)
	}
	switch {
	case c.Code != nil && c.Code.Number > 0 && c.Code.Repository != "":
		c.ChangeKey = "pull:" + c.Code.Provider + "/" + strings.ToLower(c.Code.Repository) + "#" + strconv.Itoa(c.Code.Number)
	case c.Commit != "":
		c.ChangeKey = "commit:" + c.Commit
	case c.Project != "" && c.Version != "":
		c.ChangeKey = "version:" + c.Project + "@" + c.Version
	default:
		c.ChangeKey = ""
	}
}

// defaultTitle is a card's headline when its payload gives none.
func defaultTitle(c *Card) string {
	e, known := catalogueEvent(c.Event)
	if !known {
		return c.Event
	}
	switch {
	case strings.HasPrefix(c.Event, "build.") || strings.HasPrefix(c.Event, "task."):
		// "build-and-push passed": the name, then the catalogue's verb.
		name := ""
		if c.Pipeline != nil {
			name = c.Pipeline.Name
			if strings.HasPrefix(c.Event, "task.") {
				name = c.Pipeline.Task
			}
		}
		if name == "" {
			return e.Title
		}
		return name + e.Title[strings.Index(e.Title, " "):]
	case strings.HasPrefix(c.Event, "rollback."):
		t := e.Title
		if c.Version != "" {
			t += " to " + c.Version
		}
		if c.Environment != "" {
			t += " in " + c.Environment
		}
		return t
	case strings.HasPrefix(c.Event, "deploy."):
		t := e.Title
		if c.Version != "" {
			t += " " + c.Version
		}
		if c.Environment != "" {
			t += " to " + c.Environment
		}
		return t
	case c.Event == "push.done" && c.Branch != "" && c.Code != nil && c.Code.Commits != nil:
		n := *c.Code.Commits
		return fmt.Sprintf("Pushed %d %s to %s", n, map[bool]string{true: "commit", false: "commits"}[n == 1], c.Branch)
	case strings.HasPrefix(c.Event, "image.") && c.Image != nil && c.Image.Repository != "":
		switch {
		case c.Image.Tag != "":
			return e.Title + " " + c.Image.Repository + ":" + c.Image.Tag
		case c.Image.Digest != "":
			return e.Title + " " + c.Image.Repository + "@" + shortDigest(c.Image.Digest)
		}
		return e.Title + " " + c.Image.Repository
	}
	return e.Title
}

// shortDigest is "sha256:" and the first twelve of its hex, as registries show it.
func shortDigest(d string) string {
	algo, hex, ok := strings.Cut(d, ":")
	if !ok {
		return cut(d, 12)
	}
	return algo + ":" + cut(hex, 12)
}

// Summary is a card in one line: the message's first line and an alert's title.
func Summary(c Card) string {
	if c.Project != "" {
		return c.Project + ": " + c.Title
	}
	return c.Title
}

// Content is a bot message's text: the summary, then the card's text.
func Content(c Card) string {
	s := Summary(c)
	if c.Text != "" {
		s += "\n" + c.Text
	}
	return cut(s, maxContent)
}

// clean is a payload's text made plain: control characters other than a
// newline taken out, outer space trimmed, and text that is not UTF-8 mended.
func clean(s string) string {
	if s == "" {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	s = strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// cut keeps at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}

// link is s when it is an absolute http or https URL, and "" otherwise.
func link(s string) string {
	s = clean(s)
	if s == "" || strings.ContainsAny(s, " \n") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return s
}

// address is a registry's address for an image: text, but never a link to
// anything other than http or https.
func address(s string) string {
	s = clean(s)
	if s == "" || strings.ContainsAny(s, " \n") {
		return ""
	}
	if i := strings.Index(s, ":"); i > 0 {
		scheme := strings.ToLower(s[:i])
		looksLikeScheme := !strings.ContainsAny(scheme, "./@")
		if looksLikeScheme && scheme != "http" && scheme != "https" && !isPort(s[i+1:]) {
			return ""
		}
	}
	return s
}

// isPort says whether what follows a host's colon starts with a port number,
// as in "registry:5000/library/app", which is not a scheme.
func isPort(rest string) bool {
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	return n > 0 && (n == len(rest) || rest[n] == '/')
}

// normaliseCode cleans a code host's block, and drops it when nothing is left.
func normaliseCode(code *Code) *Code {
	if code == nil {
		return nil
	}
	c := *code
	c.Provider, c.Repository = cut(clean(strings.ToLower(c.Provider)), maxShort), cut(clean(c.Repository), maxImage)
	c.Author, c.Actor = cut(clean(c.Author), maxShort), cut(clean(c.Actor), maxShort)
	c.Head, c.Base = cut(clean(c.Head), maxBranch), cut(clean(c.Base), maxBranch)
	c.State, c.Checks = cut(clean(c.State), maxShort), cut(clean(c.Checks), maxShort)
	c.MergeCommit = cut(clean(c.MergeCommit), maxCommit)
	if c.Number < 0 {
		c.Number = 0
	}
	if c.Commits != nil && *c.Commits < 0 {
		c.Commits = nil
	}
	var reviews []Review
	for _, r := range c.Reviews {
		r.Name, r.State = cut(clean(r.Name), maxShort), cut(clean(r.State), maxShort)
		if r.Name != "" && len(reviews) < maxReviews {
			reviews = append(reviews, r)
		}
	}
	c.Reviews = reviews
	if c.Provider == "" && c.Repository == "" && c.Number == 0 && c.Author == "" && c.Actor == "" && c.Head == "" &&
		c.Base == "" && c.State == "" && c.Checks == "" && len(c.Reviews) == 0 && c.MergeCommit == "" && c.Commits == nil {
		return nil
	}
	return &c
}

// normaliseReplication cleans a replication's block, and drops it when
// nothing is left.
func normaliseReplication(rep *Replication) *Replication {
	if rep == nil {
		return nil
	}
	r := *rep
	r.Trigger = cut(clean(r.Trigger), maxShort)
	r.Source, r.Destination = cut(clean(r.Source), maxImage), cut(clean(r.Destination), maxImage)
	if r.Succeeded != nil && *r.Succeeded < 0 {
		r.Succeeded = nil
	}
	if r.Failed != nil && *r.Failed < 0 {
		r.Failed = nil
	}
	if r == (Replication{}) {
		return nil
	}
	return &r
}
