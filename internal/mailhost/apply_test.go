package mailhost_test

// MD-16: Apply is idempotent and puts back a setting changed by hand.

import (
	"testing"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

func declaration() mailhost.Declaration {
	d := mailhost.DefaultDeclaration()
	d.EventsURL = "http://teamup.invalid:8080/internal/mail/events"
	d.EventsSecret = "apply-test-secret"
	return d
}

func TestApplyTwiceChangesNothing(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		if _, err := c.Apply(ctx(t), declaration()); err != nil {
			t.Fatalf("first Apply: %v", err)
		}
		again, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatalf("second Apply: %v", err)
		}
		if len(again.Changed) != 0 || again.RestartNeeded {
			t.Errorf("MD-16: the second run changes nothing: %+v", again)
		}
		email, err := c.Singleton(ctx(t), "x:Email")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := email["maxMessageSize"].(float64); int64(got) != 36<<20 {
			t.Errorf("the largest message is 36 MB: %v", email["maxMessageSize"])
		}
		auth, _ := c.Singleton(ctx(t), "x:Authentication")
		if got, _ := auth["maxAppPasswords"].(float64); got != 10 {
			t.Errorf("ten app passwords per account: %v", auth["maxAppPasswords"])
		}

		// A new key for the events changes only the webhook.
		d := declaration()
		d.EventsSecret = "another-secret"
		res, err := c.Apply(ctx(t), d)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Changed) != 1 || res.Changed[0] != "x:WebHook" {
			t.Errorf("a new events key changes the webhook alone: %+v", res.Changed)
		}
	})
}

func TestApplyPutsBackAHandChange(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		if _, err := c.Apply(ctx(t), declaration()); err != nil {
			t.Fatal(err)
		}
		// Somebody changes the largest message and the app password limit by hand.
		if err := c.SetSingleton(ctx(t), "x:Email", map[string]any{"maxMessageSize": 1 << 20}); err != nil {
			t.Fatal(err)
		}
		if err := c.SetSingleton(ctx(t), "x:Authentication", map[string]any{"maxAppPasswords": 3}); err != nil {
			t.Fatal(err)
		}
		res, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{"x:Email.maxMessageSize": true, "x:Authentication.maxAppPasswords": true}
		if len(res.Changed) != len(want) {
			t.Errorf("MD-16: exactly the hand changes are put back: %+v", res.Changed)
		}
		for _, ch := range res.Changed {
			if !want[ch] {
				t.Errorf("MD-16: %s was not changed by hand", ch)
			}
		}
		email, _ := c.Singleton(ctx(t), "x:Email")
		if got, _ := email["maxMessageSize"].(float64); int64(got) != 36<<20 {
			t.Errorf("MD-16: the largest message is back at 36 MB: %v", email["maxMessageSize"])
		}
		auth, _ := c.Singleton(ctx(t), "x:Authentication")
		if got, _ := auth["maxAppPasswords"].(float64); got != 10 {
			t.Errorf("MD-16: ten app passwords again: %v", auth["maxAppPasswords"])
		}
	})
}
