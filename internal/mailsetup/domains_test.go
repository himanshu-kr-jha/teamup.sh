package mailsetup

// MD-2, MD-4 to MD-7 and MD-19 through the routes.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// every admin route, with a body each accepts.
var adminRoutes = []struct {
	method, path string
	body         any
}{
	{http.MethodGet, "/settings", nil},
	{http.MethodPut, "/settings", map[string]any{"addressPattern": "first.last", "dailySendLimit": 500, "maxAttachmentBytes": 26214400}},
	{http.MethodPost, "/port25-test", nil},
	{http.MethodPut, "/relay", map[string]any{"kind": "none"}},
	{http.MethodPost, "/relay/test", nil},
	{http.MethodGet, "/domains", nil},
	{http.MethodPost, "/domains", map[string]any{"name": "example.com"}},
	{http.MethodPost, "/domains/" + uuid.NewString() + "/verify", nil},
	{http.MethodPost, "/domains/" + uuid.NewString() + "/check", nil},
	{http.MethodPut, "/domains/" + uuid.NewString() + "/primary", nil},
	{http.MethodDelete, "/domains/" + uuid.NewString(), nil},
	{http.MethodPut, "/noreply", map[string]any{"on": true}},
}

// MD-2.
func TestAdminRoutesNeedMailManage(t *testing.T) {
	w := newWorld(t, false)
	for _, r := range adminRoutes {
		code, out := w.call(w.as(w.sam), r.method, r.path, r.body)
		if code != http.StatusForbidden {
			t.Errorf("MD-2: %s %s without mail.manage answers 403, got %d: %v", r.method, r.path, code, out)
		}
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_domains`).Scan(&n); err != nil || n != 0 {
		t.Errorf("and changes nothing: %d domains (%v)", n, err)
	}
	// With it, the settings answer.
	w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/domains", nil)
}

// MD-2.
func TestAdminRoutesAre404WithoutEngine(t *testing.T) {
	w := newWorld(t, false)
	w.svc.SetEngine(nil)
	for _, s := range []session{w.as(w.mia), w.as(w.org.OwnerID), w.as(w.sam)} {
		for _, r := range adminRoutes {
			code, out := w.call(s, r.method, r.path, r.body)
			if code != http.StatusNotFound || out["error"] != SentenceNotInstalled || out["code"] != CodeMailOff || out["installed"] != false {
				t.Errorf("MD-2: %s %s on a server without the engine answers 404 %q with code %q, got %d: %v", r.method, r.path, SentenceNotInstalled, CodeMailOff, code, out)
			}
		}
	}
}

// MD-4.
func TestVerifyNeedsTheToken(t *testing.T) {
	w := newWorld(t, true)
	id, name := w.addDomain()
	d := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/domains", nil)
	list := d["domains"].([]any)
	if len(list) != 1 {
		t.Fatalf("one domain: %v", list)
	}
	first := list[0].(map[string]any)
	if first["verified"] != false || first["verifyName"] != "_teamup-verify."+name || !strings.HasPrefix(first["verifyValue"].(string), "teamup-verify=") {
		t.Errorf("an unverified domain shows its TXT record: %v", first)
	}
	if tok := strings.TrimPrefix(first["verifyValue"].(string), "teamup-verify="); len(tok) != 32 {
		t.Errorf("the token is 32 characters: %q", tok)
	}
	if checks := checksOf(first); len(checks) != 1 || checks["verify"] == nil {
		t.Errorf("an unverified domain shows only the ownership step: %v", first["checks"])
	}

	// No record, then another value, then the token on the domain itself
	// rather than on _teamup-verify: none of them proves it.
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id+"/verify", nil)
	if got["verified"] != false || checksOf(got)["verify"]["state"] != "missing" {
		t.Errorf("MD-4: no record leaves it unverified: %v", got)
	}
	w.dns.SetTXT(name, VerifyValue(w.token(id)))
	w.dns.SetTXT(VerifyName(name), "teamup-verify=0123456789abcdef0123456789abcdef")
	got = w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id+"/verify", nil)
	if got["verified"] != false || checksOf(got)["verify"]["state"] != "wrong" {
		t.Errorf("MD-4: another value leaves it unverified: %v", got)
	}
	got = w.prove(id, name)
	if got["primary"] != true {
		t.Errorf("the first verified domain is the primary one: %v", got)
	}
	var at *time.Time
	if err := w.pool.QueryRow(w.ctx(), `SELECT verified_at FROM mail_domains WHERE id = $1`, id).Scan(&at); err != nil || at == nil {
		t.Errorf("MD-4: verified_at is set: %v %v", at, err)
	}
}

// MD-4.
func TestVerifyReportsWhatWasFound(t *testing.T) {
	w := newWorld(t, false)
	id, name := w.addDomain()
	w.dns.SetTXT(VerifyName(name), "teamup-verify=not-this-one", "some-other=value")
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id+"/verify", nil)
	c := checksOf(got)["verify"]
	found, _ := c["found"].(string)
	if !strings.Contains(found, "teamup-verify=not-this-one") || !strings.Contains(found, "some-other=value") {
		t.Errorf("MD-4: the answer says what was found: %v", c)
	}
	if exp, _ := c["expected"].(string); !strings.Contains(exp, VerifyValue(w.token(id))) {
		t.Errorf("and what was expected: %v", c)
	}
	if fix, _ := c["fix"].(string); fix == "" {
		t.Errorf("and how to fix it: %v", c)
	}
}

// secondOrg is another organization on the same server, with its own
// mail.manage holder.
func (w *world) secondOrg() (*testsupport.Org, session) {
	other := testsupport.SeedOrg(w.t, w.pool)
	admin := testsupport.SeedUser(w.t, w.pool, other, "admin-"+uuid.NewString()[:8]+"@example.test", "admin")
	return other, session{org: other.ID, user: admin, perms: []string{"mail.manage"}}
}

// MD-5.
func TestSecondOrganizationCannotVerifyAClaimedDomain(t *testing.T) {
	w := newWorld(t, true)
	id, name := w.addDomain()
	_, them := w.secondOrg()
	theirs := w.must(http.StatusCreated, them, http.MethodPost, "/domains", map[string]string{"name": name})
	w.prove(id, name)

	var tok string
	if err := w.pool.QueryRow(w.ctx(), `SELECT verify_token FROM mail_domains WHERE id = $1`, theirs["id"]).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	w.dns.SetTXT(VerifyName(name), VerifyValue(tok))
	code, out := w.call(them, http.MethodPost, "/domains/"+theirs["id"].(string)+"/verify", nil)
	if code != http.StatusConflict || out["error"] != SentenceDomainTaken {
		t.Errorf("MD-5: the second organization is refused with %q, got %d %v", SentenceDomainTaken, code, out)
	}
	var owner uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT org_id FROM mail_domains WHERE name = $1 AND verified_at IS NOT NULL`, name).Scan(&owner); err != nil || owner != w.org.ID {
		t.Errorf("MD-5: the first keeps it: %v %v", owner, err)
	}
}

// MD-5.
func TestFirstToVerifyOwnsIt(t *testing.T) {
	w := newWorld(t, true)
	id, name := w.addDomain()
	_, them := w.secondOrg()
	theirs := w.must(http.StatusCreated, them, http.MethodPost, "/domains", map[string]string{"name": name})
	theirID := theirs["id"].(string)

	// Both list it. They prove it first.
	var tok string
	if err := w.pool.QueryRow(w.ctx(), `SELECT verify_token FROM mail_domains WHERE id = $1`, theirID).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	w.dns.SetTXT(VerifyName(name), VerifyValue(tok))
	if got := w.must(http.StatusOK, them, http.MethodPost, "/domains/"+theirID+"/verify", nil); got["verified"] != true {
		t.Fatalf("MD-5: whoever verifies first owns it: %v", got)
	}
	w.dns.SetTXT(VerifyName(name), VerifyValue(w.token(id)))
	code, out := w.call(w.as(w.mia), http.MethodPost, "/domains/"+id+"/verify", nil)
	if code != http.StatusConflict || out["error"] != SentenceDomainTaken {
		t.Errorf("MD-5: the later one is refused: %d %v", code, out)
	}
	mine := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/domains", nil)["domains"].([]any)
	if len(mine) != 1 || mine[0].(map[string]any)["verified"] != false {
		t.Errorf("MD-5: it stays listed, unverified, for the later one: %v", mine)
	}
}

// MD-6.
func TestVerifiedDomainExistsInStalwart(t *testing.T) {
	w := newWorld(t, true)
	id, name := w.addDomain()
	w.prove(id, name)

	d, err := w.engine.DomainByName(w.ctx(), name)
	if err != nil {
		t.Fatalf("MD-6: the verified domain is made in the engine: %v", err)
	}
	engineKeys, err := w.engine.DKIMKeys(w.ctx(), d.ID)
	if err != nil || len(engineKeys) < 2 {
		t.Fatalf("MD-6: with DKIM keys: %v %v", engineKeys, err)
	}
	stored := w.storedKeys(id)
	if len(stored) != len(engineKeys) {
		t.Fatalf("MD-6: the keys the engine reports are stored: %v, engine %v", stored, engineKeys)
	}
	for i := range stored {
		if stored[i].Selector != engineKeys[i].Selector || stored[i].PublicKey != engineKeys[i].PublicKey {
			t.Errorf("MD-6: key %d: stored %+v, engine %+v", i, stored[i], engineKeys[i])
		}
	}

	// The DKIM check expects exactly those keys: green with them published,
	// red with any other.
	w.publishAll(id, name)
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id+"/check", nil)
	dkim := checksOf(got)["dkim"]
	if dkim["state"] != "ok" {
		t.Errorf("MD-6: the DKIM check is green with the engine's keys: %v", dkim)
	}
	for _, k := range engineKeys {
		if !strings.Contains(dkim["expected"].(string), DKIMName(k.Selector, name)) || !strings.Contains(dkim["expected"].(string), k.PublicKey) {
			t.Errorf("MD-6: it expects %s with the engine's key: %v", k.Selector, dkim["expected"])
		}
	}
	w.dns.Remove(DKIMName(engineKeys[0].Selector, name))
	w.dns.SetTXT(DKIMName(engineKeys[0].Selector, name), "v=DKIM1; p=bm90LXRoZS1rZXk=")
	w.now = w.now.Add(11 * time.Second)
	got = w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id+"/check", nil)
	if checksOf(got)["dkim"]["state"] != "wrong" {
		t.Errorf("MD-6: another key is red: %v", checksOf(got)["dkim"])
	}
	if got["inEngine"] != true {
		t.Errorf("the domain is no longer waiting for the mail server: %v", got)
	}

	// Check again is slowed to once every 10 seconds.
	code, out := w.call(w.as(w.mia), http.MethodPost, "/domains/"+id+"/check", nil)
	if code != http.StatusTooManyRequests || out["error"] != SentenceTooSoon {
		t.Errorf("Check again within 10 seconds is refused: %d %v", code, out)
	}
}

// MD-7.
func TestVerifyWhileEngineIsDown(t *testing.T) {
	w := newWorld(t, true)
	up := w.engine
	id, name := w.addDomain()

	w.svc.SetEngine(downEngine())
	w.prove(id, name) // verifying needs DNS, not the engine
	settings := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/settings", nil)
	engine := settings["engine"].(map[string]any)
	if engine["state"] != "down" || engine["pendingChanges"] != float64(1) {
		t.Errorf("MD-7: the engine is down with one pending change: %v", engine)
	}
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/domains", nil)["domains"].([]any)[0].(map[string]any)
	if got["verified"] != true || got["inEngine"] != false {
		t.Errorf("MD-7: verified, and waiting for the mail server: %v", got)
	}

	// The engine comes back: one pass of the worker applies the change,
	// whatever its backoff said.
	w.svc.SetEngine(up)
	if n, err := w.svc.RunJobs(w.ctx()); err != nil || n != 1 {
		t.Fatalf("MD-7: one worker pass applies the waiting job: %d, %v", n, err)
	}
	if _, err := up.DomainByName(w.ctx(), name); err != nil {
		t.Errorf("MD-7: the domain is in the engine now: %v", err)
	}
	settings = w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/settings", nil)
	if e := settings["engine"].(map[string]any); e["state"] != "ok" || e["pendingChanges"] != float64(0) {
		t.Errorf("MD-7: nothing is pending: %v", e)
	}
}

// auditRows is the organization's mail audit rows, by action.
func (w *world) auditRows() map[string][]map[string]any {
	rows, err := w.pool.Query(w.ctx(), `
		SELECT action, user_id, COALESCE(old_value::text, ''), COALESCE(new_value::text, '') FROM audit_logs
		WHERE org_id = $1 AND resource_type = 'mail' ORDER BY created_at`, w.org.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string][]map[string]any{}
	for rows.Next() {
		var action, oldV, newV string
		var actor *uuid.UUID
		if err := rows.Scan(&action, &actor, &oldV, &newV); err != nil {
			w.t.Fatal(err)
		}
		out[action] = append(out[action], map[string]any{"actor": actor, "old": oldV, "new": newV})
	}
	return out
}

// MD-19.
func TestEveryChangeIsAudited(t *testing.T) {
	w := newWorld(t, true)
	relay := mailtest.RelayAddress(t)
	mailtest.WithServerSettings(t, w.engine, func() {
		id, name := w.addDomain()
		w.prove(id, name)
		id2, name2 := w.addDomain()
		w.prove(id2, name2)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id2+"/primary", nil)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/domains/"+id+"/primary", nil)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/settings", map[string]any{"addressPattern": "firstinitial.last", "dailySendLimit": 200, "maxAttachmentBytes": 10 << 20})
		const secret = "relay-password-never-logged"
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/relay", map[string]any{"kind": "other", "host": relay.Host, "port": relay.Port, "username": "relay-user", "secret": secret})

		w.publishAll(id, name)
		w.svc.cfg.Port25Probe = greeter(t)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/port25-test", nil)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/noreply", map[string]any{"on": true})
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/noreply", map[string]any{"on": false})
		w.must(http.StatusNoContent, w.as(w.mia), http.MethodDelete, "/domains/"+id2, nil)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/relay", map[string]any{"kind": "none"})

		got := w.auditRows()
		for action, want := range map[string]int{
			"mail.domain_added": 2, "mail.domain_verified": 2, "mail.primary_changed": 2, "mail.limits_changed": 1,
			"mail.relay_changed": 2, "mail.noreply_changed": 2, "mail.domain_removed": 1,
		} {
			if len(got[action]) != want {
				t.Errorf("MD-19: %d %s rows, want %d", len(got[action]), action, want)
			}
			for _, r := range got[action] {
				if a, _ := r["actor"].(*uuid.UUID); a == nil || *a != w.mia {
					t.Errorf("MD-19: %s names its actor: %v", action, r["actor"])
				}
			}
		}
		for _, r := range got["mail.relay_changed"] {
			if strings.Contains(r["old"].(string)+r["new"].(string), secret) {
				t.Errorf("MD-19: the relay row holds no secret: %v", r)
			}
		}
		var actions []string
		raw, _ := json.Marshal(got)
		for a := range got {
			actions = append(actions, a)
		}
		slices.Sort(actions)
		if len(actions) != 7 {
			t.Errorf("only the seven mail actions are written: %v (%s)", actions, raw)
		}
	})
}
