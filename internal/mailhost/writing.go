package mailhost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Writing mail over JMAP (stage 4): uploads, drafts, the identities an
// account sends as with their signatures, and submission. Every call names
// the account it acts for; which addresses a person may send from is decided
// by the callers, since the engine sends whatever From a JMAP submission
// carries.

// Uploaded is a blob the engine took through its JMAP upload.
type Uploaded struct {
	BlobID string `json:"blobId"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
}

// Upload streams body into the account's blobs and answers the blob.
func (c *Client) Upload(ctx context.Context, accountID string, body io.Reader, typ string) (*Uploaded, error) {
	if typ == "" {
		typ = "application/octet-stream"
	}
	u := fmt.Sprintf("%s/jmap/upload/%s/", c.url, url.PathEscape(accountID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(EngineUser, c.secret)
	req.Header.Set("Content-Type", typ)
	// A large attachment takes longer than the client's timeout for
	// ordinary answers; the caller's context bounds it.
	resp, err := (&http.Client{Transport: c.http.Transport}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("%w: upload answered %d", ErrUnavailable, resp.StatusCode)
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated:
		return nil, fmt.Errorf("mailhost: upload answered %d: %s", resp.StatusCode, firstLine(raw))
	}
	var out Uploaded
	if err := json.Unmarshal(raw, &out); err != nil || out.BlobID == "" {
		return nil, fmt.Errorf("mailhost: reading the upload's answer: %s", firstLine(raw))
	}
	return &out, nil
}

// Identity is an address an account sends as. The engine makes one for the
// account's own address and each alias.
type Identity struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	TextSignature string `json:"textSignature"`
}

// Identities is every identity of an account.
func (c *Client) Identities(ctx context.Context, accountID string) ([]Identity, error) {
	var list []Identity
	err := c.getInto(ctx, "Identity", map[string]any{"accountId": accountID, "ids": nil}, &list)
	return list, err
}

// IdentityFor is the identity whose address is email, or ErrNotFound.
func (c *Client) IdentityFor(ctx context.Context, accountID, email string) (*Identity, error) {
	list, err := c.Identities(ctx, accountID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if strings.EqualFold(list[i].Email, email) {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("%w: no identity for %s", ErrNotFound, email)
}

// SetIdentity changes an identity's name and plain text signature.
func (c *Client) SetIdentity(ctx context.Context, accountID, id string, patch map[string]any) error {
	_, err := c.set(ctx, "Identity/set", map[string]any{"accountId": accountID, "update": map[string]any{id: patch}})
	return err
}

// Created is a message the engine made.
type Created struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
	BlobID   string `json:"blobId"`
	Size     int64  `json:"size"`
}

// CreateEmail makes one message from a JMAP Email object, such as a draft.
func (c *Client) CreateEmail(ctx context.Context, accountID string, email map[string]any) (*Created, error) {
	_, raw, err := c.create(ctx, "Email", email, accountID)
	if err != nil {
		return nil, err
	}
	var out Created
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Draft is a message as the composer reads it back: its addresses, its
// bodies' text, its attachments and the headers a reply carries.
type Draft struct {
	Email
	Bcc        []MailAddress `json:"bcc"`
	ReplyTo    []MailAddress `json:"replyTo"`
	InReplyTo  []string      `json:"inReplyTo"`
	References []string      `json:"references"`
	// ForwardOf is the message a draft forwards, kept in a header of the
	// draft's own (ForwardOfHeader).
	ForwardOf string `json:"header:X-TeamUp-Forward-Of:asText"`
}

// ForwardOfHeader is the header a draft names the message it forwards in.
const ForwardOfHeader = "X-TeamUp-Forward-Of"

// Drafts reads messages with everything the composer needs to continue them.
func (c *Client) Drafts(ctx context.Context, accountID string, ids []string) ([]Draft, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	props := append(append([]string{}, headProperties...), "bcc", "replyTo", "inReplyTo", "references", "header:"+ForwardOfHeader+":asText",
		"htmlBody", "textBody", "attachments", "bodyValues")
	var list []Draft
	err := c.getInto(ctx, "Email", map[string]any{
		"accountId":           accountID,
		"ids":                 ids,
		"properties":          props,
		"bodyProperties":      []string{"partId", "blobId", "size", "name", "type", "disposition", "cid"},
		"fetchHTMLBodyValues": true,
		"fetchTextBodyValues": true,
		"maxBodyValueBytes":   maxBodyValue,
	}, &list)
	return list, err
}

// OwnedBlobs answers which of ids are the account's own: uploaded into it,
// or parts of its messages. The engine lets the recovery administrator use
// any account's blob in any other's message, so this is the check that a
// message is made only of its own account's bytes (JMAP Blob/lookup, RFC
// 9404, knows a blob only in the account that has it).
func (c *Client) OwnedBlobs(ctx context.Context, accountID string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	replies, err := c.do(ctx, call{"Blob/lookup", map[string]any{"accountId": accountID, "typeNames": []string{"Email"}, "ids": ids}, "0"})
	if err != nil {
		return nil, err
	}
	var res struct {
		List []struct {
			ID string `json:"id"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, fmt.Errorf("mailhost: reading Blob/lookup: %w", err)
	}
	for _, b := range res.List {
		out[b.ID] = true
	}
	return out, nil
}

// Submission is a message handed to the engine to deliver.
type Submission struct {
	ID     string    `json:"id"`
	SendAt time.Time `json:"sendAt"`
}

// Submit hands a message of the account to the engine to deliver as the
// identity, its recipients taken from its To, Cc and Bcc (the engine leaves
// Bcc out of what it delivers and keeps it in the account's copy), and on
// success applies onSuccess to the message, such as moving it from Drafts to
// Sent.
func (c *Client) Submit(ctx context.Context, accountID, identityID, emailID string, onSuccess map[string]any) (*Submission, error) {
	args := map[string]any{
		"accountId": accountID,
		"create":    map[string]any{"s": map[string]any{"identityId": identityID, "emailId": emailID}},
	}
	if onSuccess != nil {
		args["onSuccessUpdateEmail"] = map[string]any{"#s": onSuccess}
	}
	replies, err := c.do(ctx, call{"EmailSubmission/set", args, "s"})
	if err != nil {
		return nil, err
	}
	var res setResult
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, fmt.Errorf("mailhost: reading EmailSubmission/set: %w", err)
	}
	for _, e := range res.NotCreated {
		return nil, e.err("EmailSubmission/set")
	}
	raw, ok := res.Created["s"]
	if !ok {
		return nil, fmt.Errorf("mailhost: EmailSubmission/set made nothing")
	}
	var out Submission
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	// The update onSuccess asks for comes back as its own Email/set answer.
	for _, r := range replies[1:] {
		var upd setResult
		if json.Unmarshal(r.Args, &upd) == nil {
			for _, e := range upd.NotUpdated {
				return &out, e.err("Email/set")
			}
		}
	}
	return &out, nil
}

// RecentAddresses is the addresses an account recently wrote to or heard from:
// the From of its newest received messages and the To and Cc of its newest
// sent ones, newest first, at most limit messages read.
func (c *Client) RecentAddresses(ctx context.Context, accountID string, limit int) ([]MailAddress, error) {
	replies, err := c.do(ctx,
		call{"Email/query", map[string]any{
			"accountId": accountID,
			"sort":      []map[string]any{{"property": "receivedAt", "isAscending": false}},
			"limit":     limit,
		}, "q"},
		call{"Email/get", map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": []string{"from", "to", "cc", "keywords"},
		}, "g"},
	)
	if err != nil {
		return nil, err
	}
	var got struct {
		List []struct {
			From     []MailAddress   `json:"from"`
			To       []MailAddress   `json:"to"`
			Cc       []MailAddress   `json:"cc"`
			Keywords map[string]bool `json:"keywords"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[1].Args, &got); err != nil {
		return nil, err
	}
	var out []MailAddress
	for _, e := range got.List {
		// Spam's senders are nobody to offer, and a draft's addresses may be
		// half typed.
		if e.Keywords["$junk"] || e.Keywords["$draft"] {
			continue
		}
		out = append(out, e.From...)
		out = append(out, e.To...)
		out = append(out, e.Cc...)
	}
	return out, nil
}

// ImportEmail makes a message of the account from a whole RFC 5322 message
// already uploaded as blobID (JMAP Email/import), into the folders named,
// with the keywords given. It is how TeamUp writes a message whose MIME it
// shapes itself, such as an invitation's text/calendar part with its
// method, which Email/set has no way to say.
func (c *Client) ImportEmail(ctx context.Context, accountID, blobID string, mailboxIDs []string, keywords []string) (*Created, error) {
	return c.ImportEmailAt(ctx, accountID, blobID, mailboxIDs, keywords, time.Time{})
}

// MaxUploadBytes is the largest message TeamUp writes, imported ones
// included: the engine's largest upload (its default maxUploadSize) and
// largest attachment, which every person's own upload meets. The engine does
// not apply it to its recovery administrator, who holds unlimitedUploads
// (IE-3), so TeamUp applies it itself before it uploads.
const MaxUploadBytes = 50_000_000

// ImportEmailAt is ImportEmail with the time the message was received, as
// the mailbox it is brought from says (stage 10); a zero time leaves it to
// the engine's clock. An import runs no Sieve script, no spam filter and
// raises no event (IE-1); a full account answers ErrOverQuota (IE-2).
func (c *Client) ImportEmailAt(ctx context.Context, accountID, blobID string, mailboxIDs []string, keywords []string, receivedAt time.Time) (*Created, error) {
	boxes := map[string]bool{}
	for _, id := range mailboxIDs {
		boxes[id] = true
	}
	kw := map[string]bool{}
	for _, k := range keywords {
		kw[k] = true
	}
	email := map[string]any{"blobId": blobID, "mailboxIds": boxes, "keywords": kw}
	if !receivedAt.IsZero() {
		email["receivedAt"] = receivedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	replies, err := c.do(ctx, call{"Email/import", map[string]any{
		"accountId": accountID,
		"emails":    map[string]any{"i": email},
	}, "0"})
	if err != nil {
		return nil, err
	}
	var res setResult
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, fmt.Errorf("mailhost: reading Email/import: %w", err)
	}
	for _, e := range res.NotCreated {
		return nil, e.err("Email/import")
	}
	raw, ok := res.Created["i"]
	if !ok {
		return nil, fmt.Errorf("mailhost: Email/import made nothing")
	}
	var out Created
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
