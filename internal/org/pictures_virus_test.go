package org

// AV-9 and AV-11 for pictures (.scratch/mail/spec.md, section 11;
// .scratch/mail/stage-11-test-contract.md): an avatar, a logo, a call
// background and a call picture carrying EICAR are refused with the
// sentence, what was stored before is unchanged, and each is counted under
// picture; while the scanner does not answer the avatar is refused with
// words.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

const pictureInfected = "That picture carries a virus (" + virusscantest.Signature + ") and was not added."

func dataURL(raw []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
}

func wantInfected(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var body struct{ Error, Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusUnprocessableEntity || body.Error != pictureInfected || body.Code != "INFECTED" {
		t.Errorf("%s is refused with the sentence: %d %s", what, rec.Code, rec.Body.String())
	}
}

func (w *mailWorld) pictureBlocks(t *testing.T) int {
	t.Helper()
	var n int
	if err := w.svc.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM virus_blocks WHERE org_id = $1 AND source = 'picture' AND signature = $2`,
		w.org, virusscantest.Signature).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAvatarWithVirusRefused(t *testing.T) {
	w := newMailWorld(t)
	w.svc.SetScanner(virusscantest.Clamd(t))
	me := w.as(t, "member")
	path := "/api/users/" + w.admin.ID.String() + "/avatar"
	before := tinyPNG(t)
	if got := send(t, me, http.MethodPut, path, map[string]string{"image": dataURL(before)}); got.Code != http.StatusOK {
		t.Fatalf("a clean picture: %d %s", got.Code, got.Body.String())
	}
	wantInfected(t, "an avatar", send(t, me, http.MethodPut, path, map[string]string{"image": dataURL(virusscantest.EICARPNG())}))
	if got := send(t, me, http.MethodGet, path, nil); !bytes.Equal(got.Body.Bytes(), before) {
		t.Errorf("the stored avatar is unchanged: %d", got.Code)
	}
	if n := w.pictureBlocks(t); n != 1 {
		t.Errorf("one count under picture: %d", n)
	}
}

func TestLogoWithVirusRefused(t *testing.T) {
	w := newMailWorld(t)
	w.svc.SetScanner(&virusscantest.Fake{})
	admin := w.as(t, "admin")
	before := tinyPNG(t)
	saved := brandingOf(t, send(t, admin, http.MethodPut, "/api/org/branding", map[string]any{"color": "#0f766e", "logo": dataURL(before)}))
	wantInfected(t, "a logo", send(t, admin, http.MethodPut, "/api/org/branding", map[string]any{"color": "#0f766e", "logo": dataURL(virusscantest.EICARPNG())}))
	if got := brandingOf(t, send(t, publicRouter(w), http.MethodGet, "/api/branding", nil)); got != saved {
		t.Errorf("the look is unchanged: %+v, was %+v", got, saved)
	}
	if n := w.pictureBlocks(t); n != 1 {
		t.Errorf("one count under picture: %d", n)
	}
}

func TestCallBackgroundWithVirusRefused(t *testing.T) {
	w := newMailWorld(t)
	w.svc.SetScanner(&virusscantest.Fake{})
	admin := w.as(t, "admin")
	saved := backgroundsOf(t, upload(t, admin, "dark", pngOf(t, 1920, 1080, 20)))
	wantInfected(t, "a call background", upload(t, admin, "dark", virusscantest.EICARPNG()))
	if got := backgroundsOf(t, send(t, admin, http.MethodGet, "/api/org/call-backgrounds", nil)); got.Dark != saved.Dark {
		t.Errorf("the background is unchanged: %+v, was %+v", got, saved)
	}
	if n := w.pictureBlocks(t); n != 1 {
		t.Errorf("one count under picture: %d", n)
	}
}

func TestCallPictureWithVirusRefused(t *testing.T) {
	w := newMailWorld(t)
	w.svc.SetScanner(&virusscantest.Fake{})
	admin := w.as(t, "admin")
	wantInfected(t, "a call picture", addPicture(t, admin, "Office", virusscantest.EICARPNG()))
	var n int
	if err := w.svc.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM org_call_pictures WHERE org_id = $1`, w.org).Scan(&n); err != nil || n != 0 {
		t.Errorf("nothing is saved: %d (%v)", n, err)
	}
	if n := w.pictureBlocks(t); n != 1 {
		t.Errorf("one count under picture: %d", n)
	}
}

// AV-11: while the scanner does not answer, a picture is refused with words
// and nothing is saved; once it answers, the same picture goes in.
func TestPictureWhileScannerDown(t *testing.T) {
	w := newMailWorld(t)
	fake := &virusscantest.Fake{}
	fake.Down(true)
	w.svc.SetScanner(fake)
	me := w.as(t, "member")
	path := "/api/users/" + w.admin.ID.String() + "/avatar"
	pic := tinyPNG(t)
	got := send(t, me, http.MethodPut, path, map[string]string{"image": dataURL(pic)})
	var body struct{ Error, Code string }
	_ = json.Unmarshal(got.Body.Bytes(), &body)
	if got.Code != http.StatusServiceUnavailable || body.Code != "SCANNER_UNAVAILABLE" ||
		body.Error != "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes." {
		t.Errorf("refused with words: %d %s", got.Code, got.Body.String())
	}
	if got := send(t, me, http.MethodGet, path, nil); got.Code != http.StatusNotFound {
		t.Errorf("nothing is saved: %d", got.Code)
	}
	fake.Down(false)
	if got := send(t, me, http.MethodPut, path, map[string]string{"image": dataURL(pic)}); got.Code != http.StatusOK {
		t.Errorf("once it answers, the picture goes in: %d %s", got.Code, got.Body.String())
	}
}
