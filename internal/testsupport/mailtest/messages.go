package mailtest

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/teamup/teamup/internal/mailhost"
)

// Stage 2's helpers: mail of a chosen size and verdict from outside, mail
// handed in by a mail app over submission, a mail app reading a folder over
// IMAP, and a listener for the engine's events.

// Verdicts a test message can ask the test engine's spam filter for, through
// the header X-Teamup-Test (scripts/stalwart/test-engine.sh adds the rule):
// the filter's verdict then never depends on what the internet's DNS says of
// the sender.
const (
	Ham  = "ham"
	Spam = "spam"
)

// Msg is a message to hand to the engine.
type Msg struct {
	From    string // default bob@outside.test
	To      string
	Subject string
	// Verdict is Ham, Spam or "" for none.
	Verdict string
	// Size pads the body to about this many bytes.
	Size int
	// Attach makes it multipart/mixed, each file a base64 attachment after
	// the text, as mail carries files.
	Attach []Attachment
}

// Raw is the message as it is handed to the engine.
func (m Msg) Raw() []byte {
	_, b := m.bytes()
	return b
}

func (m Msg) bytes() (string, []byte) {
	from := m.From
	if from == "" {
		from = "bob@outside.test"
	}
	id := fmt.Sprintf("<%08x@outside.test>", rand.Uint32())
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: %s\r\nMIME-Version: 1.0\r\n",
		from, m.To, m.Subject, time.Now().UTC().Format(time.RFC1123Z), id)
	if m.Verdict != "" {
		fmt.Fprintf(&b, "X-Teamup-Test: %s\r\n", m.Verdict)
	}
	const boundary = "teamup-test-part"
	if len(m.Attach) > 0 {
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n--%s\r\n", boundary, boundary)
	}
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\nHello from outside.\r\n")
	line := strings.Repeat("x", 76) + "\r\n"
	for b.Len() < m.Size {
		b.WriteString(line)
	}
	for _, a := range m.Attach {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: application/octet-stream; name=%q\r\n", boundary, a.Name)
		fmt.Fprintf(&b, "Content-Disposition: attachment; filename=%q\r\nContent-Transfer-Encoding: base64\r\n\r\n", a.Name)
		enc := base64.StdEncoding.EncodeToString(a.Data)
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	}
	if len(m.Attach) > 0 {
		fmt.Fprintf(&b, "--%s--\r\n", boundary)
	}
	return from, []byte(b.String())
}

// Send hands m to the engine's port 25 as a server outside would, and
// answers the engine's refusal, if any, at any step.
func Send(t testing.TB, m Msg) error {
	t.Helper()
	e := Environment(t)
	if e.SMTP == "" {
		t.Skipf("set %s to deliver to the mail engine", EnvSMTP)
	}
	from, body := m.bytes()
	c, err := smtp.Dial(e.SMTP)
	if err != nil {
		t.Fatalf("reach the engine's port 25 at %s: %v", e.SMTP, err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("mx.outside.test"); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(m.To); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	_ = c.Quit()
	return nil
}

// DeliverMsg is Send that has to succeed.
func DeliverMsg(t testing.TB, m Msg) {
	t.Helper()
	if err := Send(t, m); err != nil {
		t.Fatalf("the engine refused a message to %s: %v", m.To, err)
	}
}

// Submit hands a message in over submission with TLS (465) as a mail app
// does, signed in as user, from from to to, and answers the engine's
// refusal, if any.
func Submit(t testing.TB, user, password, from, to, subject string) error {
	t.Helper()
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%08x@teamup.test>\r\n\r\nHello.\r\n",
		from, to, subject, time.Now().UTC().Format(time.RFC1123Z), rand.Uint32())
	return submit(t, user, password, from, to, []byte(body))
}

// SubmitMsg hands m in over submission with TLS (465) as a mail app does,
// signed in as user, from m.From to m.To, and answers the engine's refusal,
// if any.
func SubmitMsg(t testing.TB, user, password string, m Msg) error {
	t.Helper()
	from, body := m.bytes()
	return submit(t, user, password, from, m.To, body)
}

func submit(t testing.TB, user, password, from, to string, body []byte) error {
	t.Helper()
	e := Environment(t)
	if e.Submission == "" {
		t.Skipf("set %s to hand mail to the engine's submission", EnvSubmission)
	}
	host, _, _ := net.SplitHostPort(e.Submission)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", e.Submission, TLS())
	if err != nil {
		t.Fatalf("reach the engine's submission at %s: %v", e.Submission, err)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		t.Fatalf("the engine's submission greeting: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("teamup.test"); err != nil {
		return err
	}
	if err := c.Auth(plainAuth{user: user, password: password}); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	_ = c.Quit()
	return nil
}

// IMAP signs in to the engine's IMAP over TLS with go-imap, as a mail app
// does, and answers the subjects of the messages in folder (such as "INBOX"
// or "Junk Mail"), or the server's refusal of the sign-in.
func IMAP(t testing.TB, user, password, folder string) ([]string, error) {
	t.Helper()
	e := Environment(t)
	if e.IMAP == "" {
		t.Skipf("set %s to sign in to the mail engine over IMAP", EnvIMAP)
	}
	c, err := imapclient.DialTLS(e.IMAP, &imapclient.Options{TLSConfig: TLS(), Dialer: &net.Dialer{Timeout: 10 * time.Second}})
	if err != nil {
		t.Fatalf("reach the engine's IMAP at %s: %v", e.IMAP, err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Login(user, password).Wait(); err != nil {
		return nil, err
	}
	defer func() { _ = c.Logout().Wait() }()
	sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		t.Fatalf("select %s over IMAP: %v", folder, err)
	}
	if sel.NumMessages == 0 {
		return []string{}, nil
	}
	var set imap.SeqSet
	set.AddRange(1, sel.NumMessages)
	msgs, err := c.Fetch(set, &imap.FetchOptions{Envelope: true}).Collect()
	if err != nil {
		t.Fatalf("fetch %s over IMAP: %v", folder, err)
	}
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if m.Envelope != nil {
			out = append(out, m.Envelope.Subject)
		}
	}
	return out, nil
}

// Hook receives the engine's events on the hook port while a test runs. Only
// one test may listen at a time, so it is used inside WithServerSettings,
// whose lock it shares: the port is the same for every test package, and
// listening before the lock is taken lets one package's listener stand where
// another package's webhook posts.
type Hook struct {
	URL     string
	mu      sync.Mutex
	all     []mailhost.Event
	posts   int // every post that reached the listener
	refused int // of them, the ones answered with anything but 200
}

// ListenForEvents listens on the hook port for the engine's events signed
// with secret, hands each batch to handle (nil allowed), and keeps them.
func ListenForEvents(t testing.TB, secret string, handle func(context.Context, []mailhost.Event)) *Hook {
	t.Helper()
	e := Environment(t)
	if e.HookPort == 0 {
		t.Skipf("set %s to receive the engine's events", EnvHookPort)
	}
	h := &Hook{URL: fmt.Sprintf("http://%s:%d/events", e.HookHost, e.HookPort)}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", e.HookPort))
	if err != nil {
		t.Fatalf("listen for the engine's events on %d: %v", e.HookPort, err)
	}
	inner := mailhost.EventHandler(secret, func(ctx context.Context, events []mailhost.Event) {
		h.mu.Lock()
		h.all = append(h.all, events...)
		h.mu.Unlock()
		if handle != nil {
			handle(ctx, events)
		}
	})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		inner.ServeHTTP(rec, r)
		h.mu.Lock()
		h.posts++
		if rec.code != http.StatusOK {
			h.refused++
		}
		h.mu.Unlock()
	}), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return h
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

// Events is every event received so far.
func (h *Hook) Events() []mailhost.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]mailhost.Event(nil), h.all...)
}

// Await answers the first event that match accepts, waiting up to within.
// The engine posts an event once, when it happens, and only to the webhooks
// it has loaded by then; nudge (when not nil) is called every ten seconds
// while nothing matches, so the test hands the engine another message
// instead of waiting for one it may have taken before the webhook was live.
// When nothing arrives it says how many posts reached the listener and how
// many it refused, which tells an engine that never posted from one whose
// posts were turned away.
func (h *Hook) Await(t testing.TB, within time.Duration, match func(mailhost.Event) bool, nudge func()) mailhost.Event {
	t.Helper()
	const nudgeEvery = 10 * time.Second
	start := time.Now()
	nudged := start
	for time.Since(start) < within {
		for _, e := range h.Events() {
			if match(e) {
				return e
			}
		}
		if nudge != nil && time.Since(nudged) >= nudgeEvery {
			nudged = time.Now()
			nudge()
		}
		time.Sleep(300 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t.Fatalf("no matching event within %s; the engine posted %d times to the listener (%d refused), %d events: %+v", within, h.posts, h.refused, len(h.all), h.all)
	return mailhost.Event{}
}

// Eventually waits up to within for fn to answer true, failing the test
// otherwise with what.
func Eventually(t testing.TB, within time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !fn() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", within, what)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// IMAPSeen signs in to the engine's IMAP as a mail app does and says
// whether the message in folder whose subject contains subject carries the
// \Seen flag; with mark it first sets the flag, as a mail app reading the
// message does.
func IMAPSeen(t testing.TB, user, password, folder, subject string, mark bool) bool {
	t.Helper()
	e := Environment(t)
	if e.IMAP == "" {
		t.Skipf("set %s to sign in to the mail engine over IMAP", EnvIMAP)
	}
	c, err := imapclient.DialTLS(e.IMAP, &imapclient.Options{TLSConfig: TLS(), Dialer: &net.Dialer{Timeout: 10 * time.Second}})
	if err != nil {
		t.Fatalf("reach the engine's IMAP at %s: %v", e.IMAP, err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Login(user, password).Wait(); err != nil {
		t.Fatalf("sign in over IMAP as %s: %v", user, err)
	}
	defer func() { _ = c.Logout().Wait() }()
	sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: !mark}).Wait()
	if err != nil {
		t.Fatalf("select %s over IMAP: %v", folder, err)
	}
	if sel.NumMessages == 0 {
		t.Fatalf("%s is empty over IMAP", folder)
	}
	var all imap.SeqSet
	all.AddRange(1, sel.NumMessages)
	msgs, err := c.Fetch(all, &imap.FetchOptions{Envelope: true, Flags: true}).Collect()
	if err != nil {
		t.Fatalf("fetch %s over IMAP: %v", folder, err)
	}
	for _, m := range msgs {
		if m.Envelope == nil || !strings.Contains(m.Envelope.Subject, subject) {
			continue
		}
		if mark {
			var one imap.SeqSet
			one.AddNum(m.SeqNum)
			if err := c.Store(one, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil {
				t.Fatalf("mark %q seen over IMAP: %v", subject, err)
			}
			return true
		}
		for _, f := range m.Flags {
			if f == imap.FlagSeen {
				return true
			}
		}
		return false
	}
	t.Fatalf("no message with %q in its subject in %s over IMAP", subject, folder)
	return false
}
