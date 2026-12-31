package drive

// The second review of stage 11c (.scratch/mail/spec.md, section 11): an
// upload completed twice, again after a lost answer or twice at once, makes
// one item charged once; and Save to Drive keeps the kind its source was
// checked as, whatever the file has been renamed to.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

func TestCompletingAnUploadTwiceMakesOneItem(t *testing.T) {
	w := newWorld(t)
	w.files.SetScanner(&virusscantest.Fake{}, 0)
	root := w.root(w.ann)

	body := testsupport.Genuine("plan.pdf", 2048)
	up, _ := w.askAndPut(w.ann, root, "plan.pdf", body)
	first := w.complete(w.ann, up.UploadID)
	expectCode(t, first, http.StatusCreated, "complete")
	again := w.complete(w.ann, up.UploadID)
	expectCode(t, again, http.StatusCreated, "complete again after a lost answer")
	if a, b := decode[itemJSON](t, first), decode[itemJSON](t, again); a.ID != b.ID || a.Name != b.Name {
		t.Errorf("the same item: %+v then %+v", a, b)
	}

	twin := testsupport.Genuine("twin.pdf", 4096)
	up, _ = w.askAndPut(w.ann, root, "twin.pdf", twin)
	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	for i := range recs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = w.complete(w.ann, up.UploadID)
		}(i)
	}
	wg.Wait()
	for _, rec := range recs {
		if rec.Code != http.StatusCreated {
			t.Errorf("both completions at once answer the item: %d %s", rec.Code, rec.Body.String())
		}
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE org_id = $1 AND kind = 'file'`, w.org.ID); n != 2 {
		t.Errorf("one item per upload, two in all, not %d", n)
	}
	if used := w.used(w.ann); used != 2048+4096 {
		t.Errorf("each charged once: %d", used)
	}
	if left := w.objectsUnder("org-" + w.org.ID.String() + "/drive/" + up.UploadID.String() + "/"); len(left) != 1 {
		t.Errorf("one checked copy is kept: %v", left)
	}
}

// A chat file sent as notes.txt and renamed notes.pdf is saved into Drive
// under a key that still says .txt, so it is never shown as a PDF.
func TestSaveToDriveKeepsTheSourceKind(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("notes", w.ann, w.bob)
	sent := w.sendChatFile(w.ann, ch, "notes.txt", 300)
	w.exec(`UPDATE attachments SET filename = 'notes.pdf' WHERE id = $1`, sent.id)

	rec := w.save(w.bob, "chat", sent.id, w.root(w.bob))
	expectCode(t, rec, http.StatusCreated, "save the renamed file")
	item := decode[itemJSON](t, rec)
	if item.Name != "notes.pdf" {
		t.Errorf("the item keeps the name it was saved under: %q", item.Name)
	}
	if key := w.keyOf(item.ID); !strings.HasSuffix(key, ".txt") {
		t.Errorf("its key keeps the kind it was checked as: %q", key)
	}
}
