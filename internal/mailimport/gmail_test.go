package mailimport

// Slice 10b: Gmail over IMAP with an app password. From
// .scratch/mail/stage-10-test-contract.md, IE-7, IE-12 and IE-13 (Gmail's
// words), against a fake Gmail (imaptest.Gmail) that answers X-GM-LABELS.

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailimport/imaptest"
)

// gmailWorld is a world whose importer talks to a fake Gmail.
func gmailWorld(t *testing.T, translated bool) (*world, *imaptest.Gmail) {
	t.Helper()
	w := newWorld(t)
	// The daily window is per Google account, and every test is the same
	// account in the same database: each starts with none.
	if _, err := w.pool.Exec(w.ctx(), `DELETE FROM mail_import_windows`); err != nil {
		t.Fatal(err)
	}
	g := imaptest.StartGmail(t, imaptest.GmailOptions{Translated: translated})
	w.svc.Endpoints = Endpoints{RootCAs: g.RootCAs, GmailAddr: g.Addr()}
	return w, g
}

func (w *world) gmailRequest(box uuid.UUID, opts Options) StartRequest {
	return StartRequest{MailboxID: box, Source: SourceGmailPassword, Address: imaptest.GmailUser,
		Password: imaptest.GmailPassword, Options: opts}
}

func (w *world) startGmail(user uuid.UUID, opts Options) Import {
	w.t.Helper()
	var im Import
	w.must(http.StatusCreated, user, false, http.MethodPost, "/api/mail/imports", w.gmailRequest(w.box(user), opts), &im)
	return im
}

// gmailAdd puts one message in the fake's All Mail.
func gmailAdd(t *testing.T, g *imaptest.Gmail, subject string, n int, labels []string, flags ...string) {
	t.Helper()
	g.Add(t, labels, oldMessage(subject, n), oldDay.Add(time.Duration(n)*time.Hour), flags...)
}

// sized is a message of about size bytes.
func sized(subject string, n, size int) []byte {
	head := oldMessage(subject, n)
	if len(head) >= size {
		return head
	}
	return append(append([]byte{}, head...), bytes.Repeat([]byte("0123456789abcdef\r\n"), (size-len(head))/18+1)...)
}

// IE-7: All Mail is read once; a message with several labels is one message
// in several folders; Spam is never opened.
func TestGmailAllMailOnce(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Labelled", 1, []string{`\Inbox`, "Work", "Work/2024"}, `\Seen`)
	gmailAdd(t, g, "Plain inbox", 2, []string{`\Inbox`})
	g.AddSpam(t, oldMessage("Spam never comes", 3), oldDay)
	im := w.startGmail(w.asha, Options{})
	g.ResetSelected()
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 2 || got.Written != 2 {
		t.Fatalf("found 2, written 2: %+v", got)
	}
	if sel := g.Selected(); len(sel) != 1 || sel[0] != g.AllMail() {
		t.Errorf("only All Mail is opened, once: %v", sel)
	}
	if n := len(w.engineEmails(w.asha)); n != 2 {
		t.Fatalf("the engine has %d messages, want 2 (one engine message however many labels)", n)
	}
	m := w.bySubject(w.asha, "Labelled")
	if len(m) != 1 {
		t.Fatalf("Labelled is one message: %d", len(m))
	}
	f := w.folders(w.asha)
	want := []string{f["inbox"], f["Imported from Gmail/Work"], f["Imported from Gmail/Work/2024"]}
	if slices.Contains(want, "") || len(m[0].MailboxIDs) != 3 {
		t.Fatalf("in Inbox, Work and Work/2024 (%v): %v", want, m[0].MailboxIDs)
	}
	for _, id := range want {
		if !m[0].MailboxIDs[id] {
			t.Errorf("Labelled is missing from a folder: %v", m[0].MailboxIDs)
		}
	}
	if !m[0].Keywords["$seen"] {
		t.Errorf("Labelled came read: %v", m[0].Keywords)
	}
	for _, e := range w.engineEmails(w.asha) {
		if !e.Keywords[mailhost.KeywordImported] {
			t.Errorf("every Gmail message is marked imported: %v", e.Keywords)
		}
	}
	if !m[0].ReceivedAt.Equal(oldDay.Add(time.Hour)) {
		t.Errorf("INTERNALDATE kept: %s", m[0].ReceivedAt)
	}
}

func TestGmailLabelsAreFolders(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Starred one", 1, []string{`\Inbox`, `\Starred`, `\Important`, "Category Promotions"})
	gmailAdd(t, g, "Sent one", 2, []string{`\Sent`}, `\Seen`)
	gmailAdd(t, g, "Draft one", 3, []string{`\Draft`}, `\Draft`)
	gmailAdd(t, g, "Answered", 4, []string{`\Inbox`}, `\Seen`, `\Answered`)
	w.startGmail(w.asha, Options{})
	w.drain()
	f := w.folders(w.asha)
	for name := range f {
		if strings.HasPrefix(name, "Imported from Gmail") {
			t.Errorf("system labels and categories make no folder, but %q was made", name)
		}
	}
	check := func(subject, folder string, keywords ...string) {
		t.Helper()
		m := w.bySubject(w.asha, subject)
		if len(m) != 1 || len(m[0].MailboxIDs) != 1 || !m[0].MailboxIDs[f[folder]] {
			t.Errorf("%q is only in %s: %+v", subject, folder, m)
			return
		}
		for _, k := range keywords {
			if !m[0].Keywords[k] {
				t.Errorf("%q lacks %s: %v", subject, k, m[0].Keywords)
			}
		}
	}
	check("Starred one", "inbox", "$flagged")
	check("Sent one", "sent", "$seen")
	check("Draft one", "drafts", "$draft")
	check("Answered", "inbox", "$seen", "$answered")
}

func TestGmailArchivedGoesToArchive(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Nothing at all", 1, nil, `\Seen`)
	gmailAdd(t, g, "Only a label", 2, []string{"Clients"})
	w.startGmail(w.asha, Options{})
	w.drain()
	f := w.folders(w.asha)
	none := w.bySubject(w.asha, "Nothing at all")
	label := w.bySubject(w.asha, "Only a label")
	if len(none) != 1 || len(none[0].MailboxIDs) != 1 || !none[0].MailboxIDs[f["archive"]] {
		t.Errorf("a message with no label is in Archive: %+v", none)
	}
	if len(label) != 1 || !label[0].MailboxIDs[f["archive"]] || !label[0].MailboxIDs[f["Imported from Gmail/Clients"]] || len(label[0].MailboxIDs) != 2 {
		t.Errorf("a message with only a user label is in Archive and that label: %+v", label)
	}
}

func TestGmailSpamNeverTrashWhenTicked(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Kept", 1, []string{`\Inbox`})
	g.AddSpam(t, oldMessage("Spam", 2), oldDay)
	g.AddTrash(t, oldMessage("Thrown away", 3), oldDay.Add(time.Hour), `\Seen`)
	im := w.startGmail(w.asha, Options{})
	g.ResetSelected()
	w.drain()
	if got := w.row(im.ID); got.Written != 1 {
		t.Errorf("Trash is left out unless ticked: %+v", got)
	}
	if sel := g.Selected(); slices.Contains(sel, g.TrashFolder()) || slices.Contains(sel, g.SpamFolder()) {
		t.Errorf("neither Trash nor Spam was opened: %v", sel)
	}
	// Ticked: Trash comes, into Trash, and Spam still does not.
	im2 := w.startGmail(w.ravi, Options{Trash: true})
	g.ResetSelected()
	w.drain()
	if got := w.row(im2.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("with Trash ticked 2 are written: %+v", got)
	}
	sel := g.Selected()
	if !slices.Contains(sel, g.TrashFolder()) || slices.Contains(sel, g.SpamFolder()) {
		t.Errorf("Trash opened, Spam never: %v", sel)
	}
	f := w.folders(w.ravi)
	m := w.bySubject(w.ravi, "Thrown away")
	if len(m) != 1 || !m[0].MailboxIDs[f["trash"]] || len(m[0].MailboxIDs) != 1 || !m[0].Keywords["$seen"] {
		t.Errorf("the trashed message is in Trash: %+v", m)
	}
	if n := len(w.bySubject(w.ravi, "Spam")); n != 0 {
		t.Errorf("Spam never comes: %d", n)
	}
}

// A German account names its folders differently; the result is the same,
// because All Mail is found by its \All attribute.
func TestGmailTranslatedFolderNames(t *testing.T) {
	w, g := gmailWorld(t, true)
	gmailAdd(t, g, "Labelled", 1, []string{`\Inbox`, "Work"})
	gmailAdd(t, g, "Archived", 2, nil)
	g.AddSpam(t, oldMessage("Spam", 3), oldDay)
	im := w.startGmail(w.asha, Options{})
	g.ResetSelected()
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("2 written: %+v", got)
	}
	if sel := g.Selected(); len(sel) != 1 || sel[0] != "[Google Mail]/Alle Nachrichten" {
		t.Errorf("All Mail found by attribute, opened once: %v", sel)
	}
	f := w.folders(w.asha)
	m := w.bySubject(w.asha, "Labelled")
	if len(m) != 1 || !m[0].MailboxIDs[f["inbox"]] || !m[0].MailboxIDs[f["Imported from Gmail/Work"]] {
		t.Errorf("same folders as with English names: %+v", m)
	}
}

func TestGmailLabelNonASCII(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Cafe", 1, []string{`\Inbox`, "Café", "日本語/Ünï"})
	w.startGmail(w.asha, Options{})
	w.drain()
	f := w.folders(w.asha)
	m := w.bySubject(w.asha, "Cafe")
	if len(m) != 1 || !m[0].MailboxIDs[f["Imported from Gmail/Café"]] || !m[0].MailboxIDs[f["Imported from Gmail/日本語/Ünï"]] {
		t.Errorf("labels decoded from modified UTF-7: %v %+v", f, m)
	}
}

// IE-15 for Gmail: the estimate counts All Mail alone.
func TestGmailEstimate(t *testing.T) {
	w, g := gmailWorld(t, false)
	var total int64
	for i := range 6 {
		raw := oldMessage("Counted", i)
		total += int64(len(raw))
		g.Add(t, []string{`\Inbox`}, raw, oldDay)
	}
	g.AddSpam(t, oldMessage("Spam", 9), oldDay)
	g.AddTrash(t, oldMessage("Trash", 10), oldDay)
	im := w.startGmail(w.asha, Options{})
	if im.EstimateCount != 6 || im.EstimateBytes != total {
		t.Errorf("estimate is All Mail alone, 6 messages and %d bytes: %+v", total, im)
	}
	if im.Host != "imap.gmail.com" || im.Port != 993 {
		t.Errorf("Gmail is always imap.gmail.com:993: %s:%d", im.Host, im.Port)
	}
}

// The start screen shows the estimate before anything is queued: a dry run
// signs in, counts, and writes no import.
func TestGmailDryRunEstimatesWithoutStarting(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 3 {
		gmailAdd(t, g, "Counted", i, []string{`\Inbox`})
	}
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.DryRun = true
	var im Import
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports", req, &im)
	if im.EstimateCount != 3 || im.EstimateBytes == 0 {
		t.Errorf("the dry run answers the estimate: %+v", im)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE mailbox_id = $1`, w.box(w.asha)); n != 0 {
		t.Errorf("a dry run queues nothing: %d imports", n)
	}
	// A wrong password is refused the same way, so the screen can say so.
	req.Password = "wrongwrongwrong1"
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceGmailRefused) {
		t.Errorf("a wrong app password in a dry run answers 400 with the sentence: %d %s", rec.Code, rec.Body)
	}
}

// The whole of a Gmail's source goes through the same writer: a second
// import of the same account adds nothing, and a catch up writes the new.
func TestGmailCatchUp(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 4 {
		gmailAdd(t, g, "Before", i, []string{`\Inbox`})
	}
	im := w.startGmail(w.asha, Options{})
	w.drain()
	gmailAdd(t, g, "Since", 50, []string{`\Inbox`, "Work"})
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 5 || got.Duplicates != 0 || got.Found != 5 {
		t.Errorf("catch up writes only the new one: %+v", got)
	}
	// The same account again, into another mailbox's copy: duplicates only
	// where the mailbox already has the message.
	im2 := w.startGmail(w.asha, Options{})
	w.drain()
	if got := w.row(im2.ID); got.Written != 0 || got.Duplicates != 5 {
		t.Errorf("a second import of the same mail writes nothing: %+v", got)
	}
}

// A message over the largest size is listed with its subject, read from the
// header alone.
func TestGmailTooLargeIsListed(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 4 {
		gmailAdd(t, g, "Small", i, []string{`\Inbox`})
	}
	head := oldMessage("A very large Gmail message", 99)
	big := append(append([]byte{}, head...), bytes.Repeat([]byte("x"), MaxMessageBytes+1-len(head))...)
	g.Add(t, []string{`\Inbox`}, big, oldDay.Add(30*time.Hour))
	im := w.startGmail(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.Written != 4 || got.TooLarge != 1 || got.State != StateDone {
		t.Fatalf("4 written, 1 too large: %+v", got)
	}
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	if len(out.Problems) != 1 || out.Problems[0].Subject != "A very large Gmail message" || out.Problems[0].Size != int64(len(big)) {
		t.Errorf("the problem has its subject and size: %+v", out.Problems)
	}
	if g.BodyBytes() > 5*1000 {
		t.Errorf("the oversized body was never downloaded: %d bytes read", g.BodyBytes())
	}
}

// IE-12: Google's daily limit pauses the import with the time it continues,
// and it continues then.
func TestGmailDailyLimitPauses(t *testing.T) {
	w, g := gmailWorld(t, false)
	w.svc.GmailDailyBytes = 1 << 20
	const size = 400 * 1024
	for i := range 5 {
		g.Add(t, []string{`\Inbox`}, sized("Heavy", i, size), oldDay.Add(time.Duration(i)*time.Hour))
	}
	im := w.startGmail(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	resume := w.now.Add(24 * time.Hour)
	if got.State != StatePaused || got.Written != 3 || got.ResumeAt == nil || !got.ResumeAt.Equal(resume) {
		t.Fatalf("paused after 3 (1.2 MB passes 1 MB), resuming 24 hours after the first byte: %+v", got)
	}
	if got.Sentence != SentenceGoogleLimit(resume) || !strings.HasPrefix(got.Sentence, "Paused by Google's daily limit, continues at ") {
		t.Errorf("the sentence says when: %q", got.Sentence)
	}
	// Nothing runs before the time.
	w.now = w.now.Add(23 * time.Hour)
	w.drain()
	if got := w.row(im.ID); got.State != StatePaused || got.Written != 3 {
		t.Fatalf("still paused an hour early: %+v", got)
	}
	w.now = resume.Add(time.Minute)
	w.drain()
	got = w.row(im.ID)
	if got.State != StateDone || got.Written != 5 || got.Duplicates != 0 {
		t.Errorf("it carries on by itself and writes the rest: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 5 {
		t.Errorf("the engine has %d messages, want 5", n)
	}
}

// The limit is Google's, per account: a second import of the same address
// finds the window already used.
func TestGmailDailyLimitIsPerAccount(t *testing.T) {
	w, g := gmailWorld(t, false)
	w.svc.GmailDailyBytes = 1 << 20
	const size = 400 * 1024
	for i := range 4 {
		g.Add(t, []string{`\Inbox`}, sized("Shared", i, size), oldDay.Add(time.Duration(i)*time.Hour))
	}
	first := w.startGmail(w.asha, Options{})
	second := w.startGmail(w.ravi, Options{})
	w.drain()
	a, b := w.row(first.ID), w.row(second.ID)
	if a.State != StatePaused || a.Written != 3 {
		t.Fatalf("the first stops at the limit: %+v", a)
	}
	if b.State != StatePaused || b.Written != 0 {
		t.Errorf("the second finds the window used up and writes nothing: %+v", b)
	}
	if a.ResumeAt == nil || b.ResumeAt == nil || !b.ResumeAt.Equal(*a.ResumeAt) {
		t.Errorf("the second resumes when the account's window ends: %v and %v", a.ResumeAt, b.ResumeAt)
	}
}

func TestGmailBandwidthAnswerPauses(t *testing.T) {
	w, g := gmailWorld(t, false)
	const size = 100 * 1024
	for i := range 5 {
		g.Add(t, []string{`\Inbox`}, sized("Bandwidth", i, size), oldDay.Add(time.Duration(i)*time.Hour))
	}
	g.BandwidthAfter(2 * size)
	im := w.startGmail(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	resume := w.now.Add(24 * time.Hour)
	if got.State != StatePaused || got.Written != 2 || got.ResumeAt == nil || !got.ResumeAt.Equal(resume) {
		t.Fatalf("Gmail's bandwidth answer pauses it for 24 hours: %+v", got)
	}
	if got.Sentence != SentenceGoogleLimit(resume) {
		t.Errorf("the same sentence: %q", got.Sentence)
	}
	g.BandwidthAfter(-1)
	w.now = resume.Add(time.Second)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 5 {
		t.Errorf("it carries on after 24 hours: %+v", got)
	}
}

// IE-13 in Gmail's words: a refused app password needs the person, keeps the
// cursor, and Resume with a working one writes only the rest.
func TestGmailRefusedAppPassword(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 10 {
		gmailAdd(t, g, "Refused", i, []string{`\Inbox`})
	}
	// A wrong password at the start is refused in the same words.
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.Password = "wrongwrongwrong1"
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceGmailRefused) {
		t.Fatalf("a wrong app password at the start answers 400 with the sentence: %d %s", rec.Code, rec.Body)
	}
	im := w.startGmail(w.asha, Options{})
	ctx, cancel := context.WithCancel(w.ctx())
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 4 {
			g.SetPassword("qrstuvwxyzabcdef")
			cancel()
		}
		return nil
	})
	if _, err := w.svc.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	if got := w.row(im.ID); got.State != StateNeedsYou || got.Written != 4 || got.Sentence != SentenceGmailRefused {
		t.Fatalf("needs you with Google's sentence after 4: %+v", got)
	}
	// Google shows the password as four groups; people paste it so.
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/resume",
		map[string]string{"password": "qrst uvwx yzab cdef"}, nil)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 10 || got.Duplicates != 0 {
		t.Errorf("Resume writes only the rest: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 10 {
		t.Errorf("the engine has %d messages, want 10", n)
	}
}

func TestGmailAppPasswordWithSpaces(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Spaced", 1, []string{`\Inbox`})
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.Password = "abcd efgh ijkl mnop"
	var im Import
	w.must(http.StatusCreated, w.asha, false, http.MethodPost, "/api/mail/imports", req, &im)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Errorf("an app password pasted in groups of four works: %+v", got)
	}
}

func TestGmailNeedsAnAddress(t *testing.T) {
	w, _ := gmailWorld(t, false)
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.Address = "not-an-address"
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an old address without @ answers 400: %d %s", rec.Code, rec.Body)
	}
}

// The labels to folders mapping on its own.
func TestGmailPlacement(t *testing.T) {
	cases := []struct {
		labels  []string
		roles   []string
		user    []string
		flagged bool
	}{
		{[]string{`\Inbox`}, []string{"inbox"}, nil, false},
		{nil, []string{"archive"}, nil, false},
		{[]string{`\Sent`, `\Inbox`}, []string{"inbox", "sent"}, nil, false},
		{[]string{`\Draft`}, []string{"drafts"}, nil, false},
		{[]string{`\Important`, "Category Updates"}, []string{"archive"}, nil, false},
		{[]string{`\Starred`, "Work"}, []string{"archive"}, []string{"Work"}, true},
		{[]string{"Work/2024", `\Inbox`}, []string{"inbox"}, []string{"Work/2024"}, false},
		{[]string{"a", "a"}, []string{"archive"}, []string{"a"}, false},
	}
	for _, c := range cases {
		p := gmailPlace(c.labels)
		if !slices.Equal(p.roles, c.roles) || !slices.Equal(p.user, c.user) || p.flagged != c.flagged {
			t.Errorf("%v: roles %v user %v flagged %v, want %v %v %v", c.labels, p.roles, p.user, p.flagged, c.roles, c.user, c.flagged)
		}
	}
}

func TestModifiedUTF7(t *testing.T) {
	cases := map[string]string{
		"Plain":          "Plain",
		"Caf&AOk-":       "Café",
		"A&-B":           "A&B",
		"&ZeVnLIqe-":     "日本語",
		"x &AOk-&AOk- y": "x éé y",
		"Broken&":        "Broken&",
	}
	for in, want := range cases {
		if got := decodeMUTF7(in); got != want {
			t.Errorf("decode %q = %q, want %q", in, got, want)
		}
	}
}

// Gmail's labels are mapped once for both of Gmail's sources: the same
// labels read over IMAP (X-GM-LABELS) and from a Takeout file
// (X-Gmail-Labels) give the same folders, in the same order, and the same
// star.
func TestGmailLabelsSameFromBothSources(t *testing.T) {
	cases := []struct {
		imap    []string
		takeout string
	}{
		{[]string{`\Inbox`}, "Inbox,Opened"},
		{nil, "Archived,Opened"},
		{[]string{`\Sent`, `\Inbox`}, "Sent,Inbox,Opened"},
		{[]string{`\Draft`}, "Drafts,Opened"},
		{[]string{`\Important`, "Category Updates"}, "Important,Category Updates,Opened"},
		{[]string{`\Starred`, "Work"}, "Starred,Work,Opened"},
		{[]string{"Work/2024", `\Inbox`, "Work"}, "Work/2024,Inbox,Work,Opened"},
		{[]string{"Clients, Acme", " Nested / Deep "}, `"Clients, Acme", Nested / Deep ,Opened`},
		{[]string{"a", "a", "a/"}, "a,a,a/,Opened"},
		{[]string{"[Imap]/Sent", `\Inbox`}, "[Imap]/Sent,Inbox,Opened"},
	}
	describe := func(list []sourceFolder) string {
		var out []string
		for _, f := range list {
			if f.role != "" {
				out = append(out, f.role)
			} else {
				out = append(out, strings.Join(f.path, "/"))
			}
		}
		return strings.Join(out, " + ")
	}
	for _, c := range cases {
		p := gmailPlace(c.imap)
		plan := takeoutPlan(c.takeout, Options{})
		if got, want := describe(plan.targets), describe(p.folders()); got != want {
			t.Errorf("%q from Takeout goes to %s, and %v over IMAP to %s", c.takeout, got, c.imap, want)
		}
		if starred := slices.Contains(plan.keywords, "$flagged"); starred != p.flagged {
			t.Errorf("%q starred %v from Takeout, %v over IMAP", c.takeout, starred, p.flagged)
		}
	}
	// The top folder is one name, whichever source made it.
	if got := describe(gmailPlace([]string{"Work"}).folders()); got != "archive + "+GmailFolder+"/Work" {
		t.Errorf("a user label goes under %q: %s", GmailFolder, got)
	}
}
