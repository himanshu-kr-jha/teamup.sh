// Package dnstest is a small DNS server that tests fill with records, so the
// mail domain checks ask a world whose answers the test decides
// (.scratch/mail/spec.md, "How the tests run Stalwart"). cmd/fakedns serves
// it to the browser tests. Nothing in production uses it.
package dnstest

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/miekg/dns"
)

// Server answers over UDP and TCP on one loopback port.
type Server struct {
	mu      sync.Mutex
	records map[string][]dns.RR
	dropped map[string]bool
	udp     *dns.Server
	tcp     *dns.Server
	addr    string
}

// Start runs a server for the test, stopped when it ends.
func Start(t testing.TB) *Server {
	t.Helper()
	s, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start the test DNS server: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// Listen runs a server on addr (host:port; port 0 picks one).
func Listen(addr string) (*Server, error) {
	s := &Server{records: map[string][]dns.RR{}, dropped: map[string]bool{}}
	pc, ln, err := listenBoth(addr)
	if err != nil {
		return nil, err
	}
	s.addr = pc.LocalAddr().String()
	s.udp = &dns.Server{PacketConn: pc, Handler: s}
	s.tcp = &dns.Server{Listener: ln, Handler: s}
	go func() { _ = s.udp.ActivateAndServe() }()
	go func() { _ = s.tcp.ActivateAndServe() }()
	return s, nil
}

// listenBoth listens for UDP and for TCP on one port, for answers too large
// for UDP. With port 0 the system picks the UDP port, and that port can
// already be someone else's for TCP (another test's connection on the same
// machine): then another port is tried.
func listenBoth(addr string) (net.PacketConn, net.Listener, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, nil, err
	}
	for attempt := 0; ; attempt++ {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return nil, nil, err
		}
		ln, err := net.Listen("tcp", pc.LocalAddr().String())
		if err == nil {
			return pc, ln, nil
		}
		_ = pc.Close()
		if port != "0" || attempt == 20 {
			return nil, nil, err
		}
	}
}

// Addr is the server's host:port.
func (s *Server) Addr() string { return s.addr }

// Close stops it.
func (s *Server) Close() {
	_ = s.udp.Shutdown()
	_ = s.tcp.Shutdown()
}

func fqdn(name string) string { return dns.Fqdn(strings.ToLower(name)) }

func (s *Server) put(name string, rrs ...dns.RR) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := fqdn(name)
	delete(s.dropped, key)
	s.records[key] = append(s.records[key], rrs...)
}

func hdr(name string, typ uint16) dns.RR_Header {
	return dns.RR_Header{Name: fqdn(name), Rrtype: typ, Class: dns.ClassINET, Ttl: 60}
}

// SetTXT adds one TXT record per value. A string in DNS holds at most 255
// bytes, so a longer value (a 2048-bit DKIM key) is stored as several
// strings, as every DNS provider stores it; a resolver joins them again.
func (s *Server) SetTXT(name string, values ...string) {
	for _, v := range values {
		s.put(name, &dns.TXT{Hdr: hdr(name, dns.TypeTXT), Txt: chunks(v)})
	}
}

// maxTXTString is the most one string of a TXT record holds (RFC 1035).
const maxTXTString = 255

func chunks(v string) []string {
	out := []string{}
	for len(v) > maxTXTString {
		out = append(out, v[:maxTXTString])
		v = v[maxTXTString:]
	}
	return append(out, v)
}

// SetTXTSplit adds one TXT record made of several strings, as a long DKIM
// key is published.
func (s *Server) SetTXTSplit(name string, parts ...string) {
	var txt []string
	for _, p := range parts {
		txt = append(txt, chunks(p)...)
	}
	s.put(name, &dns.TXT{Hdr: hdr(name, dns.TypeTXT), Txt: txt})
}

// SetA adds A records.
func (s *Server) SetA(name string, ips ...string) {
	for _, ip := range ips {
		s.put(name, &dns.A{Hdr: hdr(name, dns.TypeA), A: net.ParseIP(ip).To4()})
	}
}

// SetMX adds an MX record.
func (s *Server) SetMX(name, host string, preference uint16) {
	s.put(name, &dns.MX{Hdr: hdr(name, dns.TypeMX), Preference: preference, Mx: fqdn(host)})
}

// SetPTR names an address (its reverse DNS).
func (s *Server) SetPTR(ip, host string) {
	rev, err := dns.ReverseAddr(ip)
	if err != nil {
		panic(fmt.Sprintf("dnstest: %q is not an address", ip))
	}
	s.put(rev, &dns.PTR{Hdr: hdr(rev, dns.TypePTR), Ptr: fqdn(host)})
}

// SetCNAME points name at target.
func (s *Server) SetCNAME(name, target string) {
	s.put(name, &dns.CNAME{Hdr: hdr(name, dns.TypeCNAME), Target: fqdn(target)})
}

// Remove forgets every record of name.
func (s *Server) Remove(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records, fqdn(name))
}

// Reset forgets every record.
func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = map[string][]dns.RR{}
	s.dropped = map[string]bool{}
}

// Drop makes questions about name go unanswered, as a server that times out.
func (s *Server) Drop(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropped[fqdn(name)] = true
}

// ServeDNS answers a question from the records: the records of its type, a
// CNAME of the name (followed once more, as a resolver does), or nothing.
func (s *Server) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	if len(r.Question) != 1 {
		_ = w.WriteMsg(new(dns.Msg).SetRcode(r, dns.RcodeFormatError))
		return
	}
	q := r.Question[0]
	name := strings.ToLower(q.Name)
	s.mu.Lock()
	if s.dropped[name] {
		s.mu.Unlock()
		return
	}
	m := new(dns.Msg)
	m.SetReply(r)
	m.Authoritative = true
	found := false
	for hops := 0; hops < 8; hops++ {
		rrs, ok := s.records[name]
		if !ok {
			break
		}
		found = true
		next := ""
		for _, rr := range rrs {
			if rr.Header().Rrtype == q.Qtype {
				m.Answer = append(m.Answer, dns.Copy(rr))
			} else if c, ok := rr.(*dns.CNAME); ok && q.Qtype != dns.TypeCNAME {
				m.Answer = append(m.Answer, dns.Copy(c))
				next = c.Target
			}
		}
		if next == "" {
			break
		}
		name = next
	}
	s.mu.Unlock()
	if !found {
		m.Rcode = dns.RcodeNameError
	}
	// As a real server does: as much as the asker said it takes over UDP
	// (512 bytes, or its EDNS size), marked truncated beyond that.
	if _, udp := w.RemoteAddr().(*net.UDPAddr); udp {
		size := dns.MinMsgSize
		if opt := r.IsEdns0(); opt != nil {
			size = int(opt.UDPSize())
			m.SetEdns0(opt.UDPSize(), false)
		}
		m.Truncate(size)
	}
	_ = w.WriteMsg(m)
}
