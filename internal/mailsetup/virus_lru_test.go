package mailsetup

// The sessions kept for counting the milter's refusals (virus.go) are
// bounded: a flood of sessions, of refusals waiting for their addresses, or
// of recipients in one message cannot grow them past their caps.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
)

func TestMilterSessionsAreBounded(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	l := newLRU[int](3)
	for i := range 5 {
		l.put(fmt.Sprint(i), i, now.Add(time.Duration(i)*time.Second))
	}
	if l.order.Len() != 3 || len(l.items) != 3 {
		t.Fatalf("past its size the least recently touched go: %d %d", l.order.Len(), len(l.items))
	}
	for _, gone := range []string{"0", "1"} {
		if _, ok := l.get(gone); ok {
			t.Errorf("%s, touched first, is gone", gone)
		}
	}
	// Touching keeps one; pruning drops what is older.
	l.put("2", 2, now.Add(time.Minute))
	l.prune(now.Add(30 * time.Second))
	if _, ok := l.get("2"); !ok || l.order.Len() != 1 {
		t.Errorf("pruning keeps what was touched since and drops the rest: %d left", l.order.Len())
	}

	// Recipients past the cap are not kept, and the sessions stay within theirs.
	s := &Service{cfg: Config{Milter: "clamav:7357"}, Now: func() time.Time { return now }}
	var events []mailhost.Event
	for i := range recipientsKept + 50 {
		events = append(events, mailhost.Event{Type: "smtp.rcpt-to", Data: []byte(fmt.Sprintf(`{"spanId": 1, "to": "r%d@example.test"}`, i))})
	}
	for i := range spansKept + 10 {
		events = append(events, mailhost.Event{Type: "smtp.mail-from", Data: []byte(fmt.Sprintf(`{"spanId": %d, "from": "a@example.test"}`, 100+i))})
	}
	for i := range earlyKept + 10 {
		events = append(events, mailhost.Event{Type: "milter.action-reply-code", Data: []byte(fmt.Sprintf(`{"spanId": %d}`, 900000+i))})
	}
	s.countMilterRefusals(context.Background(), events[:recipientsKept+50])
	if sp, ok := s.refusals.spans.get("1"); !ok || len(sp.to) != recipientsKept {
		t.Errorf("one message keeps at most %d recipients", recipientsKept)
	}
	s.countMilterRefusals(context.Background(), events[recipientsKept+50:])
	if n := s.refusals.spans.order.Len(); n != spansKept {
		t.Errorf("at most %d sessions are kept, got %d", spansKept, n)
	}
	if n := s.refusals.early.order.Len(); n != earlyKept {
		t.Errorf("at most %d refusals wait for their addresses, got %d", earlyKept, n)
	}
}
