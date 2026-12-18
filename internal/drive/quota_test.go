package drive

// Drive stage 2: Drive uploads and the storage quota. The rule is stage 1's
// (internal/quota); here it is applied to Drive, with the declared size when
// an upload is asked for and the stored size when it completes.
// Written before the build, from .scratch/drive/spec.md "The quota rule",
// "What counts against a person's quota" and criteria MF-15, MF-16 and MF-17;
// the names the spec does not fix are in .scratch/drive/stage-2-test-contract.md.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/quota"
)

type refusalBody struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes *int64 `json:"quotaBytes"`
	Scope      string `json:"scope"`
}

func refusalOf(t *testing.T, code int, body []byte) refusalBody {
	t.Helper()
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d: %s", code, body)
	}
	var b refusalBody
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if b.Code != "QUOTA_EXCEEDED" {
		t.Errorf("code QUOTA_EXCEEDED: %+v", b)
	}
	return b
}

const moreSpace = " Delete files in Drive or empty its trash, or ask an administrator for more space."

// MF-15: with Q = 1,000 and U = 1,000, asking to upload is 413 and makes
// nothing; completing an upload that no longer fits removes its bytes and
// makes nothing.
func TestMF15AnUploadThatDoesNotFitIsRefusedAtBothChecks(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.setQuota(w.ann, 1000)
	w.upload(w.ann, root, "first.bin", bytesOf(1000))
	if got := w.used(w.ann); got != 1000 {
		t.Fatalf("U = 1,000, got %d", got)
	}

	rec := w.ask(w.ann, root, "one-more.bin", 1)
	b := refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.UsedBytes != 1000 || b.QuotaBytes == nil || *b.QuotaBytes != 1000 || b.Scope != "person" {
		t.Errorf("MF-15: the refusal's numbers: %+v", b)
	}
	if b.Error != "You have used all "+files.HumanBytes(1000)+" of your storage, so new files cannot be uploaded."+moreSpace {
		t.Errorf("MF-15: the words: %q", b.Error)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_user_id = $1 AND kind = 'file'`, w.ann); n != 1 {
		t.Errorf("MF-15: no item made, have %d files", n)
	}

	// Two uploads asked for while both fitted; the second no longer fits when it completes.
	w.setQuota(w.ann, 2000)
	recA := w.ask(w.ann, root, "a.bin", 600)
	recB := w.ask(w.ann, root, "b.bin", 600)
	expectCode(t, recA, http.StatusCreated, "ask a")
	expectCode(t, recB, http.StatusCreated, "ask b")
	upA, upB := decode[uploadJSON](t, recA), decode[uploadJSON](t, recB)
	for _, up := range []uploadJSON{upA, upB} {
		if code := w.put(up.UploadURL, up.Headers, bytesOf(600)); code != http.StatusOK {
			t.Fatalf("PUT: %d", code)
		}
	}
	expectCode(t, w.complete(w.ann, upA.UploadID), http.StatusCreated, "complete a")
	late := w.complete(w.ann, upB.UploadID)
	b = refusalOf(t, late.Code, late.Body.Bytes())
	if want := "b.bin is " + files.HumanBytes(600) + ", and you have " + files.HumanBytes(400) + " of your " + files.HumanBytes(2000) + " left." + moreSpace; b.Error != want {
		t.Errorf("MF-15: the words at completion: %q", b.Error)
	}
	if w.exists(upB.UploadID) {
		t.Error("MF-15: the late upload made no item")
	}
	prefix := "org-" + w.org.ID.String() + "/drive/" + upB.UploadID.String() + "/"
	if left := w.objectsUnder(prefix); len(left) > 0 {
		t.Errorf("MF-15: the late upload's bytes are removed: %v", left)
	}
	if got := w.used(w.ann); got != 1600 {
		t.Errorf("usage counts only what was recorded: %d, want 1600", got)
	}
}

// MF-16: at U = 900 of Q = 1,000, exactly 100 bytes go in, and the person is
// then full.
func TestMF16ExactlyTheRestFitsAndThenThePersonIsFull(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.setQuota(w.ann, 1000)
	w.upload(w.ann, root, "nine-hundred.bin", bytesOf(900))
	if st := w.me(w.ann).State; st != quota.Warning {
		t.Errorf("at 90%% the state is warning, got %s", st)
	}
	w.upload(w.ann, root, "hundred.bin", bytesOf(100))
	m := w.me(w.ann)
	if m.UsedBytes != 1000 || m.State != quota.Full {
		t.Errorf("MF-16: U = 1,000 and full: %+v", m)
	}
	rec := w.ask(w.ann, root, "nothing-more.bin", 1)
	refusalOf(t, rec.Code, rec.Body.Bytes())
}

// The organization's total refuses a Drive upload too, with its own words.
func TestTheOrganizationsTotalRefusesADriveUpload(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.upload(w.ann, root, "seed.bin", bytesOf(500))
	orgUsed, err := w.quota.OrgUsed(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	total := orgUsed
	if err := w.quota.SetSettings(w.ctx(), w.org.ID, w.org.OwnerID, quota.DefaultQuotaBytes, &total); err != nil {
		t.Fatal(err)
	}
	rec := w.ask(w.ann, root, "over.bin", 1)
	b := refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.Scope != "organization" || !strings.HasPrefix(b.Error, "Your organization has used all of its ") {
		t.Errorf("the organization's refusal: %+v", b)
	}
}

// MF-17 (usage half) and "trash counts until deleted forever": trashing moves
// bytes from My files to Trash in the breakdown and changes nothing else;
// deleting forever frees them.
func TestTrashKeepsCountingUntilDeletedForever(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Old")
	for _, name := range []string{"a.bin", "b.bin", "c.bin"} {
		w.upload(w.ann, folder.ID, name, bytesOf(100))
	}
	w.upload(w.ann, root, "keep.bin", bytesOf(50))
	m := w.me(w.ann)
	if m.UsedBytes != 350 || m.Breakdown.MyFiles != 350 || m.Breakdown.Trash != 0 {
		t.Fatalf("before: %+v", m)
	}

	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "trash the folder")
	m = w.me(w.ann)
	if m.UsedBytes != 350 {
		t.Errorf("MF-17: usage unchanged by trashing: %d", m.UsedBytes)
	}
	if m.Breakdown.MyFiles != 50 || m.Breakdown.Trash != 300 {
		t.Errorf("the breakdown shows the trash apart: %+v", m.Breakdown)
	}
	// A full person stays full with things in the trash.
	w.setQuota(w.ann, 350)
	if rec := w.ask(w.ann, root, "x.bin", 1); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("trash is no way round the quota: got %d", rec.Code)
	}

	expectCode(t, w.deleteForever(w.ann, folder.ID), http.StatusOK, "delete forever")
	m = w.me(w.ann)
	if m.UsedBytes != 50 || m.Breakdown.Trash != 0 || m.Breakdown.MyFiles != 50 {
		t.Errorf("deleting forever frees the bytes at once: %+v", m)
	}
	expectCode(t, w.ask(w.ann, root, "x.bin", 1), http.StatusCreated, "room again")
}
