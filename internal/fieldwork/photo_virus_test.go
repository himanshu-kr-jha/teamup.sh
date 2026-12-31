package fieldwork

// A check-in's photo passes the virus scanner (.scratch/mail/spec.md,
// section 11, "Pictures"): one carrying EICAR is refused with the sentence,
// nothing is saved, and it is counted under picture.

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

func TestCheckInPhotoWithVirusRefused(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if err := w.svc.SetSettings(ctx, w.org.ID, Settings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	w.svc.SetScanner(&virusscantest.Fake{})

	in := checkin(23.3441, 85.3096, 12)
	in.Photo = "data:image/png;base64," + base64.StdEncoding.EncodeToString(virusscantest.EICARPNG())
	_, err := w.svc.CheckIn(ctx, w.org.ID, w.ravi, in)
	if !apperrors.IsCode(err, apperrors.CodeInfected) ||
		apperrors.GetMessage(err) != "That photo carries a virus ("+virusscantest.Signature+") and was not added." {
		t.Fatalf("refused with the sentence: %v", err)
	}
	var saved, blocks int
	if err := w.svc.db.QueryRow(ctx, `SELECT COUNT(*) FROM field_checkins WHERE org_id = $1`, w.org.ID).Scan(&saved); err != nil || saved != 0 {
		t.Errorf("nothing is saved: %d (%v)", saved, err)
	}
	if err := w.svc.db.QueryRow(ctx, `SELECT COUNT(*) FROM virus_blocks WHERE org_id = $1 AND source = 'picture' AND signature = $2`,
		w.org.ID, virusscantest.Signature).Scan(&blocks); err != nil || blocks != 1 {
		t.Errorf("one count under picture: %d (%v)", blocks, err)
	}

	// A clean photo is checked and saved as before.
	if _, err := w.svc.CheckIn(ctx, w.org.ID, w.ravi, checkin(23.3441, 85.3096, 12)); err != nil {
		t.Errorf("a clean photo is saved: %v", err)
	}
}
