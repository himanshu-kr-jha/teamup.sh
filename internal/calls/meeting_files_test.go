package calls

// Pictures and files in a meeting's chat: who may add them, who may open them,
// and for how long. The rule for opening one is the rule for reading the chat:
// everybody in the meeting while it is on, guests included, and afterwards
// only whoever may read the call's chat. Never anybody else, and never from
// another organization.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
	"github.com/teamup/teamup/internal/virusscan"
)

// fileStore stands in for object storage. A presigned upload is only a
// promise; land says the browser's PUT arrived, with the bytes it sent.
type fileStore struct {
	mu       sync.Mutex
	limit    int64
	declared map[string]int64
	stored   map[string]int64
	reads    []fileRead
	removed  []string
	// fakes are the keys whose bytes are not what their name says.
	fakes map[string]bool
	// infected are the keys whose bytes carry a virus; scannerDown is the
	// virus scanner not answering; scans counts the files checked for one.
	infected    map[string]bool
	scannerDown bool
	scans       int
}

type fileRead struct {
	key, filename string
	inline        bool
	expiry        time.Duration
}

func newFileStore(limit int64) *fileStore {
	return &fileStore{limit: limit, declared: map[string]int64{}, stored: map[string]int64{}}
}

func (f *fileStore) MeetingFileLimit() int64 { return f.limit }

func (f *fileStore) MeetingFileKey(orgID, callID uuid.UUID, filename string) string {
	return fmt.Sprintf("org-%s/meetings/%s/%s-%s", orgID, callID, uuid.NewString()[:12], filename)
}

func (f *fileStore) PresignMeetingFileUpload(_ context.Context, key string, size int64, contentType string) (string, map[string]string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.declared[key] = size
	return "https://storage.example.test/" + key + "?X-Amz-Signature=put", map[string]string{"Content-Type": contentType}, time.Now().Add(15 * time.Minute), nil
}

func (f *fileStore) StoredSize(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.stored[key]
	if !ok {
		return 0, errors.New("no such object")
	}
	return n, nil
}

func (f *fileStore) CheckStored(_ context.Context, s files.Stored) (*string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fakes[s.Key] {
		return nil, files.MismatchError(s.Name, false, s.Outcome)
	}
	if f.scannerDown {
		return nil, files.ScannerUnavailableError(s.Name)
	}
	f.scans++
	if f.infected[s.Key] {
		return nil, files.InfectedError(s.Name, virusscantest.Signature)
	}
	clean := virusscan.MarkClean
	return &clean, nil
}

// landInfected is one upload arriving with bytes that carry a virus.
func (f *fileStore) landInfected(urlOrKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.infected == nil {
		f.infected = map[string]bool{}
	}
	for k, n := range f.declared {
		if strings.Contains(urlOrKey, k) {
			f.stored[k] = n
			f.infected[k] = true
		}
	}
}

// landFake is one upload arriving with bytes that are not what its name says.
func (f *fileStore) landFake(urlOrKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fakes == nil {
		f.fakes = map[string]bool{}
	}
	for k, n := range f.declared {
		if strings.Contains(urlOrKey, k) {
			f.stored[k] = n
			f.fakes[k] = true
		}
	}
}

func (f *fileStore) PresignMeetingFileRead(_ context.Context, key, filename string, inline bool, expiry time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, fileRead{key, filename, inline, expiry})
	return "https://storage.example.test/" + key + "?X-Amz-Signature=get", nil
}

func (f *fileStore) RemoveStored(_ context.Context, key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, key)
	delete(f.stored, key)
}

// land is every upload so far arriving with the size it declared.
func (f *fileStore) land() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, n := range f.declared {
		f.stored[k] = n
	}
}

// landAs is one upload arriving with a size of its own.
func (f *fileStore) landAs(urlOrKey string, size int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.declared {
		if strings.Contains(urlOrKey, k) {
			f.stored[k] = size
		}
	}
}

func (f *fileStore) lastRead() fileRead {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reads) == 0 {
		return fileRead{}
	}
	return f.reads[len(f.reads)-1]
}

func (f *fileStore) removals() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.removed...)
}

// preparedFile is what a page is handed to put a file's bytes in storage.
type preparedFile struct {
	ID        string            `json:"id"`
	UploadURL string            `json:"uploadUrl"`
	Headers   map[string]string `json:"headers"`
	MaxBytes  int64             `json:"maxBytes"`
}

func prepare(t *testing.T, w *httptest.ResponseRecorder) preparedFile {
	t.Helper()
	wantCode(t, w, http.StatusCreated)
	var p preparedFile
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.ID == "" || p.UploadURL == "" {
		t.Fatalf("a prepared upload: %s (%v)", w.Body.String(), err)
	}
	return p
}

func fileBody(name, contentType string, size int64) string {
	return fmt.Sprintf(`{"filename":%q,"contentType":%q,"size":%d}`, name, contentType, size)
}

func sendBody(content string, files ...string) string {
	ids, _ := json.Marshal(files)
	return fmt.Sprintf(`{"content":%q,"files":%s}`, content, ids)
}

// fileLink asks for a link to one file, and says whether one came.
func fileLink(t *testing.T, r *gin.Engine, path string, headers ...string) (string, int) {
	t.Helper()
	w := guestRequest(t, r, http.MethodGet, path, "", headers...)
	var body struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return body.URL, w.Code
}

// filesEnv is a call that is on, with the organizer and an invitee in the room,
// somebody invited who has not come in, and somebody with nothing to do with it.
type filesEnv struct {
	*lkEnv
	media                 *fakeMedia
	store                 *fileStore
	call                  *Call
	org, inv, away, other uuid.UUID
	chatPath, filesPath   string
}

func newFilesEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := newLK(t)
	f := &filesEnv{lkEnv: e, store: newFileStore(16 << 20)}
	f.org = e.person(t, "Olga Organizer", "member")
	f.inv = e.person(t, "Ivan Invited", "member")
	f.away = e.person(t, "Alma Away", "member")
	f.other = e.person(t, "Otto Other", "member")
	f.call = e.call(t, f.org, f.inv, f.away)
	if _, err := e.pool.Exec(context.Background(), `UPDATE calls SET status = 'active' WHERE id = $1`, f.call.ID); err != nil {
		t.Fatal(err)
	}
	f.media = &fakeMedia{present: map[string]bool{
		f.call.RoomName + "/" + f.org.String(): true,
		f.call.RoomName + "/" + f.inv.String(): true,
	}}
	e.svc.media = f.media
	e.svc.SetMeetingFileStore(f.store)
	f.chatPath = "/api/calls/" + f.call.ID.String() + "/chat"
	f.filesPath = f.chatPath + "/files"
	return f
}

func (f *filesEnv) end(t *testing.T) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `UPDATE calls SET status = 'ended', ended_at = NOW() WHERE id = $1`, f.call.ID); err != nil {
		t.Fatal(err)
	}
}

// guest lets a guest in through the call's link and puts them in the room.
func (f *filesEnv) guest(t *testing.T, name string) (*gin.Engine, string, GuestJoin) {
	t.Helper()
	link, err := f.svc.SetGuestLink(context.Background(), f.lkEnv.org.ID, f.call.ID, f.org, false, GuestLinkChange{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	r := f.guestRouter(t)
	at := "/api/guest/" + strings.TrimPrefix(link.Path, "/join/")
	w := guestJoin(t, r, at, `{"name":"`+name+`"}`, "203.0.113.5")
	wantCode(t, w, http.StatusOK)
	var join GuestJoin
	_ = json.Unmarshal(w.Body.Bytes(), &join)
	f.media.mu.Lock()
	f.media.present[f.call.RoomName+"/"+join.Identity] = true
	f.media.mu.Unlock()
	return r, at, join
}

func TestPeopleInAMeetingShareFilesInItsChat(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")

	deck := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("Quarterly plan.pdf", "application/pdf", 2048)))
	photo := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("whiteboard.png", "image/png", 4096)))
	if deck.MaxBytes != 16<<20 {
		t.Errorf("the page is told the largest file it may send: %d", deck.MaxBytes)
	}
	if deck.Headers["Content-Type"] != "application/pdf" {
		t.Errorf("the upload is told what it carries: %+v", deck.Headers)
	}

	// Sent before its bytes are in storage, a file is not there to share.
	w := doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", deck.ID))
	wantCode(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "Quarterly plan.pdf") {
		t.Errorf("the refusal names the file: %s", w.Body.String())
	}
	if len(f.media.sent) != 0 {
		t.Fatalf("nothing reached the room: %+v", f.media.sent)
	}

	f.store.land()
	w = doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", photo.ID, deck.ID))
	wantCode(t, w, http.StatusCreated)
	var sent ChatMessage
	_ = json.Unmarshal(w.Body.Bytes(), &sent)
	if sent.Content != "" || len(sent.Files) != 2 || sent.Files[0].ID.String() != photo.ID || sent.Files[1].Filename != "Quarterly plan.pdf" ||
		sent.Files[1].ContentType != "application/pdf" || sent.Files[1].SizeBytes != 2048 {
		t.Fatalf("a message of only files keeps them in the order chosen: %+v", sent)
	}

	// The room is sent the files with the message, as it is sent any other.
	var delivered ChatMessage
	if len(f.media.sent) != 1 || json.Unmarshal(f.media.sent[0].data, &delivered) != nil || len(delivered.Files) != 2 || delivered.Files[0].Filename != "whiteboard.png" {
		t.Fatalf("delivered to the room: %+v", f.media.sent)
	}
	if strings.Contains(string(f.media.sent[0].data), "org-") {
		t.Errorf("where a file is kept never leaves the server: %s", f.media.sent[0].data)
	}

	// Sent once, a file belongs to its message: it is not sent again.
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("again", deck.ID)), http.StatusBadRequest)

	// Somebody else in the room reads it with the chat, and opens it.
	ivan := f.as(t, f.inv, "member")
	got, code := chatsIn(t, ivan, f.chatPath)
	if code != http.StatusOK || len(got) != 1 || len(got[0].Files) != 2 {
		t.Fatalf("the chat comes with its files: %d %+v", code, got)
	}
	url, code := fileLink(t, ivan, f.filesPath+"/"+photo.ID+"?inline=1")
	if code != http.StatusOK || !strings.HasPrefix(url, "https://storage.example.test/") {
		t.Fatalf("an invitee in the room opens a picture: %d %q", code, url)
	}
	if r := f.store.lastRead(); !r.inline || r.filename != "whiteboard.png" || r.expiry <= 0 || r.expiry > 15*time.Minute {
		t.Errorf("a picture is shown in place, under its own name, for a short while: %+v", r)
	}
	if _, code = fileLink(t, ivan, f.filesPath+"/"+deck.ID); code != http.StatusOK || f.store.lastRead().inline {
		t.Errorf("a file asked for without inline is a download: %d %+v", code, f.store.lastRead())
	}

	// Invited and not yet in, somebody reads along and opens it, as they read the chat.
	if _, code = fileLink(t, f.as(t, f.away, "member"), f.filesPath+"/"+deck.ID); code != http.StatusOK {
		t.Errorf("an invited member opens a file: %d", code)
	}
	// Somebody with nothing to do with the meeting cannot tell it has files.
	if _, code = fileLink(t, f.as(t, f.other, "member"), f.filesPath+"/"+deck.ID); code != http.StatusNotFound {
		t.Errorf("an uninvited member is refused: %d", code)
	}
	wantCode(t, doJSON(t, f.as(t, f.other, "member"), http.MethodPost, f.filesPath, fileBody("x.png", "image/png", 10)), http.StatusNotFound)

	// After the meeting, the people who may read its chat still open its files.
	f.end(t)
	if _, code = fileLink(t, ivan, f.filesPath+"/"+deck.ID); code != http.StatusOK {
		t.Errorf("afterwards an invitee still opens it: %d", code)
	}
	if _, code = fileLink(t, f.as(t, f.away, "member"), f.filesPath+"/"+photo.ID+"?inline=1"); code != http.StatusOK {
		t.Errorf("afterwards an invitee who never came still opens it: %d", code)
	}
	if _, code = fileLink(t, f.as(t, f.other, "member"), f.filesPath+"/"+deck.ID); code != http.StatusNotFound {
		t.Errorf("afterwards an uninvited member is still refused: %d", code)
	}
	// Nobody adds a file to a meeting that is over.
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("late.png", "image/png", 10)), http.StatusConflict)
}

func TestOnlyWhoeverUploadedAFileSendsIt(t *testing.T) {
	f := newFilesEnv(t)
	mine := prepare(t, doJSON(t, f.as(t, f.org, "member"), http.MethodPost, f.filesPath, fileBody("mine.png", "image/png", 100)))
	f.store.land()

	ivan := f.as(t, f.inv, "member")
	wantCode(t, doJSON(t, ivan, http.MethodPost, f.chatPath, sendBody("look", mine.ID)), http.StatusBadRequest)
	wantCode(t, doJSON(t, ivan, http.MethodPost, f.chatPath, sendBody("look", uuid.NewString())), http.StatusBadRequest)
	wantCode(t, doJSON(t, ivan, http.MethodPost, f.chatPath, sendBody("look", "not-an-id")), http.StatusBadRequest)
	// Nor are unsent files anybody's to open, the uploader's included.
	if _, code := fileLink(t, f.as(t, f.org, "member"), f.filesPath+"/"+mine.ID); code != http.StatusNotFound {
		t.Errorf("an unsent file is not there to open: %d", code)
	}
	// Nor to throw away, but by whoever uploaded it.
	wantCode(t, doJSON(t, ivan, http.MethodDelete, f.filesPath+"/"+mine.ID, ""), http.StatusNotFound)
	wantCode(t, doJSON(t, f.as(t, f.org, "member"), http.MethodDelete, f.filesPath+"/"+mine.ID, ""), http.StatusNoContent)
	if rm := f.store.removals(); len(rm) != 1 || !strings.Contains(rm[0], "/meetings/"+f.call.ID.String()+"/") {
		t.Errorf("a file thrown away goes from storage too: %v", rm)
	}
	wantCode(t, doJSON(t, f.as(t, f.org, "member"), http.MethodPost, f.chatPath, sendBody("", mine.ID)), http.StatusBadRequest)
}

func TestAGuestSharesAndOpensFilesOnlyWhileTheMeetingIsOn(t *testing.T) {
	f := newFilesEnv(t)
	guest, at, join := f.guest(t, "Pat Partner")
	key := []string{GuestKeyHeader, join.RejoinKey}

	// Without their key a guest is nobody.
	wantCode(t, guestRequest(t, guest, http.MethodPost, at+"/chat/files", fileBody("notes.txt", "text/plain", 300)), http.StatusForbidden)
	w := guestRequest(t, guest, http.MethodPost, at+"/chat/files", fileBody("notes.txt", "text/plain", 300), key...)
	p := prepare(t, w)
	if p.MaxBytes != 16<<20 {
		t.Errorf("a guest may send as large a file as a member: %d", p.MaxBytes)
	}
	f.store.land()
	w = guestRequest(t, guest, http.MethodPost, at+"/chat", sendBody("My notes", p.ID), key...)
	wantCode(t, w, http.StatusCreated)
	var sent ChatMessage
	_ = json.Unmarshal(w.Body.Bytes(), &sent)
	if !sent.Guest || len(sent.Files) != 1 || sent.Files[0].Filename != "notes.txt" {
		t.Fatalf("a guest's message carries their file: %+v", sent)
	}

	// A member sends a picture; the guest sees both and opens both.
	olga := f.as(t, f.org, "member")
	pic := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("chart.png", "image/png", 999)))
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", pic.ID)), http.StatusCreated)
	got, code := chatsIn(t, guest, at+"/chat", key...)
	if code != http.StatusOK || len(got) != 2 || len(got[1].Files) != 1 {
		t.Fatalf("the guest reads the chat with its files: %d %+v", code, got)
	}
	for _, id := range []string{p.ID, pic.ID} {
		if _, code := fileLink(t, guest, at+"/chat/files/"+id+"?inline=1", key...); code != http.StatusOK {
			t.Errorf("a guest in the meeting opens %s: %d", id, code)
		}
		if _, code := fileLink(t, guest, at+"/chat/files/"+id, GuestKeyHeader, "not-the-key"); code != http.StatusForbidden {
			t.Errorf("a wrong key opens nothing: %d", code)
		}
	}
	// The member opens the guest's file too.
	if _, code := fileLink(t, olga, f.filesPath+"/"+p.ID); code != http.StatusOK {
		t.Errorf("a member opens a guest's file: %d", code)
	}

	// Once it is over, the guest opens nothing, and the members still do.
	f.end(t)
	for _, id := range []string{p.ID, pic.ID} {
		if _, code := fileLink(t, guest, at+"/chat/files/"+id, key...); code != http.StatusConflict {
			t.Errorf("after the meeting a guest opens nothing: %d", code)
		}
	}
	wantCode(t, guestRequest(t, guest, http.MethodPost, at+"/chat/files", fileBody("late.txt", "text/plain", 3), key...), http.StatusConflict)
	if _, code := fileLink(t, f.as(t, f.inv, "member"), f.filesPath+"/"+p.ID); code != http.StatusOK {
		t.Errorf("after the meeting an invitee opens a guest's file: %d", code)
	}
}

func TestAGuestPutOutOfTheMeetingOpensNothing(t *testing.T) {
	f := newFilesEnv(t)
	guest, at, join := f.guest(t, "Pat Partner")
	olga := f.as(t, f.org, "member")
	pic := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("chart.png", "image/png", 999)))
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", pic.ID)), http.StatusCreated)

	guestID := strings.TrimPrefix(join.Identity, GuestIdentityPrefix)
	if _, err := f.pool.Exec(context.Background(), `UPDATE call_guests SET removed_at = NOW() WHERE id = $1`, guestID); err != nil {
		t.Fatal(err)
	}
	if _, code := fileLink(t, guest, at+"/chat/files/"+pic.ID, GuestKeyHeader, join.RejoinKey); code != http.StatusForbidden {
		t.Errorf("a guest put out opens nothing: %d", code)
	}
}

func TestAnotherOrganizationCannotReachAMeetingsFiles(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")
	p := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("secret.pdf", "application/pdf", 50)))
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", p.ID)), http.StatusCreated)

	other := testsupport.SeedOrg(t, f.pool)
	foreign := routerFor(t, f.svc, other.ID, other.OwnerID, "owner", "admin")
	if _, code := fileLink(t, foreign, f.filesPath+"/"+p.ID); code != http.StatusNotFound {
		t.Errorf("another organization's owner opens nothing: %d", code)
	}
	wantCode(t, doJSON(t, foreign, http.MethodPost, f.filesPath, fileBody("x.png", "image/png", 10)), http.StatusNotFound)
	wantCode(t, doJSON(t, foreign, http.MethodDelete, f.filesPath+"/"+p.ID, ""), http.StatusNotFound)

	// A call of their own does not open somebody else's file either.
	theirs, err := f.svc.CreateCall(context.Background(), other.ID, other.OwnerID, nil, "video", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, code := fileLink(t, foreign, "/api/calls/"+theirs.ID.String()+"/chat/files/"+p.ID); code != http.StatusNotFound {
		t.Errorf("a file is only ever reached through its own call: %d", code)
	}
	// Nor does another call of the same organization.
	second := f.call
	f.call = f.lkEnv.call(t, f.org)
	if _, code := fileLink(t, olga, "/api/calls/"+f.call.ID.String()+"/chat/files/"+p.ID); code != http.StatusNotFound {
		t.Errorf("a file is not reached through another call: %d", code)
	}
	f.call = second
}

func TestAMeetingFileOverTheLimitIsRefused(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")

	w := doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("film.mp4", "video/mp4", (16<<20)+1))
	wantCode(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "16 MB") {
		t.Errorf("the refusal says how large a file may be, in plain words: %s", w.Body.String())
	}
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("empty.txt", "text/plain", 0)), http.StatusBadRequest)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("", "text/plain", 10)), http.StatusBadRequest)

	// What storage holds is what counts, not what the page said it would send.
	p := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("small.png", "image/png", 100)))
	f.store.landAs(p.UploadURL, (16<<20)+5)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", p.ID)), http.StatusBadRequest)
	if rm := f.store.removals(); len(rm) != 1 {
		t.Errorf("a file over the limit does not stay in storage: %v", rm)
	}

	// The size kept is the size stored.
	q := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("shot.png", "image/png", 100)))
	f.store.landAs(q.UploadURL, 77)
	w = doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", q.ID))
	wantCode(t, w, http.StatusCreated)
	var sent ChatMessage
	_ = json.Unmarshal(w.Body.Bytes(), &sent)
	if len(sent.Files) != 1 || sent.Files[0].SizeBytes != 77 {
		t.Errorf("the size is measured: %+v", sent.Files)
	}
}

// A file shown in place has to be what its name says. A fake is refused in
// words, with nothing sent, and its bytes are thrown away; the real file
// beside it is still there to send.
func TestAFakePictureIsRefusedInAMeetingsChat(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")

	fake := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("holiday.png", "image/png", 300)))
	plan := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("plan.pdf", "application/pdf", 300)))
	f.store.landFake(fake.UploadURL)
	f.store.landAs(plan.UploadURL, 300)

	w := doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("look", plan.ID, fake.ID))
	wantCode(t, w, http.StatusUnprocessableEntity)
	var refusal struct {
		Error, Code, Filename string
	}
	_ = json.Unmarshal(w.Body.Bytes(), &refusal)
	if refusal.Error != "holiday.png is not really a PNG image, so it was not sent." || refusal.Code != "FILE_MISMATCH" || refusal.Filename != "holiday.png" {
		t.Errorf("the refusal: %s", w.Body.String())
	}
	if rm := f.store.removals(); len(rm) != 1 || !strings.Contains(fake.UploadURL, rm[0]) {
		t.Errorf("the fake is thrown away, and only it: %v", rm)
	}
	var messages int
	if err := f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM call_messages WHERE call_id = $1`, f.call.ID).Scan(&messages); err != nil || messages != 0 {
		t.Errorf("nothing is sent: %d messages (%v)", messages, err)
	}

	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("look", plan.ID)), http.StatusCreated)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("again", fake.ID)), http.StatusBadRequest)
}

func TestAMessageCarriesAFewFilesAtMost(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")
	var ids []string
	for i := 0; i <= maxFilesPerChatMessage; i++ {
		ids = append(ids, prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody(fmt.Sprintf("p%d.png", i), "image/png", 10))).ID)
	}
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", ids...)), http.StatusBadRequest)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", ids[:maxFilesPerChatMessage]...)), http.StatusCreated)
	// The same file twice is one file.
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", ids[maxFilesPerChatMessage], ids[maxFilesPerChatMessage])), http.StatusBadRequest)
}

func TestNobodyPilesUpUnsentMeetingFiles(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")
	for i := 0; i < maxUnsentChatFiles; i++ {
		prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("p.png", "image/png", 10)))
	}
	wantCode(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("one-more.png", "image/png", 10)), http.StatusTooManyRequests)
}

func TestUnsentMeetingFilesAreSwept(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")
	old := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("old.png", "image/png", 10)))
	fresh := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("fresh.png", "image/png", 10)))
	sentOne := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("sent.png", "image/png", 10)))
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", sentOne.ID)), http.StatusCreated)
	if _, err := f.pool.Exec(context.Background(), `UPDATE call_message_files SET created_at = NOW() - INTERVAL '2 days' WHERE id = ANY($1::uuid[])`, []string{old.ID, sentOne.ID}); err != nil {
		t.Fatal(err)
	}

	n, err := f.svc.SweepUnsentMeetingFiles(context.Background(), 24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("one unsent file is old enough to sweep: %d %v", n, err)
	}
	if rm := f.store.removals(); len(rm) != 1 || !strings.Contains(old.UploadURL, rm[0]) {
		t.Errorf("its bytes go too: %v", rm)
	}
	f.store.land()
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", old.ID)), http.StatusBadRequest)
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("", fresh.ID)), http.StatusCreated)
	if _, code := fileLink(t, olga, f.filesPath+"/"+sentOne.ID); code != http.StatusOK {
		t.Errorf("a sent file is never swept: %d", code)
	}
}

func TestAServerWithNowhereToKeepFilesSaysSo(t *testing.T) {
	f := newFilesEnv(t)
	f.svc.SetMeetingFileStore(nil)
	olga := f.as(t, f.org, "member")
	w := doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("a.png", "image/png", 10))
	wantCode(t, w, http.StatusServiceUnavailable)
	var body struct {
		MaxFileBytes int64 `json:"maxFileBytes"`
	}
	w = doJSON(t, olga, http.MethodGet, f.chatPath, "")
	wantCode(t, w, http.StatusOK)
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.MaxFileBytes != 0 {
		t.Errorf("a page is told it cannot send files: %d", body.MaxFileBytes)
	}
	// Text alone still goes.
	wantCode(t, doJSON(t, olga, http.MethodPost, f.chatPath, `{"content":"hello"}`), http.StatusCreated)
}

func TestTheChatSaysHowLargeAFileMayBe(t *testing.T) {
	f := newFilesEnv(t)
	var body struct {
		MaxFileBytes int64 `json:"maxFileBytes"`
	}
	w := doJSON(t, f.as(t, f.inv, "member"), http.MethodGet, f.chatPath, "")
	wantCode(t, w, http.StatusOK)
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.MaxFileBytes != 16<<20 {
		t.Errorf("members: %d", body.MaxFileBytes)
	}
	guest, at, join := f.guest(t, "Pat Partner")
	w = guestRequest(t, guest, http.MethodGet, at+"/chat", "", GuestKeyHeader, join.RejoinKey)
	wantCode(t, w, http.StatusOK)
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.MaxFileBytes != 16<<20 {
		t.Errorf("guests: %d", body.MaxFileBytes)
	}
}

func TestAFileIsKeptByItsNameAlone(t *testing.T) {
	long := strings.Repeat("a", 300) + ".pdf"
	for in, want := range map[string]string{
		"  Quarterly plan.pdf ":    "Quarterly plan.pdf",
		"C:\\Users\\ann\\deck.pdf": "deck.pdf",
		"../../etc/passwd":         "passwd",
		"line\nbreak.txt":          "linebreak.txt",
		"..":                       "",
		"/":                        "",
		long:                       strings.Repeat("a", maxChatFileName-4) + ".pdf",
	} {
		if got := cleanFileName(in); got != want {
			t.Errorf("cleanFileName(%q) = %q, want %q", in, got, want)
		}
	}
}
