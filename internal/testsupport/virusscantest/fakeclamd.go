package virusscantest

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// FakeClamd is an in-process TCP server speaking clamd's protocol, for the
// answers the real clamd cannot be made to give on demand: a stall, a
// garbled answer, "INSTREAM size limit exceeded" at a chosen byte, a slow
// PONG. It answers INSTREAM "stream: OK", PING "PONG" and VERSION as the
// production clamd does, until told otherwise, and records every stream.
type FakeClamd struct {
	ln net.Listener

	mu       sync.Mutex
	answer   string
	pong     string
	version  string
	stall    time.Duration
	hold     time.Duration
	limitAt  int
	streams  []Stream
	active   int
	mostOnce int
	closed   chan struct{}
}

// Stream is one INSTREAM the fake received.
type Stream struct {
	Command string // as sent, without its NUL: "zINSTREAM"
	Chunks  []int  // each chunk's length as its header said, the final 0 included
	Data    []byte // every byte of the chunks
}

// NewFakeClamd listens on a free port on this machine until the test ends.
func NewFakeClamd(t testing.TB) *FakeClamd {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &FakeClamd{ln: ln, answer: "stream: OK", pong: "PONG",
		version: "ClamAV 1.4.7/28210/Sun Dec 13 06:26:32 2026", closed: make(chan struct{})}
	go f.serve()
	t.Cleanup(func() {
		close(f.closed)
		_ = ln.Close()
	})
	return f
}

// Addr is where the fake listens, host:port.
func (f *FakeClamd) Addr() string { return f.ln.Addr().String() }

// Answer is what INSTREAM answers from now on, without its NUL.
func (f *FakeClamd) Answer(s string) { f.set(func() { f.answer = s }) }

// Pong is what PING answers from now on.
func (f *FakeClamd) Pong(s string) { f.set(func() { f.pong = s }) }

// Version is what VERSION answers from now on.
func (f *FakeClamd) Version(s string) { f.set(func() { f.version = s }) }

// Stall makes every command wait this long before the fake reads it.
func (f *FakeClamd) Stall(d time.Duration) { f.set(func() { f.stall = d }) }

// Hold keeps each INSTREAM open this long after its last chunk before the
// fake answers, so scans overlap.
func (f *FakeClamd) Hold(d time.Duration) { f.set(func() { f.hold = d }) }

// LimitAt answers "INSTREAM size limit exceeded. ERROR" and closes the
// connection once a stream passes n bytes, as clamd does past StreamMaxLength.
func (f *FakeClamd) LimitAt(n int) { f.set(func() { f.limitAt = n }) }

// Streams is every INSTREAM received so far, finished or not.
func (f *FakeClamd) Streams() []Stream {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Stream(nil), f.streams...)
}

// MostAtOnce is the most INSTREAMs that were open at the same time.
func (f *FakeClamd) MostAtOnce() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mostOnce
}

func (f *FakeClamd) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *FakeClamd) serve() {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(conn)
	}
}

// wait sleeps for d, or less if the test ends first.
func (f *FakeClamd) wait(d time.Duration) {
	if d <= 0 {
		return
	}
	select {
	case <-time.After(d):
	case <-f.closed:
	}
}

func (f *FakeClamd) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	f.mu.Lock()
	stall, hold, limit, answer, pong, version := f.stall, f.hold, f.limitAt, f.answer, f.pong, f.version
	f.mu.Unlock()
	f.wait(stall)
	r := bufio.NewReader(conn)
	cmd, err := r.ReadString(0)
	if err != nil {
		return
	}
	cmd = cmd[:len(cmd)-1]
	reply := func(s string) { _, _ = conn.Write([]byte(s + "\x00")) }
	switch cmd {
	case "zPING":
		reply(pong)
		return
	case "zVERSION":
		reply(version)
		return
	case "zINSTREAM":
	default:
		reply("UNKNOWN COMMAND")
		return
	}

	f.mu.Lock()
	idx := len(f.streams)
	f.streams = append(f.streams, Stream{Command: cmd})
	f.active++
	f.mostOnce = max(f.mostOnce, f.active)
	f.mu.Unlock()
	// A stream stops counting before its answer is written: the client
	// lets the next scan go as soon as it reads the answer, which can be
	// before this goroutine runs again.
	var once sync.Once
	done := func() {
		once.Do(func() {
			f.mu.Lock()
			f.active--
			f.mu.Unlock()
		})
	}
	defer done()
	record := func(n int, data []byte) {
		f.mu.Lock()
		s := &f.streams[idx]
		s.Chunks = append(s.Chunks, n)
		s.Data = append(s.Data, data...)
		f.mu.Unlock()
	}
	total := 0
	var head [4]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint32(head[:]))
		if n == 0 {
			record(0, nil)
			break
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			return
		}
		record(n, data)
		total += n
		if limit > 0 && total > limit {
			done()
			reply("INSTREAM size limit exceeded. ERROR")
			// As clamd: the answer goes, then the rest of the stream is
			// read and dropped, so the answer reaches the client rather
			// than a reset that would hide it.
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, _ = io.Copy(io.Discard, r)
			return
		}
	}
	f.wait(hold)
	done()
	reply(answer)
}
