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
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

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

// milterAt puts the milter at addr (as the engine reaches it) in front of
// the engine for mail from domain alone. Only inside WithServerSettings,
// which takes it away.
func (w *world) milterAt(addr, domain string) {
	w.t.Helper()
	if _, err := w.engine.AddMilter(w.ctx(), addr, "sender_domain == '"+domain+"'"); err != nil {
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
	rec = w.upload(w.asha, mailtest.Attachment{Name: "figures.csv", Data: []byte("quarter,total\nQ4,1200\n")})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("with the scanner down the upload answered %d, want 503: %s", rec.Code, rec.Body)
	}
	r = readRefusal(t, rec.Body.Bytes())
	if r.Error != SentenceFileScannerDown || r.Code != apperrors.CodeScannerUnavailable {
		t.Errorf("the refusal is %+v, want %q", r, SentenceFileScannerDown)
	}
	// The browser test of the composer's Retry answers with this same body
	// (web/e2e/fixtures/mail-upload-scanner-down.json), so it is the server's.
	fixture, err := os.ReadFile("../../web/e2e/fixtures/mail-upload-scanner-down.json")
	if err != nil {
		t.Fatal(err)
	}
	var want503, got503 map[string]any
	if err := json.Unmarshal(fixture, &want503); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got503); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got503, want503) {
		t.Errorf("the 503 is\n %v\nand the browser test's fixture\n %v", got503, want503)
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

// sends is how many sends count under the person's daily cap.
func (w *world) sends(user uuid.UUID) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_sends WHERE mailbox_id = $1`, w.box(user)).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// forwardOf makes a forward of a message in Asha's mailbox, to somebody
// outside, as the composer does, and answers the draft and the address.
func (w *world) forwardOf(id string) (Draft, string) {
	w.t.Helper()
	var start ComposeStart
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+id+"&mode=forward", nil, &start)
	dan := outside("dan")
	return w.draft(w.asha, DraftBody{To: []string{dan}, Subject: start.Subject, HTML: start.HTML, ForwardOf: start.ForwardOf, Attachments: start.Attachments}), dan
}

// sendRefused sends a draft that has to be refused with status, and answers
// the refusal.
func (w *world) sendRefused(id string, status int) refusal {
	w.t.Helper()
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+id+"/send", nil)
	if rec.Code != status {
		w.t.Fatalf("the send answered %d, want %d: %s", rec.Code, status, rec.Body)
	}
	return readRefusal(w.t, rec.Body.Bytes())
}

// stayedDraft says the refused message is still in Drafts, once, nothing is
// in Sent, nothing counts under the daily cap and nothing reached Mailpit.
func (w *world) stayedDraft(pit *mailtest.Mailbox, subject, to string) {
	w.t.Helper()
	if n := len(withSubject(w.inFolder(w.asha, "drafts"), subject)); n != 1 {
		w.t.Errorf("the message is still in Drafts, once: %d", n)
	}
	if n := len(withSubject(w.inFolder(w.asha, "sent"), subject)); n != 0 {
		w.t.Errorf("nothing is in Sent: %d", n)
	}
	if n := w.sends(w.asha); n != 0 {
		w.t.Errorf("a refused send gives its place under the daily cap back: %d counted", n)
	}
	time.Sleep(2 * time.Second)
	if n := pit.Count(to, subject); n != 0 {
		w.t.Errorf("the refused message reached Mailpit (%d)", n)
	}
}

// AV-13: a forward keeping an infected attachment of a message delivered
// before the milter was configured is not scanned by Go as it is written;
// the milter refuses it at sending, Go then finds which attachment it was,
// and the forward stays in Drafts with the sentence naming the attachment
// and the virus. Nothing reaches Mailpit.
func TestForwardWithVirusStaysDraft(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	fake := &virusscantest.Fake{}
	w.svc.SetScanner(fake)
	w.svc.SetMilter(true)
	mailtest.WithServerSettings(t, w.engine, func() {
		// Delivered under the lock too, so no milter of another test,
		// scanning everything, refuses it on the way in.
		subj := subject("A file for you")
		mailtest.DeliverMsg(t, mailtest.Msg{From: outside("bob"), To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham,
			Attach: []mailtest.Attachment{{Name: "eicar.zip", Data: virusscantest.EICARZip()}}})
		got := w.arrived(w.asha, subj)

		w.milterAt(virusscantest.Milter(t), w.domainName)
		d, dan := w.forwardOf(got.ID)
		if len(d.Attachments) != 1 || d.Attachments[0].Name != "eicar.zip" {
			t.Fatalf("the forward keeps eicar.zip: %+v", d.Attachments)
		}
		if fake.Streams() != 0 {
			t.Errorf("Go does not scan a forward's attachments as it is written: %d scans", fake.Streams())
		}
		r := w.sendRefused(d.ID, http.StatusUnprocessableEntity)
		if want := "Not sent: eicar.zip carries a virus (" + virusscantest.Signature + ")."; r.Error != want || r.Code != apperrors.CodeInfected {
			t.Errorf("the refusal is %+v, want %q", r, want)
		}
		if fake.Streams() != 1 {
			t.Errorf("after the refusal, the one attachment is scanned to name it: %d scans", fake.Streams())
		}
		w.stayedDraft(pit, d.Subject, dan)
	})
}

// AV-13: the milter does not say which part carries the virus. With several
// attachments the one Go finds it in is named; a virus in the message's own
// text, with no attachment, is said of the message.
func TestRefusedSendNamesTheAttachment(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	w.svc.SetScanner(&virusscantest.Fake{})
	w.svc.SetMilter(true)
	mailtest.WithServerSettings(t, w.engine, func() {
		subj := subject("Two files for you")
		mailtest.DeliverMsg(t, mailtest.Msg{From: outside("bob"), To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham,
			Attach: []mailtest.Attachment{{Name: "notes.txt", Data: []byte("Plain notes.\n")}, {Name: "eicar.zip", Data: virusscantest.EICARZip()}}})
		got := w.arrived(w.asha, subj)

		w.milterAt(virusscantest.Milter(t), w.domainName)
		d, dan := w.forwardOf(got.ID)
		if len(d.Attachments) != 2 {
			t.Fatalf("the forward keeps both files: %+v", d.Attachments)
		}
		r := w.sendRefused(d.ID, http.StatusUnprocessableEntity)
		if want := "Not sent: eicar.zip carries a virus (" + virusscantest.Signature + ")."; r.Error != want {
			t.Errorf("the second attachment is named: %q, want %q", r.Error, want)
		}
		w.stayedDraft(pit, d.Subject, dan)

		kim := outside("kim")
		own := subject("The string itself")
		text := w.draft(w.asha, DraftBody{To: []string{kim}, Subject: own, HTML: "<p>" + string(virusscantest.EICAR()) + "</p>"})
		r = w.sendRefused(text.ID, http.StatusUnprocessableEntity)
		if want := "Not sent: this message carries a virus (" + virusscantest.Signature + ")."; r.Error != want || r.Code != apperrors.CodeInfected {
			t.Errorf("a virus in the text is said of the message: %+v, want %q", r, want)
		}
		w.stayedDraft(pit, own, kim)
	})
}

// AV-13: with the milter not answering, a clean draft is refused at sending
// with words, kept in Drafts, and nothing reaches Mailpit; the place under
// the daily cap is given back. Proves the engine's answer: forbiddenToSend,
// "Server rejected DATA: 451 4.3.5 ..." (V-27). Without a milter configured
// on this server, the same 451 is not taken for the virus scanner.
func TestSendWhileMilterDownStaysDraft(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	mailtest.WithServerSettings(t, w.engine, func() {
		addr := virusscantest.Milter(t)
		host, p, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		port, _ := strconv.Atoi(p)
		w.milterAt(net.JoinHostPort(host, strconv.Itoa(port+1)), w.domainName)
		dan := outside("dan")
		subj := subject("While the scanner is down")
		d := w.draft(w.asha, DraftBody{To: []string{dan}, Subject: subj, HTML: "<p>Hello.</p>"})

		w.svc.SetMilter(false)
		rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/send", nil)
		if r := readRefusal(t, rec.Body.Bytes()); rec.Code == http.StatusOK || r.Code == apperrors.CodeScannerUnavailable {
			t.Errorf("without a milter of its own, the server does not blame the scanner: %d %+v", rec.Code, r)
		}

		w.svc.SetMilter(true)
		r := w.sendRefused(d.ID, http.StatusServiceUnavailable)
		if r.Error != SentenceMailScannerDown || r.Code != apperrors.CodeScannerUnavailable {
			t.Errorf("the refusal is %+v, want %q", r, SentenceMailScannerDown)
		}
		w.stayedDraft(pit, subj, dan)
	})
}

// AV-13: with the milter answering but clamd behind it not (clamav-milter's
// OnFail Defer, a temporary failure at the end of the body), sending is
// refused with the same words and the draft kept.
func TestSendWhileClamdDownStaysDraft(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	w.svc.SetMilter(true)
	deferring := virusscantest.StartDeferringMilter(t)
	mailtest.WithServerSettings(t, w.engine, func() {
		w.milterAt(deferring.Addr(mailtest.Environment(t).HookHost), w.domainName)
		dan := outside("dan")
		subj := subject("While clamd is down")
		d := w.draft(w.asha, DraftBody{To: []string{dan}, Subject: subj, HTML: "<p>Hello.</p>"})
		r := w.sendRefused(d.ID, http.StatusServiceUnavailable)
		if r.Error != SentenceMailScannerDown || r.Code != apperrors.CodeScannerUnavailable {
			t.Errorf("the refusal is %+v, want %q", r, SentenceMailScannerDown)
		}
		if deferring.Deferred() == 0 {
			t.Errorf("the message reached the milter, which deferred it")
		}
		w.stayedDraft(pit, subj, dan)
	})
}
