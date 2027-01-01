package webmail

// MI-4: "Save to Drive" on an attachment (or "Save all") copies its bytes
// from the engine into a new Drive item owned by the saver, in a folder they
// may edit, checked against their storage as drive.Save checks it. The mail
// keeps its attachment, so the bytes count twice (ADR 0004).

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// driveItems is the live files in a Drive folder.
func (w *world) driveItems(folder uuid.UUID) []struct {
	ID    uuid.UUID
	Name  string
	Owner uuid.UUID
	Size  int64
	Key   string
} {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `
		SELECT id, name, owner_id, size_bytes, object_key FROM drive_items
		WHERE parent_id = $1 AND kind = 'file' AND trashed_at IS NULL ORDER BY name`, folder)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []struct {
		ID    uuid.UUID
		Name  string
		Owner uuid.UUID
		Size  int64
		Key   string
	}
	for rows.Next() {
		var it struct {
			ID    uuid.UUID
			Name  string
			Owner uuid.UUID
			Size  int64
			Key   string
		}
		if err := rows.Scan(&it.ID, &it.Name, &it.Owner, &it.Size, &it.Key); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

// myFiles is a person's My files folder.
func (tg *together) myFiles(w *world, who uuid.UUID) uuid.UUID {
	w.t.Helper()
	sp, err := tg.drive.Spaces(w.ctx(), w.org.ID, who)
	if err != nil {
		w.t.Fatal(err)
	}
	return sp.MyFiles
}

func TestSaveAttachmentToFolder(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	att, data := w.attachmentOf(w.asha, e, "report.pdf")
	folder := tg.myFiles(w, w.asha)
	before := tg.used(w, w.asha)

	var out SavedToDrive
	w.must(http.StatusCreated, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: folder}, &out)
	if len(out.Items) != 1 || out.Items[0].Name != "report.pdf" || out.Items[0].SizeBytes != int64(len(data)) ||
		out.Items[0].Kind != "file" {
		t.Fatalf("one Drive file answered: %+v", out.Items)
	}
	items := w.driveItems(folder)
	if len(items) != 1 {
		t.Fatalf("the folder has the file: %+v", items)
	}
	it := items[0]
	if it.ID != out.Items[0].ID || it.Name != "report.pdf" || it.Owner != w.asha || it.Size != int64(len(data)) {
		t.Errorf("the Drive file, owned by the saver: %+v", it)
	}
	if !sameBytes(tg.stored(w, it.Key), data) {
		t.Errorf("the Drive file has the attachment's bytes")
	}
	if after := tg.used(w, w.asha); after != before+int64(len(data)) {
		t.Errorf("counted against the saver: %d, was %d, file %d", after, before, len(data))
	}
	// The mail keeps its attachment.
	if a, again := w.attachmentOf(w.asha, e, "report.pdf"); a.ID != att.ID || !sameBytes(again, data) {
		t.Errorf("the mail keeps its attachment")
	}
	// Saved again, it is a second file beside the first, under a free name.
	w.must(http.StatusCreated, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: folder}, &out)
	if items := w.driveItems(folder); len(items) != 2 || items[0].Name == items[1].Name {
		t.Errorf("a second save is a second file with its own name: %+v", items)
	}

	// Nothing chosen, an attachment the message does not have, another
	// person's mailbox.
	w.must(http.StatusBadRequest, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{FolderID: folder}, nil)
	w.must(http.StatusNotFound, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{"99"}, FolderID: folder}, nil)
	w.must(http.StatusNotFound, w.ravi, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: tg.myFiles(w, w.ravi)}, nil)
}

func TestSaveRefusedOverQuota(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	att, data := w.attachmentOf(w.asha, e, "report.pdf")
	folder := tg.myFiles(w, w.asha)
	tg.setQuota(w, w.asha, tg.used(w, w.asha)+int64(len(data))-1)

	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: folder})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a file that does not fit is refused with 413: %d %s", rec.Code, rec.Body)
	}
	if items := w.driveItems(folder); len(items) != 0 {
		t.Errorf("nothing was saved: %+v", items)
	}
	// With room for it, it goes.
	tg.setQuota(w, w.asha, tg.used(w, w.asha)+int64(len(data)))
	w.must(http.StatusCreated, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: folder}, nil)
}

func TestSaveRefusedIntoFolderYouCannotEdit(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	att, _ := w.attachmentOf(w.asha, e, "report.pdf")
	before := tg.used(w, w.asha)

	// Ravi's My files is not Asha's to put things in.
	his := tg.myFiles(w, w.ravi)
	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: his})
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Errorf("a folder Asha cannot edit is refused: %d %s", rec.Code, rec.Body)
	}
	if items := w.driveItems(his); len(items) != 0 {
		t.Errorf("nothing went into Ravi's files: %+v", items)
	}
	// A folder that is not there.
	rec = w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save",
		SaveBody{AttachmentIDs: []string{att.ID}, FolderID: uuid.New()})
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Errorf("a folder that is not there is refused: %d %s", rec.Code, rec.Body)
	}
	if after := tg.used(w, w.asha); after != before {
		t.Errorf("nothing counted: %d, was %d", after, before)
	}
}

// A file that is not what its name says is not saved, and the refusal says
// what was saved before it (nothing, here).
func TestRefusedFileSavesNothing(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "png-fake.eml", mailtest.EML{})
	att, _ := w.attachmentOf(w.asha, e, "photo.png")
	folder := tg.myFiles(w, w.asha)
	before := tg.used(w, w.asha)

	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/attachments/save", SaveBody{AttachmentIDs: []string{att.ID}, FolderID: folder})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a picture that is not one is refused: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Saved []struct {
			ID uuid.UUID `json:"id"`
		} `json:"saved"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Saved) != 0 {
		t.Errorf("the refusal says nothing was saved: %s", rec.Body)
	}
	if items := w.driveItems(folder); len(items) != 0 {
		t.Errorf("nothing was saved: %+v", items)
	}
	if after := tg.used(w, w.asha); after != before {
		t.Errorf("nothing counted: %d, was %d", after, before)
	}
}
