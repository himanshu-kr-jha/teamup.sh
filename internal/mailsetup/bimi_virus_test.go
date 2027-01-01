package mailsetup

// An uploaded BIMI logo passes the virus scanner (.scratch/mail/spec.md,
// section 11, "Pictures"): one carrying EICAR is refused with the sentence,
// nothing is saved, and it is counted under picture.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

func TestBIMILogoWithVirusRefused(t *testing.T) {
	w := newWorld(t, false)
	w.svc.SetBIMIScanner(&virusscantest.Fake{})
	id := w.domainRow("bimi-virus-"+strings.ToLower(w.org.ID.String()[:8])+".example.test", true, nil)
	path := "/domains/" + id.String() + "/bimi"

	infected := strings.Replace(goodLogo, "<desc>The Example Ltd mark</desc>", "<desc>"+string(virusscantest.EICAR())+"</desc>", 1)
	if infected == goodLogo {
		t.Fatal("the fixture did not take the test string")
	}
	code, out := w.call(w.as(w.mia), http.MethodPut, path, bimiBody(infected, ""))
	if code != http.StatusUnprocessableEntity || out["error"] != "That logo carries a virus ("+virusscantest.Signature+") and was not added." || out["code"] != "INFECTED" {
		t.Errorf("refused with the sentence: %d %v", code, out)
	}
	var saved, blocks int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM mail_bimi WHERE domain_id = $1`, id).Scan(&saved); err != nil || saved != 0 {
		t.Errorf("nothing is saved: %d (%v)", saved, err)
	}
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM virus_blocks WHERE org_id = $1 AND source = 'picture' AND signature = $2`,
		w.org.ID, virusscantest.Signature).Scan(&blocks); err != nil || blocks != 1 {
		t.Errorf("one count under picture: %d (%v)", blocks, err)
	}

	// The clean logo is checked and saved as before.
	if code, out := w.call(w.as(w.mia), http.MethodPut, path, bimiBody(goodLogo, "")); code != http.StatusOK {
		t.Errorf("a clean logo is saved: %d %v", code, out)
	}
}
