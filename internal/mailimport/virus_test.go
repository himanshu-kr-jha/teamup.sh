package mailimport

// AV-14: an import scans every message before it is written, since
// Email/import passes no milter (V-29); an infected one is skipped and
// listed, and while the scanner does not answer the import pauses and
// carries on by itself (.scratch/mail/spec.md, section 11, "Imports";
// .scratch/mail/stage-11-test-contract.md).

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

func (w *world) problems(user uuid.UUID, id uuid.UUID) []Problem {
	w.t.Helper()
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, user, false, http.MethodGet, "/api/mail/imports/"+id.String()+"/problems", nil, &out)
	return out.Problems
}

func TestImportSkipsInfected(t *testing.T) {
	w := newWorld(t)
	// The real clamd here, so an import's scan is proven end to end once;
	// it is counted through a Fake in the other tests.
	w.svc.SetScanner(virusscantest.Clamd(t))
	w.fill("INBOX", "Clean", 4)
	virus := virusscantest.EICARMessage("eicar.zip", virusscantest.EICARZip())
	at := oldDay.Add(30 * time.Hour)
	w.imap.Add(t, "INBOX", virus, at)

	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 4 || got.Infected != 1 || got.Sentence != "Done, 1 message not copied" {
		t.Fatalf("4 written, 1 infected, done: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 4 {
		t.Errorf("the engine holds the 4 clean messages, got %d", n)
	}
	if n := len(w.bySubject(w.asha, "A file for you")); n != 0 {
		t.Errorf("the infected message is not in the mailbox (%d)", n)
	}
	list := w.problems(w.asha, im.ID)
	if len(list) != 1 {
		t.Fatalf("one problem: %+v", list)
	}
	p := list[0]
	if p.Reason != ProblemInfected || p.Signature != virusscantest.Signature || p.Folder != "INBOX" || p.Subject != "A file for you" ||
		p.Size != int64(len(virus)) || p.ReceivedAt == nil || !p.ReceivedAt.Equal(at) {
		t.Errorf("the problem has reason infected, the signature, folder, date, size and subject: %+v", p)
	}
	if p.Sentence != "Not copied: it carries a virus ("+virusscantest.Signature+")." {
		t.Errorf("the report's words: %q", p.Sentence)
	}
	var blocks int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM virus_blocks WHERE org_id = $1 AND source = 'mail_import' AND signature = $2`,
		w.org.ID, virusscantest.Signature).Scan(&blocks); err != nil {
		t.Fatal(err)
	}
	if blocks != 1 {
		t.Errorf("one block from an import is counted, got %d", blocks)
	}

	// Again: nothing new is written, the infected one is listed again, and
	// only it is scanned again (a duplicate never is).
	fake := &virusscantest.Fake{}
	w.svc.SetScanner(fake)
	again := w.startIMAP(w.asha, Options{})
	w.drain()
	got = w.row(again.ID)
	if got.State != StateDone || got.Written != 0 || got.Duplicates != 4 || got.Infected != 1 {
		t.Fatalf("run again: 0 written, 4 duplicates, 1 infected: %+v", got)
	}
	if list := w.problems(w.asha, again.ID); len(list) != 1 || list[0].Reason != ProblemInfected {
		t.Errorf("the infected message is listed again: %+v", list)
	}
	if fake.Streams() != 1 {
		t.Errorf("only the infected message is scanned again, got %d scans", fake.Streams())
	}
	if n := len(w.engineEmails(w.asha)); n != 4 {
		t.Errorf("the engine still holds 4, got %d", n)
	}
}

func TestImportPausesWhileScannerDown(t *testing.T) {
	w := newWorld(t)
	fake := &virusscantest.Fake{}
	w.svc.SetScanner(fake)
	w.fill("INBOX", "Waiting", 5)
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 2 {
			fake.Down(true)
		}
		return nil
	})
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StatePaused || got.Sentence != SentenceScannerDown || got.ResumeAt == nil {
		t.Fatalf("paused with %q and a time to carry on: %+v", SentenceScannerDown, got)
	}
	if n := len(w.engineEmails(w.asha)); n != 2 {
		t.Errorf("the engine holds the 2 written before the scanner stopped, got %d", n)
	}
	// Still down when it is due again: still paused, nothing written
	// unscanned, never given up on.
	w.svc.SetAfterEngine(nil)
	for range 3 {
		w.now = got.ResumeAt.Add(time.Second)
		w.drain()
		got = w.row(im.ID)
		if got.State != StatePaused || got.Sentence != SentenceScannerDown {
			t.Fatalf("while the scanner is down the import stays paused: %+v", got)
		}
	}
	if n := len(w.engineEmails(w.asha)); n != 2 {
		t.Errorf("nothing is written unscanned, got %d", n)
	}

	fake.Down(false)
	w.now = got.ResumeAt.Add(time.Second)
	w.drain()
	got = w.row(im.ID)
	if got.State != StateDone || got.Written != 5 {
		t.Fatalf("with the scanner back, the next run writes the rest: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 5 {
		t.Errorf("the engine holds all 5, got %d", n)
	}
	if fake.Streams() != 5 {
		t.Errorf("each message was scanned once, got %d", fake.Streams())
	}
}

// AV-14: waiting for the scanner never counts toward the failures that end
// an import: past maxFailures waits, it is still paused, its failures are
// still 0, and with the scanner back it finishes.
func TestScannerWaitsNeverFailImport(t *testing.T) {
	w := newWorld(t)
	fake := &virusscantest.Fake{}
	fake.Down(true)
	w.svc.SetScanner(fake)
	w.fill("INBOX", "Patient", 2)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	for i := range maxFailures + 5 {
		if got.State != StatePaused || got.Sentence != SentenceScannerDown || got.ResumeAt == nil {
			t.Fatalf("wait %d: still paused for the scanner: %+v", i, got)
		}
		if d := got.ResumeAt.Sub(w.now); d != ScannerRetry {
			t.Errorf("wait %d: tried again in %v, want %v", i, d, ScannerRetry)
		}
		w.now = got.ResumeAt.Add(time.Second)
		w.drain()
		got = w.row(im.ID)
	}
	if n := w.count(`SELECT failures FROM mail_imports WHERE id = $1`, im.ID); n != 0 {
		t.Errorf("the scanner's waits are not failures: %d", n)
	}
	fake.Down(false)
	w.now = got.ResumeAt.Add(time.Second)
	w.drain()
	if got = w.row(im.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("with the scanner back it finishes: %+v", got)
	}
}
