package webmail

// What the stage 6 tests add to the writing tests' world
// (.scratch/mail/stage-6-test-contract.md): the real tasks, chat, Drive,
// files and quota services over the object store, wired into the mail
// service as cmd/teamup wires them, so a task made from a mail, a card shared
// into a channel and a file saved to Drive are the real thing.

import (
	"bytes"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/drive"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// together is the rest of TeamUp that mail is wired into.
type together struct {
	drive *drive.Service
	files *files.Service
	quota *quota.Service
	chat  *chat.Service
	tasks *tasks.Service
}

// withTogether wires tasks, chat, Drive and the object store into the
// service; it skips the test where there is no object store.
func (w *world) withTogether() *together {
	w.t.Helper()
	d, fs, q := w.storage()
	c := chat.NewService(w.pool, nil)
	c.SetQuota(q)
	c.SetObjectCopier(fs)
	tk := tasks.NewService(w.pool)
	d.SetChat(c)
	d.SetTasks(tk)
	w.svc.SetDrive(d, siteURL)
	w.svc.SetTasks(tk)
	w.svc.SetChat(c)
	w.svc.SetStore(fs, q)
	// The task page asks mail where a task came from and whether the viewer
	// may open it.
	tk.SetMailSources(w.svc)
	return &together{drive: d, files: fs, quota: q, chat: c, tasks: tk}
}

// messagePath is the route of one message of a person's own mailbox.
func (w *world) messagePath(user uuid.UUID, id string) string {
	return w.boxPath(user) + "/messages/" + id
}

// conversation opens the conversation of a message, peeking, as its reader.
func (w *world) conversation(user uuid.UUID, e mailhost.Email) Conversation {
	w.t.Helper()
	var c Conversation
	w.must(http.StatusOK, user, http.MethodGet, w.boxPath(user)+"/threads/"+e.ThreadID+"?peek=1", nil, &c)
	return c
}

// attachmentOf is the attachment named name of a delivered message, with
// its bytes as the attachment route serves them.
func (w *world) attachmentOf(user uuid.UUID, e mailhost.Email, name string) (Attachment, []byte) {
	w.t.Helper()
	c := w.conversation(user, e)
	for _, m := range c.Messages {
		if m.ID != e.ID {
			continue
		}
		for _, a := range m.Attachments {
			if a.Name == name {
				rec := w.raw(user, http.MethodGet, AttachmentPath(w.box(user), e.ID, a.ID), nil)
				if rec.Code != http.StatusOK {
					w.t.Fatalf("fetch %s answered %d", name, rec.Code)
				}
				return a, rec.Body.Bytes()
			}
		}
	}
	w.t.Fatalf("the message has no attachment %s", name)
	return Attachment{}, nil
}

// used is what a person stores, as the quota counts it.
func (tg *together) used(w *world, who uuid.UUID) int64 {
	w.t.Helper()
	n, err := tg.quota.Used(w.ctx(), w.org.ID, who)
	if err != nil {
		w.t.Fatalf("used: %v", err)
	}
	return n
}

// setQuota gives a person a quota of n bytes.
func (tg *together) setQuota(w *world, who uuid.UUID, n int64) {
	w.t.Helper()
	if err := tg.quota.SetPersonQuota(w.ctx(), w.org.ID, w.org.OwnerID, who, quota.ModeCustom, &n); err != nil {
		w.t.Fatalf("set quota: %v", err)
	}
}

// stored is the bytes kept under an object key.
func (tg *together) stored(w *world, key string) []byte {
	w.t.Helper()
	rc, err := tg.files.OpenStored(w.ctx(), key)
	if err != nil {
		w.t.Fatalf("open %s: %v", key, err)
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		w.t.Fatalf("read %s: %v", key, err)
	}
	return b
}

// fileRow is one row of attachments, as a task or a chat message keeps it.
type fileRow struct {
	ID         uuid.UUID
	UploadedBy uuid.UUID
	Category   string
	RefID      string
	Filename   string
	Size       int64
	Key        string
}

// filesOn is the attachments filed under a channel or a task.
func (w *world) filesOn(category string, ref uuid.UUID) []fileRow {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `
		SELECT id, uploaded_by, category, ref_id, filename, size_bytes, object_key
		FROM attachments WHERE org_id = $1 AND category = $2 AND ref_id = $3 AND deleted_at IS NULL
		ORDER BY created_at`, w.org.ID, category, ref.String())
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []fileRow
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.ID, &f.UploadedBy, &f.Category, &f.RefID, &f.Filename, &f.Size, &f.Key); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

// channel makes a private group channel of the world's organization.
func (w *world) channel(name string, members ...uuid.UUID) uuid.UUID {
	w.t.Helper()
	return testsupport.SeedChannel(w.t, w.pool, w.org, name, members...)
}

// sameBytes says whether two files are byte for byte the same.
func sameBytes(a, b []byte) bool { return len(a) > 0 && bytes.Equal(a, b) }
