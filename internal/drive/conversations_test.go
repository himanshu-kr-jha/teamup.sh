package drive

// Drive stage 6: Shared in conversations, the files a person sent in chats,
// task comments and meetings, which count against them.
// Written before the build, from .scratch/drive/spec.md section 6, criteria
// SC-1 to SC-4 and SC-18; the names the spec does not fix are in
// .scratch/drive/stage-6-test-contract.md.

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// SC-1: GET /conversations lists a chat file, a task comment file and a
// meeting file the caller sent, each with where it was sent, and not files
// other people sent.
func TestSC1SharedInConversationsListsWhatTheCallerSentAndWhere(t *testing.T) {
	w := newConvWorld(t)
	general := w.channel("design-review", w.ann, w.bob)
	dm := w.directMessage(w.ann, w.bob)
	task := w.task("Write the brief", w.org.OwnerID)
	call := w.meeting("Weekly review", w.ann, w.bob)

	chatFile := w.sendChatFile(w.ann, general, "mock.png", 300)
	dmFile := w.sendChatFile(w.ann, dm, "contract.pdf", 200)
	taskFile := w.sendTaskFile(w.ann, task, "brief.pdf", 500)
	meetFile := w.sendMeetingFile(w.ann, call, "deck.pdf", 400)
	// What other people sent, in the same places, is not Ann's.
	bobsChat := w.sendChatFile(w.bob, general, "bobs.png", 900)
	bobsTask := w.sendTaskFile(w.bob, task, "bobs.pdf", 800)
	bobsMeet := w.sendMeetingFile(w.bob, call, "bobs-deck.pdf", 700)
	// A file Ann uploaded but has not sent yet is not "shared" anywhere.
	unsent, _ := w.uploadAttachment(w.ann, "chat", general.String(), "draft.txt", contentOf("draft.txt", 50))

	rows := w.conversations(w.ann, "")
	if len(rows) != 4 {
		t.Fatalf("SC-1: Ann sent four files, listed %d: %v", len(rows), convNames(rows))
	}
	for _, other := range []uuid.UUID{bobsChat.id, bobsTask.id, bobsMeet.id, unsent} {
		if convByID(rows, other) != nil {
			t.Errorf("SC-1: %s is not a file Ann sent, yet it is listed", other)
		}
	}

	want := []struct {
		f     sentFile
		kind  string
		name  string
		ctype string
		where string
	}{
		{chatFile, "chat", "mock.png", "image/png", "design-review"},
		{dmFile, "chat", "contract.pdf", "application/pdf", "Direct message with Bob Baker"},
		{taskFile, "tasks", "brief.pdf", "application/pdf", "Write the brief"},
		{meetFile, "meetings", "deck.pdf", "application/pdf", "Weekly review"},
	}
	for _, c := range want {
		r := convByID(rows, c.f.id)
		if r == nil {
			t.Errorf("SC-1: %s is not listed", c.name)
			continue
		}
		if r.Kind != c.kind || r.Name != c.name || r.SizeBytes != int64(c.f.size) || r.ContentType != c.ctype {
			t.Errorf("SC-1: %s listed as %+v", c.name, *r)
		}
		if r.Where != c.where {
			t.Errorf("SC-1: %s was sent in %q, listed as %q", c.name, c.where, r.Where)
		}
		if r.SentAt.IsZero() {
			t.Errorf("SC-1: %s has no date sent", c.name)
		}
		if !r.CanOpenSource {
			t.Errorf("SC-1: Ann is still in every conversation, so she can open where %s was sent", c.name)
		}
	}

	// Each row says how to get back to where it was sent.
	if r := convByID(rows, chatFile.id); r != nil {
		if r.ChannelID == nil || *r.ChannelID != general || r.MessageID == nil || *r.MessageID != chatFile.message {
			t.Errorf("SC-1: the chat row points at its channel and message: %+v", *r)
		}
	}
	if r := convByID(rows, taskFile.id); r != nil {
		if r.TaskID == nil || *r.TaskID != task || r.CommentID == nil || *r.CommentID != taskFile.message {
			t.Errorf("SC-1: the task row points at its task and comment: %+v", *r)
		}
	}
	if r := convByID(rows, meetFile.id); r != nil {
		if r.CallID == nil || *r.CallID != call {
			t.Errorf("SC-1: the meeting row points at its call: %+v", *r)
		}
	}

	// Newest first by default; sort=size puts the largest first.
	w.exec(`UPDATE messages SET created_at = NOW() - interval '3 hours' WHERE id = $1`, chatFile.message)
	w.exec(`UPDATE attachments SET created_at = NOW() - interval '3 hours' WHERE id = $1`, chatFile.id)
	byDate := w.conversations(w.ann, "sort=date")
	if len(byDate) == 4 && byDate[3].ID != chatFile.id {
		t.Errorf("SC-1: by date the oldest (mock.png, sent three hours ago) is last: %v", convNames(byDate))
	}
	if got := strings.Join(convNames(w.conversations(w.ann, "")), "|"); got != strings.Join(convNames(byDate), "|") {
		t.Errorf("SC-1: the default order is by date: %s", got)
	}
	if got := strings.Join(convNames(w.conversations(w.ann, "sort=size")), "|"); got != "brief.pdf|deck.pdf|mock.png|contract.pdf" {
		t.Errorf("SC-1: by size, largest first: %s", got)
	}

	// kind narrows the list.
	if got := strings.Join(convNames(w.conversations(w.ann, "kind=chat&sort=size")), "|"); got != "mock.png|contract.pdf" {
		t.Errorf("SC-1: kind=chat: %s", got)
	}
	if got := strings.Join(convNames(w.conversations(w.ann, "kind=tasks")), "|"); got != "brief.pdf" {
		t.Errorf("SC-1: kind=tasks: %s", got)
	}
	if got := strings.Join(convNames(w.conversations(w.ann, "kind=meetings")), "|"); got != "deck.pdf" {
		t.Errorf("SC-1: kind=meetings: %s", got)
	}
	for _, bad := range []string{"kind=drive", "sort=name"} {
		rec := w.get(w.ann, "/api/drive/conversations?"+bad)
		expectCode(t, rec, http.StatusBadRequest, "GET /drive/conversations?"+bad)
	}

	// Bob sees his own three, not Ann's.
	bobs := w.conversations(w.bob, "")
	if len(bobs) != 3 || convByID(bobs, bobsChat.id) == nil || convByID(bobs, bobsTask.id) == nil || convByID(bobs, bobsMeet.id) == nil {
		t.Errorf("SC-1: Bob lists exactly what he sent: %v", convNames(bobs))
	}
	// Cy sent nothing.
	if rows := w.conversations(w.cy, ""); len(rows) != 0 {
		t.Errorf("SC-1: Cy sent nothing: %v", convNames(rows))
	}
	// Without a session there is no list.
	rec := send(t, router(w.files, w.svc, nil), http.MethodGet, "/api/drive/conversations", nil)
	expectCode(t, rec, http.StatusUnauthorized, "GET /drive/conversations without a session")
}

// SC-2: a chat file whose message is deleted is no longer listed and no
// longer counts.
func TestSC2AFileWhoseMessageIsDeletedIsNotListedAndDoesNotCount(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("standup", w.ann, w.bob)
	kept := w.sendChatFile(w.ann, ch, "kept.txt", 100)
	gone := w.sendChatFile(w.ann, ch, "gone.txt", 250)
	if got := w.used(w.ann); got != 350 {
		t.Fatalf("Ann's usage before: %d, want 350", got)
	}

	// Ann deletes the message inside its first three minutes, as chat allows.
	if err := w.chat.DeleteMessage(w.ctx(), gone.message, w.ann); err != nil {
		t.Fatalf("delete the message: %v", err)
	}

	rows := w.conversations(w.ann, "")
	if convByID(rows, gone.id) != nil {
		t.Errorf("SC-2: the file of a deleted message is still listed: %v", convNames(rows))
	}
	if convByID(rows, kept.id) == nil {
		t.Errorf("SC-2: the other file is still listed: %v", convNames(rows))
	}
	if got := w.used(w.ann); got != 100 {
		t.Errorf("SC-2: the deleted message's file no longer counts: usage %d, want 100", got)
	}
	// Nor can it be fetched from Drive's list.
	expectCode(t, w.get(w.ann, convLinkPath("chat", gone.id)), http.StatusNotFound, "link to a deleted message's file")
}

// SC-3: a person who has left a channel still sees their file from it, can
// download it, and gets canOpenSource false.
func TestSC3AfterLeavingAChannelTheSenderStillHasTheirFile(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("project-x", w.ann, w.bob)
	mine := w.sendChatFile(w.ann, ch, "spec.pdf", 640)
	bobs := w.sendChatFile(w.bob, ch, "review.pdf", 320)

	if err := w.chat.RemoveMember(w.ctx(), w.org.ID, ch, w.ann); err != nil {
		t.Fatalf("Ann leaves the channel: %v", err)
	}
	// The conversation's own route no longer lets her in: she is not a member.
	if code, _ := w.downloadAsMember(w.ann, mine.key, "spec.pdf"); code == http.StatusOK {
		t.Fatalf("after leaving, the channel's own route still opens the file for Ann")
	}

	rows := w.conversations(w.ann, "")
	r := convByID(rows, mine.id)
	if r == nil {
		t.Fatalf("SC-3: after leaving, Ann still sees her file: %v", convNames(rows))
	}
	if r.CanOpenSource {
		t.Errorf("SC-3: canOpenSource is false once Ann has left the channel")
	}
	if r.Where != "project-x" {
		t.Errorf("SC-3: it still says where it was sent: %q", r.Where)
	}
	if got := w.used(w.ann); got != 640 {
		t.Errorf("SC-3: it still counts against her: %d", got)
	}

	// She can download it, and preview it, from Drive.
	for _, q := range []string{"", "?inline=1"} {
		rec := w.get(w.ann, convLinkPath("chat", mine.id)+q)
		expectCode(t, rec, http.StatusOK, "GET the conversation file's link"+q)
		link := decode[linkJSON](t, rec)
		if link.ExpiresAt.IsZero() {
			t.Errorf("SC-3: the link says when it expires")
		}
		code, body := w.fetch(link.URL)
		if code != http.StatusOK || !bytes.Equal(body, mine.body) {
			t.Errorf("SC-3: the link%s gives the file's bytes: %d, %d bytes", q, code, len(body))
		}
	}

	// The link is only ever for the caller's own file.
	expectCode(t, w.get(w.ann, convLinkPath("chat", bobs.id)), http.StatusNotFound, "Ann asking for Bob's file through Drive")
	expectCode(t, w.get(w.bob, convLinkPath("chat", mine.id)), http.StatusNotFound, "Bob asking for Ann's file through Drive")
	expectCode(t, w.get(w.ann, convLinkPath("tasks", mine.id)), http.StatusNotFound, "the right id under the wrong kind")
	expectCode(t, w.get(w.ann, convLinkPath("chat", uuid.New())), http.StatusNotFound, "an id that is nothing")
}

// SC-4: the rows of Shared in conversations cannot be renamed, moved or
// trashed through any Drive route: each answers 404.
func TestSC4ConversationFilesAreNotDriveItems(t *testing.T) {
	w := newConvWorld(t)
	root := w.root(w.ann)
	ch := w.channel("ops", w.ann, w.bob)
	f := w.sendChatFile(w.ann, ch, "runbook.pdf", 210)
	task := w.task("Fix the build", w.ann)
	tf := w.sendTaskFile(w.ann, task, "log.txt", 90)
	call := w.meeting("Retro", w.ann)
	mf := w.sendMeetingFile(w.ann, call, "board.png", 120)

	for _, id := range []uuid.UUID{f.id, tf.id, mf.id} {
		ids := []uuid.UUID{id}
		checks := []struct {
			what string
			rec  func() int
		}{
			{"GET /items/:id", func() int { return w.get(w.ann, itemPath(id)).Code }},
			{"GET /items/:id/link", func() int { return w.get(w.ann, linkPath(id)).Code }},
			{"PATCH /items/:id", func() int { return w.rename(w.ann, id, "renamed.pdf").Code }},
			{"POST /items/move", func() int { return w.move(w.ann, root, ids...).Code }},
			{"POST /items/trash", func() int { return w.trash(w.ann, ids...).Code }},
			{"POST /items/restore", func() int { return w.restore(w.ann, ids...).Code }},
			{"POST /items/delete-forever", func() int { return w.deleteForever(w.ann, ids...).Code }},
			{"PUT /items/:id/sharing", func() int { return w.putSharing(w.ann, id, "viewer").Code }},
			{"GET /items/:id/sharing", func() int { return w.get(w.ann, itemPath(id)+"/sharing").Code }},
			{"POST /items/:id/send", func() int { return w.sendToChannels(w.ann, id, "", ch).Code }},
			{"POST /items/:id/attach", func() int { return w.attachToTask(w.ann, id, task).Code }},
		}
		for _, c := range checks {
			if got := c.rec(); got != http.StatusNotFound {
				t.Errorf("SC-4: %s on a conversation file %s answers %d, want 404", c.what, id, got)
			}
		}
	}

	// Nothing about them changed.
	var name string
	var removed, deleted bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT filename, removed_at IS NOT NULL, deleted_at IS NOT NULL FROM attachments WHERE id = $1`, f.id).Scan(&name, &removed, &deleted); err != nil {
		t.Fatal(err)
	}
	if name != "runbook.pdf" || removed || deleted {
		t.Errorf("SC-4: the chat file is unchanged: %q removed=%v deleted=%v", name, removed, deleted)
	}
	if !w.stored(f.key) || !w.stored(tf.key) || !w.stored(mf.key) {
		t.Errorf("SC-4: every object is still stored")
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE kind = 'file'`); n != 0 {
		t.Errorf("SC-4: no Drive item was made: %d", n)
	}
	if rows := w.conversations(w.ann, ""); len(rows) != 3 {
		t.Errorf("SC-4: all three are still listed: %v", convNames(rows))
	}
}

// SC-18: a file removed from its conversation is no longer listed and no
// longer counts.
func TestSC18AFileRemovedFromItsConversationIsNotListedAndDoesNotCount(t *testing.T) {
	w := newConvWorld(t)
	root := w.root(w.ann)
	ch := w.channel("launch", w.ann, w.bob)
	task := w.task("Launch checklist", w.ann)
	call := w.meeting("Launch sync", w.ann)
	chatFile := w.sendChatFile(w.ann, ch, "poster.png", 700)
	taskFile := w.sendTaskFile(w.ann, task, "list.pdf", 300)
	meetFile := w.sendMeetingFile(w.ann, call, "notes.txt", 100)
	if got := w.used(w.ann); got != 1100 {
		t.Fatalf("Ann's usage before: %d, want 1100", got)
	}

	// The same route the message's own menu uses (stage 1).
	for _, f := range []sentFile{chatFile, taskFile} {
		rec := w.do(w.ann, http.MethodPost, "/api/files/"+f.id.String()+"/remove", nil)
		expectCode(t, rec, http.StatusOK, "POST /files/:id/remove")
	}
	// The meeting chat's route lives in the calls service; its effect on the row is this.
	w.exec(`UPDATE call_message_files SET removed_at = NOW(), removed_by = $2, bytes_deleted_at = NOW() WHERE id = $1`, meetFile.id, w.ann)

	if rows := w.conversations(w.ann, ""); len(rows) != 0 {
		t.Errorf("SC-18: removed files are not listed: %v", convNames(rows))
	}
	if got := w.used(w.ann); got != 0 {
		t.Errorf("SC-18: removed files no longer count: %d", got)
	}
	expectCode(t, w.get(w.ann, convLinkPath("chat", chatFile.id)), http.StatusNotFound, "a removed file's link from Drive")

	// A removed file cannot be saved into Drive either, by its sender or by
	// anybody who was in the conversation.
	for _, who := range []uuid.UUID{w.ann, w.bob} {
		dest := root
		if who == w.bob {
			dest = w.root(w.bob)
		}
		rec := w.save(who, "chat", chatFile.id, dest)
		expectCode(t, rec, http.StatusNotFound, "saving a removed file")
		if msg := errorOf(t, rec); msg != "File removed by the sender" {
			t.Errorf("SC-18: saving a removed file says %q", msg)
		}
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE kind = 'file'`); n != 0 {
		t.Errorf("SC-18: nothing was saved: %d", n)
	}
}
