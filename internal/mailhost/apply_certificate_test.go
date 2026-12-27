package mailhost_test

// Apply with a certificate on an engine that has no domain yet: the engine
// validates the whole x:SystemSettings singleton on every update and refuses
// one that lacks a host name and a default domain, so the certificate is
// pointed at only together with them. A small fake engine stands in, because
// the shared test engine already has a default domain from other tests.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/teamup/teamup/internal/mailhost"
)

type fakeEngine struct {
	mu       sync.Mutex
	objects  map[string]map[string]map[string]any // type -> id -> object
	next     int
	updates  []string // the type of each update, in order
	reloads  int
	rejected []string
}

func newFakeEngine(t *testing.T) (*fakeEngine, *mailhost.Client) {
	f := &fakeEngine{objects: map[string]map[string]map[string]any{}}
	f.objects["x:BlobStore"] = map[string]map[string]any{"singleton": {"@type": "Default"}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, mailhost.New(srv.URL, "secret")
}

func (f *fakeEngine) of(typ string) map[string]map[string]any {
	if f.objects[typ] == nil {
		f.objects[typ] = map[string]map[string]any{}
	}
	return f.objects[typ]
}

func (f *fakeEngine) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MethodCalls [][3]json.RawMessage `json:"methodCalls"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []any
	for _, mc := range req.MethodCalls {
		var name, id string
		var args map[string]json.RawMessage
		_ = json.Unmarshal(mc[0], &name)
		_ = json.Unmarshal(mc[1], &args)
		_ = json.Unmarshal(mc[2], &id)
		out = append(out, []any{name, f.method(name, args), id})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": out})
}

func (f *fakeEngine) method(name string, args map[string]json.RawMessage) any {
	switch {
	case strings.HasSuffix(name, "/get"):
		typ := strings.TrimSuffix(name, "/get")
		var ids []string
		_ = json.Unmarshal(args["ids"], &ids)
		list := []map[string]any{}
		if ids == nil {
			for id, o := range f.of(typ) {
				list = append(list, withID(o, id))
			}
		} else {
			for _, id := range ids {
				if o, ok := f.of(typ)[id]; ok {
					list = append(list, withID(o, id))
				} else if id == "singleton" {
					list = append(list, map[string]any{"id": id})
				}
			}
		}
		return map[string]any{"list": list}
	case strings.HasSuffix(name, "/query"):
		// Every object of the type, whatever the filter: the callers read
		// what they asked for back with /get and pick from it.
		ids := []string{}
		for id := range f.of(strings.TrimSuffix(name, "/query")) {
			ids = append(ids, id)
		}
		return map[string]any{"ids": ids}
	case strings.HasSuffix(name, "/set"):
		typ := strings.TrimSuffix(name, "/set")
		res := map[string]any{}
		var create map[string]map[string]any
		_ = json.Unmarshal(args["create"], &create)
		for ref, obj := range create {
			if typ == "x:Action" {
				f.reloads++
			}
			f.next++
			id := fmt.Sprintf("id%d", f.next)
			f.of(typ)[id] = obj
			res["created"] = map[string]any{ref: map[string]any{"id": id}}
		}
		var update map[string]map[string]any
		_ = json.Unmarshal(args["update"], &update)
		for id, patch := range update {
			f.updates = append(f.updates, typ)
			merged := map[string]any{}
			for k, v := range f.of(typ)[id] {
				merged[k] = v
			}
			for k, v := range patch {
				merged[k] = v
			}
			// What the real engine does: it validates the whole singleton.
			if typ == "x:SystemSettings" {
				desc := ""
				for _, k := range []string{"defaultHostname", "defaultDomainId"} {
					if merged[k] == nil {
						desc += k + ": Required "
					}
				}
				if desc != "" {
					f.rejected = append(f.rejected, desc)
					res["notUpdated"] = map[string]any{id: map[string]any{"type": "validationFailed", "description": desc}}
					continue
				}
			}
			f.of(typ)[id] = merged
			res["updated"] = map[string]any{id: nil}
		}
		return res
	}
	return []any{}
}

func withID(o map[string]any, id string) map[string]any {
	out := map[string]any{"id": id}
	for k, v := range o {
		out[k] = v
	}
	return out
}

func certDeclaration() mailhost.Declaration {
	d := declaration()
	d.CertFile = "/opt/stalwart/etc/certs/mail.crt"
	d.KeyFile = "/opt/stalwart/etc/certs/mail.key"
	d.Blobs = &mailhost.BlobStore{URL: "http://minio:9000", Bucket: "teamup", KeyPrefix: "mail/"}
	return d
}

func TestApplyWithACertificateAndNoDomainYetCarriesOn(t *testing.T) {
	f, c := newFakeEngine(t)
	res, err := c.Apply(ctx(t), certDeclaration())
	if err != nil {
		t.Fatalf("Apply with a certificate and no domain yet: %v", err)
	}
	if len(f.of("x:Certificate")) != 1 {
		t.Errorf("the certificate is still made early: %v", f.of("x:Certificate"))
	}
	for _, typ := range f.updates {
		if typ == "x:SystemSettings" {
			t.Errorf("no domain yet: x:SystemSettings is not touched (rejected: %v)", f.rejected)
		}
	}
	if f.of("x:BlobStore")["singleton"]["@type"] != "S3" || !res.RestartNeeded {
		t.Errorf("the blob store step still runs: %v restart=%v", f.of("x:BlobStore")["singleton"], res.RestartNeeded)
	}
	if f.reloads == 0 {
		t.Error("the engine's settings are still reloaded")
	}
}

func TestApplyWithACertificateAndADomainSetsItWithTheHostAndDomain(t *testing.T) {
	f, c := newFakeEngine(t)
	d := certDeclaration()
	d.Hostname = "mail.example.test"
	d.DefaultDomainID = "dom1"
	if _, err := c.Apply(ctx(t), d); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	sys := f.of("x:SystemSettings")["singleton"]
	certs := f.of("x:Certificate")
	if len(certs) != 1 {
		t.Fatalf("one certificate: %v", certs)
	}
	for id := range certs {
		if sys["defaultCertificateId"] != id {
			t.Errorf("defaultCertificateId is the certificate %q: %v", id, sys)
		}
	}
	if sys["defaultHostname"] != d.Hostname || sys["defaultDomainId"] != d.DefaultDomainID {
		t.Errorf("host name and default domain are set with it: %v", sys)
	}
	if len(f.rejected) != 0 {
		t.Errorf("the engine refused an update: %v", f.rejected)
	}
	n := len(f.updates)
	if _, err := c.Apply(ctx(t), d); err != nil {
		t.Fatal(err)
	}
	if len(f.updates) != n {
		t.Errorf("a second run changes nothing: %v", f.updates[n:])
	}
}
