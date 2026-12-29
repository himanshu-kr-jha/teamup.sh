package mailimport

// Slice 10b after review: how Gmail's refusals at sign-in are read, the
// parser's bounds, a message Gmail will not serve, a missing UIDNEXT, the
// start screen's limits and the room left in the mailbox.

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/mailimport/imaptest"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/ratelimit"
)

const gmailLimitAnswer = "[ALERT] Account exceeded command or bandwidth limits. (Failure)"

// IE-12 at sign-in: Gmail answers its daily limit to LOGIN once the person's
// own devices used it up. That is a pause of 24 hours, never a wrong password.
func TestGmailLimitAtSignInPauses(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 3 {
		gmailAdd(t, g, "Later", i, []string{`\Inbox`})
	}
	im := w.startGmail(w.asha, Options{})
	g.RefuseLogin(gmailLimitAnswer)
	w.drain()
	got := w.row(im.ID)
	resume := w.now.Add(24 * time.Hour)
	if got.State != StatePaused || got.ResumeAt == nil || !got.ResumeAt.Equal(resume) || got.Sentence != SentenceGoogleLimit(resume) {
		t.Fatalf("a limit answer at LOGIN pauses for 24 hours with Google's sentence: %+v", got)
	}
	// The window is the account's: another import of it waits as long.
	g.RefuseLogin("")
	other := w.startGmail(w.ravi, Options{}).ID
	g.RefuseLogin(gmailLimitAnswer)
	w.drain()
	if b := w.row(other); b.State != StatePaused || b.ResumeAt == nil || !b.ResumeAt.Equal(resume) || b.Written != 0 {
		t.Errorf("a second import of the account waits for the same window: %+v", b)
	}
	g.RefuseLogin("")
	w.now = resume.Add(time.Minute)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 3 {
		t.Errorf("it carries on by itself after the window: %+v", got)
	}
}

// Too many connections at once is Gmail's to settle: tried again with the
// backoff, not sent to the person for a new password.
func TestGmailBusyAtSignInTriesAgain(t *testing.T) {
	w, g := gmailWorld(t, false)
	gmailAdd(t, g, "Busy", 1, []string{`\Inbox`})
	im := w.startGmail(w.asha, Options{})
	g.RefuseLogin("[ALERT] Too many simultaneous connections. (Failure)")
	w.drain()
	got := w.row(im.ID)
	if got.State != StatePaused || got.ResumeAt == nil || got.ResumeAt.After(w.now.Add(time.Minute)) {
		t.Fatalf("a busy answer at LOGIN is tried again shortly: %+v", got)
	}
	if got.Sentence == SentenceGmailRefused {
		t.Errorf("a busy Gmail is not a refused app password: %q", got.Sentence)
	}
	g.RefuseLogin("")
	w.now = w.now.Add(time.Minute)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Errorf("it carries on once Gmail lets it in: %+v", got)
	}
}

// The start screen says the limit is used up, not that the password is wrong.
func TestGmailLimitAtSignInOnTheStartScreen(t *testing.T) {
	w, g := gmailWorld(t, false)
	g.RefuseLogin(gmailLimitAnswer)
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.DryRun = true
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), SentenceGmailRefused) ||
		!strings.Contains(rec.Body.String(), "daily limit") {
		t.Errorf("the start screen names Google's daily limit: %d %s", rec.Code, rec.Body)
	}
}

// pipeConn is a gmConn talking to a script: each command read gets answer.
func pipeConn(t *testing.T, answer string) *gmConn {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	go func() {
		br := bufio.NewReader(server)
		if _, err := br.ReadString('\n'); err != nil {
			return
		}
		_, _ = io.WriteString(server, answer)
	}()
	return &gmConn{conn: client, br: bufio.NewReaderSize(client, 64*1024)}
}

// A literal larger than the cap is never held: it is read past, and the
// message is known by the size it declared.
func TestGmailLiteralOverTheCapIsNotHeld(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 4096)
	c := pipeConn(t, fmt.Sprintf("* 1 FETCH (UID 7 BODY[] {%d}\r\n%s)\r\nG1 OK Success\r\n", len(big), big))
	c.maxLiteral = 1024
	var got []gmMessage
	if err := c.fetch("7", "UID BODY.PEEK[]", func(m gmMessage) error { got = append(got, m); return nil }); err != nil {
		t.Fatalf("the answer after the literal is still read: %v", err)
	}
	if len(got) != 1 || got[0].uid != 7 || got[0].body != nil || got[0].over != int64(len(big)) {
		t.Fatalf("the body is not kept, its size is: %+v", got)
	}
}

// Lines, atoms and nesting are bounded, so a broken answer cannot grow
// without end.
func TestGmailParserBounds(t *testing.T) {
	long := strings.Repeat("a", gmMaxToken+10)
	c := pipeConn(t, "* 1 FETCH (UID 1 X-GM-MSGID "+long+")\r\nG1 OK Success\r\n")
	if err := c.fetch("1", "UID", func(gmMessage) error { return nil }); err == nil {
		t.Error("an atom over the bound is refused")
	}
	c = pipeConn(t, "* OK "+long+"\r\nG1 OK Success\r\n")
	if _, err := c.cmd("NOOP", nil); err == nil {
		t.Error("a status line over the bound is refused")
	}
	deep := strings.Repeat("(", gmMaxDepth+5) + strings.Repeat(")", gmMaxDepth+5)
	c = pipeConn(t, "* 1 FETCH (UID 1 X "+deep+")\r\nG1 OK Success\r\n")
	if err := c.fetch("1", "UID", func(gmMessage) error { return nil }); err == nil {
		t.Error("nesting over the bound is refused")
	}
}

// A body far larger than Gmail said is not held whole: it is listed as too
// large, with its subject, and the rest are written.
func TestGmailUnderstatedBodyIsListed(t *testing.T) {
	w, g := gmailWorld(t, false)
	w.svc.maxLiteral = 32 * 1024
	gmailAdd(t, g, "Small one", 1, []string{`\Inbox`})
	g.Add(t, []string{`\Inbox`}, sized("Larger than it said", 2, 100*1024), oldDay.Add(2*time.Hour))
	gmailAdd(t, g, "Small two", 3, []string{`\Inbox`})
	g.UnderstateSizes(true)
	im := w.startGmail(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 2 || got.TooLarge != 1 {
		t.Fatalf("2 written, 1 too large: %+v", got)
	}
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	if len(out.Problems) != 1 || out.Problems[0].Subject != "Larger than it said" || out.Problems[0].Size < 100*1024 {
		t.Errorf("listed with its subject and real size: %+v", out.Problems)
	}
}

// A message Gmail will not serve is tried a few times, then listed as
// unreadable, and the import goes on past it.
func TestGmailUnservableMessageIsSkipped(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 3 {
		gmailAdd(t, g, "Served", i, []string{`\Inbox`})
	}
	g.Withhold(2, true)
	im := w.startGmail(w.asha, Options{})
	for range 5 {
		w.drain()
		w.now = w.now.Add(time.Hour)
	}
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 2 || got.Unreadable != 1 {
		t.Fatalf("2 written and the unservable one listed: %+v", got)
	}
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	if len(out.Problems) != 1 || out.Problems[0].Reason != ProblemUnreadable {
		t.Errorf("the problem says unreadable: %+v", out.Problems)
	}
}

// Without UIDNEXT the run still reads every message, and a catch up the new.
func TestGmailWithoutUIDNext(t *testing.T) {
	w, g := gmailWorld(t, false)
	for i := range 3 {
		gmailAdd(t, g, "No next", i, []string{`\Inbox`})
	}
	g.OmitUIDNext(true)
	im := w.startGmail(w.asha, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 3 {
		t.Fatalf("every message read without UIDNEXT: %+v", got)
	}
	gmailAdd(t, g, "No next, later", 9, []string{`\Inbox`})
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 4 || got.Duplicates != 0 {
		t.Errorf("catch up writes only the new one: %+v", got)
	}
}

// The address and password go into the LOGIN line itself: a line end, a
// control character or a non-ASCII one is refused before Gmail is asked.
func TestGmailRefusesControlCharacters(t *testing.T) {
	w, g := gmailWorld(t, false)
	for _, c := range []struct{ address, password string }{
		{imaptest.GmailUser + "\r\nG9 LOGOUT", imaptest.GmailPassword},
		{imaptest.GmailUser, "abcdefgh\x00ijklmnop"},
		{imaptest.GmailUser, "abcdefghijklmnöp"},
	} {
		req := w.gmailRequest(w.box(w.asha), Options{})
		req.Address, req.Password, req.DryRun = c.address, c.password, true
		if rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req); rec.Code != http.StatusBadRequest {
			t.Errorf("%q / %q answers 400: %d %s", c.address, c.password, rec.Code, rec.Body)
		}
	}
	if n := g.LoginAttempts(); n != 0 {
		t.Errorf("Gmail was never asked: %d LOGINs", n)
	}
}

// Google counts its limit per account however the address is written.
func TestGmailWindowIsPerAccount(t *testing.T) {
	for in, want := range map[string]string{
		"First.Last+old@googlemail.com": "firstlast@gmail.com",
		" firstlast@GMAIL.com ":         "firstlast@gmail.com",
		"First.Last@acme.example":       "first.last@acme.example",
	} {
		if got := windowKey(in); got != want {
			t.Errorf("windowKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// Signing in is a password check: the start screen's sign-ins are limited per
// person and per old address, dry runs included, and a dry run is audited.
func TestGmailStartIsRateLimited(t *testing.T) {
	w, _ := gmailWorld(t, false)
	w.svc.SetLimiter(ratelimit.New(nil, zerolog.Nop()))
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.DryRun = true
	for i := range startLimit.N {
		if rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req); rec.Code != http.StatusOK {
			t.Fatalf("dry run %d answers 200: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	if rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req); rec.Code != http.StatusTooManyRequests {
		t.Errorf("one more than the limit answers 429: %d %s", rec.Code, rec.Body)
	}
	theirs := w.gmailRequest(w.box(w.ravi), Options{})
	theirs.DryRun = true
	if rec := w.raw(w.ravi, false, http.MethodPost, "/api/mail/imports", theirs); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the same old address from somebody else is limited too: %d %s", rec.Code, rec.Body)
	}
	theirs.Address = "someone.else@gmail.test"
	if rec := w.raw(w.ravi, false, http.MethodPost, "/api/mail/imports", theirs); rec.Code == http.StatusTooManyRequests {
		t.Errorf("another person with another address is not limited: %d", rec.Code)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.import_counted'`, w.org.ID); n != startLimit.N {
		t.Errorf("every dry run that signed in is audited: %d", n)
	}
}

// The estimate says how much room the mailbox has, so the screen can warn
// when the old mail will not fit.
func TestGmailEstimateSaysTheRoom(t *testing.T) {
	w, g := gmailWorld(t, false)
	q := quota.NewService(w.pool)
	w.svc.SetRoom(q)
	gmailAdd(t, g, "Counted", 1, []string{`\Inbox`})
	const limit = 5 << 30
	if _, err := w.pool.Exec(w.ctx(), `INSERT INTO storage_quotas (org_id, user_id, quota_bytes) VALUES ($1, $2, $3)`,
		w.org.ID, w.asha, int64(limit)); err != nil {
		t.Fatal(err)
	}
	used, err := q.Used(w.ctx(), w.org.ID, w.asha)
	if err != nil {
		t.Fatal(err)
	}
	req := w.gmailRequest(w.box(w.asha), Options{})
	req.DryRun = true
	var im Import
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports", req, &im)
	if im.FreeBytes == nil || *im.FreeBytes != limit-used {
		t.Errorf("the estimate carries the room left, %d: %v", limit-used, im.FreeBytes)
	}
}
