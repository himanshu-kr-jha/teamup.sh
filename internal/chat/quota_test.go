package chat

// Drive stage 1 in chat: sending and forwarding while full, and how a file its
// sender removed reads in the conversation. Written before the build, from
// .scratch/drive/spec.md section 1 and Q-10, Q-11, Q-41, Q-42, Q-45; names the
// spec does not fix are in .scratch/drive/stage-1-test-contract.md.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// quotaWorld is the forwarding world with quotas switched on.
func newQuotaForwardWorld(t *testing.T) (*forwardWorld, *quota.Service) {
	t.Helper()
	w := newForwardWorld(t)
	q := quota.NewService(w.svc.db)
	w.svc.SetQuota(q)
	return w, q
}

func setQuota(t *testing.T, q *quota.Service, w *forwardWorld, who uuid.UUID, n int64) {
	t.Helper()
	if err := q.SetPersonQuota(context.Background(), w.org.ID, w.org.OwnerID, who, quota.ModeCustom, &n); err != nil {
		t.Fatalf("set quota: %v", err)
	}
}

func usedBy(t *testing.T, q *quota.Service, w *forwardWorld, who uuid.UUID) int64 {
	t.Helper()
	n, err := q.Used(context.Background(), w.org.ID, who)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// removeAsTheFilesRouteDoes marks a file removed by its sender, as
// POST /api/files/:id/remove does in internal/files.
func removeAsTheFilesRouteDoes(t *testing.T, svc *Service, file, by uuid.UUID) {
	t.Helper()
	if _, err := svc.db.Exec(context.Background(), `UPDATE attachments SET removed_at = NOW(), removed_by = $2 WHERE id = $1`, file, by); err != nil {
		t.Fatal(err)
	}
}

func (w *forwardWorld) messageCount(t *testing.T, channel uuid.UUID) int {
	t.Helper()
	var n int
	if err := w.svc.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM messages WHERE channel_id = $1`, channel).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ── Q-10 ──────────────────────────────────────────────────────────────────

func TestQ10AFullPersonStillSendsAndForwardsMessagesWithNoFiles(t *testing.T) {
	w, q := newQuotaForwardWorld(t)
	ctx := context.Background()
	setQuota(t, q, w, w.alice, 0)

	if _, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.alice, "still here", nil, nil, false); err != nil {
		t.Errorf("Q-10: a message with no files is never refused: %v", err)
	}
	words, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "pass this on", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.ForwardMessage(ctx, w.org.ID, words.ID, w.alice, []uuid.UUID{w.target}, false); err != nil {
		t.Errorf("Q-10: a forward with no files is never refused: %v", err)
	}
}

// ── Q-11 ──────────────────────────────────────────────────────────────────

func TestQ11AFullPersonForwardingAFileIsRefusedAndNothingGoesAnywhere(t *testing.T) {
	w, q := newQuotaForwardWorld(t)
	ctx := context.Background()
	file := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "plan.pdf")
	orig, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "the plan", nil, []uuid.UUID{file}, false)
	if err != nil {
		t.Fatal(err)
	}
	second := testsupport.SeedChannel(t, w.svc.db, w.org, "second", w.alice)
	setQuota(t, q, w, w.alice, 0)
	before := w.messageCount(t, w.target) + w.messageCount(t, second)

	_, err = w.svc.ForwardMessage(ctx, w.org.ID, orig.ID, w.alice, []uuid.UUID{w.target, second}, false)
	if !apperrors.IsCode(err, apperrors.CodeQuotaExceeded) {
		t.Fatalf("Q-11: refused with QUOTA_EXCEEDED (413): %v", err)
	}
	if apperrors.HTTPStatus(err) != 413 {
		t.Errorf("Q-11: 413: %d", apperrors.HTTPStatus(err))
	}
	if len(w.copier.copied) != 0 {
		t.Errorf("Q-11: nothing was copied: %v", w.copier.copied)
	}
	if after := w.messageCount(t, w.target) + w.messageCount(t, second); after != before {
		t.Errorf("Q-11: nothing was forwarded to any target: %d -> %d", before, after)
	}
	if got := usedBy(t, q, w, w.alice); got != 0 {
		t.Errorf("Q-11: Alice's usage is unchanged: %d", got)
	}
}

// The check is on every copy at once: room for one copy is not room for two.
func TestQ11AForwardIsCheckedForEveryCopyItWouldMake(t *testing.T) {
	w, q := newQuotaForwardWorld(t)
	ctx := context.Background()
	file := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "plan.pdf") // 1,234 bytes
	orig, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "the plan", nil, []uuid.UUID{file}, false)
	if err != nil {
		t.Fatal(err)
	}
	second := testsupport.SeedChannel(t, w.svc.db, w.org, "second", w.alice)
	setQuota(t, q, w, w.alice, 2000)

	if _, err := w.svc.ForwardMessage(ctx, w.org.ID, orig.ID, w.alice, []uuid.UUID{w.target, second}, false); !apperrors.IsCode(err, apperrors.CodeQuotaExceeded) {
		t.Fatalf("Q-11: two copies of 1,234 bytes do not fit 2,000: %v", err)
	}
	if len(w.copier.copied) != 0 || w.messageCount(t, w.target) != 0 || w.messageCount(t, second) != 0 {
		t.Errorf("Q-11: checked before copying anything: %v", w.copier.copied)
	}
	// One copy fits, and counts against the forwarder.
	if _, err := w.svc.ForwardMessage(ctx, w.org.ID, orig.ID, w.alice, []uuid.UUID{w.target}, false); err != nil {
		t.Fatalf("one copy fits: %v", err)
	}
	if got := usedBy(t, q, w, w.alice); got != 1234 {
		t.Errorf("the forwarded copy counts against Alice: %d", got)
	}
}

// ── Q-41 ──────────────────────────────────────────────────────────────────

func TestQ41AForwardedCopyOutlivesTheOriginalsRemoval(t *testing.T) {
	w, q := newQuotaForwardWorld(t)
	ctx := context.Background()
	file := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "plan.pdf")
	orig, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "the plan", nil, []uuid.UUID{file}, false)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := w.svc.ForwardMessage(ctx, w.org.ID, orig.ID, w.alice, []uuid.UUID{w.target}, false)
	if err != nil {
		t.Fatal(err)
	}
	removeAsTheFilesRouteDoes(t, w.svc, file, w.org.OwnerID)

	history, err := w.svc.GetMessages(ctx, w.target, 10, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fwd := history[len(history)-1]
	if len(fwd.Attachments) != 1 || fwd.Attachments[0].Removed || fwd.Attachments[0].Filename != "plan.pdf" || fwd.Attachments[0].ObjectKey != sent[0].Attachments[0].ObjectKey {
		t.Errorf("Q-41: the forwarded copy is untouched: %+v", fwd.Attachments)
	}
	if got := usedBy(t, q, w, w.alice); got != 1234 {
		t.Errorf("Q-41: and still counts against the forwarder: %d", got)
	}
	if got := usedBy(t, q, w, w.org.OwnerID); got != 0 {
		t.Errorf("Q-34: the original no longer counts against its sender: %d", got)
	}
}

// ── Q-42 ──────────────────────────────────────────────────────────────────

func TestQ42AMessageKeepsEverythingButTheRemovedFile(t *testing.T) {
	w, _ := newQuotaForwardWorld(t)
	ctx := context.Background()
	gone := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "salaries.xlsx")
	kept := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "agenda.pdf")
	msg, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "two files", nil, []uuid.UUID{gone, kept}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.AddReaction(ctx, msg.ID, w.alice, "👍"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.alice, "thanks", &msg.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	only := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "only.png")
	lone, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "", nil, []uuid.UUID{only}, false)
	if err != nil {
		t.Fatal(err)
	}

	removeAsTheFilesRouteDoes(t, w.svc, gone, w.org.OwnerID)
	removeAsTheFilesRouteDoes(t, w.svc, only, w.org.OwnerID)

	history, err := w.svc.GetMessages(ctx, w.source, 50, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got, gotLone *Message
	for i := range history {
		switch history[i].ID {
		case msg.ID:
			got = &history[i]
		case lone.ID:
			gotLone = &history[i]
		}
	}
	if got == nil {
		t.Fatalf("Q-42: the message is still in the history")
	}
	if got.Content != "two files" || len(got.Reactions["👍"]) != 1 || got.ReplyCount != 1 {
		t.Errorf("Q-42: text, reactions and replies unchanged: %q %v %d", got.Content, got.Reactions, got.ReplyCount)
	}
	if len(got.Attachments) != 2 {
		t.Fatalf("Q-42: both files keep their places: %+v", got.Attachments)
	}
	removed, other := got.Attachments[0], got.Attachments[1]
	if removed.ID != gone.String() || !removed.Removed || removed.Filename != "" || removed.ObjectKey != "" || removed.SizeBytes != 0 || removed.ContentType != "" {
		t.Errorf("Q-35/Q-42: the removed file is {id, removed: true} and nothing else: %+v", removed)
	}
	if other.ID != kept.String() || other.Removed || other.Filename != "agenda.pdf" || other.ObjectKey == "" {
		t.Errorf("Q-42: the other file is unchanged: %+v", other)
	}

	// On the wire: no name, size or key.
	raw, _ := json.Marshal(removed)
	var asJSON map[string]any
	_ = json.Unmarshal(raw, &asJSON)
	if asJSON["removed"] != true || asJSON["id"] != gone.String() {
		t.Errorf("Q-35: {id, removed: true}: %s", raw)
	}
	for _, key := range []string{"filename", "sizeBytes", "objectKey", "contentType", "thumbnailKey"} {
		if _, ok := asJSON[key]; ok {
			t.Errorf("Q-35: a removed file carries no %s: %s", key, raw)
		}
	}

	if gotLone == nil || len(gotLone.Attachments) != 1 || !gotLone.Attachments[0].Removed {
		t.Errorf("Q-42: a message that carried only the removed file is still in the history: %+v", gotLone)
	}

	// The thread shows the root's removed file the same way.
	thread, err := w.svc.GetThread(ctx, w.org.ID, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Root.Attachments) != 2 || !thread.Root.Attachments[0].Removed {
		t.Errorf("Q-42: the thread's root too: %+v", thread.Root.Attachments)
	}

	// Search never finds a removed file.
	found, err := w.svc.SearchFiles(ctx, w.org.ID, w.alice, SearchQuery{Text: "salaries"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("Q-35: search does not find a removed file: %+v", found)
	}
	if found, _ := w.svc.SearchFiles(ctx, w.org.ID, w.alice, SearchQuery{Text: "agenda"}); len(found) != 1 {
		t.Errorf("Q-42: the other file is still found: %+v", found)
	}
}

// A removed file is not forwarded: there is nothing to copy, and the forward
// carries the message's words.
func TestQ42ARemovedFileIsNotForwarded(t *testing.T) {
	w, q := newQuotaForwardWorld(t)
	ctx := context.Background()
	file := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "plan.pdf")
	orig, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "the plan", nil, []uuid.UUID{file}, false)
	if err != nil {
		t.Fatal(err)
	}
	removeAsTheFilesRouteDoes(t, w.svc, file, w.org.OwnerID)
	setQuota(t, q, w, w.alice, 0) // and so it is not refused, being a forward with no files

	sent, err := w.svc.ForwardMessage(ctx, w.org.ID, orig.ID, w.alice, []uuid.UUID{w.target}, false)
	if err != nil {
		t.Fatalf("Q-10/Q-42: %v", err)
	}
	if len(sent) != 1 || sent[0].Content != "the plan" || len(sent[0].Attachments) != 0 {
		t.Errorf("Q-42: the words go, the removed file does not: %+v", sent)
	}
	if len(w.copier.copied) != 0 {
		t.Errorf("Q-42: nothing was copied: %v", w.copier.copied)
	}
}

// ── Q-45, the server half: the people in the conversation are told ────────

type channelFrames struct {
	mu   sync.Mutex
	sent []channelFrame
}

type channelFrame struct {
	channel, exclude string
	msg              *protocol.Message
}

func (c *channelFrames) BroadcastToChannel(channelID string, msg *protocol.Message, excludeUserID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, channelFrame{channelID, excludeUserID, msg})
}

func (c *channelFrames) frames() []channelFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]channelFrame(nil), c.sent...)
}

func TestQ45TheConversationIsToldAFileWasRemovedAsAnEditIs(t *testing.T) {
	w, _ := newQuotaForwardWorld(t)
	ctx := context.Background()
	gone := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "report.pdf")
	kept := seedFile(t, w.svc, w.org, w.source, w.org.OwnerID, "agenda.pdf")
	msg, err := w.svc.SendMessage(ctx, w.org.ID, w.source, w.org.OwnerID, "see attached", nil, []uuid.UUID{gone, kept}, false)
	if err != nil {
		t.Fatal(err)
	}
	frames := &channelFrames{}
	w.svc.SetBroadcaster(frames)
	removeAsTheFilesRouteDoes(t, w.svc, gone, w.org.OwnerID)

	var listener files.RemovalListener = w.svc
	listener.SentFileRemoved(ctx, files.RemovedFile{
		ID: gone, OrgID: w.org.ID, Category: "chat", RefID: w.source.String(), MessageID: &msg.ID, RemovedBy: w.org.OwnerID,
	})

	got := frames.frames()
	if len(got) != 1 {
		t.Fatalf("Q-45: one frame to the conversation: %+v", got)
	}
	f := got[0]
	if f.channel != w.source.String() || f.exclude != "" || f.msg.Type != protocol.TypeChatMessage {
		t.Errorf("Q-45: a chat.message to the whole conversation, the sender's other tabs included: %+v", f)
	}
	var payload protocol.ChatMessagePayload
	if err := json.Unmarshal(f.msg.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	m := payload.Message
	if m.ID != msg.ID.String() || m.ChannelID != w.source.String() || m.Content != "see attached" || m.UserID != "" || !m.CreatedAt.IsZero() {
		t.Errorf("Q-45: a partial message, as an edit is (no author, no createdAt): %+v", m)
	}
	if len(m.Attachments) != 2 || m.Attachments[0].ID != gone.String() || !m.Attachments[0].Removed || m.Attachments[0].Filename != "" ||
		m.Attachments[1].ID != kept.String() || m.Attachments[1].Removed || m.Attachments[1].Filename != "agenda.pdf" {
		t.Errorf("Q-45: the message's files, the removed one marked: %+v", m.Attachments)
	}
	if raw := string(f.msg.Payload); strings.Contains(raw, "report.pdf") {
		t.Errorf("Q-35: the removed file's name does not travel: %s", raw)
	}

	// A task comment's removal is not chat's business.
	listener.SentFileRemoved(ctx, files.RemovedFile{ID: uuid.New(), OrgID: w.org.ID, Category: "tasks", RefID: uuid.NewString(), RemovedBy: w.org.OwnerID})
	if n := len(frames.frames()); n != 1 {
		t.Errorf("Q-45: other categories are ignored: %d frames", n)
	}
}
