package calls

// AV-8 and AV-11 for meeting files (.scratch/mail/spec.md, section 11;
// .scratch/mail/stage-11-test-contract.md): a file carrying a virus is
// refused at send with the sentence, thrown away, and no message is posted;
// while the scanner does not answer the send is refused with words, the file
// is kept, and the same send succeeds once it answers.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

func meetingMessages(t *testing.T, f *filesEnv) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM call_messages WHERE call_id = $1`, f.call.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMeetingFileWithVirusRefused(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")

	bad := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("eicar.png", "image/png", 300)))
	f.store.landInfected(bad.UploadURL)

	w := doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("look", bad.ID))
	wantCode(t, w, http.StatusUnprocessableEntity)
	var refusal struct{ Error, Code, Filename string }
	_ = json.Unmarshal(w.Body.Bytes(), &refusal)
	want := "eicar.png carries a virus (" + virusscantest.Signature + ") and was not added."
	if refusal.Error != want || refusal.Code != "INFECTED" || refusal.Filename != "eicar.png" {
		t.Errorf("the refusal: %s", w.Body.String())
	}
	if rm := f.store.removals(); len(rm) != 1 || !strings.Contains(bad.UploadURL, rm[0]) {
		t.Errorf("the file is thrown away: %v", rm)
	}
	if n := meetingMessages(t, f); n != 0 {
		t.Errorf("no message is posted: %d", n)
	}
	var rows int
	if err := f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM call_message_files WHERE id = $1`, bad.ID).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("no row is kept: %d (%v)", rows, err)
	}
}

func TestMeetingFileWhileScannerDown(t *testing.T) {
	f := newFilesEnv(t)
	olga := f.as(t, f.org, "member")

	p := prepare(t, doJSON(t, olga, http.MethodPost, f.filesPath, fileBody("plan.pdf", "application/pdf", 300)))
	f.store.landAs(p.UploadURL, 300)
	f.store.mu.Lock()
	f.store.scannerDown = true
	f.store.mu.Unlock()

	w := doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("plan", p.ID))
	wantCode(t, w, http.StatusServiceUnavailable)
	var refusal struct{ Error, Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &refusal)
	if refusal.Error != "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes." || refusal.Code != "SCANNER_UNAVAILABLE" {
		t.Errorf("the refusal: %s", w.Body.String())
	}
	if rm := f.store.removals(); len(rm) != 0 {
		t.Errorf("the bytes stay for a retry: %v", rm)
	}
	if n := meetingMessages(t, f); n != 0 {
		t.Errorf("no message is posted: %d", n)
	}

	f.store.mu.Lock()
	f.store.scannerDown = false
	f.store.mu.Unlock()
	w = doJSON(t, olga, http.MethodPost, f.chatPath, sendBody("plan", p.ID))
	wantCode(t, w, http.StatusCreated)
	var scan *string
	if err := f.pool.QueryRow(context.Background(), `SELECT scan FROM call_message_files WHERE id = $1`, p.ID).Scan(&scan); err != nil || scan == nil || *scan != "clean" {
		t.Errorf("sent once the scanner answers, marked clean: %v (%v)", scan, err)
	}
	var sent ChatMessage
	_ = json.Unmarshal(w.Body.Bytes(), &sent)
	if len(sent.Files) != 1 || sent.Files[0].Scan == nil || *sent.Files[0].Scan != "clean" {
		t.Errorf("the page is told the mark: %+v", sent.Files)
	}
}
