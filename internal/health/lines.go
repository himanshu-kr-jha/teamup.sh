package health

import (
	"fmt"

	"github.com/teamup/teamup/internal/mail"
)

type mailMessage = mail.Message

// plural is "1 person" or "3 people".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// size is a number of bytes as people read it.
func size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// linesOf is what needs attention, most pressing first, each with where it
// is put right. The page and the email say the same words.
func linesOf(r *Report) []Line {
	var out []Line
	add := func(key, tone, text, link string, n int) {
		out = append(out, Line{Key: key, Tone: tone, Text: text, Link: link, Count: n})
	}

	if r.Server.DiskTotalBytes != nil && r.Server.DiskFreeBytes != nil && *r.Server.DiskTotalBytes > 0 {
		used := 100 * float64(*r.Server.DiskTotalBytes-*r.Server.DiskFreeBytes) / float64(*r.Server.DiskTotalBytes)
		if used >= diskWarn {
			tone := "warn"
			if used >= 90 {
				tone = "alarm"
			}
			add("disk", tone, fmt.Sprintf("The server's disk is %.0f%% full", used), linkSystem, int(used))
		}
	}
	if q := r.Storage.QuotaBytes; q != nil && *q > 0 {
		pct := int(100 * r.Storage.UsedBytes / *q)
		if pct >= 80 {
			tone := "warn"
			if pct >= 95 {
				tone = "alarm"
			}
			add("storage", tone, fmt.Sprintf("Storage is %d%% used: %s of %s, %s more this week",
				pct, size(r.Storage.UsedBytes), size(*q), size(r.Storage.GrowthBytes)), linkStorage, pct)
		}
	}
	if n := r.LeaveCount; n > 0 {
		add("leave", "warn", plural(n, "leave request has", "leave requests have")+" waited over 2 days for an answer", linkLeave, n)
	}
	// Late work in one project links to that project; across several, to the
	// whole board. Stale tasks are not overdue, so they open every task.
	overdue, stale := linkOverdue, linkAllTasks
	if len(r.Tasks.Projects) == 1 {
		p := r.Tasks.Projects[0]
		overdue, stale = projectView("overdue", p.Key), projectView("all", p.Key)
	}
	if n := r.Tasks.Overdue; n > 0 {
		add("overdue", "warn", plural(n, "task is", "tasks are")+" overdue", overdue, n)
	}
	if n := r.Tasks.Stale; n > 0 {
		add("stale", "warn", plural(n, "open task has", "open tasks have")+" not changed in 2 weeks", stale, n)
	}
	for _, st := range r.Standups {
		if st.Rate != nil && *st.Rate < lowAttendance {
			add("standup:"+st.ID.String(), "warn", fmt.Sprintf("%s was attended %d%% of the time", st.Name, *st.Rate), st.Link, *st.Rate)
		}
	}
	if n := r.People.NeverJoinedCount; n > 0 {
		add("never_joined", "warn", plural(n, "person was", "people were")+" invited and never signed in", linkMembers, n)
	}
	if n := r.People.NotSignedInCount; n > 0 {
		add("not_signed_in", "warn", plural(n, "person has", "people have")+" not signed in for a week", linkMembers, n)
	}
	if n := r.Unscanned; n > 0 {
		add("unscanned", "warn", plural(n, "file has", "files have")+" not been checked for viruses", linkSystem, n)
	}
	if r.Mail != nil && r.Mail.Failed > 0 {
		add("mail", "alarm", plural(r.Mail.Failed, "message", "messages")+" in Mail could not be sent", linkMail, r.Mail.Failed)
	}
	if n := r.EmailFailed; n > 0 {
		add("email", "alarm", plural(n, "email", "emails")+" from TeamUp could not be sent", linkEmail, n)
	}
	if n := r.PushFailed; n > 0 {
		add("push", "warn", plural(n, "notification", "notifications")+" did not reach a phone or browser", linkSystem, n)
	}
	for _, j := range r.Jobs {
		add("job:"+j.Kind, "alarm", fmt.Sprintf("%d %s failed", j.Count, j.Label), j.Link, j.Count)
	}
	if out == nil {
		out = []Line{}
	}
	return out
}
