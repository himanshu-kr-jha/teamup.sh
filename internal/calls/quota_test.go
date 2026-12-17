package calls

// Drive stage 1 in a meeting's chat: a member's files count against them and
// are refused over the quota, a guest's count against nobody, and a member
// removes a file they sent. Written before the build, from
// .scratch/drive/spec.md section 1 and Q-5, Q-12, Q-16, Q-38 to Q-40, Q-43;
// names the spec does not fix are in .scratch/drive/stage-1-test-contract.md.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/quota"
)

// quotaFiles is the files world with quotas switched on.
func newQuotaFiles(t *testing.T) (*filesEnv, *quota.Service) {
	t.Helper()
	f := newFilesEnv(t)
	q := quota.NewService(f.pool)
	f.svc.SetQuota(q)
	return f, q
}

func (f *filesEnv) setQuota(t *testing.T, q *quota.Service, who uuid.UUID, n int64) {
	t.Helper()
	if err := q.SetPersonQuota(context.Background(), f.lkEnv.org.ID, f.lkEnv.org.OwnerID, who, quota.ModeCustom, &n); err != nil {
		t.Fatalf("set quota: %v", err)
	}
}

func (f *filesEnv) used(t *testing.T, q *quota.Service, who uuid.UUID) int64 {
	t.Helper()
	n, err := q.Used(context.Background(), f.lkEnv.org.ID, who)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// shareFile is Olga sending one file of size bytes in the meeting's chat.
func (f *filesEnv) shareFile(t *testing.T, name string, size int64) preparedFile {
	t.Helper()
	olga := f.as(t, f.org, "member")
	p := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody(name, "application/pdf", size)))
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("have a look", p.ID)), http.StatusCreated)
	return p
}

func (f *filesEnv) packets() []sentData {
	f.media.mu.Lock()
	defer f.media.mu.Unlock()
	return append([]sentData(nil), f.media.sent...)
}

func (f *filesEnv) rowCountFor(t *testing.T, who uuid.UUID) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM call_message_files WHERE uploaded_by_user = $1`, who).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ── Q-12 ──────────────────────────────────────────────────────────────────

func TestQ12AFullMemberIsRefusedAMeetingFileAndAGuestIsNot(t *testing.T) {
	f, q := newQuotaFiles(t)
	f.setQuota(t, q, f.org, 1000)
	f.shareFile(t, "earlier.pdf", 1000)
	if got := f.used(t, q, f.org); got != 1000 {
		t.Fatalf("Q-3: a member's meeting file counts against them: %d", got)
	}
	before := f.rowCountFor(t, f.org)

	w := doJSON(t, f.as(t, f.org, "member"), http.MethodPost, f.filesPath, fileBody("more.pdf", "application/pdf", 1))
	wantCode(t, w, http.StatusRequestEntityTooLarge)
	var body struct {
		Error      string `json:"error"`
		Code       string `json:"code"`
		UsedBytes  int64  `json:"usedBytes"`
		QuotaBytes int64  `json:"quotaBytes"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Code != "QUOTA_EXCEEDED" || body.UsedBytes != 1000 || body.QuotaBytes != 1000 ||
		!strings.HasPrefix(body.Error, "You have used all 1000 bytes of your storage") {
		t.Errorf("Q-12: refused in the quota's words: %s", w.Body.String())
	}
	if n := f.rowCountFor(t, f.org); n != before {
		t.Errorf("Q-12: nothing kept for the refused file: %d -> %d", before, n)
	}

	// A guest in the same meeting still adds one, and it counts against nobody.
	guest, at, join := f.guest(t, "Pat Partner")
	key := []string{GuestKeyHeader, join.RejoinKey}
	p := prepare(t, guestRequest(t, guest, http.MethodPost, at+"/chat/files", fileBody("notes.txt", "text/plain", 300), key...))
	f.store.land()
	wantCode(t, guestRequest(t, guest, http.MethodPost, at+"/chat", sendBody("mine", p.ID), key...), http.StatusCreated)
	for _, who := range []uuid.UUID{f.org, f.inv, f.lkEnv.org.OwnerID} {
		want := int64(0)
		if who == f.org {
			want = 1000
		}
		if got := f.used(t, q, who); got != want {
			t.Errorf("Q-5: a guest's file counts against nobody: %s uses %d", who, got)
		}
	}
	people, err := q.People(context.Background(), f.lkEnv.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if people.GuestBytes != 300 {
		t.Errorf("Q-5: guestBytes: %d", people.GuestBytes)
	}
}

// The stored size is checked again when the message is sent.
func TestQ13AMeetingFileIsCheckedAgainWithItsStoredSize(t *testing.T) {
	f, q := newQuotaFiles(t)
	f.setQuota(t, q, f.org, 1000)
	olga := f.as(t, f.org, "member")
	p := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("claims.pdf", "application/pdf", 100)))
	f.store.landAs(p.UploadURL, 1500)
	w := doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", p.ID))
	wantCode(t, w, http.StatusRequestEntityTooLarge)
	if !strings.Contains(w.Body.String(), "QUOTA_EXCEEDED") {
		t.Errorf("Q-13: refused as over the quota: %s", w.Body.String())
	}
	if rm := f.store.removals(); len(rm) != 1 {
		t.Errorf("Q-13: the object is removed: %v", rm)
	}
	if got := f.used(t, q, f.org); got != 0 {
		t.Errorf("Q-13: nothing counts: %d", got)
	}
	if n := len(f.packets()); n != 0 {
		t.Errorf("Q-13: nothing reached the room: %d", n)
	}
}

// ── Q-16 ──────────────────────────────────────────────────────────────────

func TestQ16AFullOrganizationRefusesMembersAndGuestsInAMeeting(t *testing.T) {
	f, q := newQuotaFiles(t)
	f.shareFile(t, "big.pdf", 10000)
	total := int64(10000)
	if err := q.SetSettings(context.Background(), f.lkEnv.org.ID, f.lkEnv.org.OwnerID, quota.DefaultQuotaBytes, &total); err != nil {
		t.Fatal(err)
	}
	w := doJSON(t, f.as(t, f.inv, "member"), http.MethodPost, f.filesPath, fileBody("a.pdf", "application/pdf", 1))
	wantCode(t, w, http.StatusRequestEntityTooLarge)
	if !strings.Contains(w.Body.String(), "Your organization has used all of its") {
		t.Errorf("Q-16: the organization's words: %s", w.Body.String())
	}
	guest, at, join := f.guest(t, "Pat Partner")
	w = guestRequest(t, guest, http.MethodPost, at+"/chat/files", fileBody("b.txt", "text/plain", 1), GuestKeyHeader, join.RejoinKey)
	wantCode(t, w, http.StatusRequestEntityTooLarge)
	if !strings.Contains(w.Body.String(), "Your organization has used all of its") {
		t.Errorf("Q-16: a guest's file is refused with the organization's words: %s", w.Body.String())
	}
}

// ── Q-38: removing a file sent in a meeting's chat ────────────────────────

func TestQ38AMemberRemovesAFileTheySentInAMeeting(t *testing.T) {
	f, q := newQuotaFiles(t)
	p := f.shareFile(t, "Quarterly plan.pdf", 2048)
	guest, at, join := f.guest(t, "Pat Partner")
	key := []string{GuestKeyHeader, join.RejoinKey}
	ivan := f.as(t, f.inv, "member")
	if _, code := fileLink(t, ivan, f.filesPath+"/"+p.ID); code != http.StatusOK {
		t.Fatalf("before: Ivan opens it: %d", code)
	}
	if got := f.used(t, q, f.org); got != 2048 {
		t.Fatalf("before: %d", got)
	}
	packetsBefore := len(f.packets())

	w := doJSON(t, f.as(t, f.org, "member"), http.MethodPost, f.filesPath+"/"+p.ID+"/remove", "")
	wantCode(t, w, http.StatusOK)

	if got := f.used(t, q, f.org); got != 0 {
		t.Errorf("Q-38: usage drops at once: %d", got)
	}
	if rm := f.store.removals(); len(rm) != 1 || !strings.Contains(rm[0], "/meetings/"+f.call.ID.String()+"/") {
		t.Errorf("Q-38: the object is deleted: %v", rm)
	}
	var removedAt *time.Time
	var removedBy *uuid.UUID
	if err := f.pool.QueryRow(context.Background(), `SELECT removed_at, removed_by FROM call_message_files WHERE id = $1`, p.ID).Scan(&removedAt, &removedBy); err != nil ||
		removedAt == nil || removedBy == nil || *removedBy != f.org {
		t.Errorf("Q-38: removed_at and removed_by: %v %v %v", removedAt, removedBy, err)
	}

	// Nobody opens it: a member, the sender, and a guest in the call.
	for who, path := range map[string]string{"Ivan": f.filesPath + "/" + p.ID, "Olga": f.filesPath + "/" + p.ID} {
		router := ivan
		if who == "Olga" {
			router = f.as(t, f.org, "member")
		}
		w := guestRequest(t, router, http.MethodGet, path, "")
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "File removed by the sender") {
			t.Errorf("Q-38: %s gets 404 File removed by the sender: %d %s", who, w.Code, w.Body.String())
		}
	}
	w = guestRequest(t, guest, http.MethodGet, at+"/chat/files/"+p.ID, "", key...)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "File removed by the sender") {
		t.Errorf("Q-38: a guest in the call then gets 404 for it: %d %s", w.Code, w.Body.String())
	}

	// The message stays, with the file as {id, removed: true}.
	for name, r := range map[string]func() ([]byte, int){
		"Ivan": func() ([]byte, int) {
			w := guestRequest(t, ivan, http.MethodGet, f.chatPath, "")
			return w.Body.Bytes(), w.Code
		},
		"the guest": func() ([]byte, int) {
			w := guestRequest(t, guest, http.MethodGet, at+"/chat", "", key...)
			return w.Body.Bytes(), w.Code
		},
	} {
		raw, code := r()
		if code != http.StatusOK {
			t.Fatalf("%s reads the chat: %d", name, code)
		}
		var body struct {
			Messages []struct {
				ID      string           `json:"id"`
				Content string           `json:"content"`
				Files   []map[string]any `json:"files"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &body)
		if len(body.Messages) != 1 || body.Messages[0].Content != "have a look" || len(body.Messages[0].Files) != 1 {
			t.Fatalf("Q-42: %s still sees the message: %s", name, raw)
		}
		file := body.Messages[0].Files[0]
		if file["id"] != p.ID || file["removed"] != true {
			t.Errorf("Q-38: %s sees {id, removed: true}: %v", name, file)
		}
		for _, k := range []string{"filename", "sizeBytes", "contentType"} {
			if _, ok := file[k]; ok {
				t.Errorf("Q-35/Q-38: %s is not told its %s: %v", name, k, file)
			}
		}
	}

	// The room is sent the message again, with the file marked removed.
	pk := f.packets()
	if len(pk) != packetsBefore+1 {
		t.Fatalf("Q-45/Q-46: one packet to the room: %d -> %d", packetsBefore, len(pk))
	}
	last := pk[len(pk)-1]
	if last.topic != MeetingChatTopic {
		t.Errorf("on the meeting chat's topic: %q", last.topic)
	}
	var again struct {
		ID      string           `json:"id"`
		Content string           `json:"content"`
		Files   []map[string]any `json:"files"`
	}
	_ = json.Unmarshal(last.data, &again)
	if again.Content != "have a look" || len(again.Files) != 1 || again.Files[0]["removed"] != true || again.Files[0]["id"] != p.ID {
		t.Errorf("Q-46: the whole message again, the file removed: %s", last.data)
	}
	if strings.Contains(string(last.data), "Quarterly plan.pdf") {
		t.Errorf("Q-35: the removed file's name does not travel: %s", last.data)
	}
}

// After the meeting, at any time, the sender still removes it.
func TestQ38AMeetingFileIsRemovedAfterTheMeetingToo(t *testing.T) {
	f, q := newQuotaFiles(t)
	p := f.shareFile(t, "deck.pdf", 500)
	f.end(t)
	if _, err := f.pool.Exec(context.Background(), `UPDATE call_message_files SET created_at = NOW() - interval '30 days' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, doJSON(t, f.as(t, f.org, "member"), http.MethodPost, f.filesPath+"/"+p.ID+"/remove", ""), http.StatusOK)
	if got := f.used(t, q, f.org); got != 0 {
		t.Errorf("Q-38: removed a month later, usage drops: %d", got)
	}
	if _, code := fileLink(t, f.as(t, f.inv, "member"), f.filesPath+"/"+p.ID); code != http.StatusNotFound {
		t.Errorf("Q-38: and nobody opens it: %d", code)
	}
}

// ── Q-39, Q-40, Q-43 ──────────────────────────────────────────────────────

func TestQ39OnlyTheMemberWhoSentAMeetingFileRemovesIt(t *testing.T) {
	f, q := newQuotaFiles(t)
	p := f.shareFile(t, "deck.pdf", 500)
	before := len(f.packets())

	for name, r := range map[string]func() int{
		"Ivan, in the meeting": func() int {
			return doJSON(t, f.as(t, f.inv, "member"), http.MethodPost, f.filesPath+"/"+p.ID+"/remove", "").Code
		},
		"the owner, who holds every permission": func() int {
			return doJSON(t, f.asOwner(t), http.MethodPost, f.filesPath+"/"+p.ID+"/remove", "").Code
		},
		"an administrator": func() int {
			return doJSON(t, f.as(t, f.away, "admin"), http.MethodPost, f.filesPath+"/"+p.ID+"/remove", "").Code
		},
	} {
		if code := r(); code != http.StatusNotFound {
			t.Errorf("Q-39: %s gets 404: %d", name, code)
		}
	}
	if got := f.used(t, q, f.org); got != 500 {
		t.Errorf("Q-39: nothing changed: %d", got)
	}
	if rm := f.store.removals(); len(rm) != 0 {
		t.Errorf("Q-39: nothing deleted: %v", rm)
	}
	if n := len(f.packets()); n != before {
		t.Errorf("Q-39: nothing sent to the room: %d -> %d", before, n)
	}
	if _, code := fileLink(t, f.as(t, f.inv, "member"), f.filesPath+"/"+p.ID); code != http.StatusOK {
		t.Errorf("Q-39: it still opens: %d", code)
	}
}

func TestQ40AGuestHasNoRouteToRemoveAMeetingFile(t *testing.T) {
	f, q := newQuotaFiles(t)
	guest, at, join := f.guest(t, "Pat Partner")
	key := []string{GuestKeyHeader, join.RejoinKey}
	mine := prepare(t, guestRequest(t, guest, http.MethodPost, at+"/chat/files", fileBody("notes.txt", "text/plain", 300), key...))
	f.store.land()
	wantCode(t, guestRequest(t, guest, http.MethodPost, at+"/chat", sendBody("mine", mine.ID), key...), http.StatusCreated)
	theirs := f.shareFile(t, "deck.pdf", 500)

	for _, id := range []string{mine.ID, theirs.ID} {
		w := guestRequest(t, guest, http.MethodPost, at+"/chat/files/"+id+"/remove", "", key...)
		if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("Q-40: there is no guest route to remove a file: %d %s", w.Code, w.Body.String())
		}
		// Nor does the discard route take a sent file.
		if w := guestRequest(t, guest, http.MethodDelete, at+"/chat/files/"+id, "", key...); w.Code != http.StatusNotFound {
			t.Errorf("Q-40: a sent file is not discarded either: %d", w.Code)
		}
	}
	if rm := f.store.removals(); len(rm) != 0 {
		t.Errorf("Q-40: nothing deleted: %v", rm)
	}
	if got := f.used(t, q, f.org); got != 500 {
		t.Errorf("Q-40: nothing changed: %d", got)
	}
}

func TestQ43RemovingAMeetingFileTwiceOrUnsentIs404(t *testing.T) {
	f, _ := newQuotaFiles(t)
	olga := f.as(t, f.org, "member")
	p := f.shareFile(t, "deck.pdf", 500)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath+"/"+p.ID+"/remove", ""), http.StatusOK)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath+"/"+p.ID+"/remove", ""), http.StatusNotFound)

	unsent := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("later.pdf", "application/pdf", 10)))
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath+"/"+unsent.ID+"/remove", ""), http.StatusNotFound)
	// Still the discard route's to throw away.
	wantCode(t, doJSON(t, olga, http.MethodDelete, f.filesPath+"/"+unsent.ID, ""), http.StatusNoContent)

	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath+"/"+uuid.NewString()+"/remove", ""), http.StatusNotFound)
}
