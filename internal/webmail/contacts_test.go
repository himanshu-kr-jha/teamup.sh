package webmail

// The To field's addresses against the real engine: MW-10
// (.scratch/mail/spec.md section 4, .scratch/mail/stage-4-test-contract.md).

import (
	"net/http"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MW-10: "as" finds the member Asha Patel first, then addresses Ravi
// recently heard from outside.
func TestContactsMembersFirst(t *testing.T) {
	w := newWorld(t)
	jasmine := outside("jasmine")
	w.deliver(w.ravi, "body-word.eml", mailtest.EML{From: "Jasmine Rao <" + jasmine + ">"})

	var out struct {
		Contacts []Contact `json:"contacts"`
	}
	w.must(http.StatusOK, w.ravi, http.MethodGet, "/api/mail/contacts?q=as", nil, &out)
	if len(out.Contacts) < 2 {
		t.Fatalf("contacts for \"as\": %+v", out.Contacts)
	}
	first := out.Contacts[0]
	if first.Name != "Asha Patel" || !first.Member || !strings.EqualFold(first.Address, w.address(w.asha)) {
		t.Errorf("the member Asha Patel comes first, with her mail address: %+v", first)
	}
	found := -1
	for i, c := range out.Contacts {
		if strings.EqualFold(c.Address, jasmine) {
			found = i
			if c.Member || c.Name != "Jasmine Rao" {
				t.Errorf("an outside address is not a member, and keeps its name: %+v", c)
			}
		}
		if c.Member && i > 0 && !out.Contacts[i-1].Member {
			t.Errorf("members come before outside addresses: %+v", out.Contacts)
		}
		if strings.EqualFold(c.Address, w.address(w.ravi)) {
			t.Errorf("a person is not offered their own address")
		}
	}
	if found < 0 {
		t.Errorf("the recent outside address is offered: %+v", out.Contacts)
	}

	// Somebody without a mailbox has nothing to look up.
	sam := w.person("Sam Nobox", "member")
	if rec := w.raw(sam, http.MethodGet, "/api/mail/contacts?q=as", nil); rec.Code != http.StatusNotFound {
		t.Errorf("contacts without a mailbox answered %d", rec.Code)
	}
}
