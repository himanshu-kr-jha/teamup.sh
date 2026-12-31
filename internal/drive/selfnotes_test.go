package drive

// Files you send yourself (owner, 27 Dec 2026): a file sent in your own chat
// is also in your Drive, in "Sent to myself" in My files, as one stored copy
// counted once, as My files. Deleting it forever in Drive takes it out of the
// chat, and removing it in the chat, or deleting its message, takes it out of
// Drive. Written before the build.

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// selfChat is who's own chat.
func (w *convWorld) selfChat(who uuid.UUID) uuid.UUID {
	w.t.Helper()
	ch, err := w.chat.OpenDirectMessage(w.ctx(), w.org.ID, who, who)
	if err != nil {
		w.t.Fatalf("open your own chat: %v", err)
	}
	return ch.ID
}

// sentToMyself is the "Sent to myself" folder in who's My files, or uuid.Nil.
func (w *convWorld) sentToMyself(who uuid.UUID) uuid.UUID {
	w.t.Helper()
	for _, it := range w.list(who, w.root(who)).Items {
		if it.Kind == "folder" && it.Name == SentToMyselfFolder {
			return it.ID
		}
	}
	return uuid.Nil
}

// driveItemOf is the Drive item a chat file is, or uuid.Nil.
func (w *convWorld) driveItemOf(attachment uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id *uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT drive_item_id FROM attachments WHERE id = $1`, attachment).Scan(&id); err != nil {
		w.t.Fatalf("drive item of %s: %v", attachment, err)
	}
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func (w *convWorld) removedInChat(attachment uuid.UUID) bool {
	return w.count(`SELECT COUNT(*) FROM attachments WHERE id = $1 AND removed_at IS NOT NULL`, attachment) == 1
}

func TestAFileSentToYourselfIsInDriveOnceAndCountsOnceAsMyFiles(t *testing.T) {
	w := newConvWorld(t)
	mine := w.selfChat(w.ann)
	f := w.sendChatFile(w.ann, mine, "boarding-pass.pdf", 3000)

	folder := w.sentToMyself(w.ann)
	if folder == uuid.Nil {
		t.Fatalf("no %q folder in Ann's My files: %v", SentToMyselfFolder, w.names(w.ann, w.root(w.ann)))
	}
	items := w.list(w.ann, folder).Items
	if len(items) != 1 || items[0].Name != "boarding-pass.pdf" || items[0].SizeBytes != 3000 {
		t.Fatalf("the file is in Sent to myself: %+v", items)
	}
	item := items[0].ID
	if got := w.driveItemOf(f.id); got != item {
		t.Errorf("the chat file knows its Drive item: %s, want %s", got, item)
	}
	if w.keyOf(item) != f.key {
		t.Errorf("one stored copy: Drive's key %q, the chat's %q", w.keyOf(item), f.key)
	}
	if !bytes.Equal(w.downloadItem(w.ann, item), f.body) {
		t.Error("Drive opens the bytes that were sent")
	}
	me := w.me(w.ann)
	if me.UsedBytes != 3000 || me.Breakdown.MyFiles != 3000 || me.Breakdown.Chat != 0 {
		t.Errorf("counted once, as My files: used %d, breakdown %+v", me.UsedBytes, me.Breakdown)
	}
	for _, c := range w.conversations(w.ann, "") {
		if c.Name == "boarding-pass.pdf" {
			t.Error("a file in My files is not listed again among files in conversations")
		}
	}

	// A second file of the same name is numbered beside it, and a file sent
	// anywhere else stays a chat file.
	w.sendChatFile(w.ann, mine, "boarding-pass.pdf", 1000)
	if got := w.names(w.ann, folder); len(got) != 2 || got[0] == got[1] {
		t.Errorf("two files, two names: %v", got)
	}
	room := w.channel("travel", w.ann, w.bob)
	other := w.sendChatFile(w.ann, room, "itinerary.pdf", 500)
	if w.driveItemOf(other.id) != uuid.Nil {
		t.Error("a file sent to a channel went to Drive")
	}
	me = w.me(w.ann)
	if me.Breakdown.MyFiles != 4000 || me.Breakdown.Chat != 500 || me.UsedBytes != 4500 {
		t.Errorf("after three files: used %d, breakdown %+v", me.UsedBytes, me.Breakdown)
	}
}

func TestDeletingItForeverInDriveTakesItOutOfTheChat(t *testing.T) {
	w := newConvWorld(t)
	mine := w.selfChat(w.ann)
	f := w.sendChatFile(w.ann, mine, "receipt.png", 2000)
	item := w.driveItemOf(f.id)

	// In the trash, it still opens from the chat and counts once, as trash.
	expectCode(t, w.trash(w.ann, item), http.StatusOK, "trash")
	if w.removedInChat(f.id) {
		t.Fatal("the trash took it out of the chat")
	}
	if code, _ := w.downloadAsMember(w.ann, f.key, "receipt.png"); code != http.StatusOK {
		t.Errorf("a file in the trash still opens from the chat: %d", code)
	}
	if me := w.me(w.ann); me.UsedBytes != 2000 || me.Breakdown.Trash != 2000 {
		t.Errorf("in the trash, counted once as trash: %d %+v", me.UsedBytes, me.Breakdown)
	}
	expectCode(t, w.restore(w.ann, item), http.StatusOK, "restore")
	expectCode(t, w.trash(w.ann, item), http.StatusOK, "trash again")

	expectCode(t, w.deleteForever(w.ann, item), http.StatusOK, "delete forever")
	if !w.removedInChat(f.id) {
		t.Error("deleted forever in Drive, it is still in the chat")
	}
	if w.stored(f.key) {
		t.Error("the bytes are still stored")
	}
	if code, _ := w.downloadAsMember(w.ann, f.key, "receipt.png"); code == http.StatusOK {
		t.Error("the chat still opens it")
	}
	if me := w.me(w.ann); me.UsedBytes != 0 {
		t.Errorf("nothing counts any more: %d %+v", me.UsedBytes, me.Breakdown)
	}
}

func TestRemovingItInTheChatTakesItOutOfDrive(t *testing.T) {
	w := newConvWorld(t)
	mine := w.selfChat(w.ann)
	f := w.sendChatFile(w.ann, mine, "notes.txt", 1200)
	item := w.driveItemOf(f.id)

	expectCode(t, w.do(w.ann, http.MethodPost, "/api/files/"+f.id.String()+"/remove", nil), http.StatusOK, "remove the file")
	if w.exists(item) {
		t.Error("removed in the chat, it is still in Drive")
	}
	if w.stored(f.key) {
		t.Error("the bytes are still stored")
	}
	if me := w.me(w.ann); me.UsedBytes != 0 {
		t.Errorf("nothing counts any more: %d %+v", me.UsedBytes, me.Breakdown)
	}
}

func TestDeletingItsMessageTakesItOutOfDrive(t *testing.T) {
	w := newConvWorld(t)
	mine := w.selfChat(w.ann)
	f := w.sendChatFile(w.ann, mine, "scan.pdf", 1500)
	item := w.driveItemOf(f.id)
	// Days later: a note to yourself is yours to delete whenever.
	w.exec(`UPDATE messages SET created_at = NOW() - interval '3 days' WHERE id = $1`, f.message)

	if err := w.chat.DeleteMessage(w.ctx(), f.message, w.ann); err != nil {
		t.Fatalf("delete the message: %v", err)
	}
	if w.exists(item) {
		t.Error("its message deleted, the file is still in Drive")
	}
	if me := w.me(w.ann); me.UsedBytes != 0 {
		t.Errorf("nothing counts any more: %d %+v", me.UsedBytes, me.Breakdown)
	}
	// The bytes go with the hourly sweep of removed files.
	if _, err := w.files.SweepAbandonedUploads(w.ctx(), time.Hour); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if w.stored(f.key) {
		t.Error("the bytes outlived the sweep")
	}
}

func TestRenamingItInDriveKeepsTheNameItWasSentWith(t *testing.T) {
	w := newConvWorld(t)
	mine := w.selfChat(w.ann)
	f := w.sendChatFile(w.ann, mine, "draft.txt", 800)
	item := w.driveItemOf(f.id)
	expectCode(t, w.rename(w.ann, item, "final.txt"), http.StatusOK, "rename")
	var name string
	if err := w.pool.QueryRow(w.ctx(), `SELECT filename FROM attachments WHERE id = $1`, f.id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "draft.txt" {
		t.Errorf("the chat shows what was sent: %q", name)
	}
	if w.keyOf(item) != f.key {
		t.Error("renaming moved the bytes")
	}
}
