package mailhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

// Domain is a mail domain the engine serves (x:Domain).
type Domain struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ZoneFile is the records the engine says to publish, as BIND text.
	ZoneFile string `json:"dnsZoneFile"`
}

// DKIMKey is one key the engine signs a domain's mail with
// (x:DkimSignature). Its public half is published at
// <Selector>._domainkey.<domain>.
type DKIMKey struct {
	Selector  string `json:"selector"`
	Algorithm string `json:"algorithm"`
	PublicKey string `json:"publicKey"`
}

// CreateDomain makes a domain with DKIM managed by the engine: it makes an
// Ed25519 and an RSA key at once. DNS stays managed by hand (by the
// organization's administrator, guided by TeamUp's checks), which also means
// the engine never rotates the keys on its own.
func (c *Client) CreateDomain(ctx context.Context, name string) (*Domain, error) {
	id, _, err := c.create(ctx, "x:Domain", map[string]any{
		"name":           name,
		"dkimManagement": map[string]any{"@type": "Automatic"},
		"dnsManagement":  map[string]any{"@type": "Manual"},
	}, "")
	if err != nil {
		return nil, err
	}
	return c.Domain(ctx, id)
}

// Domain reads one domain.
func (c *Client) Domain(ctx context.Context, id string) (*Domain, error) {
	var list []Domain
	if err := c.getInto(ctx, "x:Domain", map[string]any{"ids": []string{id}, "properties": []string{"id", "name", "dnsZoneFile"}}, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: domain %s", ErrNotFound, id)
	}
	return &list[0], nil
}

// DomainByName finds a domain by its name.
func (c *Client) DomainByName(ctx context.Context, name string) (*Domain, error) {
	ids, err := c.query(ctx, "x:Domain", map[string]any{"name": name}, "")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		d, err := c.Domain(ctx, id)
		if err != nil {
			return nil, err
		}
		if d.Name == name {
			return d, nil
		}
	}
	return nil, fmt.Errorf("%w: domain %s", ErrNotFound, name)
}

// DKIMKeys is the keys the engine signs a domain's mail with, by selector.
// The engine makes them a moment after the domain, so a caller that has just
// made a domain waits with WaitForDKIM.
func (c *Client) DKIMKeys(ctx context.Context, domainID string) ([]DKIMKey, error) {
	ids, err := c.query(ctx, "x:DkimSignature", map[string]any{"domainId": domainID}, "")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var list []struct {
		DomainID  string `json:"domainId"`
		Selector  string `json:"selector"`
		Type      string `json:"@type"`
		PublicKey string `json:"publicKey"`
		Stage     string `json:"stage"`
	}
	if err := c.getInto(ctx, "x:DkimSignature", map[string]any{"ids": ids}, &list); err != nil {
		return nil, err
	}
	var out []DKIMKey
	for _, k := range list {
		if k.DomainID != domainID || k.PublicKey == "" {
			continue
		}
		out = append(out, DKIMKey{Selector: k.Selector, Algorithm: k.Type, PublicKey: k.PublicKey})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Selector < out[j].Selector })
	return out, nil
}

// WaitForDKIM waits up to a while for the engine to have made a new domain's
// keys, and answers them.
func (c *Client) WaitForDKIM(ctx context.Context, domainID string, within time.Duration) ([]DKIMKey, error) {
	deadline := time.Now().Add(within)
	for {
		keys, err := c.DKIMKeys(ctx, domainID)
		if err != nil {
			return nil, err
		}
		// Two keys, Ed25519 and RSA; the RSA one takes the engine longer.
		if len(keys) >= 2 || time.Now().After(deadline) {
			if len(keys) == 0 {
				return nil, fmt.Errorf("mailhost: the engine made no DKIM key for domain %s within %s", domainID, within)
			}
			return keys, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// ErrDomainIsDefault is the engine's last domain, which is its default and
// so cannot be removed; it stays, holding nothing.
var ErrDomainIsDefault = errors.New("mailhost: the engine's last domain is its default and stays")

// DeleteDomain removes a domain and its DKIM keys. The engine refuses while
// accounts or lists still use the domain (a *MethodError of type
// "objectIsLinked"); a domain already gone is not an error.
func (c *Client) DeleteDomain(ctx context.Context, id string) error {
	// The engine's default domain cannot go, and cannot be unset: it moves
	// to another domain first, and the last domain stays (ErrDomainIsDefault).
	sys, err := c.Singleton(ctx, "x:SystemSettings")
	if err != nil {
		return err
	}
	if fmt.Sprint(sys["defaultDomainId"]) == id {
		others, err := c.query(ctx, "x:Domain", nil, "")
		if err != nil {
			return err
		}
		moved := false
		for _, other := range others {
			if other != id {
				if err := c.SetSingleton(ctx, "x:SystemSettings", map[string]any{"defaultDomainId": other}); err != nil {
					return err
				}
				moved = true
				break
			}
		}
		if !moved {
			return ErrDomainIsDefault
		}
	}
	keys, err := c.query(ctx, "x:DkimSignature", map[string]any{"domainId": id}, "")
	if err != nil {
		return err
	}
	if err := c.destroy(ctx, "x:DkimSignature", keys, ""); err != nil {
		return err
	}
	return c.destroy(ctx, "x:Domain", []string{id}, "")
}

// Alias is an extra address on an account or a list: <Name>@<the domain>.
type Alias struct {
	Name     string `json:"name"`
	DomainID string `json:"domainId"`
}

// Account is a mailbox in the engine (x:Account of @type User). Its own
// address is <Name>@<its domain>; Aliases add more.
type Account struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	DomainID    string  `json:"domainId"`
	Email       string  `json:"emailAddress"`
	Aliases     []Alias `json:"-"`
	Description string  `json:"description"`
	// UsedBytes is what the engine counts as stored for the account.
	UsedBytes int64 `json:"usedDiskQuota"`
}

// objectList is how the engine writes a list of objects: a map from position.
func objectList[T any](items []T) map[string]T {
	out := make(map[string]T, len(items))
	for i, it := range items {
		out[fmt.Sprint(i)] = it
	}
	return out
}

func fromObjectList[T any](m map[string]T) []T {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) < len(keys[j])
		}
		return keys[i] < keys[j]
	})
	out := make([]T, 0, len(m))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

// CreateAccount makes an account with no password of its own: it signs in
// only with app passwords.
func (c *Client) CreateAccount(ctx context.Context, a Account) (*Account, error) {
	obj := map[string]any{
		"@type":       "User",
		"name":        a.Name,
		"domainId":    a.DomainID,
		"aliases":     objectList(a.Aliases),
		"credentials": map[string]any{},
	}
	if a.Description != "" {
		obj["description"] = a.Description
	}
	id, _, err := c.create(ctx, "x:Account", obj, "")
	if err != nil {
		return nil, err
	}
	return c.Account(ctx, id)
}

// Account reads one account.
func (c *Client) Account(ctx context.Context, id string) (*Account, error) {
	var list []struct {
		Account
		Aliases     map[string]Alias `json:"aliases"`
		Description *string          `json:"description"`
	}
	if err := c.getInto(ctx, "x:Account", map[string]any{"ids": []string{id}}, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: account %s", ErrNotFound, id)
	}
	a := list[0].Account
	a.Aliases = fromObjectList(list[0].Aliases)
	if list[0].Description != nil {
		a.Description = *list[0].Description
	}
	return &a, nil
}

// AccountByName finds an account by its name.
func (c *Client) AccountByName(ctx context.Context, name string) (*Account, error) {
	ids, err := c.query(ctx, "x:Account", map[string]any{"name": name}, "")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		a, err := c.Account(ctx, id)
		if err != nil {
			return nil, err
		}
		if a.Name == name {
			return a, nil
		}
	}
	return nil, fmt.Errorf("%w: account %s", ErrNotFound, name)
}

// SetAliases replaces an account's extra addresses.
func (c *Client) SetAliases(ctx context.Context, accountID string, aliases []Alias) error {
	return c.update(ctx, "x:Account", accountID, map[string]any{"aliases": objectList(aliases)})
}

// AccountsOnDomain is the ids of the accounts whose own address is on a domain.
func (c *Client) AccountsOnDomain(ctx context.Context, domainID string) ([]string, error) {
	return c.query(ctx, "x:Account", map[string]any{"domainId": domainID}, "")
}

// DeleteAccount removes an account and everything in it; one already gone is
// not an error.
func (c *Client) DeleteAccount(ctx context.Context, id string) error {
	return c.destroy(ctx, "x:Account", []string{id}, "")
}

// MailingList delivers to a set of addresses (x:MailingList); its address is
// <Name>@<its domain>.
type MailingList struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	DomainID   string   `json:"domainId"`
	Email      string   `json:"emailAddress"`
	Recipients []string `json:"-"`
}

// CreateMailingList makes a list.
func (c *Client) CreateMailingList(ctx context.Context, l MailingList) (*MailingList, error) {
	id, _, err := c.create(ctx, "x:MailingList", map[string]any{
		"name":       l.Name,
		"domainId":   l.DomainID,
		"recipients": setOf(l.Recipients),
	}, "")
	if err != nil {
		return nil, err
	}
	return c.MailingList(ctx, id)
}

// MailingList reads one list.
func (c *Client) MailingList(ctx context.Context, id string) (*MailingList, error) {
	var list []struct {
		MailingList
		Recipients map[string]bool `json:"recipients"`
	}
	if err := c.getInto(ctx, "x:MailingList", map[string]any{"ids": []string{id}}, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: mailing list %s", ErrNotFound, id)
	}
	l := list[0].MailingList
	l.Recipients = keysOf(list[0].Recipients)
	return &l, nil
}

// SetRecipients replaces who a list delivers to.
func (c *Client) SetRecipients(ctx context.Context, id string, recipients []string) error {
	return c.update(ctx, "x:MailingList", id, map[string]any{"recipients": setOf(recipients)})
}

// ListsOnDomain is the ids of the lists on a domain.
func (c *Client) ListsOnDomain(ctx context.Context, domainID string) ([]string, error) {
	// x:MailingList/query takes no domainId filter (v1.3.1 answers
	// unsupportedFilter), so the lists are read and picked here.
	var list []struct {
		ID       string `json:"id"`
		DomainID string `json:"domainId"`
	}
	if err := c.getInto(ctx, "x:MailingList", map[string]any{"ids": nil, "properties": []string{"id", "domainId"}}, &list); err != nil {
		return nil, err
	}
	out := []string{}
	for _, l := range list {
		if l.DomainID == domainID {
			out = append(out, l.ID)
		}
	}
	return out, nil
}

// DeleteMailingList removes a list; one already gone is not an error.
func (c *Client) DeleteMailingList(ctx context.Context, id string) error {
	return c.destroy(ctx, "x:MailingList", []string{id}, "")
}

// AppPassword is a password one mail app signs in to an account with. The
// engine makes the secret (app_...) and shows it once, when it is made.
type AppPassword struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	// Secret is set only on the answer to CreateAppPassword.
	Secret string `json:"-"`
}

// CreateAppPassword makes an app password for an account.
func (c *Client) CreateAppPassword(ctx context.Context, accountID, description string) (*AppPassword, error) {
	id, raw, err := c.create(ctx, "x:AppPassword", map[string]any{"description": description}, accountID)
	if err != nil {
		return nil, err
	}
	var made struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(raw, &made); err != nil || made.Secret == "" {
		return nil, fmt.Errorf("mailhost: the engine did not show the new app password")
	}
	return &AppPassword{ID: id, Description: description, Secret: made.Secret}, nil
}

// AppPasswords lists an account's app passwords, without their secrets.
func (c *Client) AppPasswords(ctx context.Context, accountID string) ([]AppPassword, error) {
	var list []AppPassword
	if err := c.getInto(ctx, "x:AppPassword", map[string]any{"ids": nil, "accountId": accountID}, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// DeleteAppPassword revokes one app password.
func (c *Client) DeleteAppPassword(ctx context.Context, accountID, id string) error {
	return c.destroy(ctx, "x:AppPassword", []string{id}, accountID)
}

func setOf(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		out[s] = true
	}
	return out
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, on := range m {
		if on {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
