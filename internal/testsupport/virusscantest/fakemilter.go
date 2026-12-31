package virusscantest

import (
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
)

// DeferringMilter is a milter that answers every message as clamav-milter
// does when clamd does not answer (OnFail Defer): a temporary failure at the
// end of the body. It listens on every address of this machine, so the mail
// engine's container reaches it at the host the tests' webhooks use.
type DeferringMilter struct {
	ln   net.Listener
	mu   sync.Mutex
	seen int
}

// StartDeferringMilter starts one for the test; it stops when the test ends.
func StartDeferringMilter(t testing.TB) *DeferringMilter {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &DeferringMilter{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go m.serve()
	return m
}

// Addr is the milter's address for an engine that sees this machine as host.
func (m *DeferringMilter) Addr(host string) string {
	return net.JoinHostPort(host, strconv.Itoa(m.ln.Addr().(*net.TCPAddr).Port))
}

// Deferred is how many messages it answered with a temporary failure.
func (m *DeferringMilter) Deferred() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen
}

func (m *DeferringMilter) serve() {
	for {
		c, err := m.ln.Accept()
		if err != nil {
			return
		}
		go m.session(c)
	}
}

// session speaks the milter protocol: a 4-byte big-endian length, then a
// command byte and its data, each way.
func (m *DeferringMilter) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	reply := func(b ...byte) bool {
		if err := binary.Write(c, binary.BigEndian, uint32(len(b))); err != nil {
			return false
		}
		_, err := c.Write(b)
		return err == nil
	}
	for {
		var n uint32
		if err := binary.Read(c, binary.BigEndian, &n); err != nil || n == 0 || n > 1<<20 {
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(c, buf); err != nil {
			return
		}
		ok := true
		switch buf[0] {
		case 'O': // option negotiation: version 6, no actions, every step
			r := []byte{'O'}
			r = binary.BigEndian.AppendUint32(r, 6)
			r = binary.BigEndian.AppendUint32(r, 0)
			r = binary.BigEndian.AppendUint32(r, 0)
			ok = reply(r...)
		case 'D', 'A': // macros and abort take no answer
		case 'Q':
			return
		case 'E': // end of body: tempfail
			m.mu.Lock()
			m.seen++
			m.mu.Unlock()
			ok = reply('t')
		default:
			ok = reply('c')
		}
		if !ok {
			return
		}
	}
}
