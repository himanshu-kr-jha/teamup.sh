package mail

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

type settingsConfig struct{ s *Settings }

func (c settingsConfig) GetConfigInto(_ context.Context, _ uuid.UUID, key string, dst interface{}) error {
	if key != "smtp" || c.s == nil {
		return ErrNotConfigured
	}
	*(dst.(*Settings)) = *c.s
	return nil
}

// The weekly health check counts emails TeamUp could not send. A server that
// was never set up is not a failure to count: nothing was tried.
func TestAFailedSendIsReported(t *testing.T) {
	// A port nothing listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	_ = l.Close()
	p, _ := strconv.Atoi(port)

	org := uuid.New()
	var failed []uuid.UUID
	s := NewService(settingsConfig{&Settings{Host: "127.0.0.1", Port: p, From: "a@example.test"}}, "https://teamup.example.test", zerolog_())
	s.SetFailures(func(_ context.Context, orgID uuid.UUID) { failed = append(failed, orgID) })
	if err := s.Send(context.Background(), org, Message{To: "b@example.test", Subject: "s", Body: "b"}); err == nil {
		t.Fatal("sending to a closed port worked")
	}
	if len(failed) != 1 || failed[0] != org {
		t.Errorf("failures = %v, want the one organization", failed)
	}

	none := NewService(settingsConfig{}, "https://teamup.example.test", zerolog_())
	none.SetFailures(func(context.Context, uuid.UUID) { t.Error("a server with no mail set up counted a failure") })
	if err := none.Send(context.Background(), org, Message{To: "b@example.test"}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("err = %v, want not configured", err)
	}
}
