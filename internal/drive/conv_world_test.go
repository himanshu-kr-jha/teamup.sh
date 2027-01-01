package drive

// What the Drive stage 6 tests add to the stage 2 and stage 4 worlds: chat and
// tasks wired into Drive as cmd/teamup wires them, files sent in channels,
// task comments and a meeting's chat the way people send them, and Drive's
// conversation routes as the browser asks for them.
//
// Written before the build, from .scratch/drive/spec.md section 6; the names
// the spec does not fix are in .scratch/drive/stage-6-test-contract.md.

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// convWorld is the sharing world with the real chat and tasks services given
// to Drive, so a file sent from Drive becomes a real message or comment.
type convWorld struct {
	*shareWorld
	chat  *chat.Service
	tasks *tasks.Service
}

func newConvWorld(t *testing.T) *convWorld {
	t.Helper()
	w := newShareWorld(t)
	c := chat.NewService(w.pool, nil)
	c.SetQuota(w.quota)
	c.SetObjectCopier(w.files)
	tk := tasks.NewService(w.pool)
	// The contract: Drive is given chat and tasks through setters, as files
	// is given Drive; *chat.Service and *tasks.Service satisfy what they take.
	w.svc.SetChat(c)
	w.svc.SetTasks(tk)
	// Files sent to yourself go to Drive, as cmd/teamup wires it.
	c.SetSelfFiles(w.svc)
	// Removing a sent file tells chat and tasks, as cmd/teamup wires it.
	w.files.AddRemovalListener(c)
	w.files.AddRemovalListener(tk)
	return &convWorld{shareWorld: w, chat: c, tasks: tk}
}

// contentOf is n bytes that say which file they are, so "the same bytes" can
// tell one file from another.
func contentOf(name string, n int) []byte {
	pattern := []byte(name + "|")
	out := bytes.Repeat(pattern, n/len(pattern)+1)
	return out[:n]
}

// ── Conversations ────────────────────────────────────────────────────────

// channel makes a private group channel of the world's organization.
func (w *world) channel(name string, members ...uuid.UUID) uuid.UUID {
	w.t.Helper()
	return testsupport.SeedChannel(w.t, w.pool, w.org, name, members...)
}

// directMessage opens the direct message between two people, as the chat
// screen's "new chat" does.
func (w *convWorld) directMessage(a, b uuid.UUID) uuid.UUID {
	w.t.Helper()
	ch, err := w.chat.OpenDirectMessage(w.ctx(), w.org.ID, a, b)
	if err != nil {
		w.t.Fatalf("open direct message: %v", err)
	}
	return ch.ID
}

// uploadAttachment puts a file up the way the chat composer and the task
// comment box do: ask for a URL, PUT the bytes, record it. It answers the
// attachment's id and object key; the file is not sent yet.
func (w *convWorld) uploadAttachment(who uuid.UUID, category, refID, name string, body []byte) (uuid.UUID, string) {
	w.t.Helper()
	// Made genuine for its name in place, as upload does.
	testsupport.MakeGenuine(name, body)
	rec := w.do(who, http.MethodPost, "/api/files/upload-url", map[string]any{
		"category": category, "refId": refID, "filename": name, "contentType": contentTypeOf(name), "size": len(body),
	})
	expectCode(w.t, rec, http.StatusOK, "POST /files/upload-url "+name)
	up := decode[struct {
		UploadURL string            `json:"uploadUrl"`
		ObjectKey string            `json:"objectKey"`
		Headers   map[string]string `json:"headers"`
	}](w.t, rec)
	if code := w.put(up.UploadURL, up.Headers, body); code != http.StatusOK {
		w.t.Fatalf("PUT %s: storage answered %d", name, code)
	}
	rec = w.do(who, http.MethodPost, "/api/files/record", map[string]any{
		"category": category, "refId": refID, "objectKey": up.ObjectKey, "filename": name,
		"contentType": contentTypeOf(name), "size": len(body),
	})
	expectCode(w.t, rec, http.StatusCreated, "POST /files/record "+name)
	att := decode[struct {
		ID        uuid.UUID `json:"id"`
		ObjectKey string    `json:"objectKey"`
	}](w.t, rec)
	// What was recorded: a checked copy beside the key the bytes went up to.
	return att.ID, att.ObjectKey
}

// sentFile is a file somebody sent in a conversation.
type sentFile struct {
	id      uuid.UUID // the attachments (or call_message_files) row
	key     string
	message uuid.UUID // the chat message, the task comment or the meeting chat message
	ref     uuid.UUID // the channel, the task or the call
	size    int
	body    []byte
}

// sendChatFile sends a file in a channel as who, with words.
func (w *convWorld) sendChatFile(who, channel uuid.UUID, name string, size int) sentFile {
	w.t.Helper()
	body := contentOf(name, size)
	att, key := w.uploadAttachment(who, "chat", channel.String(), name, body)
	msg, err := w.chat.SendMessage(w.ctx(), w.org.ID, channel, who, "here is "+name, nil, []uuid.UUID{att}, false)
	if err != nil {
		w.t.Fatalf("send %s: %v", name, err)
	}
	return sentFile{id: att, key: key, message: msg.ID, ref: channel, size: size, body: body}
}

// task makes a task, which everybody in the organization can open.
func (w *world) task(title string, reporter uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO tasks (id, org_id, reporter_id, title, status, priority, created_at)
		VALUES ($1, $2, $3, $4, 'todo', 'medium', NOW())`, id, w.org.ID, reporter, title)
	return id
}

// sendTaskFile posts a comment with a file on a task as who.
func (w *convWorld) sendTaskFile(who, task uuid.UUID, name string, size int) sentFile {
	w.t.Helper()
	body := contentOf(name, size)
	att, key := w.uploadAttachment(who, "tasks", task.String(), name, body)
	c, err := w.tasks.AddComment(w.ctx(), w.org.ID, task, who, "see "+name, []uuid.UUID{att})
	if err != nil {
		w.t.Fatalf("comment with %s: %v", name, err)
	}
	return sentFile{id: att, key: key, message: c.ID, ref: task, size: size, body: body}
}

// meeting makes a call titled title that who has joined.
func (w *world) meeting(title string, who ...uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO calls (id, org_id, room_name, title, call_type, status, created_by, started_at)
		VALUES ($1, $2, $3, $4, 'video', 'active', $5, NOW())`, id, w.org.ID, "room-"+id.String(), title, w.org.OwnerID)
	for _, u := range who {
		w.exec(`INSERT INTO call_participants (call_id, user_id, joined_at) VALUES ($1, $2, NOW())`, id, u)
	}
	return id
}

// sendMeetingFile stores a file a member sent in a meeting's chat, as the
// calls service records it once its message is sent.
func (w *world) sendMeetingFile(who, call uuid.UUID, name string, size int) sentFile {
	w.t.Helper()
	body := testsupport.MakeGenuine(name, contentOf(name, size))
	key := fmt.Sprintf("org-%s/meetings/%s/20261219T000000Z-%s-%s", w.org.ID, call, uuid.NewString()[:12], name)
	w.storeAt(key, body)
	msg := uuid.New()
	w.exec(`INSERT INTO call_messages (id, call_id, sender_user_id, sender_name, content) VALUES ($1, $2, $3, 'Member', $4)`,
		msg, call, who, "here is "+name)
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO call_message_files (org_id, call_id, message_id, uploaded_by_user, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		w.org.ID, call, msg, who, key, name, contentTypeOf(name), size).Scan(&id); err != nil {
		w.t.Fatalf("seed meeting file: %v", err)
	}
	return sentFile{id: id, key: key, message: msg, ref: call, size: size, body: body}
}

// downloadAsMember asks the generic file route for a link to a chat or task
// file, as the conversation's own page does, and fetches it.
func (w *world) downloadAsMember(who uuid.UUID, key, name string) (int, []byte) {
	w.t.Helper()
	q := url.Values{"objectKey": {key}, "filename": {name}}
	rec := w.do(who, http.MethodGet, "/api/files/download-url?"+q.Encode(), nil)
	if rec.Code != http.StatusOK {
		return rec.Code, rec.Body.Bytes()
	}
	link := decode[struct {
		DownloadURL string `json:"downloadUrl"`
	}](w.t, rec)
	return w.fetch(link.DownloadURL)
}

// ── Drive's conversation routes (see the contract) ───────────────────────

// convJSON is one row of Shared in conversations.
type convJSON struct {
	ID            uuid.UUID  `json:"id"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	SizeBytes     int64      `json:"sizeBytes"`
	ContentType   string     `json:"contentType"`
	SentAt        time.Time  `json:"sentAt"`
	Where         string     `json:"where"`
	CanOpenSource bool       `json:"canOpenSource"`
	ChannelID     *uuid.UUID `json:"channelId"`
	MessageID     *uuid.UUID `json:"messageId"`
	TaskID        *uuid.UUID `json:"taskId"`
	CommentID     *uuid.UUID `json:"commentId"`
	CallID        *uuid.UUID `json:"callId"`
}

func (w *world) conversations(who uuid.UUID, query string) []convJSON {
	w.t.Helper()
	path := "/api/drive/conversations"
	if query != "" {
		path += "?" + query
	}
	rec := w.do(who, http.MethodGet, path, nil)
	expectCode(w.t, rec, http.StatusOK, "GET "+path)
	return decode[struct {
		Items []convJSON `json:"items"`
	}](w.t, rec).Items
}

func convByID(rows []convJSON, id uuid.UUID) *convJSON {
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

func convNames(rows []convJSON) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

func convLinkPath(kind string, id uuid.UUID) string {
	return "/api/drive/conversations/" + kind + "/" + id.String() + "/link"
}

// save is POST /drive/save as who.
func (w *world) save(who uuid.UUID, kind string, source, parent uuid.UUID) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPost, "/api/drive/save", map[string]any{
		"source": map[string]any{"kind": kind, "id": source}, "parentId": parent,
	})
}

// sendToChannels is POST /drive/items/:id/send as who.
func (w *world) sendToChannels(who, item uuid.UUID, message string, channels ...uuid.UUID) *httptest.ResponseRecorder {
	w.t.Helper()
	if channels == nil {
		channels = []uuid.UUID{}
	}
	return w.do(who, http.MethodPost, "/api/drive/items/"+item.String()+"/send", map[string]any{
		"channelIds": channels, "message": message,
	})
}

// attachToTask is POST /drive/items/:id/attach as who.
func (w *world) attachToTask(who, item, task uuid.UUID) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPost, "/api/drive/items/"+item.String()+"/attach", map[string]any{"taskId": task})
}

// sentMessageJSON is one message POST /send answers, in chat's own shape.
type sentMessageJSON struct {
	ID          uuid.UUID `json:"id"`
	ChannelID   uuid.UUID `json:"channelId"`
	UserID      uuid.UUID `json:"userId"`
	Content     string    `json:"content"`
	Attachments []struct {
		ID        string `json:"id"`
		Filename  string `json:"filename"`
		SizeBytes int64  `json:"sizeBytes"`
		ObjectKey string `json:"objectKey"`
	} `json:"attachments"`
}

// chatCopy is an attachments row as the database holds it.
type chatCopy struct {
	id         uuid.UUID
	uploadedBy uuid.UUID
	category   string
	refID      string
	key        string
	filename   string
	size       int64
	messageID  *uuid.UUID
	commentID  *uuid.UUID
}

// copiesIn lists the attachments rows filed against a channel or task.
func (w *world) copiesIn(ref uuid.UUID) []chatCopy {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `
		SELECT id, uploaded_by, category, ref_id, object_key, filename, size_bytes, message_id, comment_id
		FROM attachments WHERE ref_id = $1 ORDER BY created_at`, ref.String())
	if err != nil {
		w.t.Fatalf("list attachments of %s: %v", ref, err)
	}
	defer rows.Close()
	var out []chatCopy
	for rows.Next() {
		var c chatCopy
		if err := rows.Scan(&c.id, &c.uploadedBy, &c.category, &c.refID, &c.key, &c.filename, &c.size, &c.messageID, &c.commentID); err != nil {
			w.t.Fatalf("scan attachment: %v", err)
		}
		out = append(out, c)
	}
	return out
}

func (w *world) messagesIn(channel uuid.UUID) int {
	return w.count(`SELECT COUNT(*) FROM messages WHERE channel_id = $1`, channel)
}

func (w *world) driveFilesOf(owner uuid.UUID) int {
	return w.count(`SELECT COUNT(*) FROM drive_items WHERE owner_id = $1 AND kind = 'file'`, owner)
}

// downloadItem fetches a Drive item's bytes through its link, as who.
func (w *world) downloadItem(who, item uuid.UUID) []byte {
	w.t.Helper()
	rec := w.get(who, linkPath(item))
	expectCode(w.t, rec, http.StatusOK, "GET /drive/items/:id/link")
	code, body := w.fetch(decode[linkJSON](w.t, rec).URL)
	if code != http.StatusOK {
		w.t.Fatalf("fetch the item's bytes: storage answered %d", code)
	}
	return body
}

// humanOf is a size in the words the refusals use (files.HumanBytes).
func humanOf(n int64) string { return files.HumanBytes(n) }
