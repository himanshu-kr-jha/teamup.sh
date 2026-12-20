package mailhost_test

// The engine client against the real Stalwart (.scratch/mail/spec.md,
// section 1; .scratch/mail/stage-1-test-contract.md): making, reading and
// deleting a domain, an account, a mailing list and an app password, and the
// engine's errors as Go errors. Written before the build.

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return c
}

// accountName is a principal named as TeamUp names them: m-<uuid-like>.
func accountName() string {
	return fmt.Sprintf("m-%08x-0000-4000-8000-%012x", rand.Uint32(), rand.Uint64()&0xffffffffffff)
}

func TestDomainIsMadeWithDKIMKeys(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	if d.ID == "" || !strings.HasSuffix(d.Name, ".test") {
		t.Fatalf("the domain as made: %+v", d)
	}
	keys, err := c.WaitForDKIM(ctx(t), d.ID, 30*time.Second)
	if err != nil {
		t.Fatalf("the engine makes the domain's DKIM keys: %v", err)
	}
	algs := map[string]bool{}
	for _, k := range keys {
		algs[k.Algorithm] = true
		if k.Selector == "" || k.PublicKey == "" {
			t.Errorf("a key has its selector and public key: %+v", k)
		}
	}
	if !algs["Dkim1Ed25519Sha256"] || !algs["Dkim1RsaSha256"] {
		t.Errorf("an Ed25519 and an RSA key: %+v", keys)
	}
	again, err := c.Domain(ctx(t), d.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if !strings.Contains(again.ZoneFile, k.Selector+"._domainkey."+d.Name+".") {
			t.Errorf("the zone file names the selector %s:\n%s", k.Selector, again.ZoneFile)
		}
	}
	byName, err := c.DomainByName(ctx(t), d.Name)
	if err != nil || byName.ID != d.ID {
		t.Errorf("the domain is found by its name: %+v, %v", byName, err)
	}
}

func TestAccountRoundTrip(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	name := accountName()
	made, err := c.CreateAccount(ctx(t), mailhost.Account{
		Name: name, DomainID: d.ID, Description: "a test mailbox",
		Aliases: []mailhost.Alias{{Name: "amy", DomainID: d.ID}, {Name: "old.amy", DomainID: d.ID}},
	})
	if err != nil {
		t.Fatalf("make an account: %v", err)
	}
	got, err := c.Account(ctx(t), made.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != name || got.DomainID != d.ID || got.Description != "a test mailbox" {
		t.Errorf("read back: %+v", got)
	}
	if got.Email != name+"@"+d.Name {
		t.Errorf("an account's own address is its name at its domain: %q", got.Email)
	}
	if len(got.Aliases) != 2 || got.Aliases[0].Name != "amy" || got.Aliases[1].Name != "old.amy" {
		t.Errorf("its aliases, in order: %+v", got.Aliases)
	}
	if err := c.SetAliases(ctx(t), made.ID, []mailhost.Alias{{Name: "amy", DomainID: d.ID}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Account(ctx(t), made.ID); len(got.Aliases) != 1 {
		t.Errorf("aliases replaced: %+v", got.Aliases)
	}
	byName, err := c.AccountByName(ctx(t), name)
	if err != nil || byName.ID != made.ID {
		t.Errorf("found by its name: %+v, %v", byName, err)
	}
	if err := c.DeleteAccount(ctx(t), made.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Account(ctx(t), made.ID); !errors.Is(err, mailhost.ErrNotFound) {
		t.Errorf("a deleted account is not found: %v", err)
	}
}

func TestMailingListRecipients(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	l, err := c.CreateMailingList(ctx(t), mailhost.MailingList{Name: "sales", DomainID: d.ID, Recipients: []string{"b@example.org", "a@example.org"}})
	if err != nil {
		t.Fatalf("make a list: %v", err)
	}
	if l.Email != "sales@"+d.Name || strings.Join(l.Recipients, ",") != "a@example.org,b@example.org" {
		t.Errorf("as made: %+v", l)
	}
	if err := c.SetRecipients(ctx(t), l.ID, []string{"c@example.org"}); err != nil {
		t.Fatal(err)
	}
	got, err := c.MailingList(ctx(t), l.ID)
	if err != nil || strings.Join(got.Recipients, ",") != "c@example.org" {
		t.Errorf("recipients replaced: %+v, %v", got, err)
	}
	ids, err := c.ListsOnDomain(ctx(t), d.ID)
	if err != nil || len(ids) != 1 || ids[0] != l.ID {
		t.Errorf("the domain's lists: %v, %v", ids, err)
	}
	if err := c.DeleteMailingList(ctx(t), l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MailingList(ctx(t), l.ID); !errors.Is(err, mailhost.ErrNotFound) {
		t.Errorf("a deleted list is not found: %v", err)
	}
}

func TestAppPasswordShownOnceAndWorksForIMAP(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID, Aliases: []mailhost.Alias{{Name: "ivy", DomainID: d.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.CreateAppPassword(ctx(t), a.ID, "Ivy's phone")
	if err != nil {
		t.Fatalf("make an app password: %v", err)
	}
	if !strings.HasPrefix(p.Secret, "app_") {
		t.Errorf("the engine makes the secret and shows it when it is made: %q", p.Secret)
	}
	list, err := c.AppPasswords(ctx(t), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != p.ID || list[0].Description != "Ivy's phone" || list[0].Secret != "" {
		t.Errorf("listed by its description, never with its secret: %+v", list)
	}
	if err := mailtest.IMAPLogin(t, "ivy@"+d.Name, p.Secret); err != nil {
		t.Errorf("a mail app signs in over IMAP with the app password: %v", err)
	}
	if err := mailtest.IMAPLogin(t, "ivy@"+d.Name, "app_not-the-password"); err == nil {
		t.Errorf("a wrong password is refused")
	}
	if err := c.DeleteAppPassword(ctx(t), a.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := mailtest.IMAPLogin(t, "ivy@"+d.Name, p.Secret); err == nil {
		t.Errorf("a revoked app password no longer signs in")
	}
}

func TestUnknownAccountIsNotFound(t *testing.T) {
	c := mailtest.Engine(t)
	if _, err := c.Account(ctx(t), "zzzzzzzz"); !errors.Is(err, mailhost.ErrNotFound) {
		t.Errorf("an unknown account: %v", err)
	}
	if _, err := c.AccountByName(ctx(t), accountName()); !errors.Is(err, mailhost.ErrNotFound) {
		t.Errorf("an unknown account name: %v", err)
	}
	if err := c.DeleteAccount(ctx(t), "zzzzzzzz"); err != nil {
		t.Errorf("deleting what is already gone is not an error: %v", err)
	}
	if _, err := c.Domain(ctx(t), "zzzzzzzz"); !errors.Is(err, mailhost.ErrNotFound) {
		t.Errorf("an unknown domain: %v", err)
	}

	// A domain still in use cannot go, and says why.
	d := mailtest.Domain(t, c)
	if _, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID}); err != nil {
		t.Fatal(err)
	}
	var me *mailhost.MethodError
	if err := c.DeleteDomain(ctx(t), d.ID); !errors.As(err, &me) || me.Type != "objectIsLinked" {
		t.Errorf("a domain with an account on it is refused as linked: %v", err)
	}

	// An engine that is not there is unavailable, not missing.
	down := mailhost.New("http://127.0.0.1:1", "x")
	if err := down.Ready(ctx(t)); !errors.Is(err, mailhost.ErrUnavailable) {
		t.Errorf("Ready on a stopped engine: %v", err)
	}
	if _, err := down.Account(ctx(t), "b"); !errors.Is(err, mailhost.ErrUnavailable) {
		t.Errorf("a call to a stopped engine: %v", err)
	}
}
