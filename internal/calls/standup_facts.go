package calls

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// What a stand-up draft is written from: only things the person did or was
// given, and only where they may see them. Tasks are read by everybody in the
// organization, so a task they moved, finished, commented on or hold is theirs
// to mention. A pull request counts when they opened it or it belongs to one
// of their tasks. A message counts when they wrote it in a conversation they
// are still in, and never in a direct message, which is between two people.

const (
	maxStandupFacts    = 12
	maxStandupMessages = 8
	maxMessageChars    = 160
)

// standupFacts is what a draft is written from, by part.
type standupFacts struct {
	yesterday []StandupSource
	today     []StandupSource
	blocked   []StandupSource
}

func (f standupFacts) all() []StandupSource {
	out := make([]StandupSource, 0, len(f.yesterday)+len(f.today)+len(f.blocked))
	out = append(out, f.yesterday...)
	out = append(out, f.today...)
	return append(out, f.blocked...)
}

var taskStatusLabels = map[string]string{
	"todo": "To do", "in_progress": "In progress", "in_review": "In review", "done": "Done", "blocked": "Blocked",
}

func taskStatusLabel(s string) string {
	if l, ok := taskStatusLabels[s]; ok {
		return l
	}
	return s
}

func taskName(key *string, title string) string {
	if key != nil && *key != "" {
		return *key + " " + title
	}
	return title
}

func shortText(s string, most int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most-1]) + "\u2026"
}

// standupFacts reads one person's activity between since and until.
func (s *Service) standupFacts(ctx context.Context, orgID uuid.UUID, m *StandingMeeting, userID uuid.UUID, since, until time.Time) (standupFacts, error) {
	var f standupFacts
	at := func(t time.Time) *time.Time { return &t }

	// Tasks they moved or finished: the last move of each task.
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT ON (t.id) t.id, t.task_key, t.title, a.new_value, a.created_at
		FROM task_activities a JOIN tasks t ON t.id = a.task_id
		WHERE a.user_id = $2 AND a.field = 'status' AND a.created_at >= $3 AND a.created_at < $4
		  AND t.org_id = $1 AND t.deleted_at IS NULL
		ORDER BY t.id, a.created_at DESC
	`, orgID, userID, since, until)
	if err != nil {
		return f, fmt.Errorf("read task moves: %w", err)
	}
	moved := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		var key *string
		var title, to string
		var when time.Time
		if err := rows.Scan(&id, &key, &title, &to, &when); err != nil {
			rows.Close()
			return f, err
		}
		moved[id] = true
		text := "Moved " + taskName(key, title) + " to " + taskStatusLabel(to)
		if to == "done" {
			text = "Finished " + taskName(key, title)
		}
		f.yesterday = append(f.yesterday, StandupSource{Kind: "task", Text: text, At: at(when), Link: "/tasks/" + id.String(), Part: "yesterday"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}

	// Tasks they commented on, once each, unless already moved.
	rows, err = s.db.Query(ctx, `
		SELECT t.id, t.task_key, t.title, max(c.created_at)
		FROM task_comments c JOIN tasks t ON t.id = c.task_id
		WHERE c.user_id = $2 AND c.deleted_at IS NULL AND c.created_at >= $3 AND c.created_at < $4
		  AND t.org_id = $1 AND t.deleted_at IS NULL
		GROUP BY t.id, t.task_key, t.title
		ORDER BY max(c.created_at) DESC LIMIT $5
	`, orgID, userID, since, until, maxStandupFacts)
	if err != nil {
		return f, fmt.Errorf("read task comments: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var key *string
		var title string
		var when time.Time
		if err := rows.Scan(&id, &key, &title, &when); err != nil {
			rows.Close()
			return f, err
		}
		if moved[id] {
			continue
		}
		f.yesterday = append(f.yesterday, StandupSource{Kind: "comment", Text: "Commented on " + taskName(key, title), At: at(when), Link: "/tasks/" + id.String(), Part: "yesterday"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}

	// Pull requests they opened, or of their tasks, opened or merged in the range.
	rows, err = s.db.Query(ctx, `
		SELECT p.number, p.title, p.html_url, p.state, p.opened_at, p.merged_at
		FROM code_pull_requests p
		WHERE p.org_id = $1
		  AND (p.author_id = $2 OR EXISTS (
		        SELECT 1 FROM task_code_links l JOIN tasks t ON t.id = l.task_id
		        WHERE l.pull_request_id = p.id AND t.assignee_id = $2 AND t.deleted_at IS NULL))
		  AND ((p.merged_at >= $3 AND p.merged_at < $4) OR (p.opened_at >= $3 AND p.opened_at < $4))
		ORDER BY COALESCE(p.merged_at, p.opened_at) DESC LIMIT $5
	`, orgID, userID, since, until, maxStandupFacts)
	if err != nil {
		return f, fmt.Errorf("read pull requests: %w", err)
	}
	for rows.Next() {
		var number int
		var title, url, state string
		var opened time.Time
		var merged *time.Time
		if err := rows.Scan(&number, &title, &url, &state, &opened, &merged); err != nil {
			rows.Close()
			return f, err
		}
		text, when := fmt.Sprintf("Opened pull request #%d %s", number, title), opened
		if merged != nil && !merged.Before(since) {
			text, when = fmt.Sprintf("Pull request #%d %s merged", number, title), *merged
		}
		link := ""
		if strings.HasPrefix(url, "https://") {
			link = url
		}
		f.yesterday = append(f.yesterday, StandupSource{Kind: "pr", Text: text, At: at(when), Link: link, Part: "yesterday"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}

	// Branches started for their tasks.
	rows, err = s.db.Query(ctx, `
		SELECT b.name, t.id, t.task_key, t.title, b.created_at
		FROM task_branches b JOIN tasks t ON t.id = b.task_id
		WHERE b.org_id = $1 AND t.deleted_at IS NULL AND (b.created_by = $2 OR t.assignee_id = $2)
		  AND b.created_at >= $3 AND b.created_at < $4
		ORDER BY b.created_at DESC LIMIT $5
	`, orgID, userID, since, until, maxStandupFacts)
	if err != nil {
		return f, fmt.Errorf("read branches: %w", err)
	}
	for rows.Next() {
		var name, title string
		var id uuid.UUID
		var key *string
		var when time.Time
		if err := rows.Scan(&name, &id, &key, &title, &when); err != nil {
			rows.Close()
			return f, err
		}
		f.yesterday = append(f.yesterday, StandupSource{Kind: "branch", Text: "Started branch " + name + " for " + taskName(key, title), At: at(when), Link: "/tasks/" + id.String(), Part: "yesterday"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}

	// Their own messages, in conversations they are still in, never in a
	// direct message.
	rows, err = s.db.Query(ctx, `
		SELECT c.id, COALESCE(c.name, ''), m.content, m.created_at
		FROM messages m
		JOIN channels c ON c.id = m.channel_id
		JOIN channel_members cm ON cm.channel_id = c.id AND cm.user_id = $2
		WHERE m.org_id = $1 AND m.user_id = $2 AND m.deleted_at IS NULL AND m.kind = 'user'
		  AND m.created_at >= $3 AND m.created_at < $4
		  AND c.deleted_at IS NULL AND c.type NOT IN ('dm', 'self')
		ORDER BY m.created_at DESC LIMIT $5
	`, orgID, userID, since, until, maxStandupMessages)
	if err != nil {
		return f, fmt.Errorf("read messages: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var name, content string
		var when time.Time
		if err := rows.Scan(&id, &name, &content, &when); err != nil {
			rows.Close()
			return f, err
		}
		text := shortText(content, maxMessageChars)
		if text == "" {
			continue
		}
		if name != "" {
			text = "In #" + name + ": " + text
		}
		f.yesterday = append(f.yesterday, StandupSource{Kind: "message", Text: text, At: at(when), Link: "/chat/" + id.String(), Part: "yesterday"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}

	// Today: their tasks in hand, and those due by the end of the stand-up's day.
	loc, err := time.LoadLocation(m.TimeZone)
	if err != nil {
		return f, err
	}
	local := until.In(loc)
	endOfDay := time.Date(local.Year(), local.Month(), local.Day(), 23, 59, 59, 0, loc)
	rows, err = s.db.Query(ctx, `
		SELECT t.id, t.task_key, t.title, t.status, t.due_date, COALESCE(t.blocked_note, '')
		FROM tasks t
		WHERE t.org_id = $1 AND t.assignee_id = $2 AND t.deleted_at IS NULL AND t.status <> 'done'
		  AND (t.status IN ('in_progress', 'in_review', 'blocked') OR t.due_date <= $3)
		ORDER BY t.status = 'blocked' DESC, t.due_date NULLS LAST, t.updated_at DESC LIMIT $4
	`, orgID, userID, endOfDay, maxStandupFacts)
	if err != nil {
		return f, fmt.Errorf("read tasks in hand: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var key *string
		var title, status, note string
		var due *time.Time
		if err := rows.Scan(&id, &key, &title, &status, &due, &note); err != nil {
			rows.Close()
			return f, err
		}
		name := taskName(key, title)
		link := "/tasks/" + id.String()
		if status == "blocked" {
			text := name
			if strings.TrimSpace(note) != "" {
				text += ": " + shortText(note, maxMessageChars)
			}
			f.blocked = append(f.blocked, StandupSource{Kind: "task", Text: text, Link: link, Part: "blocked"})
			continue
		}
		text := name
		switch {
		case due != nil && due.Before(until):
			text += " (overdue)"
		case due != nil:
			text += " (due today)"
		case status == "in_review":
			text += " (in review)"
		}
		f.today = append(f.today, StandupSource{Kind: "task", Text: text, Link: link, Part: "today"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}
	if len(f.yesterday) > maxStandupFacts+maxStandupMessages {
		f.yesterday = f.yesterday[:maxStandupFacts+maxStandupMessages]
	}
	return f, nil
}

// standupDraftText is the three parts of an update.
type standupDraftText struct {
	Yesterday string `json:"yesterday"`
	Today     string `json:"today"`
	Blocked   string `json:"blocked"`
}

func bullets(items []StandupSource) string {
	lines := make([]string, len(items))
	for i, it := range items {
		lines[i] = "- " + it.Text
	}
	return strings.Join(lines, "\n")
}

// plainDraft is the draft written without a model: the things themselves.
func (f standupFacts) plainDraft() standupDraftText {
	d := standupDraftText{Yesterday: bullets(f.yesterday), Today: bullets(f.today), Blocked: bullets(f.blocked)}
	if d.Blocked == "" {
		d.Blocked = "Nothing"
	}
	return d
}

const standupSystemPrompt = `You write a person's stand-up update from a list of their own work activity.
Be faithful: use only what is in the list, never invent work, names, numbers or dates.
Write in English, in the first person without "I", plainly, in one to three short sentences per part, naming task keys such as PHO-12 where given.
Answer with JSON only, no other text, in exactly this shape:
{"yesterday": "what was done since the last stand-up", "today": "what is planned today", "blocked": "what is blocked, or Nothing"}`

// prompt is the question put to the model.
func (f standupFacts) prompt(meeting string, since, until time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Stand-up: %s\nActivity from %s to %s.\n\nDone since the last stand-up:\n", meeting,
		since.UTC().Format("Mon 2 Jan 15:04 MST"), until.UTC().Format("Mon 2 Jan 15:04 MST"))
	list := func(items []StandupSource) {
		if len(items) == 0 {
			b.WriteString("(nothing)\n")
		}
		for _, it := range items {
			b.WriteString("- " + it.Text + "\n")
		}
	}
	list(f.yesterday)
	b.WriteString("\nTheir tasks in hand or due today:\n")
	list(f.today)
	b.WriteString("\nTheir blocked tasks:\n")
	list(f.blocked)
	return b.String()
}

// parseStandupDraft reads the model's JSON, allowing for the thinking or the
// sentence some models put around it.
func parseStandupDraft(answer string) (standupDraftText, bool) {
	if i := strings.LastIndex(answer, "</think>"); i >= 0 {
		answer = answer[i+len("</think>"):]
	}
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end <= start {
		return standupDraftText{}, false
	}
	var d standupDraftText
	if err := json.Unmarshal([]byte(answer[start:end+1]), &d); err != nil {
		return standupDraftText{}, false
	}
	d.Yesterday, d.Today, d.Blocked = strings.TrimSpace(d.Yesterday), strings.TrimSpace(d.Today), strings.TrimSpace(d.Blocked)
	if d.Yesterday == "" && d.Today == "" {
		return standupDraftText{}, false
	}
	if d.Blocked == "" {
		d.Blocked = "Nothing"
	}
	return d, true
}
