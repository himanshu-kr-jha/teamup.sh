package mailsetup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// DefaultDNSServers are asked when TEAMUP_MAIL_DNS_SERVERS is not set: public
// resolvers, not the container's, so the answer is the world's and not a
// cache (spec, "The checks").
var DefaultDNSServers = []string{"1.1.1.1:53", "8.8.8.8:53"}

// ErrDNSTimeout is a question no server answered in time. A check that meets
// it is "error" ("Could not ask DNS just now"), never "wrong".
var ErrDNSTimeout = errors.New("could not ask DNS just now")

// Resolver asks the given DNS servers directly.
type Resolver struct {
	Servers []string
	Timeout time.Duration
}

// NewResolver asks servers (host:port each), or the public defaults.
func NewResolver(servers []string) *Resolver {
	var out []string
	for _, s := range servers {
		if s = strings.TrimSpace(s); s != "" {
			if _, _, err := net.SplitHostPort(s); err != nil {
				s = net.JoinHostPort(s, "53")
			}
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		out = DefaultDNSServers
	}
	return &Resolver{Servers: out, Timeout: 3 * time.Second}
}

// ask answers the records of type typ at name; none (and no error) when
// the name or the type does not exist.
func (r *Resolver) ask(ctx context.Context, name string, typ uint16) ([]dns.RR, error) {
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(strings.ToLower(name)), typ)
	q.RecursionDesired = true
	// A 2048-bit DKIM key does not fit the 512 bytes of plain DNS over UDP.
	q.SetEdns0(4096, false)
	last := ErrDNSTimeout
	for _, server := range r.Servers {
		for _, network := range []string{"udp", "tcp"} {
			c := &dns.Client{Net: network, Timeout: r.Timeout}
			resp, _, err := c.ExchangeContext(ctx, q, server)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded) {
					last = ErrDNSTimeout
					break // the next server
				}
				last = fmt.Errorf("%w: %v", ErrDNSTimeout, err)
				if network == "udp" {
					continue // the same server over TCP
				}
				break
			}
			if resp.Truncated && network == "udp" {
				continue // the same server over TCP
			}
			switch resp.Rcode {
			case dns.RcodeSuccess, dns.RcodeNameError:
				return resp.Answer, nil
			default:
				last = fmt.Errorf("%w: %s", ErrDNSTimeout, dns.RcodeToString[resp.Rcode])
			}
			break
		}
	}
	return nil, last
}

// TXT is each TXT record at name, its strings joined, as a receiver reads it.
// A CNAME at name is followed.
func (r *Resolver) TXT(ctx context.Context, name string) ([]string, error) {
	rrs, err := r.follow(ctx, name, dns.TypeTXT)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range rrs {
		if t, ok := rr.(*dns.TXT); ok {
			out = append(out, strings.Join(t.Txt, ""))
		}
	}
	return out, nil
}

// follow asks for typ at name, following CNAMEs the server did not follow
// itself, up to a few hops.
func (r *Resolver) follow(ctx context.Context, name string, typ uint16) ([]dns.RR, error) {
	for hops := 0; hops < 5; hops++ {
		rrs, err := r.ask(ctx, name, typ)
		if err != nil {
			return nil, err
		}
		var direct []dns.RR
		target := ""
		for _, rr := range rrs {
			if rr.Header().Rrtype == typ {
				direct = append(direct, rr)
			} else if c, ok := rr.(*dns.CNAME); ok {
				target = c.Target
			}
		}
		if len(direct) > 0 || target == "" {
			return direct, nil
		}
		name = target
	}
	return nil, nil
}

// A is the IPv4 addresses of name.
func (r *Resolver) A(ctx context.Context, name string) ([]string, error) {
	rrs, err := r.follow(ctx, name, dns.TypeA)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range rrs {
		if a, ok := rr.(*dns.A); ok {
			out = append(out, a.A.String())
		}
	}
	return out, nil
}

// MX is the mail hosts of name, without the trailing dot.
func (r *Resolver) MX(ctx context.Context, name string) ([]string, error) {
	rrs, err := r.ask(ctx, name, dns.TypeMX)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range rrs {
		if m, ok := rr.(*dns.MX); ok {
			out = append(out, strings.TrimSuffix(m.Mx, "."))
		}
	}
	return out, nil
}

// PTR is the names of an address (its reverse DNS), without the trailing dot.
func (r *Resolver) PTR(ctx context.Context, ip string) ([]string, error) {
	rev, err := dns.ReverseAddr(ip)
	if err != nil {
		return nil, err
	}
	rrs, err := r.ask(ctx, rev, dns.TypePTR)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range rrs {
		if p, ok := rr.(*dns.PTR); ok {
			out = append(out, strings.TrimSuffix(p.Ptr, "."))
		}
	}
	return out, nil
}
