package feeds

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// GitLab sends its webhooks with an X-Gitlab-Event header naming the hook
// ("Merge Request Hook", "Pipeline Hook", "Push Hook") and the webhook's
// secret token in X-Gitlab-Token, which a GitLab feed checks as a header.

type gitlabUser struct {
	Name     string `json:"name"`
	Username string `json:"username"`
}

func (u gitlabUser) name() string { return first(u.Name, u.Username) }

type gitlabProject struct {
	Name              string `json:"name"`
	WebURL            string `json:"web_url"`
	PathWithNamespace string `json:"path_with_namespace"`
	DefaultBranch     string `json:"default_branch"`
}

type gitlabPayload struct {
	ObjectKind string        `json:"object_kind"`
	User       gitlabUser    `json:"user"`
	Project    gitlabProject `json:"project"`
	// A merge request's.
	MergeRequest *struct {
		IID          int    `json:"iid"`
		Title        string `json:"title"`
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		State        string `json:"state"`
		URL          string `json:"url"`
	} `json:"merge_request"`
	Reviewers []gitlabUser `json:"reviewers"`
	Changes   struct {
		Reviewers *struct {
			Previous []gitlabUser `json:"previous"`
			Current  []gitlabUser `json:"current"`
		} `json:"reviewers"`
		Draft *struct {
			Previous bool `json:"previous"`
			Current  bool `json:"current"`
		} `json:"draft"`
	} `json:"changes"`
	ObjectAttributes json.RawMessage `json:"object_attributes"`
	Builds           []struct {
		Stage  string `json:"stage"`
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"builds"`
	// A push's.
	Ref          string `json:"ref"`
	Before       string `json:"before"`
	After        string `json:"after"`
	UserName     string `json:"user_name"`
	UserUsername string `json:"user_username"`
	Commits      []struct {
		ID        string `json:"id"`
		Message   string `json:"message"`
		Timestamp string `json:"timestamp"`
	} `json:"commits"`
	TotalCommits *int `json:"total_commits_count"`
}

type gitlabMergeAttributes struct {
	IID            int    `json:"iid"`
	Title          string `json:"title"`
	State          string `json:"state"`
	Action         string `json:"action"`
	Draft          bool   `json:"draft"`
	WorkInProgress bool   `json:"work_in_progress"`
	SourceBranch   string `json:"source_branch"`
	TargetBranch   string `json:"target_branch"`
	MergeCommitSHA string `json:"merge_commit_sha"`
	URL            string `json:"url"`
	UpdatedAt      string `json:"updated_at"`
	OldRev         string `json:"oldrev"`
	LastCommit     *struct {
		ID string `json:"id"`
	} `json:"last_commit"`
}

type gitlabPipelineAttributes struct {
	ID         int64  `json:"id"`
	IID        int64  `json:"iid"`
	Name       string `json:"name"`
	Ref        string `json:"ref"`
	Tag        bool   `json:"tag"`
	SHA        string `json:"sha"`
	Status     string `json:"status"`
	Duration   *int   `json:"duration"`
	CreatedAt  string `json:"created_at"`
	FinishedAt string `json:"finished_at"`
	URL        string `json:"url"`
}

// gitlabPipelineEvents is a pipeline's status as an event.
var gitlabPipelineEvents = map[string]string{
	"created": "build.queued", "waiting_for_resource": "build.queued", "preparing": "build.queued",
	"pending": "build.queued", "scheduled": "build.queued", "manual": "build.queued",
	"running": "build.started", "success": "build.done", "failed": "build.failed",
	"canceled": "build.cancelled", "skipped": "build.cancelled",
}

// gitlabChecks is a pipeline's status as a pull request's checks.
var gitlabChecks = map[string]string{
	"success": "passing", "failed": "failing", "running": "pending", "pending": "pending", "created": "pending",
}

// readGitLab reads one GitLab webhook.
func readGitLab(header http.Header, body []byte, f *Feed) (Card, string, error) {
	var p gitlabPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return Card{}, "", invalid("the body is not JSON")
	}
	card := Card{Source: SourceGitLab}
	code := &Code{Provider: SourceGitLab, Repository: p.Project.PathWithNamespace}

	switch header.Get("X-Gitlab-Event") {
	case "Merge Request Hook":
		var a gitlabMergeAttributes
		_ = json.Unmarshal(p.ObjectAttributes, &a)
		readGitLabMerge(&card, code, p, a)
	case "Pipeline Hook":
		var a gitlabPipelineAttributes
		_ = json.Unmarshal(p.ObjectAttributes, &a)
		readGitLabPipeline(&card, code, p, a)
	case "Push Hook":
		branch, isBranch := strings.CutPrefix(p.Ref, "refs/heads/")
		if !isBranch || branch != p.Project.DefaultBranch {
			card.Event = "gitlab.push"
			card.Title = "Pushed to " + strings.TrimPrefix(strings.TrimPrefix(p.Ref, "refs/heads/"), "refs/tags/")
			break
		}
		card.Event, card.Branch, card.Commit = "push.done", branch, p.After
		code.Author = first(p.UserName, p.UserUsername)
		n := len(p.Commits)
		if p.TotalCommits != nil {
			n = *p.TotalCommits
		}
		code.Commits = &n
		messages := make([]string, len(p.Commits))
		for i, cm := range p.Commits {
			messages[i] = cm.Message
		}
		card.Text = CommitLines(messages)
		if p.Project.WebURL != "" && p.Before != "" && p.After != "" {
			card.URL = p.Project.WebURL + "/-/compare/" + p.Before + "..." + p.After
		}
		for _, cm := range p.Commits {
			if cm.ID == p.After {
				card.OccurredAt = gitlabTime(cm.Timestamp)
			}
		}
	default:
		kind := eventName(p.ObjectKind)
		if kind == "" {
			kind = "event"
		}
		card.Event = "gitlab." + kind
		code = nil
	}

	card.Code = code
	card.Project = first(feedProject(f), p.Project.Name)
	Normalise(&card)

	id := first(header.Get("Idempotency-Key"), header.Get("X-Gitlab-Event-UUID"), header.Get("X-Gitlab-Webhook-UUID"))
	if id == "" {
		sum := sha256.Sum256(body)
		id = "sha256:" + hex.EncodeToString(sum[:])
	}
	return card, longID("gitlab:sha256:", "gitlab:"+id), nil
}

func readGitLabMerge(card *Card, code *Code, p gitlabPayload, a gitlabMergeAttributes) {
	code.Number, code.Head, code.Base = a.IID, a.SourceBranch, a.TargetBranch
	switch a.State {
	case "merged":
		code.State = "merged"
	case "closed", "locked":
		code.State = "closed"
	default:
		code.State = "open"
		if a.Draft || a.WorkInProgress {
			code.State = "draft"
		}
	}
	actor := p.User.name()
	switch a.Action {
	case "open":
		card.Event, code.Author = "pull.opened", actor
	case "reopen":
		card.Event, code.Actor = "pull.reopened", actor
	case "close":
		card.Event, code.Actor = "pull.closed", actor
	case "merge":
		card.Event, code.Actor = "pull.merged", actor
	case "approved", "approval":
		card.Event, code.Actor = "pull.approved", actor
	case "unapproved", "unapproval":
		card.Event, code.Actor, card.Text = "pull.reviewed", actor, "Approval withdrawn"
	default:
		card.Event, code.Actor = "pull.updated", actor
		if r := p.Changes.Reviewers; r != nil {
			before := map[string]bool{}
			for _, u := range r.Previous {
				before[u.Username] = true
			}
			for _, u := range r.Current {
				if !before[u.Username] {
					card.Event, code.Actor = "pull.review_requested", u.name()
					break
				}
			}
		}
		if d := p.Changes.Draft; card.Event == "pull.updated" && d != nil && d.Previous && !d.Current {
			card.Event = "pull.ready"
		}
	}
	for _, u := range p.Reviewers {
		state := "requested"
		if card.Event == "pull.approved" && u.Username == p.User.Username {
			state = "approved"
		}
		code.Reviews = append(code.Reviews, Review{Name: u.name(), State: state})
	}
	card.Title = fmt.Sprintf("!%d %s", a.IID, a.Title)
	card.URL = a.URL
	card.Branch = a.SourceBranch
	if a.LastCommit != nil {
		card.Commit = a.LastCommit.ID
	}
	if code.State == "merged" && a.MergeCommitSHA != "" {
		code.MergeCommit, card.Commit = a.MergeCommitSHA, a.MergeCommitSHA
	}
	card.OccurredAt = gitlabTime(a.UpdatedAt)
}

func readGitLabPipeline(card *Card, code *Code, p gitlabPayload, a gitlabPipelineAttributes) {
	card.Event = gitlabPipelineEvents[a.Status]
	if card.Event == "" {
		card.Event = "build." + eventName(a.Status)
	}
	run := a.IID
	if run == 0 {
		run = a.ID
	}
	card.Pipeline = &Pipeline{Name: first(a.Name, "Pipeline"), Run: fmt.Sprintf("#%d", run)}
	if a.Status == "failed" {
		for _, b := range p.Builds {
			if b.Status == "failed" {
				card.Pipeline.Task, card.Pipeline.Step = b.Stage, b.Name
				break
			}
		}
	}
	card.Commit, card.DurationSeconds = a.SHA, a.Duration
	if a.Tag {
		card.Version = a.Ref
	} else {
		card.Branch = a.Ref
	}
	card.URL = a.URL
	if card.URL == "" && p.Project.WebURL != "" && a.ID != 0 {
		card.URL = fmt.Sprintf("%s/-/pipelines/%d", p.Project.WebURL, a.ID)
	}
	code.Checks = gitlabChecks[a.Status]
	if mr := p.MergeRequest; mr != nil {
		code.Number, code.Head, code.Base = mr.IID, mr.SourceBranch, mr.TargetBranch
		code.State = map[string]string{"opened": "open", "merged": "merged", "closed": "closed", "locked": "closed"}[mr.State]
	}
	card.OccurredAt = gitlabTime(first(a.FinishedAt, a.CreatedAt))
}

// CommitLines is a push's commits in a few lines: the first line of each of
// the first five messages, and how many more there were.
func CommitLines(messages []string) string {
	var lines []string
	for i, m := range messages {
		if i == 5 {
			lines = append(lines, fmt.Sprintf("and %d more", len(messages)-5))
			break
		}
		line, _, _ := strings.Cut(strings.TrimSpace(m), "\n")
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// gitlabTime reads GitLab's times: RFC 3339, or "2026-12-24 10:12:03 UTC".
func gitlabTime(s string) time.Time {
	if t := parseTime(s); !t.IsZero() {
		return t
	}
	for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
