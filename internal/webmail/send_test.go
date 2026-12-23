package webmail

// Sending from TeamUp's screens against the real engine: MW-1, MW-4 to MW-6
// (.scratch/mail/spec.md section 4, .scratch/mail/stage-4-test-contract.md).

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MW-1: a new message reaches an outside address from the person's main
// address, signed with the domain's DKIM key.
func TestSendReachesOutsideSigned(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	to := outside("carol")
	subj := subject("Quarterly plan")
	sent := w.write(w.asha, DraftBody{To: []string{"Carol <" + to + ">"}, Subject: subj, HTML: "<p>Hello <b>Carol</b></p>"})
	if sent.ID == "" || sent.ThreadID == "" || sent.SentAt.IsZero() {
		t.Fatalf("the send answers the message's id, conversation and time: %+v", sent)
	}

	raw := pit.RawTo(to, subj)
	if !mailtest.HasDKIMSignature(t, raw, w.domainName) {
		t.Errorf("the message reached the outside unsigned by %s:\n%s", w.domainName, head(raw))
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	from, err := mail.ParseAddress(msg.Header.Get("From"))
	if err != nil || !strings.EqualFold(from.Address, w.address(w.asha)) || from.Name != "Asha Patel" {
		t.Errorf("the message is from Asha's main address with her name: %q", msg.Header.Get("From"))
	}
}

// head is the header block of a raw message.
func head(raw []byte) []byte {
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		return raw[:i]
	}
	return raw
}

// MW-1: what was sent is in the sender's Sent, read, and not a draft.
func TestSentIsInSent(t *testing.T) {
	w := newWorld(t)
	subj := subject("Sent copy")
	sent := w.write(w.asha, DraftBody{To: []string{outside("dan")}, Bcc: []string{outside("eve")}, Subject: subj, HTML: "<p>Kept</p>"})
	if got := w.folderOf(w.asha, sent.ID); got != "sent" {
		t.Fatalf("the sent message is in %q, want sent", got)
	}
	kw := w.keywords(w.asha, sent.ID)
	if !kw["$seen"] || kw["$draft"] {
		t.Errorf("the copy in Sent is read and no longer a draft: %v", kw)
	}
	page := w.threads(w.asha, "folder=sent")
	if _, ok := row(page, subj); !ok {
		t.Errorf("Sent lists the message: %+v", page.Threads)
	}
	if len(withSubject(w.inFolder(w.asha, "drafts"), subj)) != 0 {
		t.Errorf("nothing of it is left in Drafts")
	}
}

// MW-4: 26 MB of attachments is refused with the sentence, naming the
// largest, and nothing goes; 25 MB is sent.
func TestAttachmentLimit(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	const mb = 1 << 20
	big := w.attach(w.asha, mailtest.FakeAttachment("report.bin", 14*mb))
	small := w.attach(w.asha, mailtest.FakeAttachment("notes.bin", 12*mb))
	to := outside("frank")
	tooMuch := subject("Too much")
	d := w.draft(w.asha, DraftBody{To: []string{to}, Subject: tooMuch, Attachments: []Attached{small, big}})
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/send", nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("26 MB of attachments answered %d, want 413: %s", rec.Code, rec.Body)
	}
	var refusal struct {
		Error      string `json:"error"`
		Attachment string `json:"attachment"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
	if want := "Attachments can be 25 MB in all. Send report.bin as a Drive link instead."; refusal.Error != want || refusal.Attachment != "report.bin" {
		t.Errorf("the refusal is %+v, want %q naming report.bin", refusal, want)
	}
	if len(withSubject(w.inFolder(w.asha, "drafts"), tooMuch)) != 1 {
		t.Errorf("a refused draft stays in Drafts")
	}

	// One file over the limit is refused on upload, before the send.
	rec = w.upload(w.asha, mailtest.FakeAttachment("film.bin", 26*mb))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "Send film.bin as a Drive link instead.") {
		t.Errorf("a 26 MB upload answered %d: %s", rec.Code, rec.Body)
	}

	fits := w.attach(w.asha, mailtest.FakeAttachment("rest.bin", 13*mb))
	justRight := subject("Just right")
	w.write(w.asha, DraftBody{To: []string{to}, Subject: justRight, Attachments: []Attached{small, fits}})
	pit.To(to, justRight)
	if len(withSubject(w.inFolder(w.asha, "sent"), tooMuch)) != 0 {
		t.Errorf("the refused message was never sent")
	}
}

// MW-5: with a cap of 3, the fourth message sent from TeamUp in 24 hours is
// refused with the time it can send again, in the sender's zone, and nothing
// is submitted.
func TestDailyCapFromScreens(t *testing.T) {
	w := newWorld(t)
	w.setLimits(3, 26214400)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET timezone = 'Asia/Kolkata' WHERE id = $1`, w.asha); err != nil {
		t.Fatal(err)
	}
	to := outside("gita")
	for i := range 3 {
		w.write(w.asha, DraftBody{To: []string{to}, Subject: subject("Capped " + string(rune('a'+i)))})
		w.now = w.now.Add(time.Minute)
	}
	fourth := subject("Capped d")
	d := w.draft(w.asha, DraftBody{To: []string{to}, Subject: fourth})
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/send", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("the fourth send answered %d, want 429: %s", rec.Code, rec.Body)
	}
	// The first went at 09:00 UTC: 14:30 in Kolkata, a day later.
	if want := "You have sent 3 messages today, the most allowed. You can send again from 14:30."; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("the refusal is %s, want %q", rec.Body, want)
	}
	if len(withSubject(w.inFolder(w.asha, "sent"), fourth)) != 0 {
		t.Errorf("nothing was submitted")
	}
	if len(withSubject(w.inFolder(w.asha, "drafts"), fourth)) != 1 {
		t.Errorf("the refused message stays a draft")
	}

	// A day after the first, one place is free again.
	w.now = time.Date(2026, 12, 23, 9, 0, 30, 0, time.UTC)
	w.send(w.asha, d.ID)
}

// MW-6: a From the person may not send as is refused with 403, on saving and
// on sending.
func TestFromMustBeYours(t *testing.T) {
	w := newWorld(t)
	ravi := w.address(w.ravi)
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts", DraftBody{From: ravi, To: []string{outside("hal")}, Subject: subject("Not mine")})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "You cannot send from "+ravi+".") {
		t.Errorf("saving a draft from Ravi's address answered %d: %s", rec.Code, rec.Body)
	}

	// A draft a mail app wrote from somebody else's address is not sent either.
	subj := subject("Forged")
	drafts := ""
	folders, err := w.engine.Folders(w.ctx(), w.accountID(w.asha))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.Role == "drafts" {
			drafts = f.ID
		}
	}
	made, err := w.engine.CreateEmail(w.ctx(), w.accountID(w.asha), map[string]any{
		"mailboxIds": map[string]bool{drafts: true},
		"keywords":   map[string]bool{"$draft": true},
		"from":       []map[string]string{{"email": ravi}},
		"to":         []map[string]string{{"email": outside("hal")}},
		"subject":    subj,
		"bodyValues": map[string]any{"t": map[string]any{"value": "Hello"}},
		"textBody":   []map[string]string{{"partId": "t", "type": "text/plain"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+made.ID+"/send", nil)
	if rec.Code != http.StatusForbidden {
		t.Errorf("sending a draft from Ravi's address answered %d, want 403: %s", rec.Code, rec.Body)
	}
	if len(withSubject(w.inFolder(w.asha, "sent"), subj)) != 0 {
		t.Errorf("nothing was sent")
	}
}

// MW-6: the engine refuses the same over SMTP, for a mail app signed in with
// an app password.
func TestSMTPRefusesForeignFrom(t *testing.T) {
	w := newWorld(t)
	secret := w.appPassword(w.asha)
	err := mailtest.Submit(t, w.address(w.asha), secret, w.address(w.ravi), outside("ivy"), subject("Foreign from"))
	if err == nil {
		t.Fatal("submission took a message from Ravi's address signed in as Asha")
	}
	if !strings.Contains(err.Error(), "not allowed to send from") {
		t.Errorf("the refusal is %v", err)
	}
	if err := mailtest.Submit(t, w.address(w.asha), secret, w.address(w.asha), outside("ivy"), subject("Own from")); err != nil {
		t.Errorf("her own address is taken: %v", err)
	}
}
