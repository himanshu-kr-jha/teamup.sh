package feeds

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/testsupport"
)

// api is the management API as a signed-in actor reaches it.
func (w *world) api(a Actor) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api", func(c *gin.Context) {
		c.Set("user_id", a.UserID.String())
		c.Set("org_id", a.OrgID.String())
		perms := []string{}
		if a.OrgAdmin {
			perms = append(perms, auth.PermChannelsAll)
		}
		c.Set("user_permissions", perms)
	})
	RegisterRoutes(g, w.svc)
	RegisterHook(r.Group("/api"), w.svc)
	return r
}

func call(t *testing.T, r http.Handler, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, url, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: not JSON: %s", method, url, rec.Body.String())
		}
	}
	return rec.Code, out
}

func keys(m map[string]any) string {
	var k []string
	for name := range m {
		k = append(k, name)
	}
	sort.Strings(k)
	return strings.Join(k, ",")
}

// checkFeed holds a Feed's JSON to section 3.2, field by field.
func checkFeed(t *testing.T, v any) map[string]any {
	t.Helper()
	f, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("feed: %v", v)
	}
	if got := keys(f); got != "canManage,createdAt,createdBy,dashboardUrl,destination,destinations,events,failedCount,filters,id,lastEventAt,name,noAccess,personal,project,repository,source,updatedAt,urlHint,verify" {
		t.Errorf("feed fields: %s", got)
	}
	if keys(f["destination"].(map[string]any)) != "id,name,type" {
		t.Errorf("destination: %v", f["destination"])
	}
	ds, ok := f["destinations"].([]any)
	if !ok || len(ds) == 0 {
		t.Fatalf("destinations: %v", f["destinations"])
	}
	for _, d := range ds {
		checkDestination(t, d)
	}
	if keys(f["verify"].(map[string]any)) != "header,mode" {
		t.Errorf("verify: %v", f["verify"])
	}
	if f["source"] != "webhook" {
		t.Errorf("source: %v", f["source"])
	}
	if by, ok := f["createdBy"].(map[string]any); !ok || keys(by) != "id,name" {
		t.Errorf("createdBy: %v", f["createdBy"])
	}
	if _, ok := f["events"].([]any); !ok {
		t.Errorf("events: %v", f["events"])
	}
	if _, ok := f["failedCount"].(float64); !ok {
		t.Errorf("failedCount: %v", f["failedCount"])
	}
	return f
}

func checkDestination(t *testing.T, v any) map[string]any {
	t.Helper()
	d, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("destination: %v", v)
	}
	if got := keys(d); got != "canRemove,createdAt,createdBy,filters,gone,hidden,id,name,noAccess,targetId,type" {
		t.Errorf("destination fields: %s", got)
	}
	if keys(d["filters"].(map[string]any)) != "branches,environments,failuresOnly,projects" {
		t.Errorf("destination filters: %v", d["filters"])
	}
	return d
}

func checkEvent(t *testing.T, v any) map[string]any {
	t.Helper()
	e, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("event: %v", v)
	}
	if got := keys(e); got != "attempts,card,deliveredAt,deliveries,id,lastError,receivedAt,state,test" {
		t.Errorf("event fields: %s", got)
	}
	for _, d := range e["deliveries"].([]any) {
		if got := keys(d.(map[string]any)); got != "attempts,deliveredAt,destinationId,lastError,name,state,type" {
			t.Errorf("delivery fields: %s", got)
		}
	}
	card := e["card"].(map[string]any)
	for _, k := range []string{"v", "kind", "source", "event", "status", "alert", "title", "occurredAt", "changeKey"} {
		if _, ok := card[k]; !ok {
			t.Errorf("card has no %s: %v", k, card)
		}
	}
	return e
}

func TestTheManagementAPIsShapes(t *testing.T) {
	w := newWorld(t)
	r := w.api(w.admin)

	status, body := call(t, r, http.MethodGet, "/api/feed-catalogue", nil)
	if status != http.StatusOK || keys(body) != "groups" {
		t.Fatalf("catalogue: %d %v", status, body)
	}
	groups := body["groups"].([]any)
	g := groups[0].(map[string]any)
	ev := g["events"].([]any)[0].(map[string]any)
	if len(groups) != 6 || g["name"] != "Builds" || keys(g) != "events,name,sources" || keys(ev) != "default,name,title" {
		t.Errorf("catalogue: %v", groups)
	}

	status, body = call(t, r, http.MethodPost, "/api/feeds", map[string]any{
		"name": "Harbor", "destination": map[string]any{"type": "channel", "id": w.channel.String()},
		"project": "billing-api", "events": []string{"image.pushed", "scan.failed"},
		"verify": map[string]any{"mode": "header", "header": "X-Harbor-Auth"},
	})
	if status != http.StatusCreated || keys(body) != "feed,secret,url" {
		t.Fatalf("create: %d %v", status, body)
	}
	f := checkFeed(t, body["feed"])
	id := f["id"].(string)
	url := body["url"].(string)
	if !strings.HasPrefix(url, "https://teamup.example.com/api/hooks/tuf_") || !strings.HasPrefix(body["secret"].(string), "tuh_") {
		t.Errorf("url and secret: %v", body)
	}
	if d := f["destination"].(map[string]any); d["type"] != "channel" || d["id"] != w.channel.String() || d["name"] == "" {
		t.Errorf("destination: %v", d)
	}
	if v := f["verify"].(map[string]any); v["mode"] != "header" || v["header"] != "X-Harbor-Auth" {
		t.Errorf("verify: %v", v)
	}
	if f["lastEventAt"] != nil || f["project"] != "billing-api" || f["urlHint"] != url[:strings.Index(url, "tuf_")+4]+"\u2026"+url[len(url)-4:] {
		t.Errorf("feed: %v", f)
	}

	// No verification: no secret member at all.
	status, body = call(t, r, http.MethodPost, "/api/feeds", map[string]any{
		"name": "Tekton", "destination": map[string]any{"type": "channel", "id": w.channel.String()},
	})
	if status != http.StatusCreated || keys(body) != "feed,url" {
		t.Errorf("create without verification: %d %v", status, body)
	}

	status, body = call(t, r, http.MethodGet, "/api/feeds?channelId="+w.channel.String(), nil)
	if status != http.StatusOK || keys(body) != "feeds" || len(body["feeds"].([]any)) != 2 {
		t.Fatalf("list: %d %v", status, body)
	}
	checkFeed(t, body["feeds"].([]any)[0])
	if status, body = call(t, r, http.MethodGet, "/api/feeds", nil); status != http.StatusOK || len(body["feeds"].([]any)) != 2 {
		t.Errorf("list all: %d %v", status, body)
	}

	status, body = call(t, r, http.MethodGet, "/api/feeds/"+id, nil)
	if status != http.StatusOK || keys(body) != "feed" {
		t.Fatalf("get: %d %v", status, body)
	}
	checkFeed(t, body["feed"])

	status, body = call(t, r, http.MethodPatch, "/api/feeds/"+id, map[string]any{"name": "Registry", "events": []string{"*"}})
	if status != http.StatusOK || keys(body) != "feed" || body["feed"].(map[string]any)["name"] != "Registry" {
		t.Fatalf("patch: %d %v", status, body)
	}
	status, body = call(t, r, http.MethodPatch, "/api/feeds/"+id, map[string]any{"verify": map[string]any{"mode": "hmac"}})
	if status != http.StatusOK || keys(body) != "feed,secret" || !strings.HasPrefix(body["secret"].(string), "tus_") {
		t.Fatalf("patch verify: %d %v", status, body)
	}

	status, body = call(t, r, http.MethodPost, "/api/feeds/"+id+"/token", nil)
	if status != http.StatusOK || keys(body) != "feed,url" || body["url"] == url {
		t.Fatalf("token: %d %v", status, body)
	}
	checkFeed(t, body["feed"])

	status, body = call(t, r, http.MethodPost, "/api/feeds/"+id+"/test", nil)
	if status != http.StatusAccepted || keys(body) != "event" {
		t.Fatalf("test: %d %v", status, body)
	}
	e := checkEvent(t, body["event"])
	if e["state"] != "pending" || e["test"] != true || e["deliveredAt"] != nil || e["attempts"] != float64(0) {
		t.Errorf("test event: %v", e)
	}

	status, body = call(t, r, http.MethodGet, "/api/feeds/"+id+"/events?limit=10", nil)
	if status != http.StatusOK || keys(body) != "events" || len(body["events"].([]any)) != 1 {
		t.Fatalf("events: %d %v", status, body)
	}
	checkEvent(t, body["events"].([]any)[0])
	for _, bad := range []string{"0", "201", "x"} {
		if status, body = call(t, r, http.MethodGet, "/api/feeds/"+id+"/events?limit="+bad, nil); status != http.StatusBadRequest {
			t.Errorf("limit %s: %d %v", bad, status, body)
		}
	}

	if status, _ = call(t, r, http.MethodDelete, "/api/feeds/"+id, nil); status != http.StatusNoContent {
		t.Errorf("delete: %d", status)
	}
	if status, body = call(t, r, http.MethodGet, "/api/feeds/"+id, nil); status != http.StatusNotFound || body["error"] != "feed not found" {
		t.Errorf("after delete: %d %v", status, body)
	}
}

func TestTheAPIsRefusals(t *testing.T) {
	w := newWorld(t)
	f, _ := w.channelFeed(CreateInput{})
	member := w.api(w.member)
	for _, c := range []struct{ method, url string }{
		{http.MethodGet, "/api/feeds/" + f.ID.String()},
		{http.MethodPatch, "/api/feeds/" + f.ID.String()},
		{http.MethodDelete, "/api/feeds/" + f.ID.String()},
		{http.MethodPost, "/api/feeds/" + f.ID.String() + "/token"},
		{http.MethodPost, "/api/feeds/" + f.ID.String() + "/test"},
		{http.MethodGet, "/api/feeds/" + f.ID.String() + "/events"},
		{http.MethodGet, "/api/feeds/not-an-id"},
		{http.MethodGet, "/api/feeds/" + uuid.NewString()},
	} {
		if status, body := call(t, member, c.method, c.url, map[string]any{}); status != http.StatusNotFound {
			t.Errorf("%s %s: %d %v", c.method, c.url, status, body)
		}
	}
	if status, _ := call(t, member, http.MethodGet, "/api/feeds", nil); status != http.StatusForbidden {
		t.Errorf("every feed: %d", status)
	}
	if status, _ := call(t, member, http.MethodGet, "/api/feed-catalogue", nil); status != http.StatusOK {
		t.Errorf("the catalogue is for anybody: %d", status)
	}

	admin := w.api(w.admin)
	status, body := call(t, admin, http.MethodPost, "/api/feeds", map[string]any{
		"name": "", "destination": map[string]any{"type": "channel", "id": w.channel.String()}, "events": []string{"nope"},
	})
	fields, _ := body["fields"].(map[string]any)
	if status != http.StatusBadRequest || fields["name"] == nil || fields["events"] == nil {
		t.Errorf("validation: %d %v", status, body)
	}
}

func TestTheDestinationsAPI(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedChannel(t, w.pool, w.org, "oncall-"+uuid.NewString()[:6], w.org.OwnerID)
	admin := w.api(w.admin)
	status, body := call(t, admin, http.MethodPost, "/api/feeds", map[string]any{
		"name": "Deploys", "destinations": []map[string]any{
			{"type": "channel", "id": w.channel.String()},
			{"type": "channel", "id": other.String(), "filters": map[string]any{"failuresOnly": true}},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("create with a list: %d %v", status, body)
	}
	f := checkFeed(t, body["feed"])
	id := f["id"].(string)
	ds := f["destinations"].([]any)
	if len(ds) != 2 || f["canManage"] != true {
		t.Fatalf("two destinations: %v", ds)
	}
	second := ds[1].(map[string]any)
	if second["filters"].(map[string]any)["failuresOnly"] != true || second["targetId"] != other.String() {
		t.Errorf("the second with its filters: %v", second)
	}

	status, body = call(t, admin, http.MethodGet, "/api/feeds/"+id+"/destinations", nil)
	if status != http.StatusOK || keys(body) != "destinations" || len(body["destinations"].([]any)) != 2 {
		t.Fatalf("list: %d %v", status, body)
	}

	status, body = call(t, admin, http.MethodPost, "/api/feeds/"+id+"/destinations",
		map[string]any{"type": "person", "id": w.member.UserID.String()})
	if status != http.StatusCreated || keys(body) != "destination,feed" {
		t.Fatalf("add: %d %v", status, body)
	}
	added := checkDestination(t, body["destination"])
	if len(checkFeed(t, body["feed"])["destinations"].([]any)) != 3 {
		t.Errorf("three now: %v", body["feed"])
	}

	status, body = call(t, admin, http.MethodPatch, "/api/feeds/"+id+"/destinations/"+added["id"].(string),
		map[string]any{"filters": map[string]any{"environments": []string{"production"}}})
	if status != http.StatusOK || keys(body) != "destination,feed" {
		t.Fatalf("filters: %d %v", status, body)
	}
	if envs := checkDestination(t, body["destination"])["filters"].(map[string]any)["environments"].([]any); len(envs) != 1 {
		t.Errorf("environments: %v", envs)
	}

	if status, body = call(t, admin, http.MethodDelete, "/api/feeds/"+id+"/destinations/"+added["id"].(string), nil); status != http.StatusNoContent {
		t.Errorf("remove: %d %v", status, body)
	}
	if status, _ = call(t, admin, http.MethodDelete, "/api/feeds/"+id+"/destinations/not-an-id", nil); status != http.StatusNotFound {
		t.Errorf("not an id: %d", status)
	}

	status, body = call(t, admin, http.MethodGet, "/api/feed-destinations", nil)
	if status != http.StatusOK || keys(body) != "channels,people,teams" {
		t.Errorf("choices: %d %v", status, body)
	}

	// A member who manages nothing of it is told nothing.
	member := w.api(w.member)
	for _, c := range []struct{ method, url string }{
		{http.MethodGet, "/api/feeds/" + id + "/destinations"},
		{http.MethodPost, "/api/feeds/" + id + "/destinations"},
		{http.MethodPatch, "/api/feeds/" + id + "/destinations/" + uuid.NewString()},
		{http.MethodDelete, "/api/feeds/" + id + "/destinations/" + uuid.NewString()},
	} {
		if status, body := call(t, member, c.method, c.url, map[string]any{"type": "person", "id": w.member.UserID.String()}); status != http.StatusNotFound {
			t.Errorf("%s %s: %d %v", c.method, c.url, status, body)
		}
	}
}
