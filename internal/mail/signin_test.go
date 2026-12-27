package mail

import (
	"strings"
	"testing"
	"time"
)

// Mail stage 9: the welcome without a set-password link still names the
// address the member signs in with, and goes to their personal email.
func TestTheWelcomeNamesTheSignInAddress(t *testing.T) {
	s := NewService(nil, "https://teamup.example.test", zerolog_())
	msg := s.WelcomeMessage("Acme", "Ada", "ada@personal.test", "ada@acme.test", "temp-password-123")
	if msg.To != "ada@personal.test" {
		t.Errorf("to the personal email: %q", msg.To)
	}
	if !strings.Contains(msg.Body, "Sign in to TeamUp with ada@acme.test") {
		t.Errorf("names the work address:\n%s", msg.Body)
	}
}

// TeamUp's own messages about signing in share their words: every subject
// says "on TeamUp", the notices say "sign in to TeamUp with", and no
// paragraph is broken into short lines a phone then wraps again.
func TestSignInMessagesShareTheirWords(t *testing.T) {
	s := NewService(nil, "https://teamup.example.test", zerolog_())
	msgs := []Message{
		s.WelcomeMessage("Acme", "Ada", "ada@personal.test", "ada@acme.test", "temp-password-123"),
		s.WorkWelcomeMessage("Acme", "Ada", "ada@personal.test", "ada@acme.test", "tok", 7*24*time.Hour),
		s.PasswordResetMessage("Acme", "Ada", "ada@personal.test", "tok", 30*time.Minute),
		s.PasswordChangedMessage("Acme", "Ada", "ada@personal.test"),
		s.SignInChangedMessage("Acme", "Ada", "ada@personal.test", "ada@acme.test", ""),
		s.SignInChangedMessage("Acme", "Ada", "ada@personal.test", "a.lovelace@acme.test", "ada@acme.test"),
		s.SignInBackMessage("Acme", "Ada", "ada@personal.test", "ada@acme.test"),
		s.RecoveryConfirmMessage("Acme", "Ada", "ada@home.test", "tok", 24*time.Hour, false),
		s.RecoveryRequestedMessage("Acme", "Ada", "ada@personal.test", "a***@home.test", "tok", false),
		s.RecoveryChangedMessage("Acme", "Ada", "ada@personal.test", "a***@home.test", false),
	}
	for _, m := range msgs {
		if !strings.Contains(m.Subject, "on TeamUp") {
			t.Errorf("subject without \"on TeamUp\": %q", m.Subject)
		}
		// A sentence ending a line, followed by a line starting in lower
		// case, is a paragraph broken by hand.
		lines := strings.Split(m.Body, "\n")
		for i := 1; i < len(lines); i++ {
			prev, line := strings.TrimSpace(lines[i-1]), lines[i]
			if prev != "" && line != "" && line[0] >= 'a' && line[0] <= 'z' && !strings.HasSuffix(prev, ":") {
				t.Errorf("%q: a paragraph broken by hand at %q / %q", m.Subject, prev, line)
			}
		}
	}
	for _, m := range msgs[4:7] {
		if !strings.Contains(m.Body, "sign in to TeamUp with") {
			t.Errorf("%q does not say \"sign in to TeamUp with\":\n%s", m.Subject, m.Body)
		}
	}
}
