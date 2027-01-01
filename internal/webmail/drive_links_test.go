package webmail

// Drive files in mail against the real engine and object store: MW-8 and
// Attach from Drive (.scratch/mail/spec.md section 4,
// .scratch/mail/stage-4-test-contract.md).

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/drive"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MW-8: a Drive link to a file the recipient may open reaches them as a
// link to the file, which opens for them, and for nobody who may not.
func TestDriveLinkOpensForMember(t *testing.T) {
	w := newWorld(t)
	d := w.withDrive()
	data := []byte("The plan, in a file too big to attach.")
	item := w.driveFile(d, w.asha, "plan.txt", data)
	none := "none"
	if _, err := d.SetSharing(w.ctx(), w.org.ID, w.asha, item, []drive.GrantInput{{UserID: &w.ravi, Role: drive.RoleViewer}}, &none); err != nil {
		t.Fatal(err)
	}

	subj := subject("The plan")
	draft := w.draft(w.asha, DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, HTML: "<p>Here it is.</p>", DriveLinks: []string{item.String()}})
	if len(draft.Links) != 1 || draft.Links[0].Name != "plan.txt" || draft.Links[0].URL != siteURL+"/drive/f/"+item.String() {
		t.Fatalf("the draft names the link: %+v", draft.Links)
	}
	if draft.OutsideRecipients {
		t.Errorf("Ravi is inside the organization")
	}
	w.send(w.asha, draft.ID)

	got := w.arrived(w.ravi, subj)
	// Read as Ravi's screens read it: the HTML part travels quoted-printable.
	var conv Conversation
	w.must(http.StatusOK, w.ravi, http.MethodGet, w.boxPath(w.ravi)+"/threads/"+got.ThreadID+"?peek=1", nil, &conv)
	body := conv.Messages[len(conv.Messages)-1].HTML
	if !strings.Contains(body, `href="`+siteURL+`/drive/f/`+item.String()+`"`) || !strings.Contains(body, ">plan.txt</a>") {
		t.Errorf("the message carries a link to the file, named:\n%s", body)
	}
	if _, err := d.ItemPage(w.ctx(), w.org.ID, w.ravi, item); err != nil {
		t.Errorf("the file opens for Ravi: %v", err)
	}
	sam := w.person("Sam Stranger", "member")
	if _, err := d.ItemPage(w.ctx(), w.org.ID, sam, item); err == nil {
		t.Errorf("the link does not open the file for a member it was not shared with")
	}
}

// MW-8: the composer is told when a Drive link goes to somebody outside the
// organization, who cannot open it.
func TestOutsideRecipientWarning(t *testing.T) {
	w := newWorld(t)
	d := w.withDrive()
	item := w.driveFile(d, w.asha, "budget.txt", []byte("numbers"))
	draft := w.draft(w.asha, DraftBody{To: []string{w.address(w.ravi)}, Cc: []string{outside("kim")}, Subject: subject("Budget"), DriveLinks: []string{item.String()}})
	if !draft.OutsideRecipients {
		t.Errorf("a Drive link to somebody outside sets the warning")
	}
	inside := w.draft(w.asha, DraftBody{To: []string{w.address(w.ravi)}, Subject: subject("Budget inside"), DriveLinks: []string{item.String()}})
	if inside.OutsideRecipients {
		t.Errorf("no warning when everybody is inside")
	}
	plain := w.draft(w.asha, DraftBody{To: []string{outside("kim")}, Subject: subject("No link")})
	if plain.OutsideRecipients {
		t.Errorf("no warning without a Drive link")
	}
	if SentenceOutsideLinks != "People outside your organization cannot open Drive links." {
		t.Errorf("the contract's sentence changed: %q", SentenceOutsideLinks)
	}

	// A file the writer may not view cannot be linked.
	other := w.driveFile(d, w.ravi, "private.txt", []byte("mine"))
	rec := w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts", DraftBody{To: []string{w.address(w.ravi)}, DriveLinks: []string{other.String()}})
	if rec.Code != http.StatusNotFound {
		t.Errorf("linking a file of Ravi's not shared with Asha answered %d: %s", rec.Code, rec.Body)
	}
}

// Attach from Drive copies the file's bytes into the mail as an attachment.
func TestAttachFromDriveCopiesBytes(t *testing.T) {
	w := newWorld(t)
	d := w.withDrive()
	pdf := mailtest.RealAttachment("contract.pdf", "pdf", 4096)
	testsupport.MakeGenuine(pdf.Name, pdf.Data)
	item := w.driveFile(d, w.asha, pdf.Name, pdf.Data)

	var att Attached
	w.must(http.StatusCreated, w.asha, http.MethodPost, w.boxPath(w.asha)+"/uploads/drive", map[string]any{"itemId": item}, &att)
	if att.Name != "contract.pdf" || att.Size != int64(len(pdf.Data)) || att.BlobID == "" {
		t.Fatalf("the copy: %+v", att)
	}
	blob, err := w.engine.Download(w.ctx(), w.accountID(w.asha), att.BlobID, att.Name, att.Type)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(blob.Body)
	_ = blob.Body.Close()
	if !bytes.Equal(got, pdf.Data) {
		t.Errorf("the attachment holds the Drive file's bytes: %d bytes, want %d", len(got), len(pdf.Data))
	}

	subj := subject("Signed contract")
	sent := w.write(w.asha, DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, Attachments: []Attached{att}})
	heads, err := w.engine.EmailBodies(w.ctx(), w.accountID(w.asha), []string{sent.ID})
	if err != nil || len(heads) != 1 || len(heads[0].Attachments) != 1 || heads[0].Attachments[0].Name != "contract.pdf" {
		t.Errorf("the sent message carries contract.pdf: %v %+v", err, heads)
	}
	arrived := w.arrived(w.ravi, subj)
	if !arrived.HasAttachment {
		t.Errorf("Ravi's copy has the attachment")
	}
}
