package drive

// Drive stage 6: sending a Drive file into conversations and onto a task. The
// file goes as a copy filed under the conversation's or task's own key, an
// ordinary attachment uploaded by the sender, exactly as forwarding does.
// Written before the build, from .scratch/drive/spec.md section 6, criteria
// SC-8 to SC-13; the names the spec does not fix are in
// .scratch/drive/stage-6-test-contract.md.

import (
	"bytes"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// annsFile is a file in Ann's My files that nobody else has access to.
func (w *convWorld) annsFile(name string, size int) (itemJSON, []byte) {
	w.t.Helper()
	body := contentOf(name, size)
	return w.upload(w.ann, w.root(w.ann), name, body), body
}

// SC-8: sending a Drive file into two channels makes one message in each,
// with an attachment uploaded by the sender under each channel's chat key,
// and adds its size twice to the sender's usage.
func TestSC8SendingADriveFileIntoTwoChannelsMakesACopyInEach(t *testing.T) {
	w := newConvWorld(t)
	one := w.channel("marketing", w.ann, w.bob)
	two := w.channel("sales", w.ann, w.cy)
	file, body := w.annsFile("pitch.pdf", 2048)
	if got := w.used(w.ann); got != 2048 {
		t.Fatalf("Ann's usage before: %d", got)
	}

	rec := w.sendToChannels(w.ann, file.ID, "The new pitch", one, two)
	expectCode(t, rec, http.StatusCreated, "POST /drive/items/:id/send")
	answer := decode[struct {
		Messages []sentMessageJSON `json:"messages"`
	}](t, rec)
	if len(answer.Messages) != 2 {
		t.Fatalf("SC-8: one message per channel, got %d", len(answer.Messages))
	}
	inAnswer := map[uuid.UUID]sentMessageJSON{}
	for _, m := range answer.Messages {
		inAnswer[m.ChannelID] = m
	}

	for _, ch := range []uuid.UUID{one, two} {
		if n := w.messagesIn(ch); n != 1 {
			t.Errorf("SC-8: one message in %s, got %d", ch, n)
		}
		var msgID, author uuid.UUID
		var content string
		if err := w.pool.QueryRow(w.ctx(), `SELECT id, user_id, content FROM messages WHERE channel_id = $1`, ch).Scan(&msgID, &author, &content); err != nil {
			t.Fatalf("SC-8: the message in %s: %v", ch, err)
		}
		if author != w.ann || content != "The new pitch" {
			t.Errorf("SC-8: the message is Ann's, with her words: %s %q", author, content)
		}
		copies := w.copiesIn(ch)
		if len(copies) != 1 {
			t.Fatalf("SC-8: one attachment in %s, got %d", ch, len(copies))
		}
		c := copies[0]
		if c.category != "chat" || c.refID != ch.String() || c.uploadedBy != w.ann || c.messageID == nil || *c.messageID != msgID {
			t.Errorf("SC-8: an ordinary chat attachment uploaded by Ann on that message: %+v", c)
		}
		if c.filename != "pitch.pdf" || c.size != 2048 {
			t.Errorf("SC-8: the copy keeps the file's name and size: %q %d", c.filename, c.size)
		}
		if prefix := fmt.Sprintf("org-%s/chat/%s/", w.org.ID, ch); !strings.HasPrefix(c.key, prefix) || strings.Count(c.key, "/") != 3 {
			t.Errorf("SC-8: the copy is under the channel's chat key %q: %q", prefix, c.key)
		}
		if c.key == w.keyOf(file.ID) {
			t.Errorf("SC-8: the copy is a copy, not the Drive object")
		}
		if !w.stored(c.key) {
			t.Errorf("SC-8: the copy's bytes are in the bucket")
		}
		m, ok := inAnswer[ch]
		if !ok || m.ID != msgID || len(m.Attachments) != 1 || m.Attachments[0].ID != c.id.String() || m.Attachments[0].Filename != "pitch.pdf" {
			t.Errorf("SC-8: the answer carries the message in %s with its file: %+v", ch, m)
		}
	}
	if code, got := w.downloadAsMember(w.ann, w.copiesIn(one)[0].key, "pitch.pdf"); code != http.StatusOK || !bytes.Equal(got, body) {
		t.Errorf("SC-8: the copy holds the Drive file's bytes: %d", code)
	}

	// Each copy counts against Ann, as any file she sends does.
	if got := w.used(w.ann); got != 2048*3 {
		t.Errorf("SC-8: Ann's usage is the Drive file and two copies: %d, want %d", got, 2048*3)
	}
	if got := w.me(w.ann).Breakdown.Chat; got != 2048*2 {
		t.Errorf("SC-8: the copies count under Chat: %d", got)
	}
	// They are hers, so Shared in conversations lists both.
	if rows := w.conversations(w.ann, "kind=chat"); len(rows) != 2 {
		t.Errorf("SC-8: both copies are in Ann's Shared in conversations: %v", convNames(rows))
	}
	// The Drive file is untouched.
	if got := w.names(w.ann, w.root(w.ann)); strings.Join(got, "|") != "pitch.pdf" {
		t.Errorf("SC-8: the Drive file stays where it was: %v", got)
	}
}

// Several files go as one message, as the chat composer sends them: up to 10
// files, up to 10 conversations.
func TestSC8SeveralFilesGoTogetherWithinTheLimits(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("handbook", w.ann, w.bob)
	a, _ := w.annsFile("a.txt", 10)
	b, _ := w.annsFile("b.txt", 20)

	rec := w.do(w.ann, http.MethodPost, "/api/drive/send", map[string]any{
		"itemIds": []uuid.UUID{a.ID, b.ID}, "channelIds": []uuid.UUID{ch}, "message": "",
	})
	expectCode(t, rec, http.StatusCreated, "POST /drive/send with two files")
	if n := w.messagesIn(ch); n != 1 {
		t.Errorf("SC-8: two files go as one message: %d messages", n)
	}
	var names []string
	for _, c := range w.copiesIn(ch) {
		names = append(names, c.filename)
	}
	sort.Strings(names)
	if strings.Join(names, "|") != "a.txt|b.txt" {
		t.Errorf("SC-8: the message carries both: %v", names)
	}

	// Eleven files, or eleven conversations, are refused and send nothing.
	var eleven []uuid.UUID
	for i := 0; i < 11; i++ {
		f, _ := w.annsFile(fmt.Sprintf("f%02d.txt", i), 5)
		eleven = append(eleven, f.ID)
	}
	rec = w.do(w.ann, http.MethodPost, "/api/drive/send", map[string]any{
		"itemIds": eleven, "channelIds": []uuid.UUID{ch}, "message": "too many",
	})
	expectCode(t, rec, http.StatusBadRequest, "eleven files at once")
	var targets []uuid.UUID
	for i := 0; i < 11; i++ {
		targets = append(targets, w.channel(fmt.Sprintf("room-%02d", i), w.ann))
	}
	expectCode(t, w.sendToChannels(w.ann, a.ID, "everywhere", targets...), http.StatusBadRequest, "eleven conversations at once")
	expectCode(t, w.sendToChannels(w.ann, a.ID, "nowhere"), http.StatusBadRequest, "no conversation at all")
	if n := w.messagesIn(ch); n != 1 {
		t.Errorf("SC-8: a refused send sends nothing: %d messages", n)
	}
	for _, target := range targets {
		if n := w.messagesIn(target); n != 0 {
			t.Errorf("SC-8: a refused send sends nothing to %s: %d", target, n)
		}
	}

	// A folder is not a file to send.
	folder := w.mkdir(w.ann, w.root(w.ann), "Plans")
	expectCode(t, w.sendToChannels(w.ann, folder.ID, "", ch), http.StatusBadRequest, "sending a folder")
}

// SC-9: a member of the target channel who has no access to the Drive file
// can open the sent copy.
func TestSC9EverybodyInTheChannelOpensTheCopyWhateverTheDriveSharing(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("finance", w.ann, w.bob)
	file, body := w.annsFile("forecast.pdf", 900)

	// Bob cannot see the Drive file.
	expectCode(t, w.get(w.bob, itemPath(file.ID)), http.StatusNotFound, "Bob asking for Ann's Drive file")

	expectCode(t, w.sendToChannels(w.ann, file.ID, "", ch), http.StatusCreated, "send")
	c := w.copiesIn(ch)
	if len(c) != 1 {
		t.Fatalf("SC-9: one copy in the channel, got %d", len(c))
	}
	code, got := w.downloadAsMember(w.bob, c[0].key, "forecast.pdf")
	if code != http.StatusOK || !bytes.Equal(got, body) {
		t.Errorf("SC-9: Bob opens the sent copy from the channel: %d, %d bytes", code, len(got))
	}
	// Still nothing in Drive for Bob.
	expectCode(t, w.get(w.bob, linkPath(file.ID)), http.StatusNotFound, "Bob asking for the Drive file's link")
	// And Cy, who is not in the channel, opens neither.
	if code, _ := w.downloadAsMember(w.cy, c[0].key, "forecast.pdf"); code == http.StatusOK {
		t.Errorf("SC-9: Cy, outside the channel, cannot open the copy")
	}

	// A viewer of a shared Drive file may send it too; the copy is the viewer's.
	w.share(w.ann, file.ID, "none", toUser(w.bob, "viewer"))
	bobs := w.channel("bob-and-cy", w.bob, w.cy)
	expectCode(t, w.sendToChannels(w.bob, file.ID, "from Ann's Drive", bobs), http.StatusCreated, "a viewer sends the file")
	cc := w.copiesIn(bobs)
	if len(cc) != 1 || cc[0].uploadedBy != w.bob {
		t.Fatalf("SC-9: the viewer's send is a copy uploaded by the viewer: %+v", cc)
	}
	if code, got := w.downloadAsMember(w.cy, cc[0].key, "forecast.pdf"); code != http.StatusOK || !bytes.Equal(got, body) {
		t.Errorf("SC-9: Cy opens the copy Bob sent: %d", code)
	}
	if got := w.used(w.bob); got != 900 {
		t.Errorf("SC-9: the copy counts against Bob, who sent it: %d", got)
	}
}

// SC-10: sending into a channel the caller cannot post in, or a file the
// caller cannot view, answers 403 or 404, and nothing is sent anywhere.
func TestSC10ASendThatIsNotAllowedSendsNothingAnywhere(t *testing.T) {
	w := newConvWorld(t)
	mine := w.channel("my-team", w.ann, w.bob)
	theirs := w.channel("not-mine", w.bob, w.cy) // Ann is not in it
	file, _ := w.annsFile("secret.pdf", 500)
	objectsIn := func(ch uuid.UUID) int { return len(w.objectsUnder(fmt.Sprintf("org-%s/chat/%s/", w.org.ID, ch))) }

	// One channel Ann may post in and one she may not: refused as a whole.
	rec := w.sendToChannels(w.ann, file.ID, "for both", mine, theirs)
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Errorf("SC-10: a channel Ann cannot post in answers 403 or 404, got %d: %s", rec.Code, rec.Body.String())
	}
	// A channel that does not exist.
	rec = w.sendToChannels(w.ann, file.ID, "", mine, uuid.New())
	expectCode(t, rec, http.StatusNotFound, "a channel that does not exist")

	// A Drive file Bob cannot view, into a channel he is in.
	rec = w.sendToChannels(w.bob, file.ID, "", mine)
	expectCode(t, rec, http.StatusNotFound, "a file Bob cannot see")
	// A trashed file, even its owner's.
	gone, _ := w.annsFile("old.pdf", 50)
	expectCode(t, w.trash(w.ann, gone.ID), http.StatusOK, "trash old.pdf")
	expectCode(t, w.sendToChannels(w.ann, gone.ID, "", mine), http.StatusNotFound, "a file in the trash")
	// Onto a task: one that does not exist, and a file Bob cannot see.
	task := w.task("Plan", w.ann)
	expectCode(t, w.attachToTask(w.ann, file.ID, uuid.New()), http.StatusNotFound, "a task that does not exist")
	expectCode(t, w.attachToTask(w.bob, file.ID, task), http.StatusNotFound, "attaching a file Bob cannot see")

	for _, ch := range []uuid.UUID{mine, theirs} {
		if n := w.messagesIn(ch); n != 0 {
			t.Errorf("SC-10: nothing was sent to %s: %d messages", ch, n)
		}
		if n := len(w.copiesIn(ch)); n != 0 {
			t.Errorf("SC-10: no attachment was made in %s: %d", ch, n)
		}
		if n := objectsIn(ch); n != 0 {
			t.Errorf("SC-10: nothing was copied under %s: %d objects", ch, n)
		}
	}
	if n := w.count(`SELECT COUNT(*) FROM task_comments WHERE task_id = $1`, task); n != 0 {
		t.Errorf("SC-10: no comment was written: %d", n)
	}
	if got := w.used(w.ann); got != 550 {
		t.Errorf("SC-10: Ann's usage is her two Drive files only: %d", got)
	}
	if got := w.used(w.bob); got != 0 {
		t.Errorf("SC-10: Bob's usage is unchanged: %d", got)
	}
}

// SC-11: sending when full answers 413 and nothing is sent.
func TestSC11SendingWhenFullIsRefusedAndNothingIsSent(t *testing.T) {
	w := newConvWorld(t)
	one := w.channel("north", w.ann, w.bob)
	two := w.channel("south", w.ann, w.cy)
	file, _ := w.annsFile("map.png", 400)
	task := w.task("Print the map", w.ann)

	// Room for one copy is not room for two.
	w.setQuota(w.ann, 1000) // 400 used: 600 left
	rec := w.sendToChannels(w.ann, file.ID, "", one, two)
	b := refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.UsedBytes != 400 || b.QuotaBytes == nil || *b.QuotaBytes != 1000 {
		t.Errorf("SC-11: the refusal's numbers: %+v", b)
	}
	// Full: nothing at all.
	w.setQuota(w.ann, 400)
	rec = w.sendToChannels(w.ann, file.ID, "", one)
	b = refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.Error != "You have used all "+humanOf(400)+" of your storage, so new files cannot be uploaded."+moreSpace {
		t.Errorf("SC-11: the words: %q", b.Error)
	}
	rec = w.attachToTask(w.ann, file.ID, task)
	refusalOf(t, rec.Code, rec.Body.Bytes())

	for _, ch := range []uuid.UUID{one, two} {
		if n := w.messagesIn(ch); n != 0 {
			t.Errorf("SC-11: nothing was sent to %s: %d", ch, n)
		}
		if n := len(w.objectsUnder(fmt.Sprintf("org-%s/chat/%s/", w.org.ID, ch))); n != 0 {
			t.Errorf("SC-11: nothing was copied under %s: %d", ch, n)
		}
	}
	if n := w.count(`SELECT COUNT(*) FROM task_comments WHERE task_id = $1`, task); n != 0 {
		t.Errorf("SC-11: no comment was written: %d", n)
	}
	if n := len(w.objectsUnder(fmt.Sprintf("org-%s/tasks/%s/", w.org.ID, task))); n != 0 {
		t.Errorf("SC-11: nothing was copied under the task: %d", n)
	}
	if got := w.used(w.ann); got != 400 {
		t.Errorf("SC-11: Ann's usage is unchanged: %d", got)
	}

	// With room for exactly one copy, one channel is fine.
	w.setQuota(w.ann, 800)
	expectCode(t, w.sendToChannels(w.ann, file.ID, "", one), http.StatusCreated, "a send that fits exactly")
}

// SC-12: trashing and deleting forever the Drive file afterwards leaves the
// sent copies openable.
func TestSC12TheSentCopiesOutliveTheDriveFile(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("archive", w.ann, w.bob)
	task := w.task("Keep the record", w.ann)
	file, body := w.annsFile("minutes.pdf", 1300)
	driveKey := w.keyOf(file.ID)

	expectCode(t, w.sendToChannels(w.ann, file.ID, "minutes", ch), http.StatusCreated, "send")
	expectCode(t, w.attachToTask(w.ann, file.ID, task), http.StatusCreated, "attach")

	expectCode(t, w.trash(w.ann, file.ID), http.StatusOK, "trash the Drive file")
	expectCode(t, w.deleteForever(w.ann, file.ID), http.StatusOK, "delete it forever")
	if w.exists(file.ID) || w.stored(driveKey) {
		t.Fatalf("the Drive file and its bytes are gone")
	}

	chatCopy := w.copiesIn(ch)
	taskCopy := w.copiesIn(task)
	if len(chatCopy) != 1 || len(taskCopy) != 1 {
		t.Fatalf("SC-12: the copies are still filed: chat %d, task %d", len(chatCopy), len(taskCopy))
	}
	if code, got := w.downloadAsMember(w.bob, chatCopy[0].key, "minutes.pdf"); code != http.StatusOK || !bytes.Equal(got, body) {
		t.Errorf("SC-12: Bob still opens the copy in the channel: %d", code)
	}
	if code, got := w.downloadAsMember(w.cy, taskCopy[0].key, "minutes.pdf"); code != http.StatusOK || !bytes.Equal(got, body) {
		t.Errorf("SC-12: Cy still opens the copy on the task: %d", code)
	}
	// The copies still count against Ann; the Drive file no longer does.
	if got := w.used(w.ann); got != 2600 {
		t.Errorf("SC-12: Ann's usage is the two copies: %d, want 2600", got)
	}
}

// SC-13: attaching a Drive file to a task adds it to a new comment from the
// sender, opened by anyone who can open the task.
func TestSC13AttachingADriveFileToATaskMakesACommentWithACopy(t *testing.T) {
	w := newConvWorld(t)
	task := w.task("Review the design", w.org.OwnerID)
	file, body := w.annsFile("design.png", 750)

	rec := w.attachToTask(w.ann, file.ID, task)
	expectCode(t, rec, http.StatusCreated, "POST /drive/items/:id/attach")
	comment := decode[struct {
		ID          uuid.UUID `json:"id"`
		TaskID      uuid.UUID `json:"taskId"`
		UserID      uuid.UUID `json:"userId"`
		Attachments []struct {
			ID       uuid.UUID `json:"id"`
			Filename string    `json:"filename"`
		} `json:"attachments"`
	}](t, rec)
	if comment.TaskID != task || comment.UserID != w.ann || len(comment.Attachments) != 1 || comment.Attachments[0].Filename != "design.png" {
		t.Errorf("SC-13: the answer is Ann's new comment with the file: %+v", comment)
	}

	if n := w.count(`SELECT COUNT(*) FROM task_comments WHERE task_id = $1 AND user_id = $2`, task, w.ann); n != 1 {
		t.Errorf("SC-13: one new comment from Ann: %d", n)
	}
	copies := w.copiesIn(task)
	if len(copies) != 1 {
		t.Fatalf("SC-13: one attachment on the task, got %d", len(copies))
	}
	c := copies[0]
	if c.category != "tasks" || c.uploadedBy != w.ann || c.commentID == nil || *c.commentID != comment.ID || c.filename != "design.png" || c.size != 750 {
		t.Errorf("SC-13: an ordinary task comment file uploaded by Ann: %+v", c)
	}
	if prefix := fmt.Sprintf("org-%s/tasks/%s/", w.org.ID, task); !strings.HasPrefix(c.key, prefix) {
		t.Errorf("SC-13: the copy is under the task's key %q: %q", prefix, c.key)
	}

	// The comments, as the task page reads them, carry it.
	comments, err := w.tasks.ListComments(w.ctx(), w.org.ID, task)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || len(comments[0].Attachments) != 1 || comments[0].Attachments[0].Filename != "design.png" {
		t.Errorf("SC-13: the task's comments show the file: %+v", comments)
	}

	// Anybody who can open the task opens it, though the Drive file is Ann's alone.
	for _, who := range []uuid.UUID{w.bob, w.cy, w.org.OwnerID} {
		if code, got := w.downloadAsMember(who, c.key, "design.png"); code != http.StatusOK || !bytes.Equal(got, body) {
			t.Errorf("SC-13: %s opens the file on the task: %d", who, code)
		}
	}
	if got := w.used(w.ann); got != 1500 {
		t.Errorf("SC-13: the copy counts against Ann: %d", got)
	}
	if got := w.me(w.ann).Breakdown.Tasks; got != 750 {
		t.Errorf("SC-13: under Task comments: %d", got)
	}

	// A deleted task takes nothing more.
	w.exec(`UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, task)
	expectCode(t, w.attachToTask(w.ann, file.ID, task), http.StatusNotFound, "attaching to a deleted task")
}
