package mailtest

import (
	"net"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// What a mail app does over IMAP besides reading: making a folder, and
// saving a copy of what it sent.

// imapSession signs in to the engine's IMAP over TLS as a mail app does.
func imapSession(t testing.TB, user, password string) *imapclient.Client {
	t.Helper()
	e := Environment(t)
	if e.IMAP == "" {
		t.Skipf("set %s to sign in to the mail engine over IMAP", EnvIMAP)
	}
	c, err := imapclient.DialTLS(e.IMAP, &imapclient.Options{TLSConfig: TLS(), Dialer: &net.Dialer{Timeout: 10 * time.Second}})
	if err != nil {
		t.Fatalf("reach the engine's IMAP at %s: %v", e.IMAP, err)
	}
	if err := c.Login(user, password).Wait(); err != nil {
		_ = c.Close()
		t.Fatalf("sign in over IMAP as %s: %v", user, err)
	}
	return c
}

func endSession(c *imapclient.Client) {
	_ = c.Logout().Wait()
	_ = c.Close()
}

// IMAPCreate makes a top-level folder over IMAP, as a mail app does: with no
// role.
func IMAPCreate(t testing.TB, user, password, folder string) {
	t.Helper()
	c := imapSession(t, user, password)
	defer endSession(c)
	if err := c.Create(folder, nil).Wait(); err != nil {
		t.Fatalf("create %s over IMAP: %v", folder, err)
	}
}

// IMAPAppend saves a message, read, into a folder over IMAP, as a mail app
// saves the copy of what it sent into Sent.
func IMAPAppend(t testing.TB, user, password, folder string, raw []byte) {
	t.Helper()
	c := imapSession(t, user, password)
	defer endSession(c)
	cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	if _, err := cmd.Write(raw); err != nil {
		t.Fatalf("append to %s over IMAP: %v", folder, err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatalf("append to %s over IMAP: %v", folder, err)
	}
	if _, err := cmd.Wait(); err != nil {
		t.Fatalf("append to %s over IMAP: %v", folder, err)
	}
}

// IMAPFolders signs in over IMAP as a mail app does and lists the names of
// every folder the account can see, so a test can check which folders a
// person's mail app is shown.
func IMAPFolders(t testing.TB, address, password string) []string {
	t.Helper()
	c := imapSession(t, address, password)
	defer endSession(c)
	list, err := c.List("", "*", nil).Collect()
	if err != nil {
		t.Fatalf("list folders over IMAP as %s: %v", address, err)
	}
	names := make([]string, 0, len(list))
	for _, l := range list {
		names = append(names, l.Mailbox)
	}
	return names
}
