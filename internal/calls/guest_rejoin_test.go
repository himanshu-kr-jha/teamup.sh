package calls

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAGuestWhosePageReloadedComesBackAsTheSameGuestOrIsToldWhyNot(t *testing.T) {
	e := newLK(t)
	media := &fakeMedia{}
	e.svc.media = media
	org := e.person(t, "Olga Organizer", "member")
	call := e.call(t, org)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE calls SET status = 'active' WHERE id = $1`, call.ID); err != nil {
		t.Fatal(err)
	}
	// The direct link, with no passcode: the one where a removed guest could
	// otherwise walk back in as somebody new.
	link, err := e.svc.SetGuestLink(ctx, e.org.ID, call.ID, org, false, GuestLinkChange{Enabled: true, Passcode: ptr("482913")})
	if err != nil {
		t.Fatal(err)
	}
	guest := e.guestRouter(t)
	at := "/api/guest/" + token(link.DirectPath)

	w := guestJoin(t, guest, at, `{"name":"Pat Partner"}`, "203.0.113.5")
	wantCode(t, w, http.StatusOK)
	var first GuestJoin
	_ = json.Unmarshal(w.Body.Bytes(), &first)

	// Back after a reload: the same identity and name, and no second guest on record.
	w = guestJoin(t, guest, at, `{"returning":true,"rejoinKey":"`+first.RejoinKey+`"}`, "203.0.113.5")
	wantCode(t, w, http.StatusOK)
	var again GuestJoin
	_ = json.Unmarshal(w.Body.Bytes(), &again)
	if again.Identity != first.Identity || again.Name != "Pat Partner" || again.RejoinKey != first.RejoinKey || again.Token == "" {
		t.Fatalf("back as the same guest: first %+v, again %+v", first, again)
	}
	var guests int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM call_guests WHERE call_id = $1`, call.ID).Scan(&guests)
	if guests != 1 {
		t.Errorf("one guest on record, not one per reload: %d", guests)
	}

	// A key that is not theirs lets nobody in, even with a name.
	wantCode(t, guestJoin(t, guest, at, `{"returning":true,"name":"Mallory","rejoinKey":"nope"}`, "203.0.113.5"), http.StatusForbidden)
	wantCode(t, guestJoin(t, guest, at, `{"returning":true,"name":"Mallory"}`, "203.0.113.5"), http.StatusForbidden)

	// Removed while the page was away: told so, not let in as a new guest.
	guestID := strings.TrimPrefix(first.Identity, GuestIdentityPrefix)
	wantCode(t, doJSON(t, e.as(t, org, "member"), http.MethodPost, "/api/calls/"+call.ID.String()+"/guests/"+guestID+"/remove", ""), http.StatusNoContent)
	wantCode(t, guestJoin(t, guest, at, `{"returning":true,"name":"Pat Partner","rejoinKey":"`+first.RejoinKey+`"}`, "203.0.113.5"), http.StatusForbidden)
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM call_guests WHERE call_id = $1`, call.ID).Scan(&guests)
	if guests != 1 {
		t.Errorf("a removed guest coming back is not a new guest: %d", guests)
	}

	// Another guest, and the meeting ends while their page is away: that is what they are told.
	w = guestJoin(t, guest, at, `{"name":"Sam Supplier"}`, "203.0.113.6")
	wantCode(t, w, http.StatusOK)
	var sam GuestJoin
	_ = json.Unmarshal(w.Body.Bytes(), &sam)
	if _, err := e.pool.Exec(ctx, `UPDATE calls SET status = 'ended', scheduled_end = NULL WHERE id = $1`, call.ID); err != nil {
		t.Fatal(err)
	}
	w = guestJoin(t, guest, at, `{"returning":true,"rejoinKey":"`+sam.RejoinKey+`"}`, "203.0.113.6")
	wantCode(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), "ended") {
		t.Errorf("says the meeting ended: %s", w.Body.String())
	}
}
