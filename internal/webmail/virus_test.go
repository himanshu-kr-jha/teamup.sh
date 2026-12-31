package webmail

// AV-13: the composer scans each attachment as it is added, and a send the
// milter refuses stays a draft with words (.scratch/mail/spec.md, section 11;
// .scratch/mail/stage-11-test-contract.md). The milter is put in front of the
// engine by the tests themselves, inside WithServerSettings, scoped to the
// test's own domain, so no other package's mail meets it.

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// refusal is the JSON of a refused request.
type refusal struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Filename  string `json:"filename"`
	Signature string `json:"signature"`
}

func readRefusal(t *testing.T, body []byte) refusal {
	t.Helper()
	var r refusal
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("read the refusal %s: %v", body, err)
	}
	return r
}

// blocks is how many virus_blocks rows the organization has from source,
// with signature.
func (w *world) blocks(source, signature string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM virus_blocks WHERE org_id = $1 AND source = $2 AND signature IS NOT DISTINCT FROM $3`,
		w.org.ID, source, signature).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// milterFor puts the test services' milter (or a closed port beside it,
// when closed) in front of the engine for mail from domain alone. Only
// inside WithServerSettings, which takes it away.
func (w *world) milterFor(domain string, closed bool) {
	w.t.Helper()
	addr := virusscantest.Milter(w.t)
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		w.t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	if closed {
		port++
	}
	if _, err := w.engine.AddMilter(w.ctx(), net.JoinHostPort(host, strconv.Itoa(port)), "sender_domain == '"+domain+"'"); err != nil {
		w.t.Fatalf("put the milter in front of the engine: %v", err)
	}
}

// AV-13: eicar.zip uploaded to a draft is refused naming it and the virus,
// counted as a block from the composer; a clean file is still taken. With
// the scanner not answering, the upload is refused with words. The real
// clamd here, so the wiring is proven end to end once.
func TestComposerRefusesInfectedAttachment(t *testing.T) {
	w := newWorld(t)
	w.svc.SetScanner(virusscantest.Clamd(t))

	rec := w.upload(w.asha, mailtest.Attachment{Name: "eicar.zip", Data: virusscantest.EICARZip()})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("eicar.zip answered %d, want 422: %s", rec.Code, rec.Body)
	}
	r := readRefusal(t, rec.Body.Bytes())
	want := "eicar.zip carries a virus (" + virusscantest.Signature + ") and was not added."
	if r.Error != want || r.Code != apperrors.CodeInfected || r.Filename != "eicar.zip" {
		t.Errorf("the refusal is %+v, want %q, code %s, filename eicar.zip", r, want, apperrors.CodeInfected)
	}
	if n := w.blocks("compose", virusscantest.Signature); n != 1 {
		t.Errorf("one block from the composer is counted, got %d", n)
	}

	clean := w.attach(w.asha, mailtest.Attachment{Name: "notes.txt", Data: []byte("Nothing to see here.\n")})
	if clean.BlobID == "" || clean.Size != int64(len("Nothing to see here.\n")) {
		t.Errorf("a clean file is taken: %+v", clean)
	}

	fake := &virusscantest.Fake{}
	fake.Down(true)
	w.svc.SetScanner(fake)
	rec = w.upload(w.asha, mailtest.Attachment{Name: "notes.txt", Data: []byte("Still nothing.\n")})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("with the scanner down the upload answered %d, want 503: %s", rec.Code, rec.Body)
	}
	r = readRefusal(t, rec.Body.Bytes())
	if r.Error != SentenceFileScannerDown || r.Code != apperrors.CodeScannerUnavailable {
		t.Errorf("the refusal is %+v, want %q", r, SentenceFileScannerDown)
	}
	if n := w.blocks("compose", virusscantest.Signature); n != 1 {
		t.Errorf("a scanner that is down blocks nothing: %d blocks", n)
	}
}

// AV-13: a Drive file stored before stage 11 that carries EICAR is refused
// when it is attached from Drive, with the same sentence.
func TestComposerRefusesInfectedDriveFile(t *testing.T) {
	w := newWorld(t)
	d := w.withDrive()
	item := w.driveFile(d, w.asha, "eicar.zip", virusscantest.EICARZip())
	fake := &virusscantest.Fake{}
	w.svc.SetScanner(fake)

	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/uploads/drive", map[string]any{"itemId": item})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("the infected Drive file answered %d, want 422: %s", rec.Code, rec.Body)
	}
	r := readRefusal(t, rec.Body.Bytes())
	if want := "eicar.zip carries a virus (" + virusscantest.Signature + ") and was not added."; r.Error != want || r.Code != apperrors.CodeInfected {
		t.Errorf("the refusal is %+v, want %q", r, want)
	}
	if fake.Streams() != 1 {
		t.Errorf("the file was scanned once, got %d", fake.Streams())
	}
	if n := w.blocks("compose", virusscantest.Signature); n != 1 {
		t.Errorf("one block from the composer is counted, got %d", n)
	}
}

// AV-13: a forward keeping an infected attachment of a message delivered
// before the milter was configured is not scanned by Go; the milter refuses
// it at sending, and the forward stays in Drafts with the sentence naming
// the attachment and the virus. Nothing reaches Mailpit.
func TestForwardWithVirusStaysDraft(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	w.svc.SetScanner(&virusscantest.Fake{})
	subj := subject("A file for you")
	mailtest.DeliverMsg(t, mailtest.Msg{From: outside("bob"), To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham,
		Attach: []mailtest.Attachment{{Name: "eicar.zip", Data: virusscantest.EICARZip()}}})
	got := w.arrived(w.asha, subj)

	mailtest.WithServerSettings(t, w.engine, func() {
		w.milterFor(w.domainName, false)
		var start ComposeStart
		w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+got.ID+"&mode=forward", nil, &start)
		if len(start.Attachments) != 1 || start.Attachments[0].Name != "eicar.zip" {
			t.Fatalf("the forward keeps eicar.zip: %+v", start.Attachments)
		}
		dan := outside("dan")
		d := w.draft(w.asha, DraftBody{To: []string{dan}, Subject: start.Subject, HTML: start.HTML, ForwardOf: start.ForwardOf, Attachments: start.Attachments})
		rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/send", nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("the forward answered %d, want 422: %s", rec.Code, rec.Body)
		}
		r := readRefusal(t, rec.Body.Bytes())
		if want := "Not sent: eicar.zip carries a virus (" + virusscantest.Signature + ")."; r.Error != want || r.Code != apperrors.CodeInfected {
			t.Errorf("the refusal is %+v, want %q", r, want)
		}
		if n := len(withSubject(w.inFolder(w.asha, "drafts"), start.Subject)); n != 1 {
			t.Errorf("the forward is still in Drafts, once: %d", n)
		}
		if n := len(withSubject(w.inFolder(w.asha, "sent"), start.Subject)); n != 0 {
			t.Errorf("nothing is in Sent: %d", n)
		}
		time.Sleep(2 * time.Second)
		if n := pit.Count(dan, start.Subject); n != 0 {
			t.Errorf("the refused forward reached Mailpit (%d)", n)
		}
	})
}

// AV-13: with the milter not answering, a clean draft is refused at sending
// with words, kept in Drafts, and nothing reaches Mailpit; the place under
// the daily cap is given back. Proves the engine's answer: forbiddenToSend,
// "Server rejected DATA: 451 4.3.5 ..." (V-27).
func TestSendWhileMilterDownStaysDraft(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	mailtest.WithServerSettings(t, w.engine, func() {
		w.milterFor(w.domainName, true)
		dan := outside("dan")
		subj := subject("While the scanner is down")
		d := w.draft(w.asha, DraftBody{To: []string{dan}, Subject: subj, HTML: "<p>Hello.</p>"})
		rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/send", nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("the send answered %d, want 503: %s", rec.Code, rec.Body)
		}
		r := readRefusal(t, rec.Body.Bytes())
		if r.Error != SentenceMailScannerDown || r.Code != apperrors.CodeScannerUnavailable {
			t.Errorf("the refusal is %+v, want %q", r, SentenceMailScannerDown)
		}
		if n := len(withSubject(w.inFolder(w.asha, "drafts"), subj)); n != 1 {
			t.Errorf("the draft is still in Drafts, once: %d", n)
		}
		var sends int
		if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_sends WHERE mailbox_id = $1`, w.box(w.asha)).Scan(&sends); err != nil {
			t.Fatal(err)
		}
		if sends != 0 {
			t.Errorf("a refused send does not count under the daily cap: %d", sends)
		}
		time.Sleep(2 * time.Second)
		if n := pit.Count(dan, subj); n != 0 {
			t.Errorf("the refused message reached Mailpit (%d)", n)
		}
	})
}
