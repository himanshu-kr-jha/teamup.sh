// Package imaptest is an IMAP server for the stage 10 import tests: an
// in-memory store on go-imap's own server, over TLS with a certificate of its
// own that only the test's dialer trusts, which tests fill with folders,
// messages, flags, INTERNALDATEs and UIDVALIDITY.
package imaptest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// User is the one account every fake serves.
const User = "old@old.test"

// Password is the password the fake takes until a test changes it.
const Password = "old-password"

// Server is a running fake.
type Server struct {
	// Host and Port are where it listens, 127.0.0.1 and a free port.
	Host string
	Port int
	// RootCAs trusts the fake's certificate, for the importer's test hook.
	RootCAs *x509.CertPool

	mu       sync.Mutex
	user     *imapmemserver.User
	password string
	folders  map[string]*folder
	logins   int
	hanging  atomic.Bool
	release  chan struct{}
}

// HangFetch makes every later FETCH wait until the test ends, as an old
// server that stops answering in the middle of a copy.
func (s *Server) HangFetch() { s.hanging.Store(true) }

type folder struct {
	attrs    []imap.MailboxAttr
	messages []stored
}

type stored struct {
	raw   []byte
	at    time.Time
	flags []imap.Flag
}

// Options shape a fake.
type Options struct {
	// CertHosts are the names and addresses its certificate is for; empty is
	// 127.0.0.1 alone.
	CertHosts []string
	// Plain serves IMAP without TLS at all (and without STARTTLS).
	Plain bool
}

// Start runs a fake over implicit TLS until the test ends.
func Start(t testing.TB) *Server { return StartWith(t, Options{}) }

// StartWith runs a fake shaped by o until the test ends.
func StartWith(t testing.TB, o Options) *Server {
	t.Helper()
	s := &Server{Host: "127.0.0.1", password: Password, folders: map[string]*folder{}, release: make(chan struct{})}
	s.user = imapmemserver.NewUser(User, "unused")
	if err := s.user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	s.folders["INBOX"] = &folder{}
	hosts := o.CertHosts
	if len(hosts) == 0 {
		hosts = []string{"127.0.0.1"}
	}
	cert, pool := certificate(t, hosts)
	s.RootCAs = pool
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return &session{UserSession: imapmemserver.NewUserSession(s.user), s: s}, nil, nil
		},
		Caps: imap.CapSet{
			imap.CapIMAP4rev1: {}, imap.CapSpecialUse: {}, imap.CapListExtended: {},
			imap.CapUIDPlus: {}, imap.CapStatusSize: {},
		},
		InsecureAuth: true,
	})
	var ln net.Listener
	var err error
	if o.Plain {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	} else {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	if err != nil {
		t.Fatal(err)
	}
	s.Port = ln.Addr().(*net.TCPAddr).Port
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { close(s.release); _ = srv.Close() })
	return s
}

// Addr is host:port.
func (s *Server) Addr() string { return net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) }

// SetPassword changes the password the fake takes; any other is refused.
func (s *Server) SetPassword(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.password = p
}

// Logins is how many sign-ins the fake took.
func (s *Server) Logins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

// Folder makes a folder (its parents too, as \Noselect-free folders) with the
// RFC 6154 attributes given.
func (s *Server) Folder(t testing.TB, name string, attrs ...imap.MailboxAttr) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.folders[name]; ok {
		return
	}
	if err := s.user.Create(name, &imap.CreateOptions{SpecialUse: attrs}); err != nil {
		t.Fatal(err)
	}
	s.folders[name] = &folder{attrs: attrs}
}

// Add appends raw to folder with its INTERNALDATE and flags.
func (s *Server) Add(t testing.TB, name string, raw []byte, at time.Time, flags ...imap.Flag) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.folders[name]
	if !ok {
		t.Fatalf("imaptest: no folder %q", name)
	}
	if _, err := s.user.Append(name, literal{bytes.NewReader(raw), int64(len(raw))}, &imap.AppendOptions{Flags: flags, Time: at}); err != nil {
		t.Fatal(err)
	}
	f.messages = append(f.messages, stored{raw: raw, at: at, flags: flags})
}

// RenewValidity makes the folder again with the same messages, so its
// UIDVALIDITY changes, as a server rebuilding its index does.
func (s *Server) RenewValidity(t testing.TB, name string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.folders[name]
	if !ok {
		t.Fatalf("imaptest: no folder %q", name)
	}
	if err := s.user.Delete(name); err != nil {
		t.Fatal(err)
	}
	if err := s.user.Create(name, &imap.CreateOptions{SpecialUse: f.attrs}); err != nil {
		t.Fatal(err)
	}
	for _, m := range f.messages {
		if _, err := s.user.Append(name, literal{bytes.NewReader(m.raw), int64(len(m.raw))}, &imap.AppendOptions{Flags: m.flags, Time: m.at}); err != nil {
			t.Fatal(err)
		}
	}
}

type literal struct {
	*bytes.Reader
	size int64
}

func (l literal) Size() int64 { return l.size }

// session is the memory server's session with the fake's password.
type session struct {
	*imapmemserver.UserSession
	s *Server
}

// Fetch holds the answer back, for as long as the test runs, once HangFetch
// was called: an old server that stops answering mid-copy.
func (x *session) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	if x.s.hanging.Load() {
		<-x.s.release
	}
	return x.UserSession.Fetch(w, numSet, options)
}

func (x *session) Login(username, password string) error {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	if username != User || password != x.s.password {
		return imapserver.ErrAuthFailed
	}
	x.s.logins++
	return nil
}

// certificate is a self-signed certificate for hosts, and a pool trusting it.
func certificate(t testing.TB, hosts []string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: hosts[0]},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}, pool
}
