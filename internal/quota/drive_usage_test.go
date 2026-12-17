package quota

// Drive stage 2: Drive files count against their owner, in the trash too,
// until deleted forever (spec "What counts against a person's quota", and
// stage 2 "Trash counts against the owner until deleted forever, and the
// Settings breakdown shows it separately"). Written before the build; the
// names the spec does not fix are in .scratch/drive/stage-2-test-contract.md.

import (
	"testing"

	"github.com/google/uuid"
)

// driveRoot makes who's My files root, as GET /api/drive/spaces does.
func (e *env) driveRoot(who uuid.UUID) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id)
		VALUES ($1, 'personal', $2, NULL, 'folder', 'My files', $2) RETURNING id`, e.org.ID, who).Scan(&id); err != nil {
		e.t.Fatalf("seed My files root: %v", err)
	}
	return id
}

// driveFile stores a Drive file of size bytes owned by owner in folder, which
// lies in space's My files.
func (e *env) driveFile(space, folder, owner uuid.UUID, size int64) uuid.UUID {
	e.t.Helper()
	id := uuid.New()
	key := "org-" + e.org.ID.String() + "/drive/" + id.String() + "/20261218T000000Z-abc-file.bin"
	e.exec(`
		INSERT INTO drive_items (id, org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, object_key, size_bytes)
		VALUES ($1, $2, 'personal', $3, $4, 'file', $5, $6, $7, $8)`,
		id, e.org.ID, space, folder, "file-"+id.String()[:8]+".bin", owner, key, size)
	return id
}

func (e *env) driveFolder(space, parent uuid.UUID, name string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id)
		VALUES ($1, 'personal', $2, $3, 'folder', $4, $2) RETURNING id`, e.org.ID, space, parent, name).Scan(&id); err != nil {
		e.t.Fatalf("seed folder: %v", err)
	}
	return id
}

// trashed puts root and everything under it in the trash, as Drive does.
func (e *env) trashed(root uuid.UUID, by uuid.UUID) {
	e.t.Helper()
	e.exec(`
		WITH RECURSIVE under AS (
			SELECT id FROM drive_items WHERE id = $1
			UNION ALL SELECT d.id FROM drive_items d JOIN under u ON d.parent_id = u.id
		)
		UPDATE drive_items SET trashed_at = NOW(), trashed_by = $2, trash_root_id = $1
		WHERE id IN (SELECT id FROM under)`, root, by)
}

func TestDriveFilesCountAgainstTheirOwnerInMyFilesAndTrash(t *testing.T) {
	e := newEnv(t)
	root := e.driveRoot(e.ann)
	folder := e.driveFolder(e.ann, root, "Plans")
	e.driveFile(e.ann, root, e.ann, 1000)
	e.driveFile(e.ann, folder, e.ann, 2000)
	inTrash := e.driveFile(e.ann, root, e.ann, 400)
	e.trashed(inTrash, e.ann)
	e.chatFile(e.ann, 7, true)

	m := e.me(e.ann)
	if m.UsedBytes != 3407 {
		t.Errorf("usage is Drive files, trash included, plus chat: %d, want 3407", m.UsedBytes)
	}
	want := Breakdown{MyFiles: 3000, Trash: 400, Chat: 7}
	if m.Breakdown != want {
		t.Errorf("breakdown: got %+v, want %+v", m.Breakdown, want)
	}
	if got := e.used(e.ann); got != 3407 {
		t.Errorf("Used agrees with Me: %d", got)
	}
}

// A trashed folder's files count as trash.
func TestAFileInsideATrashedFolderCountsAsTrash(t *testing.T) {
	e := newEnv(t)
	root := e.driveRoot(e.ann)
	folder := e.driveFolder(e.ann, root, "Old")
	e.driveFile(e.ann, folder, e.ann, 300)
	e.driveFile(e.ann, folder, e.ann, 200)
	e.trashed(folder, e.ann)
	m := e.me(e.ann)
	if m.UsedBytes != 500 || m.Breakdown.Trash != 500 || m.Breakdown.MyFiles != 0 {
		t.Errorf("trashed folder: %+v", m)
	}
}

// The owner pays, wherever the file sits: Bob's file in Ann's folder counts
// against Bob, in his "My files" amount, and against nobody else.
func TestADriveFileCountsAgainstItsOwnerNotTheSpace(t *testing.T) {
	e := newEnv(t)
	root := e.driveRoot(e.ann)
	e.driveFile(e.ann, root, e.bob, 900)
	if got := e.used(e.ann); got != 0 {
		t.Errorf("Ann pays nothing for Bob's file in her folder: %d", got)
	}
	m := e.me(e.bob)
	if m.UsedBytes != 900 || m.Breakdown.MyFiles != 900 {
		t.Errorf("Bob pays for his file: %+v", m)
	}
	// Trashed by Ann, it is still Bob's, as trash.
	var id uuid.UUID
	if err := e.pool.QueryRow(e.ctx(), `SELECT id FROM drive_items WHERE owner_id = $1 AND kind = 'file'`, e.bob).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.trashed(id, e.ann)
	if m := e.me(e.bob); m.UsedBytes != 900 || m.Breakdown.Trash != 900 {
		t.Errorf("trashed by somebody else, still Bob's: %+v", m)
	}
}

// Folders own no bytes; a file deleted forever counts no more; the
// organization's total counts Drive files, trash included.
func TestDeletedForeverStopsCountingAndTheOrganizationCountsDrive(t *testing.T) {
	e := newEnv(t)
	root := e.driveRoot(e.ann)
	e.driveFolder(e.ann, root, "Empty")
	e.driveFile(e.ann, root, e.ann, 600)
	gone := e.driveFile(e.ann, root, e.ann, 50)
	trash := e.driveFile(e.ann, root, e.ann, 25)
	e.trashed(trash, e.ann)
	if got := e.used(e.ann); got != 675 {
		t.Fatalf("before: %d", got)
	}
	orgBefore, err := e.svc.OrgUsed(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if orgBefore != 675 {
		t.Errorf("the organization counts Drive files, trash included: %d", orgBefore)
	}
	e.exec(`DELETE FROM drive_items WHERE id = $1`, gone)
	if got := e.used(e.ann); got != 625 {
		t.Errorf("deleted forever, it no longer counts: %d", got)
	}
	people, err := e.svc.People(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range people.People {
		if p.UserID == e.ann && p.UsedBytes != 625 {
			t.Errorf("the people list agrees: %d", p.UsedBytes)
		}
	}
}

// The locked check counts Drive files too: a person whose Drive fills the
// quota is refused a chat upload.
func TestDriveFilesFillTheQuotaForEveryUpload(t *testing.T) {
	e := newEnv(t)
	root := e.driveRoot(e.ann)
	e.driveFile(e.ann, root, e.ann, 1000)
	q := int64(1000)
	e.setPerson(e.ann, ModeCustom, &q)
	if err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "chat.png", 1); !isQuotaRefusal(err) {
		t.Errorf("full from Drive, a chat upload is refused: %v", err)
	}
	if st := e.me(e.ann).State; st != Full {
		t.Errorf("state: %s", st)
	}
}
