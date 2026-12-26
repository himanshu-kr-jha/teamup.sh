package feeds

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/ratelimit"
)

// hookServer is the hook as the binary registers it.
func hookServer(s *Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterHook(r.Group("/api"), s)
	return r
}

type hookAnswer struct {
	status int
	header http.Header
	body   map[string]any
}

func postHook(t *testing.T, r http.Handler, url string, header http.Header, body []byte) hookAnswer {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return hookAnswer{rec.Code, rec.Header(), out}
}

// path is a URL's path, for posting to the test router.
func path(url string) string { return url[strings.Index(url, "/api/"):] }

func TestAGoodEventIsQueuedAndARepeatIsOneRow(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	r := hookServer(w.svc)
	h, body := loadFixture(t, "tekton-pipelinerun-failed.json")

	first := postHook(t, r, path(secrets.URL), h, body)
	if first.status != http.StatusAccepted || first.body["state"] != "pending" || first.body["duplicate"] != false {
		t.Fatalf("first: %d %v", first.status, first.body)
	}
	again := postHook(t, r, path(secrets.URL), h, body)
	if again.status != http.StatusOK || again.body["duplicate"] != true || again.body["id"] != first.body["id"] ||
		again.body["state"] != "pending" {
		t.Fatalf("again: %d %v", again.status, again.body)
	}
	var n int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_events`).Scan(&n)
	if n != 1 {
		t.Errorf("one row, got %d", n)
	}
	var last *string
	_ = w.pool.QueryRow(w.ctx, `SELECT last_event_at::text FROM feeds`).Scan(&last)
	if last == nil {
		t.Error("the feed's last event is recorded")
	}
}

func TestAnEventTheFeedDoesNotChooseIsSkipped(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{Events: []string{"deploy.done"}})
	h, body := loadFixture(t, "tekton-pipelinerun-successful.json")
	a := postHook(t, hookServer(w.svc), path(secrets.URL), h, body)
	if a.status != http.StatusAccepted || a.body["state"] != "skipped" {
		t.Fatalf("%d %v", a.status, a.body)
	}
	id := uuid.MustParse(a.body["id"].(string))
	if got := w.eventRow(id); got.state != StateSkipped {
		t.Errorf("stored as %q", got.state)
	}
	if err := w.svc.deliverDue(w.ctx); err != nil {
		t.Fatal(err)
	}
	if w.botMessages(w.channel) != 0 {
		t.Error("a skipped event is never delivered")
	}
}

func TestTokensThatAreNotAFeedsAre404(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{})
	r := hookServer(w.svc)
	body := []byte(`{"event":"deploy.done"}`)

	for name, url := range map[string]string{
		"unknown":   "/api/hooks/" + NewToken(),
		"malformed": "/api/hooks/not-a-token",
		"too short": "/api/hooks/tuf_abc",
	} {
		a := postHook(t, r, url, nil, body)
		if a.status != http.StatusNotFound || a.body["error"] != "no feed has this address" {
			t.Errorf("%s: %d %v", name, a.status, a.body)
		}
	}

	_, replaced, err := w.svc.ReplaceToken(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a := postHook(t, r, path(secrets.URL), nil, body); a.status != http.StatusNotFound {
		t.Errorf("the replaced token: %d", a.status)
	}
	if a := postHook(t, r, path(replaced.URL), nil, body); a.status != http.StatusAccepted {
		t.Errorf("the new token: %d %v", a.status, a.body)
	}
}

func TestTheRequiredHeaderAndSignature(t *testing.T) {
	w := newWorld(t)
	r := hookServer(w.svc)
	body := []byte(`{"event":"deploy.done","project":"billing-api"}`)

	header := "X-Harbor-Auth"
	_, hs := w.channelFeed(CreateInput{Name: "Harbor", Verify: &VerifyInput{Mode: VerifyHeader, Header: &header}})
	if !strings.HasPrefix(hs.Secret, "tuh_") {
		t.Fatalf("header value: %q", hs.Secret)
	}
	for name, h := range map[string]http.Header{
		"missing": {},
		"wrong":   {"X-Harbor-Auth": {hs.Secret + "x"}},
	} {
		if a := postHook(t, r, path(hs.URL), h, body); a.status != http.StatusUnauthorized ||
			a.body["error"] != "this feed needs its header or signature" {
			t.Errorf("header %s: %d %v", name, a.status, a.body)
		}
	}
	if a := postHook(t, r, path(hs.URL), http.Header{"X-Harbor-Auth": {hs.Secret}}, body); a.status != http.StatusAccepted {
		t.Errorf("the right header: %d %v", a.status, a.body)
	}

	_, ss := w.channelFeed(CreateInput{Name: "Deploys", Verify: &VerifyInput{Mode: VerifyHMAC}})
	if !strings.HasPrefix(ss.Secret, "tus_") {
		t.Fatalf("signing key: %q", ss.Secret)
	}
	mac := hmac.New(sha256.New, []byte(ss.Secret))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	for name, h := range map[string]http.Header{
		"missing": {},
		"wrong":   {"X-Teamup-Signature": {"sha256=" + strings.Repeat("ab", 32)}},
	} {
		if a := postHook(t, r, path(ss.URL), h, body); a.status != http.StatusUnauthorized {
			t.Errorf("signature %s: %d %v", name, a.status, a.body)
		}
	}
	for _, name := range []string{"X-Teamup-Signature", "X-Hub-Signature-256"} {
		h := http.Header{}
		h.Set(name, sig)
		// A new delivery id each time, so neither is a duplicate.
		h.Set("Idempotency-Key", name)
		if a := postHook(t, r, path(ss.URL), h, body); a.status != http.StatusAccepted {
			t.Errorf("signed under %s: %d %v", name, a.status, a.body)
		}
	}
}

func TestABodyOver2MiBIs413(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	big := []byte(`{"event":"deploy.done","text":"` + strings.Repeat("x", MaxHookBody) + `"}`)
	a := postHook(t, hookServer(w.svc), path(secrets.URL), nil, big)
	if a.status != http.StatusRequestEntityTooLarge || a.body["error"] != "an event can be at most 2 MB" {
		t.Errorf("%d %v", a.status, a.body)
	}

	// A body that says nothing of its length is read only as far as the limit.
	req := httptest.NewRequest(http.MethodPost, path(secrets.URL), struct{ *bytes.Reader }{bytes.NewReader(big)})
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	hookServer(w.svc).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("no Content-Length: %d", rec.Code)
	}
}

// countingLimiter counts as the real one does within one window, and
// records what it was asked.
type countingLimiter struct {
	counts map[string]int
	asked  map[string]ratelimit.Limit
}

func (l *countingLimiter) Allow(_ context.Context, name, who string, limit ratelimit.Limit) (bool, time.Duration) {
	l.counts[name+":"+who]++
	l.asked[name] = limit
	if l.counts[name+":"+who] > limit.N {
		return false, 1500 * time.Millisecond
	}
	return true, 0
}

func TestTheFeedsOwnLimitIs429WithRetryAfter(t *testing.T) {
	w := newWorld(t)
	l := &countingLimiter{counts: map[string]int{}, asked: map[string]ratelimit.Limit{}}
	w.svc.SetLimiter(l)
	f, secrets := w.channelFeed(CreateInput{})
	r := hookServer(w.svc)
	var last hookAnswer
	for i := 0; i <= 300; i++ {
		last = postHook(t, r, path(secrets.URL), http.Header{"Idempotency-Key": {strconv.Itoa(i)}}, []byte(`{"event":"deploy.done"}`))
		if i < 300 && last.status != http.StatusAccepted {
			t.Fatalf("event %d refused: %d %v", i, last.status, last.body)
		}
	}
	if last.status != http.StatusTooManyRequests || last.header.Get("Retry-After") != "2" {
		t.Fatalf("the 301st: %d, Retry-After %q", last.status, last.header.Get("Retry-After"))
	}
	if l.asked["feed-minute"] != (ratelimit.Limit{N: 300, Per: time.Minute}) ||
		l.asked["feed-hour"] != (ratelimit.Limit{N: 6000, Per: time.Hour}) {
		t.Errorf("limits: %+v", l.asked)
	}
	if _, ok := l.counts["feed-minute:"+f.ID.String()]; !ok {
		t.Errorf("counted per feed: %v", l.counts)
	}

	// Another feed has its own count.
	_, other := w.channelFeed(CreateInput{Name: "Harbor"})
	if a := postHook(t, r, path(other.URL), nil, []byte(`{"event":"deploy.done"}`)); a.status != http.StatusAccepted {
		t.Errorf("another feed: %d", a.status)
	}
}

// A feed that asks for a signature stays safe when its URL leaks: somebody
// with only the URL cannot use up the feed's own limit, so the real, signed
// sender is never turned away because of them.
func TestUnverifiedRequestsDoNotUseUpTheFeedsLimit(t *testing.T) {
	w := newWorld(t)
	l := &countingLimiter{counts: map[string]int{}, asked: map[string]ratelimit.Limit{}}
	w.svc.SetLimiter(l)
	f, ss := w.channelFeed(CreateInput{Name: "Deploys", Verify: &VerifyInput{Mode: VerifyHMAC}})
	r := hookServer(w.svc)
	body := []byte(`{"event":"deploy.done"}`)
	for i := 0; i <= 300; i++ {
		h := http.Header{"X-Teamup-Signature": {"sha256=" + strings.Repeat("ab", 32)}}
		if a := postHook(t, r, path(ss.URL), h, body); a.status != http.StatusUnauthorized {
			t.Fatalf("forged %d: %d %v", i, a.status, a.body)
		}
	}
	if n := l.counts["feed-minute:"+f.ID.String()]; n != 0 {
		t.Errorf("forged requests counted against the feed: %d", n)
	}
	mac := hmac.New(sha256.New, []byte(ss.Secret))
	mac.Write(body)
	h := http.Header{"X-Teamup-Signature": {"sha256=" + hex.EncodeToString(mac.Sum(nil))}}
	if a := postHook(t, r, path(ss.URL), h, body); a.status != http.StatusAccepted {
		t.Errorf("the signed sender after a flood of forgeries: %d %v", a.status, a.body)
	}
}

func TestTheRealLimiterRefusesAFeedThatSendsTooMuch(t *testing.T) {
	w := newWorld(t)
	w.svc.SetLimiter(limiter())
	_, secrets := w.channelFeed(CreateInput{})
	r := hookServer(w.svc)
	// The window slides, so crossing a minute's edge lets a few more through.
	for i := 0; i < 400; i++ {
		a := postHook(t, r, path(secrets.URL), http.Header{"Idempotency-Key": {strconv.Itoa(i)}}, []byte(`{"event":"deploy.done"}`))
		if a.status == http.StatusTooManyRequests {
			if i < 300 {
				t.Fatalf("refused at %d", i)
			}
			return
		}
	}
	t.Fatal("never refused")
}

func TestUnreadableEventsAndBatchesAreRefused(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	r := hookServer(w.svc)
	if a := postHook(t, r, path(secrets.URL), nil, []byte(`{"project":"x"}`)); a.status != http.StatusBadRequest ||
		a.body["error"] != "say which event this is: a CloudEvents type, or an event field" {
		t.Errorf("no event: %d %v", a.status, a.body)
	}
	batch := http.Header{"Content-Type": {"application/cloudevents-batch+json"}}
	if a := postHook(t, r, path(secrets.URL), batch, []byte(`[]`)); a.status != http.StatusUnsupportedMediaType ||
		a.body["error"] != "send one event per request" {
		t.Errorf("batch: %d %v", a.status, a.body)
	}
}

func TestOnlyPostIsAHook(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	req := httptest.NewRequest(http.MethodGet, path(secrets.URL), nil)
	rec := httptest.NewRecorder()
	hookServer(w.svc).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET: %d", rec.Code)
	}
}
