package health

import (
	"strings"
	"testing"
)

func TestAllClearHasNoLines(t *testing.T) {
	r := &Report{}
	if got := linesOf(r); len(got) != 0 {
		t.Errorf("lines = %+v, want none", got)
	}
	if summary(r) != "all clear" {
		t.Errorf("summary = %q", summary(r))
	}
}

func TestLinesSayCountsInWordsAndLink(t *testing.T) {
	total, free := uint64(100), uint64(8)
	q := int64(1000)
	r := &Report{
		Server:     Server{DiskTotalBytes: &total, DiskFreeBytes: &free},
		Storage:    Storage{UsedBytes: 960, QuotaBytes: &q, GrowthBytes: 10},
		LeaveCount: 1,
		Tasks:      Tasks{Overdue: 3, Stale: 2, Projects: []ProjectTasks{{Key: "PHO", Link: "/tasks?view=all&projects=PHO"}}},
		Jobs:       []JobFailure{{Kind: "feeds", Label: "feed deliveries", Count: 2, Link: linkFeeds}},
		Mail:       &MailHealth{Failed: 1},
	}
	lines := linesOf(r)
	want := map[string]string{
		"disk":      "The server's disk is 92% full",
		"storage":   "Storage is 96% used: 960 B of 1000 B, 10 B more this week",
		"leave":     "1 leave request has waited over 2 days for an answer",
		"overdue":   "3 tasks are overdue",
		"mail":      "1 message in Mail could not be sent",
		"job:feeds": "2 feed deliveries failed",
	}
	got := map[string]Line{}
	for _, l := range lines {
		got[l.Key] = l
	}
	for k, text := range want {
		if got[k].Text != text {
			t.Errorf("%s = %q, want %q", k, got[k].Text, text)
		}
	}
	if got["disk"].Tone != "alarm" || got["storage"].Tone != "alarm" {
		t.Errorf("tones = %s, %s; want alarm for both", got["disk"].Tone, got["storage"].Tone)
	}
	// Late tasks in one project link to that project's overdue tasks, or
	// to all its tasks for the stale ones, which are not overdue.
	if got["overdue"].Link != "/tasks?view=overdue&projects=PHO" {
		t.Errorf("overdue link = %q", got["overdue"].Link)
	}
	if got["stale"].Link != "/tasks?view=all&projects=PHO" {
		t.Errorf("stale link = %q", got["stale"].Link)
	}
	r.Tasks.Projects = append(r.Tasks.Projects, ProjectTasks{Link: projectLink("")})
	got = map[string]Line{}
	for _, l := range linesOf(r) {
		got[l.Key] = l
	}
	if got["overdue"].Link != linkOverdue || got["stale"].Link != "/tasks?view=all" {
		t.Errorf("links across projects = %q, %q", got["overdue"].Link, got["stale"].Link)
	}
}

func TestTheEmailEscapesWhatPeopleTyped(t *testing.T) {
	s := New(Deps{BaseURL: "https://teamup.example/"})
	r := &Report{Lines: []Line{{Key: "overdue", Text: "<b>3</b> tasks are overdue", Link: linkOverdue}}}
	m := s.Message("Acme & Co", "Olivia <script>", "o@example.test", r)
	if strings.Contains(m.HTML, "<script>") || strings.Contains(m.HTML, "<b>3</b>") {
		t.Errorf("html not escaped: %s", m.HTML)
	}
	if !strings.Contains(m.Body, "https://teamup.example/tasks?view=overdue") {
		t.Errorf("text has no link: %s", m.Body)
	}
	if m.Subject != "Acme & Co health check: 1 thing needs attention" {
		t.Errorf("subject = %q", m.Subject)
	}
}
