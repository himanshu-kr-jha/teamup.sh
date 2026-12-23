package webmail

// What the review of stage 4 found, each against the real engine: Bcc kept
// out of what recipients get, the cap under two sends at once, a forward
// with an attachment taken off, Reply-To, a reopened draft saved twice,
// attachments and originals that are not the mailbox's own, and Drive files
// the writer cannot see.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// Bcc: the people on Bcc get the message, and nobody who gets it can see
// them; the engine is what leaves them out, so it is read from Mailpit.
func TestBccNotDelivered(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	to, hidden := outside("joe"), outside("kay")
	subj := subject("Quiet copy")
	w.write(w.asha, DraftBody{To: []string{to}, Bcc: []string{hidden}, Subject: subj, HTML: "<p>Hi</p>"})
	raw := string(pit.RawTo(to, subj))
	// Mailpit puts a Bcc line of its own above everything for recipients
	// only the envelope named; what the engine sent starts at Return-Path.
	sent := raw
	if i := strings.Index(raw, "Return-Path:"); i >= 0 {
		sent = raw[i:]
	}
	if strings.Contains(strings.ToLower(sent), strings.ToLower(hidden)) {
		t.Errorf("the Bcc address is in what recipients receive:\n%s", head([]byte(sent)))
	}
	got := withSubject(w.inFolder(w.asha, "sent"), subj)
	if len(got) != 1 {
		t.Fatalf("Sent holds the message: %+v", got)
	}
	copies, err := w.engine.Drafts(w.ctx(), w.accountID(w.asha), []string{got[0].ID})
	if err != nil || len(copies) != 1 || len(copies[0].Bcc) != 1 || !strings.EqualFold(copies[0].Bcc[0].Email, hidden) {
		t.Errorf("the copy in Sent keeps the Bcc: %v %+v", err, copies)
	}
}

// The cap holds when two sends race for its last place: one goes, the
// other is refused, and only one is counted and sent.
func TestSendsAtOnceAtTheCap(t *testing.T) {
	w := newWorld(t)
	w.setLimits(1, 26214400)
	to := outside("lee")
	a := w.draft(w.asha, DraftBody{To: []string{to}, Subject: subject("Race a")})
	b := w.draft(w.asha, DraftBody{To: []string{to}, Subject: subject("Race b")})
	path := w.boxPath(w.asha)
	codes := make(chan int, 2)
	for _, d := range []Draft{a, b} {
		go func(id string) {
			codes <- w.rawWith(w.svc, w.asha, http.MethodPost, path+"/drafts/"+id+"/send", nil).Code
		}(d.ID)
	}
	got := map[int]int{}
	for range 2 {
		got[<-codes]++
	}
	if got[http.StatusOK] != 1 || got[http.StatusTooManyRequests] != 1 {
		t.Errorf("two sends at the last place answered %v, want one 200 and one 429", got)
	}
	sent := len(withSubject(w.inFolder(w.asha, "sent"), a.Subject)) + len(withSubject(w.inFolder(w.asha, "sent"), b.Subject))
	if sent != 1 {
		t.Errorf("%d messages were sent, want 1", sent)
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM mail_sends WHERE mailbox_id = $1`, w.box(w.asha)).Scan(&n); err != nil || n != 1 {
		t.Errorf("one send is counted: %d %v", n, err)
	}
}

// A forward sends only the attachments the composer lists: one taken off
// stays off, and the original is marked $forwarded.
func TestForwardWithAttachmentRemoved(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	_, inAsha := w.replySource(outside("carol"))
	var start ComposeStart
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+inAsha+"&mode=forward", nil, &start)
	if len(start.Attachments) != 1 {
		t.Fatalf("the forward starts with the original's attachment: %+v", start.Attachments)
	}
	dan := outside("dan")
	d := w.draft(w.asha, DraftBody{To: []string{dan}, Subject: start.Subject, HTML: start.HTML, ForwardOf: start.ForwardOf})
	if len(d.Attachments) != 0 || d.ForwardOf != inAsha {
		t.Errorf("the draft has no attachment and is a forward: %+v %q", d.Attachments, d.ForwardOf)
	}
	w.send(w.asha, d.ID)
	raw := string(pit.RawTo(dan, start.Subject))
	if strings.Contains(raw, "survey.pdf") {
		t.Errorf("the attachment taken off was sent")
	}
	if strings.Contains(raw, mailhost.ForwardOfHeader) {
		t.Errorf("the draft's own header went out")
	}
	if !w.keywords(w.asha, inAsha)["$forwarded"] {
		t.Errorf("the original is marked $forwarded")
	}
}

// A reply goes to the Reply-To the sender asked for, and the original is
// marked $answered once it is sent.
func TestReplyGoesToReplyTo(t *testing.T) {
	w := newWorld(t)
	acc := w.accountID(w.asha)
	folders, err := w.engine.Folders(w.ctx(), acc)
	if err != nil {
		t.Fatal(err)
	}
	inbox := ""
	for _, f := range folders {
		if f.Role == "inbox" {
			inbox = f.ID
		}
	}
	desk := outside("desk")
	orig, err := w.engine.CreateEmail(w.ctx(), acc, map[string]any{
		"mailboxIds": map[string]bool{inbox: true},
		"messageId":  []string{"reply-to-" + strings.TrimSuffix(mailtest.Name(), ".test") + "@client.test"},
		"from":       []map[string]string{{"name": "Carol", "email": outside("carol")}},
		"replyTo":    []map[string]string{{"name": "Help desk", "email": desk}},
		"to":         []map[string]string{{"email": w.address(w.asha)}},
		"subject":    subject("Ticket"),
		"bodyValues": map[string]any{"t": map[string]any{"value": "Please answer the desk."}},
		"textBody":   []map[string]string{{"partId": "t", "type": "text/plain"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var start ComposeStart
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+orig.ID+"&mode=reply", nil, &start)
	if len(start.To) != 1 || !strings.EqualFold(start.To[0].Address, desk) {
		t.Fatalf("the reply goes to the Reply-To: %+v", start.To)
	}
	w.write(w.asha, DraftBody{To: []string{desk}, Subject: start.Subject, HTML: "<p>Done.</p>", InReplyTo: orig.ID})
	if !w.keywords(w.asha, orig.ID)["$answered"] {
		t.Errorf("the original is marked $answered")
	}
}

// A draft opened again carries its attachment under the draft's own blob
// ids, which go with that draft: saving takes the answer's ids each time,
// and the message sent carries the attachment. An id of a draft already
// replaced is refused rather than sending a message without it.
func TestReopenedDraftSavedTwiceThenSent(t *testing.T) {
	w := newWorld(t)
	att := w.attach(w.asha, mailtest.RealAttachment("plan.pdf", "pdf", 3000))
	subj := subject("Kept attachment")
	first := w.draft(w.asha, DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, Attachments: []Attached{att}})
	var opened Draft
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/drafts/"+first.ID, nil, &opened)
	if len(opened.Attachments) != 1 || opened.Attachments[0].Name != "plan.pdf" {
		t.Fatalf("the reopened draft has its attachment: %+v", opened.Attachments)
	}
	var second Draft
	w.must(http.StatusOK, w.asha, http.MethodPut, w.boxPath(w.asha)+"/drafts/"+opened.ID,
		DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, HTML: "<p>One</p>", Attachments: opened.Attachments}, &second)
	// The first draft's ids went with it.
	rec := w.raw(w.asha, http.MethodPut, w.boxPath(w.asha)+"/drafts/"+second.ID,
		DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, Attachments: opened.Attachments})
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), SentenceAttachmentGone) {
		t.Errorf("a replaced draft's attachment ids answered %d: %s", rec.Code, rec.Body)
	}
	var third Draft
	w.must(http.StatusOK, w.asha, http.MethodPut, w.boxPath(w.asha)+"/drafts/"+second.ID,
		DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, HTML: "<p>Two</p>", Attachments: second.Attachments}, &third)
	w.send(w.asha, third.ID)
	got := w.arrived(w.ravi, subj)
	if !got.HasAttachment {
		t.Errorf("the message sent carries the attachment")
	}
}

// An attachment's blob must be the mailbox's own: an id of somebody else's
// upload is refused, though the engine would take it.
func TestForeignBlobRefused(t *testing.T) {
	w := newWorld(t)
	theirs := w.attach(w.ravi, mailtest.RealAttachment("salary.pdf", "pdf", 2000))
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts", DraftBody{To: []string{outside("max")}, Subject: subject("Not mine"), Attachments: []Attached{theirs}})
	if rec.Code != http.StatusNotFound {
		t.Errorf("an attachment of Ravi's upload answered %d: %s", rec.Code, rec.Body)
	}
}

// A reply or forward of a message that is not in the mailbox is refused.
func TestOtherMailboxMessageRefused(t *testing.T) {
	w := newWorld(t)
	got := w.deliver(w.ravi, "with-attachment.eml", mailtest.EML{})
	if heads, err := w.engine.EmailHeads(w.ctx(), w.accountID(w.asha), []string{got.ID}); err != nil || len(heads) != 0 {
		t.Fatalf("Asha's new mailbox should hold nothing, yet has %s: %v", got.ID, err)
	}
	for _, b := range []DraftBody{
		{To: []string{outside("nia")}, Subject: "Re: x", InReplyTo: got.ID},
		{To: []string{outside("nia")}, Subject: "Fwd: x", ForwardOf: got.ID},
	} {
		if rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts", b); rec.Code != http.StatusNotFound {
			t.Errorf("a draft answering Ravi's message answered %d: %s", rec.Code, rec.Body)
		}
	}
	for _, mode := range []string{ModeReply, ModeForward} {
		if rec := w.raw(w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+got.ID+"&mode="+mode, nil); rec.Code != http.StatusNotFound {
			t.Errorf("starting a %s of Ravi's message answered %d", mode, rec.Code)
		}
	}
}

// Attach from Drive copies only a file the writer may view.
func TestAttachFromDriveRefusesUnseenFile(t *testing.T) {
	w := newWorld(t)
	d := w.withDrive()
	private := w.driveFile(d, w.ravi, "private.txt", []byte("mine"))
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/uploads/drive", map[string]any{"itemId": private})
	if rec.Code != http.StatusNotFound {
		t.Errorf("attaching Ravi's private file answered %d: %s", rec.Code, rec.Body)
	}
}
