package webmail

// Replies and forwards against the real engine: MW-2 and MW-3
// (.scratch/mail/spec.md section 4, .scratch/mail/stage-4-test-contract.md).

import (
	"bytes"
	"net/http"
	"net/mail"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// replySource delivers the reply source (Carol Mendes, with survey.pdf) to
// Asha and Ravi from an outside address of the test's own, and answers its
// Message-ID and the copy in Asha's mailbox.
func (w *world) replySource(carol string) (string, string) {
	w.t.Helper()
	subj := subject("Site survey and report")
	id := "<" + uuid.NewString() + "@client.test>"
	asha, ravi := w.address(w.asha), w.address(w.ravi)
	got := w.deliver(w.asha, "reply-source.eml", mailtest.EML{
		From: "Carol Mendes <" + carol + ">", To: "Asha Patel <" + asha + ">, Ravi Kumar <" + ravi + ">",
		Subject: subj, MessageID: id,
	})
	w.arrived(w.ravi, subj)
	return id, got.ID
}

// MW-2: a reply carries In-Reply-To and References, joins the conversation
// in the sender's and the recipient's mailboxes, and Reply all leaves the
// sender's own address out.
func TestReplyJoinsConversation(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	carol := outside("carol")
	original, inAsha := w.replySource(carol)

	var start ComposeStart
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+inAsha+"&mode=all", nil, &start)
	if len(start.To) != 1 || !strings.EqualFold(start.To[0].Address, carol) {
		t.Fatalf("Reply all goes to Carol: %+v", start.To)
	}
	for _, p := range append(append([]Person{}, start.To...), start.Cc...) {
		if strings.EqualFold(p.Address, w.address(w.asha)) {
			t.Errorf("Reply all leaves out Asha's own address: %+v %+v", start.To, start.Cc)
		}
	}
	if len(start.Cc) != 1 || !strings.EqualFold(start.Cc[0].Address, w.address(w.ravi)) {
		t.Errorf("Reply all copies Ravi: %+v", start.Cc)
	}
	if !strings.HasPrefix(start.Subject, "Re: ") || start.InReplyTo != inAsha {
		t.Errorf("a reply's subject and inReplyTo: %q %q", start.Subject, start.InReplyTo)
	}
	if !strings.Contains(start.HTML, "Carol Mendes wrote:</p><blockquote>") || !strings.Contains(start.HTML, "survey report is attached") {
		t.Errorf("the reply quotes the message below the line: %s", start.HTML)
	}

	to, cc := make([]string, 0), make([]string, 0)
	for _, p := range start.To {
		to = append(to, p.Address)
	}
	for _, p := range start.Cc {
		cc = append(cc, p.Address)
	}
	sent := w.write(w.asha, DraftBody{To: to, Cc: cc, Subject: start.Subject, HTML: "<p>Thursday works.</p>" + start.HTML, InReplyTo: start.InReplyTo})

	raw := pit.RawTo(carol, start.Subject)
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("In-Reply-To"); got != original {
		t.Errorf("In-Reply-To is %q, want %q", got, original)
	}
	if got := msg.Header.Get("References"); !strings.Contains(got, original) {
		t.Errorf("References %q carries %q", got, original)
	}

	// One conversation in Asha's mailbox...
	heads, err := w.engine.EmailHeads(w.ctx(), w.accountID(w.asha), []string{inAsha, sent.ID})
	if err != nil || len(heads) != 2 {
		t.Fatalf("read Asha's two messages: %v", err)
	}
	if heads[0].ThreadID != heads[1].ThreadID || sent.ThreadID != heads[0].ThreadID {
		t.Errorf("the reply joined Asha's conversation: %s %s %s", heads[0].ThreadID, heads[1].ThreadID, sent.ThreadID)
	}
	// ...and in Ravi's, where the reply arrived beside the original.
	reply := w.arrived(w.ravi, start.Subject)
	orig := withSubject(w.inFolder(w.ravi, "inbox"), strings.TrimPrefix(start.Subject, "Re: "))
	if len(orig) != 1 || orig[0].ThreadID != reply.ThreadID {
		t.Errorf("the reply joined Ravi's conversation: %+v %s", orig, reply.ThreadID)
	}
}

// MW-3: Forward includes the original's attachments.
func TestForwardKeepsAttachments(t *testing.T) {
	w := newWorld(t)
	pit := mailtest.Mailpit(t)
	_, inAsha := w.replySource(outside("carol"))

	var start ComposeStart
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/compose?reply="+inAsha+"&mode=forward", nil, &start)
	if len(start.Attachments) != 1 || start.Attachments[0].Name != "survey.pdf" || start.Attachments[0].BlobID == "" {
		t.Fatalf("a forward starts with the original's attachments: %+v", start.Attachments)
	}
	if !strings.HasPrefix(start.Subject, "Fwd: ") || start.ForwardOf != inAsha || len(start.To) != 0 {
		t.Errorf("a forward's subject, forwardOf and empty To: %q %q %+v", start.Subject, start.ForwardOf, start.To)
	}
	dan := outside("dan")
	w.write(w.asha, DraftBody{To: []string{dan}, Subject: start.Subject, HTML: start.HTML, ForwardOf: start.ForwardOf, Attachments: start.Attachments})

	raw := string(pit.RawTo(dan, start.Subject))
	if !strings.Contains(raw, `filename="survey.pdf"`) || !strings.Contains(raw, "Content-Disposition: attachment") {
		t.Errorf("the forward carries survey.pdf as an attachment:\n%s", raw)
	}
	if !strings.Contains(raw, "JVBERi0xLjQK") {
		t.Errorf("the forwarded attachment is the original's bytes (a PDF)")
	}
}
