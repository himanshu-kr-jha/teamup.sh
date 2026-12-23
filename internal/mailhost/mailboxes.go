package mailhost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// What stage 2 asks of the engine for people's mailboxes: an account named
// after the person's main address, its other addresses as aliases, its
// quotas, its app passwords, and the queue and maintenance calls the tests
// and the usage worker need.

// MaxAppPasswords is the most app passwords one account may hold. The engine
// enforces it per account through the account's quota, so it holds whatever
// the server-wide default (x:Authentication) says.
const MaxAppPasswords = 10

// AccountSpec is how an account should be: its own address is
// Name@<DomainID's domain>, Aliases add the rest. MaxDiskBytes nil is no
// limit on what it stores.
type AccountSpec struct {
	Name         string
	DomainID     string
	Aliases      []Alias
	Description  string
	MaxDiskBytes *int64
}

func quotasOf(maxDisk *int64) map[string]any {
	q := map[string]any{"maxAppPasswords": MaxAppPasswords}
	if maxDisk != nil {
		q["maxDiskQuota"] = max(*maxDisk, 0)
	}
	return q
}

// MakeAccount makes an account as spec says, with no password of its own:
// it signs in only with app passwords.
func (c *Client) MakeAccount(ctx context.Context, spec AccountSpec) (*Account, error) {
	obj := map[string]any{
		"@type":       "User",
		"name":        spec.Name,
		"domainId":    spec.DomainID,
		"aliases":     objectList(spec.Aliases),
		"credentials": map[string]any{},
		"quotas":      quotasOf(spec.MaxDiskBytes),
	}
	if spec.Description != "" {
		obj["description"] = spec.Description
	}
	id, _, err := c.create(ctx, "x:Account", obj, "")
	if err != nil {
		return nil, err
	}
	return c.Account(ctx, id)
}

// AccountAt finds the account whose own address is name@<domainID's
// domain>: account names are unique within a domain, not on the server.
func (c *Client) AccountAt(ctx context.Context, name, domainID string) (*Account, error) {
	ids, err := c.query(ctx, "x:Account", map[string]any{"name": name}, "")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		a, err := c.Account(ctx, id)
		if err != nil {
			if isNotFound(err) {
				continue
			}
			return nil, err
		}
		if a.Name == name && a.DomainID == domainID {
			return a, nil
		}
	}
	return nil, fmt.Errorf("%w: account %s on domain %s", ErrNotFound, name, domainID)
}

// ListRef is a mailing list as TeamUp finds it again: by its name and domain.
type ListRef struct {
	ID         string
	Name       string
	DomainID   string
	Recipients []string
}

// MailingLists is every mailing list on the server.
func (c *Client) MailingLists(ctx context.Context) ([]ListRef, error) {
	var list []struct {
		ID         string          `json:"id"`
		Name       string          `json:"name"`
		DomainID   string          `json:"domainId"`
		Recipients map[string]bool `json:"recipients"`
	}
	if err := c.getInto(ctx, "x:MailingList", map[string]any{"ids": nil, "properties": []string{"id", "name", "domainId", "recipients"}}, &list); err != nil {
		return nil, err
	}
	out := make([]ListRef, 0, len(list))
	for _, l := range list {
		out = append(out, ListRef{ID: l.ID, Name: l.Name, DomainID: l.DomainID, Recipients: keysOf(l.Recipients)})
	}
	return out, nil
}

// SetAddresses renames an account and replaces its aliases in one change, so
// an address that moves from its own address to an alias never stops
// delivering.
func (c *Client) SetAddresses(ctx context.Context, accountID, name, domainID string, aliases []Alias) error {
	return c.update(ctx, "x:Account", accountID, map[string]any{
		"name":     name,
		"domainId": domainID,
		"aliases":  objectList(aliases),
	})
}

// SetDescription sets the name an account is shown by in the engine: the
// person's, or a shared inbox's.
func (c *Client) SetDescription(ctx context.Context, accountID, description string) error {
	return c.update(ctx, "x:Account", accountID, map[string]any{"description": description})
}

// SetDiskQuota sets the most an account may store; nil is no limit.
func (c *Client) SetDiskQuota(ctx context.Context, accountID string, maxDisk *int64) error {
	return c.update(ctx, "x:Account", accountID, map[string]any{"quotas": quotasOf(maxDisk)})
}

// AccountQuota is the most an account may store as the engine has it, nil
// for no limit.
func (c *Client) AccountQuota(ctx context.Context, accountID string) (*int64, error) {
	var list []struct {
		Quotas map[string]int64 `json:"quotas"`
	}
	if err := c.getInto(ctx, "x:Account", map[string]any{"ids": []string{accountID}, "properties": []string{"quotas"}}, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: account %s", ErrNotFound, accountID)
	}
	if v, ok := list[0].Quotas["maxDiskQuota"]; ok {
		return &v, nil
	}
	return nil, nil
}

// UsedBytes is what each account stores, as the engine counts it, by id.
// An account the engine does not have is left out.
func (c *Client) UsedBytes(ctx context.Context, accountIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(accountIDs))
	if len(accountIDs) == 0 {
		return out, nil
	}
	var list []struct {
		ID   string `json:"id"`
		Used int64  `json:"usedDiskQuota"`
	}
	if err := c.getInto(ctx, "x:Account", map[string]any{"ids": accountIDs, "properties": []string{"id", "usedDiskQuota"}}, &list); err != nil {
		return nil, err
	}
	for _, a := range list {
		out[a.ID] = a.Used
	}
	return out, nil
}

// RevokeAppPasswords revokes every app password of an account at once.
func (c *Client) RevokeAppPasswords(ctx context.Context, accountID string) error {
	list, err := c.AppPasswords(ctx, accountID)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	return c.destroy(ctx, "x:AppPassword", ids, accountID)
}

// PurgeAccount asks the engine to purge what has expired in an account now,
// such as mail in Junk and Trash older than the retention period, rather
// than at its nightly run.
func (c *Client) PurgeAccount(ctx context.Context, accountID string) error {
	_, _, err := c.create(ctx, "x:Task", map[string]any{
		"@type": "AccountMaintenance", "accountId": accountID, "maintenanceType": "purge",
	}, "")
	return err
}

// Queued is one recipient of a message waiting in the engine's queue, and
// why its last delivery attempt failed.
type Queued struct {
	MessageID string // the queue's id of the message
	Recipient string
	Status    string // the engine's word: TemporaryFailure, Scheduled, ...
	Code      int
	Reason    string
	Size      int64
	From      string
}

// QueuedFor is every message in the engine's queue waiting for recipient.
func (c *Client) QueuedFor(ctx context.Context, recipient string) ([]Queued, error) {
	var list []struct {
		ID         string `json:"id"`
		ReturnPath string `json:"returnPath"`
		Size       int64  `json:"size"`
		Recipients map[string]struct {
			Status struct {
				Type    string `json:"@type"`
				Code    int    `json:"responseCode"`
				Message string `json:"responseMessage"`
			} `json:"status"`
		} `json:"recipients"`
	}
	if err := c.getInto(ctx, "x:QueuedMessage", map[string]any{"ids": nil}, &list); err != nil {
		return nil, err
	}
	var out []Queued
	for _, m := range list {
		for rcpt, r := range m.Recipients {
			if strings.EqualFold(rcpt, recipient) {
				out = append(out, Queued{MessageID: m.ID, Recipient: rcpt, Status: r.Status.Type, Code: r.Status.Code,
					Reason: r.Status.Message, Size: m.Size, From: m.ReturnPath})
			}
		}
	}
	return out, nil
}

// DropQueued removes messages from the engine's queue without delivering them.
func (c *Client) DropQueued(ctx context.Context, ids []string) error {
	return c.destroy(ctx, "x:QueuedMessage", ids, "")
}

// BlobStore is where the engine keeps message bodies and attachments: an S3
// bucket under a key prefix (TeamUp keeps them in the Drive bucket, under
// mail/), as the engine reaches it. The keys are read from the engine's own
// environment (EnvBlobAccessKey, EnvBlobSecretKey), so no secret sits in the
// engine's database and a changed key needs no change here.
type BlobStore struct {
	// URL is the S3 endpoint as the engine reaches it, such as
	// https://s3.ap-south-1.amazonaws.com or http://minio:9000.
	URL       string
	Region    string
	Bucket    string
	KeyPrefix string
}

// The variables in the engine's container that hold the bucket's keys.
const (
	EnvBlobAccessKey = "TEAMUP_BLOB_ACCESS_KEY"
	EnvBlobSecretKey = "TEAMUP_BLOB_SECRET_KEY"
)

func (b BlobStore) object() map[string]any {
	region := b.Region
	if region == "" {
		region = "us-east-1"
	}
	return map[string]any{
		"@type":       "S3",
		"bucket":      b.Bucket,
		"keyPrefix":   b.KeyPrefix,
		"region":      map[string]any{"@type": "Custom", "region": region, "url": b.URL},
		"accessKeyId": map[string]any{"@type": "EnvironmentVariable", "variableName": EnvBlobAccessKey},
		"secretKey":   map[string]any{"@type": "EnvironmentVariable", "variableName": EnvBlobSecretKey},
	}
}

// BlobStoreKind is the @type of the engine's blob store: "Default" (inside
// its data store), "S3", ...
func (c *Client) BlobStoreKind(ctx context.Context) (string, error) {
	s, err := c.Singleton(ctx, "x:BlobStore")
	if err != nil {
		return "", err
	}
	kind, _ := s["@type"].(string)
	return kind, nil
}

// MailboxCounts is how many messages each of an account's mailboxes holds,
// by role ("inbox", "junk", ...; a mailbox without a role by its name).
func (c *Client) MailboxCounts(ctx context.Context, accountID string) (map[string]int, error) {
	replies, err := c.do(ctx, call{"Mailbox/get", map[string]any{"accountId": accountID, "ids": nil, "properties": []string{"name", "role", "totalEmails"}}, "m"})
	if err != nil {
		return nil, err
	}
	var res struct {
		List []struct {
			Name  string  `json:"name"`
			Role  *string `json:"role"`
			Total int     `json:"totalEmails"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, b := range res.List {
		key := b.Name
		if b.Role != nil && *b.Role != "" {
			key = *b.Role
		}
		out[key] += b.Total
	}
	return out, nil
}

// WaitFor polls fn every 300 ms until it answers true or within passes.
func WaitFor(ctx context.Context, within time.Duration, fn func() (bool, error)) error {
	deadline := time.Now().Add(within)
	for {
		ok, err := fn()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("mailhost: not so within %s", within)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
