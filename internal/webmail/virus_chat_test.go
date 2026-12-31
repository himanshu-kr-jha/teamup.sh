package webmail

// AV-8 for mail to chat (.scratch/mail/spec.md, section 11;
// .scratch/mail/stage-11-test-contract.md): sharing a mail whose attachment
// carries EICAR, delivered while the engine has no milter, is refused with
// the sentence and posts nothing. In a file of its own beside 11b's
// virus_test.go (AV-13), so the two stages merge without a conflict.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// deliverRaw hands a message made at run time to the engine's port 25, as
// deliver does a fixture.
func (w *world) deliverRaw(user uuid.UUID, msg []byte) string {
	w.t.Helper()
	path := filepath.Join(w.t.TempDir(), "virus.eml")
	if err := os.WriteFile(path, msg, 0o600); err != nil {
		w.t.Fatal(err)
	}
	subject := "A file for you " + uuid.NewString()[:8]
	mailtest.DeliverEML(w.t, path, mailtest.EML{To: w.address(user), Subject: subject, Verdict: mailtest.Ham})
	return subject
}

func TestMailToChatWithVirusRefused(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	fake := &virusscantest.Fake{}
	tg.files.SetScanner(fake, 0)
	sales := w.channel("Sales", w.asha, w.ravi)

	subject := w.deliverRaw(w.asha, virusscantest.EICARMessage("eicar.png", virusscantest.EICARPNG()))
	e := w.arrived(w.asha, subject)
	att, _ := w.attachmentOf(w.asha, e, "eicar.png")
	if fake.Streams() != 0 {
		t.Errorf("reading and downloading a mail's attachment scans nothing: %d", fake.Streams())
	}

	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share", ShareBody{ChannelIDs: []uuid.UUID{sales}, AttachmentIDs: []string{att.ID}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an infected attachment is refused: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Error, Code string
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Error != "eicar.png carries a virus ("+virusscantest.Signature+") and was not added." || out.Code != "INFECTED" {
		t.Errorf("the refusal: %s", rec.Body)
	}
	if n := len(tg.posted(w, sales)); n != 0 {
		t.Errorf("nothing is posted: %d", n)
	}
	if f := w.filesOn("chat", sales); len(f) != 0 {
		t.Errorf("no copy is left behind: %+v", f)
	}
	var blocks int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM virus_blocks WHERE source = 'chat' AND signature = $1
		AND org_id = (SELECT org_id FROM users WHERE id = $2)`, virusscantest.Signature, w.asha).Scan(&blocks); err != nil || blocks != 1 {
		t.Errorf("one count under chat: %d (%v)", blocks, err)
	}
}
