package notifications

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/testsupport"
)

// Web push delivery against what the push services really answer. In the week
// to 31 December 2026 production logged 186 "push refused" warnings that said
// only the status: every Apple subscription was refused because of the JWT we
// signed, and a handful of FCM and Mozilla ones because they were made with an
// earlier key and never could work.

type safeLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *safeLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *safeLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func keyed(t *testing.T, svc *Service) {
	t.Helper()
	public, private, err := auth.GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("generate VAPID keys: %v", err)
	}
	svc.SetVAPIDKeys(public, private)
}

// jwtSubject reads the "sub" claim out of a VAPID Authorization header,
// "vapid t=<jwt>, k=<key>".
func jwtSubject(t *testing.T, header string) string {
	t.Helper()
	_, rest, ok := strings.Cut(header, "t=")
	if !ok {
		t.Fatalf("no token in %q", header)
	}
	token, _, _ := strings.Cut(rest, ",")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", token)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatalf("parse claims: %v", err)
	}
	return claims.Sub
}

// webpush-go writes "mailto:" in front of any subject that is not https, so a
// subject configured as mailto:... went out as mailto:mailto:..., which is no
// contact at all. The JWT must carry the subject exactly as configured.
func TestAPushIsSignedWithTheSubjectAsConfigured(t *testing.T) {
	for _, subject := range []string{"mailto:ops@cognecto.com", "https://teamup.cognecto.com"} {
		t.Run(subject, func(t *testing.T) {
			pool := testsupport.DB(t)
			org := testsupport.SeedOrg(t, pool)
			svc := NewService(pool, nil, Config{VAPIDSubject: subject, PushServiceHosts: []string{"127.0.0.1"}})
			keyed(t, svc)

			got := make(chan string, 1)
			push := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got <- r.Header.Get("Authorization")
				w.WriteHeader(http.StatusCreated)
			}))
			defer push.Close()

			ctx := context.Background()
			if err := svc.SaveSubscription(ctx, org.OwnerID.String(), org.ID.String(), realSubscription(t, push.URL+"/send")); err != nil {
				t.Fatal(err)
			}
			if err := svc.SendToUser(ctx, org.ID.String(), org.OwnerID.String(), PushPayload{Title: "t"}); err != nil {
				t.Fatal(err)
			}
			if sub := jwtSubject(t, <-got); sub != subject {
				t.Errorf("the JWT says sub=%q, want %q", sub, subject)
			}
		})
	}
}

// A refusal says why: Apple answers JSON {"reason": ...}, FCM plain text. The
// endpoint's token is the device's address and is not written to the log.
func TestARefusedPushLogsWhyWithoutTheToken(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"apple", http.StatusForbidden, `{"reason":"BadJwtToken"}`, "BadJwtToken"},
		{"fcm", http.StatusForbidden, "the key in the authorization header does not correspond to the sender ID used to subscribe this user", "does not correspond"},
		{"payload too big", http.StatusRequestEntityTooLarge, `{"reason":"PayloadTooLarge"}`, "PayloadTooLarge"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := testsupport.DB(t)
			org := testsupport.SeedOrg(t, pool)
			svc := NewService(pool, nil, Config{PushServiceHosts: []string{"127.0.0.1"}})
			logs := &safeLogs{}
			svc.SetLogger(zerolog.New(logs))
			keyed(t, svc)

			push := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer push.Close()

			const token = "dQw4w9WgXcQsecretDeviceTokenThatIsTheDevicesAddressXYZ0123456789"
			ctx := context.Background()
			if err := svc.SaveSubscription(ctx, org.OwnerID.String(), org.ID.String(), realSubscription(t, push.URL+"/"+token)); err != nil {
				t.Fatal(err)
			}
			if err := svc.SendToUser(ctx, org.ID.String(), org.OwnerID.String(), PushPayload{Title: "t"}); err != nil {
				t.Fatal(err)
			}

			out := logs.String()
			if !strings.Contains(out, "push refused by the push service") {
				t.Fatalf("no refusal logged:\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("the log should carry the push service's reason %q:\n%s", tc.want, out)
			}
			if !strings.Contains(out, "127.0.0.1") {
				t.Errorf("the log should name the push host:\n%s", out)
			}
			if strings.Contains(out, token) {
				t.Errorf("the whole endpoint token was logged:\n%s", out)
			}
		})
	}
}

// A push service that answers with a page of text is cut short in the log.
func TestARefusalReasonIsCutShort(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	svc := NewService(pool, nil, Config{PushServiceHosts: []string{"127.0.0.1"}})
	logs := &safeLogs{}
	svc.SetLogger(zerolog.New(logs))
	keyed(t, svc)

	push := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(strings.Repeat("x", 10_000)))
	}))
	defer push.Close()

	ctx := context.Background()
	if err := svc.SaveSubscription(ctx, org.OwnerID.String(), org.ID.String(), realSubscription(t, push.URL+"/send")); err != nil {
		t.Fatal(err)
	}
	if err := svc.SendToUser(ctx, org.ID.String(), org.OwnerID.String(), PushPayload{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), "x"); n > 600 || n < 100 {
		t.Errorf("the reason should be the first ~512 bytes of the body, got %d of them", n)
	}
}

// scriptedPush answers /good with 201 and /stale with whatever is next in its
// script, repeating the last answer once the script runs out.
type scriptedPush struct {
	mu     sync.Mutex
	script []int
	body   string
	server *httptest.Server
}

func newScriptedPush(t *testing.T, body string, script ...int) *scriptedPush {
	t.Helper()
	p := &scriptedPush{script: script, body: body}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/good") {
			w.WriteHeader(http.StatusCreated)
			return
		}
		p.mu.Lock()
		status := p.script[0]
		if len(p.script) > 1 {
			p.script = p.script[1:]
		}
		p.mu.Unlock()
		w.WriteHeader(status)
		if status >= 300 {
			_, _ = w.Write([]byte(p.body))
		}
	}))
	t.Cleanup(p.server.Close)
	return p
}

// stalenessFixture subscribes the owner twice on one push service, a device
// that works and one that may not, and sends n pushes one after the other.
func stalenessFixture(t *testing.T, p *scriptedPush, withGood bool, sends int) (stale bool, good bool) {
	t.Helper()
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	svc := NewService(pool, nil, Config{PushServiceHosts: []string{"127.0.0.1"}})
	svc.SetLogger(zerolog.Nop())
	keyed(t, svc)
	ctx := context.Background()
	uid, oid := org.OwnerID.String(), org.ID.String()
	if withGood {
		if err := svc.SaveSubscription(ctx, uid, oid, realSubscription(t, p.server.URL+"/good")); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.SaveSubscription(ctx, uid, oid, realSubscription(t, p.server.URL+"/stale")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < sends; i++ {
		if err := svc.SendToUser(ctx, oid, uid, PushPayload{Title: "t"}); err != nil {
			t.Fatal(err)
		}
	}
	subs, err := svc.getSubscriptions(ctx, oid, uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range subs {
		switch {
		case strings.HasSuffix(s.Endpoint, "/stale"):
			stale = true
		case strings.HasSuffix(s.Endpoint, "/good"):
			good = true
		}
	}
	return stale, good
}

const keyMismatch = "the key in the authorization header does not correspond to the sender ID used to subscribe this user"

// A subscription made with an earlier key is refused with 403 every time, and
// will be for ever. Once the same push service has taken a push signed with
// today's key, three refusals in a row are proof enough, and it goes.
func TestASubscriptionMadeWithAnotherKeyIsDroppedAfterRepeatedRefusals(t *testing.T) {
	stale, good := stalenessFixture(t, newScriptedPush(t, keyMismatch, http.StatusForbidden), true, 3)
	if stale {
		t.Error("a subscription refused three times in a row, beside one that works, is still kept")
	}
	if !good {
		t.Error("the working subscription was removed")
	}
}

func TestTwoRefusalsAreNotEnough(t *testing.T) {
	stale, _ := stalenessFixture(t, newScriptedPush(t, keyMismatch, http.StatusForbidden), true, 2)
	if !stale {
		t.Error("a subscription was dropped after only two refusals")
	}
}

// If nothing on that push service takes our pushes, the fault is likely ours
// (a key or subject it refuses), and every subscription would go at once.
// None is removed then.
func TestRefusalsAreNotTakenAsStaleWhenThatPushServiceAcceptsNothing(t *testing.T) {
	stale, _ := stalenessFixture(t, newScriptedPush(t, keyMismatch, http.StatusForbidden), false, 6)
	if !stale {
		t.Error("a subscription was dropped though no push to that service had been accepted")
	}
}

// Apple's BadJwtToken is about the JWT we signed, not the device: never a
// reason to forget the subscription.
func TestApplesBadJwtTokenNeverDropsASubscription(t *testing.T) {
	stale, _ := stalenessFixture(t, newScriptedPush(t, `{"reason":"BadJwtToken"}`, http.StatusForbidden), true, 6)
	if !stale {
		t.Error("a subscription was dropped on Apple's BadJwtToken")
	}
}

// Only refusals in a row count. A push that gets through starts the count
// again, and a server error is neither.
func TestOnlyRefusalsInARowCount(t *testing.T) {
	t.Run("a success between", func(t *testing.T) {
		p := newScriptedPush(t, keyMismatch, 403, 403, 201, 403, 403, 201)
		if stale, _ := stalenessFixture(t, p, true, 6); !stale {
			t.Error("dropped though a push got through between the refusals")
		}
	})
	t.Run("server errors between", func(t *testing.T) {
		p := newScriptedPush(t, keyMismatch, 403, 500, 503, 403, 429, 201)
		if stale, _ := stalenessFixture(t, p, true, 6); !stale {
			t.Error("dropped on two refusals and some server errors")
		}
	})
}
