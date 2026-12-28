package calls

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mail"
)

// sampleFacts is a meeting as the email reads it, with fictional people.
func sampleFacts() *meetingFacts {
	start := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	return &meetingFacts{
		callID:    uuid.MustParse("6f1c2a52-3c1e-4b8e-9d3a-0c2b7a1d9e10"),
		title:     "Quarterly review with Northwind",
		org:       "Acme Studio",
		organizer: mail.Person{Name: "Olivia Owner", Email: "olivia@acme.example.test"},
		start:     &start, end: &end,
		join:     "https://teamup.example.test/join/d1r3ctT0k3nd1r3ctT0k3n",
		fallback: "https://teamup.example.test/join/pa55c0deT0k3npa55c0de",
		passcode: "482913",
		members: []mail.Person{
			{Name: "Alice Adams", Email: "alice@acme.example.test"},
			{Name: "Bob Brown", Email: "bob@acme.example.test"},
		},
		guestList: []invitedGuest{
			{email: "pat@northwind.example.test"},
			{email: "quinn@northwind.example.test", response: "accepted"},
			{email: "rae@fabrikam.example.test", response: "declined"},
		},
		notes:   true,
		logoURL: "https://teamup.example.test/api/branding/logo",
		colour:  defaultButton,
	}
}

func emailService() *Service {
	return &Service{baseURL: "https://teamup.example.test", clock: func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }}
}

func TestTheInvitationSaysWhenWhoAndHowToJoin(t *testing.T) {
	msg, ok := emailService().guestEmail(sampleFacts(), mailInvited, "pat@northwind.example.test", "Asia/Kolkata", 0, nil)
	if !ok {
		t.Fatal("nothing to send")
	}
	if want := "Invitation: Quarterly review with Northwind @ Wed 2 Dec 2026, 4:00 PM - 4:30 PM (IST)"; msg.Subject != want {
		t.Errorf("subject %q, want %q", msg.Subject, want)
	}
	for _, part := range []struct{ name, body string }{{"text", msg.Body}, {"html", msg.HTML}} {
		for _, want := range []string{
			"Olivia Owner from Acme Studio invites you to a meeting",
			"Wednesday 2 December 2026", "4:00 PM - 4:30 PM", "IST, Asia/Kolkata", "30 minutes",
			"Alice Adams", "Bob Brown", "quinn@northwind.example.test", "rae@fabrikam.example.test",
			"https://teamup.example.test/join/d1r3ctT0k3nd1r3ctT0k3n", "482913",
			"note-taker transcribes",
			"Sent by TeamUp on behalf of Acme Studio. You received this because Olivia Owner invited pat@northwind.example.test.",
		} {
			if !strings.Contains(part.body, want) {
				t.Errorf("the %s lacks %q", part.name, want)
			}
		}
	}
	for _, want := range []string{">Join meeting</a>", "No account or download needed. Join from your browser.", `src="https://teamup.example.test/api/branding/logo"`, "background:#4f46e5"} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the html lacks %q", want)
		}
	}
	if strings.Contains(msg.HTML, "ZgotmplZ") {
		t.Error("the template refused a value")
	}
}

// Everything a member typed is text in the HTML, never markup.
func TestWhatMembersTypedIsEscaped(t *testing.T) {
	f := sampleFacts()
	f.title = `<script>alert("x")</script> & <b>bold</b>`
	f.organizer.Name = `Eve <img src=x onerror=alert(1)>`
	f.members = []mail.Person{{Name: `"><a href="https://evil.example.test">click</a>`, Email: "evil@acme.example.test"}}
	msg, _ := emailService().guestEmail(f, mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	for _, bad := range []string{"<script>", "<b>bold", "<img src=x", `<a href="https://evil`} {
		if strings.Contains(msg.HTML, bad) {
			t.Errorf("the html carries %q as markup", bad)
		}
	}
	if !strings.Contains(msg.HTML, "&lt;script&gt;") {
		t.Error("the title is not shown, escaped")
	}
}

func TestChangedAndCancelledUseTheSameDesignWithABanner(t *testing.T) {
	s := emailService()
	moved, _ := s.guestEmail(sampleFacts(), mailUpdated, "pat@northwind.example.test", "Europe/Berlin", 1, nil)
	if !strings.HasPrefix(moved.Subject, "Updated: Quarterly review with Northwind @ Wed 2 Dec 2026, 11:30 AM - 12:00 PM (CET)") {
		t.Errorf("subject %q", moved.Subject)
	}
	// One opening line says it changed, not a banner and a lead saying it twice.
	const lead = "Olivia Owner from Acme Studio has changed this meeting. The new details are below."
	if strings.Count(moved.HTML, lead) != 1 || strings.Count(moved.Body, lead) != 1 || !strings.Contains(moved.HTML, ">Join meeting</a>") {
		t.Errorf("the change says so once, with a way in:\n%s", moved.Body)
	}
	if strings.Contains(moved.Body, "This meeting has changed") || strings.Contains(moved.HTML, "This meeting has changed") {
		t.Errorf("a banner repeats the lead:\n%s", moved.Body)
	}
	if moved.Calendar.Method != "REQUEST" || !strings.Contains(moved.Calendar.ICS, "SEQUENCE:1") {
		t.Errorf("the change is not a newer version of the event")
	}

	f := sampleFacts()
	f.join, f.fallback, f.passcode = "", "", "" // a link turned off still lets the cancellation through
	gone, ok := s.guestEmail(f, mailCancelled, "pat@northwind.example.test", "Asia/Kolkata", 2, nil)
	if !ok {
		t.Fatal("a cancellation is sent even with the link off")
	}
	if !strings.HasPrefix(gone.Subject, "Cancelled: ") || !strings.Contains(gone.HTML, "This meeting has been cancelled") ||
		strings.Contains(gone.HTML, "Join meeting") || strings.Contains(gone.Body, "/join/") {
		t.Errorf("cancelled:\n%s", gone.Body)
	}
	if gone.Calendar.Method != "CANCEL" || !strings.Contains(gone.Calendar.ICS, "STATUS:CANCELLED") {
		t.Error("the cancellation does not take the event away")
	}
	if _, ok := s.guestEmail(f, mailInvited, "pat@northwind.example.test", "Asia/Kolkata", 0, nil); ok {
		t.Error("an invitation with nothing to join with was sent")
	}
}

func TestTimesReadWellInAnyZone(t *testing.T) {
	start := time.Date(2026, 12, 2, 22, 0, 0, 0, time.UTC)
	end := start.Add(90 * time.Minute)
	w := whenIn(&start, &end, "Asia/Dubai")
	if w.subject != "Thu 3 Dec 2026, 2:00 AM - 3:30 AM (GMT+4)" || w.zone != "GMT+4, Asia/Dubai" || w.duration != "1 hour 30 minutes" {
		t.Errorf("Dubai: %+v", w)
	}
	w = whenIn(&start, &end, "")
	if w.subject != "Wed 2 Dec 2026, 10:00 PM - 11:30 PM (UTC)" || w.zone != "UTC" {
		t.Errorf("UTC: %+v", w)
	}
	w = whenIn(&start, &end, "Asia/Kathmandu")
	if !strings.Contains(w.subject, "(GMT+5:45)") {
		t.Errorf("Kathmandu: %+v", w)
	}
	w = whenIn(&start, &end, "Europe/London")
	if w.zone != "GMT, Europe/London" {
		t.Errorf("London: %+v", w)
	}
	// Over midnight, the end says its day.
	late := time.Date(2026, 12, 2, 23, 30, 0, 0, time.UTC)
	lateEnd := late.Add(time.Hour)
	if w := whenIn(&late, &lateEnd, "UTC"); w.time != "11:30 PM - Thu 3 Dec, 12:30 AM" {
		t.Errorf("over midnight: %q", w.time)
	}
	for d, want := range map[time.Duration]string{time.Minute: "1 minute", time.Hour: "1 hour", 2 * time.Hour: "2 hours", 45 * time.Minute: "45 minutes"} {
		if got := duration(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}

// Everybody is named, the reader as "You" first, and a long list cut short;
// with the guest list hidden, only the reader. A member with no address safe
// to show is still named.
func TestWhoIsInvited(t *testing.T) {
	f := sampleFacts()
	f.members = append(f.members, mail.Person{Name: "Cara Closed"})
	names, more := people(f, "pat@northwind.example.test")
	if got := strings.Join(names, "|"); got != "You|Alice Adams|Bob Brown|Cara Closed|quinn@northwind.example.test|rae@fabrikam.example.test" || more != 0 {
		t.Errorf("everybody: %q %d", got, more)
	}
	f.members = nil
	f.guestList = []invitedGuest{{email: "pat@northwind.example.test"}}
	if names, more := people(f, "pat@northwind.example.test"); strings.Join(names, "|") != "You" || more != 0 {
		t.Errorf("alone: %q %d", names, more)
	}
	f.members = make([]mail.Person, 30)
	for i := range f.members {
		f.members[i] = mail.Person{Name: fmt.Sprintf("Member %02d", i), Email: fmt.Sprintf("m%02d@acme.example.test", i)}
	}
	names, more = people(f, "pat@northwind.example.test")
	if len(names) != maxNamed+1 || names[0] != "You" || names[maxNamed] != "Member 19" || more != 10 {
		t.Errorf("many: %q %d", names, more)
	}
	f = sampleFacts()
	f.hideGuests = true
	if names, more := people(f, "pat@northwind.example.test"); strings.Join(names, "|") != "You" || more != 0 {
		t.Errorf("hidden: %q %d", names, more)
	}
}

// The words list one person a line, as the HTML does, so a name with a
// comma in it reads as one person; a long list ends "and N more", dimmed in
// the HTML; and a list with nobody but the reader is left out, as it would
// read like a status ("Invited: You").
func TestTheInvitedListReadsOnePersonALine(t *testing.T) {
	f := sampleFacts()
	f.members = []mail.Person{{Name: "Zoë O'Brien, Jr.", Email: "zoe@acme.example.test"}, {Name: "Alice Adams", Email: "alice@acme.example.test"}}
	msg, _ := emailService().guestEmail(f, mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	want := "Invited:   You\n" +
		"           Zoë O'Brien, Jr.\n" +
		"           Alice Adams\n" +
		"           quinn@northwind.example.test\n" +
		"           rae@fabrikam.example.test\n"
	if !strings.Contains(msg.Body, want) {
		t.Errorf("the text's Invited rows:\n%s", msg.Body)
	}

	f.members = make([]mail.Person, 25)
	for i := range f.members {
		f.members[i] = mail.Person{Name: fmt.Sprintf("Member %02d", i), Email: fmt.Sprintf("m%02d@acme.example.test", i)}
	}
	msg, _ = emailService().guestEmail(f, mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	if !strings.Contains(msg.Body, "           Member 19\n           and 7 more\n") {
		t.Errorf("the text ends the long list:\n%s", msg.Body)
	}
	if !strings.Contains(msg.HTML, `<span class="soft" style="color:#6b7280;">and 7 more</span>`) {
		t.Errorf("the html dims the rest:\n%s", msg.HTML)
	}

	f = sampleFacts()
	f.hideGuests = true
	msg, _ = emailService().guestEmail(f, mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	if strings.Contains(msg.Body, "Invited:") || strings.Contains(msg.HTML, ">Invited<") {
		t.Errorf("a hidden list still has an Invited row:\n%s", msg.Body)
	}
}

// A long address in the list or the footer wraps on a phone instead of
// stretching the email wider than the screen.
func TestLongAddressesWrapInTheHTML(t *testing.T) {
	msg, _ := emailService().guestEmail(sampleFacts(), mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	for _, cell := range []string{"Invited", "Sent by TeamUp on behalf of"} {
		at := strings.Index(msg.HTML, cell)
		if at < 0 {
			t.Fatalf("no %q in the html", cell)
		}
		// The element holding it: from the tag that opens it to the text.
		open := strings.LastIndex(msg.HTML[:at], "<")
		if cell == "Invited" {
			// The list is the cell after the label.
			next := strings.Index(msg.HTML[at:], "<td")
			open = at + next
		}
		tag := msg.HTML[open : open+strings.Index(msg.HTML[open:], ">")]
		if !strings.Contains(tag, "word-break:break-word") || !strings.Contains(tag, "overflow-wrap:anywhere") {
			t.Errorf("%s does not wrap: %s", cell, tag)
		}
	}
}

func TestALightBrandColourGetsDarkText(t *testing.T) {
	if textOn("#4f46e5") != "#ffffff" || textOn("#fde047") != "#111827" {
		t.Error("button text does not follow the colour")
	}
}

// TestRenderTheEmails writes the three emails to a folder, to look at in a
// browser: the one TEAMUP_RENDER_EMAILS names, or a temporary one. It never
// skips, because CI treats a skipped test as a failure.
func TestRenderTheEmails(t *testing.T) {
	dir := os.Getenv("TEAMUP_RENDER_EMAILS")
	if dir == "" {
		dir = t.TempDir()
	}
	s := emailService()
	for name, kind := range map[string]guestMailKind{"invitation": mailInvited, "updated": mailUpdated, "cancelled": mailCancelled} {
		msg, _ := s.guestEmail(sampleFacts(), kind, "pat@northwind.example.test", "Asia/Kolkata", 0, nil)
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(msg.HTML), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(msg.Subject+"\n\n"+msg.Body), 0o644); err != nil {
			t.Fatal(err)
		}
		if msg.Calendar != nil {
			if err := os.WriteFile(filepath.Join(dir, name+".ics"), []byte(msg.Calendar.ICS), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
