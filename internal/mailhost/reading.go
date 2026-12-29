package mailhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Reading a person's mail over JMAP (stage 3): folders, conversations,
// messages with their bodies and attachments, keywords, moves, and the raw
// bytes of a message or an attachment. Every call names the account it acts
// for; who may act for which account is decided by the callers.

// Folder is one of an account's JMAP mailboxes.
type Folder struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Role          string `json:"role"`
	TotalEmails   int    `json:"totalEmails"`
	UnreadEmails  int    `json:"unreadEmails"`
	TotalThreads  int    `json:"totalThreads"`
	UnreadThreads int    `json:"unreadThreads"`
	// ParentID is the folder it is inside, "" at the top.
	ParentID string `json:"-"`
}

// Folders is every mailbox of an account.
func (c *Client) Folders(ctx context.Context, accountID string) ([]Folder, error) {
	var list []struct {
		Folder
		Role     *string `json:"role"`
		ParentID *string `json:"parentId"`
	}
	err := c.getInto(ctx, "Mailbox", map[string]any{
		"accountId":  accountID,
		"ids":        nil,
		"properties": []string{"id", "name", "role", "parentId", "totalEmails", "unreadEmails", "totalThreads", "unreadThreads"},
	}, &list)
	if err != nil {
		return nil, err
	}
	out := make([]Folder, 0, len(list))
	for _, f := range list {
		if f.Role != nil {
			f.Folder.Role = *f.Role
		}
		if f.ParentID != nil {
			f.Folder.ParentID = *f.ParentID
		}
		out = append(out, f.Folder)
	}
	return out, nil
}

// MakeFolder makes a top-level mailbox with a role, such as "archive", and
// answers its id.
func (c *Client) MakeFolder(ctx context.Context, accountID, name, role string) (string, error) {
	id, _, err := c.create(ctx, "Mailbox", map[string]any{"name": name, "role": role}, accountID)
	return id, err
}

// MakeFolderUnder makes a mailbox with no role named name inside the mailbox
// parentID (at the top when it is empty), and answers its id. Stage 10 makes
// the folders an import brings, such as "Imported from Gmail/Work".
func (c *Client) MakeFolderUnder(ctx context.Context, accountID, name, parentID string) (string, error) {
	var parent any
	if parentID != "" {
		parent = parentID
	}
	id, _, err := c.create(ctx, "Mailbox", map[string]any{"name": name, "parentId": parent}, accountID)
	return id, err
}

// SetFolderRole gives an existing mailbox a role, such as "archive" for an
// Archive folder a mail app made without one.
func (c *Client) SetFolderRole(ctx context.Context, accountID, id, role string) error {
	_, err := c.set(ctx, "Mailbox/set", map[string]any{"accountId": accountID, "update": map[string]any{id: map[string]any{"role": role}}})
	return err
}

// MailAddress is a name and an address, as JMAP writes them.
type MailAddress struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// BodyPart is one part of a message: an attachment, or a part of its text.
type BodyPart struct {
	PartID      string `json:"partId"`
	BlobID      string `json:"blobId"`
	Size        int64  `json:"size"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Disposition string `json:"disposition"`
	Cid         string `json:"cid"`
}

// Email is a message as the screens read it. The body fields are filled
// only by EmailBodies.
type Email struct {
	ID         string          `json:"id"`
	ThreadID   string          `json:"threadId"`
	BlobID     string          `json:"blobId"`
	MailboxIDs map[string]bool `json:"mailboxIds"`
	Keywords   map[string]bool `json:"keywords"`
	Size       int64           `json:"size"`
	ReceivedAt time.Time       `json:"receivedAt"`
	SentAt     *time.Time      `json:"sentAt"`
	MessageID  []string        `json:"messageId"`
	From       []MailAddress   `json:"from"`
	To         []MailAddress   `json:"to"`
	Cc         []MailAddress   `json:"cc"`
	// Sender is who sent it for From, when that is somebody else (a
	// delegate).
	Sender        []MailAddress `json:"sender"`
	Subject       string        `json:"subject"`
	Preview       string        `json:"preview"`
	HasAttachment bool          `json:"hasAttachment"`
	// AuthResults and Received are the Authentication-Results and Received
	// headers, top first, read only by EmailHeadsAuth and EmailBodies.
	AuthResults []string `json:"header:Authentication-Results:asText:all"`
	Received    []string `json:"header:Received:all"`
	// LastReceived is one Received header, when there is any: whether the
	// message came over SMTP at all, read by EmailVouching.
	LastReceived *string `json:"header:Received"`

	HTMLBody    []BodyPart `json:"htmlBody"`
	TextBody    []BodyPart `json:"textBody"`
	Attachments []BodyPart `json:"attachments"`
	BodyValues  map[string]struct {
		Value       string `json:"value"`
		IsTruncated bool   `json:"isTruncated"`
	} `json:"bodyValues"`
}

// KeywordImported marks a message brought into a mailbox from elsewhere
// (stage 10): whatever its headers say, the engine took it from nobody, so
// it never vouches for its sender.
const KeywordImported = "$teamup-imported"

// Seen says whether the message has been read.
func (e *Email) Seen() bool { return e.Keywords["$seen"] }

var headProperties = []string{
	"id", "threadId", "blobId", "mailboxIds", "keywords", "size", "receivedAt", "sentAt",
	"messageId", "from", "sender", "to", "cc", "subject", "preview", "hasAttachment",
}

// authProperties are the headers that say how a message reached the engine.
var authProperties = []string{"header:Authentication-Results:asText:all", "header:Received:all"}

// EmailHeadsAuth is EmailHeads with the headers that say how each message
// reached the engine.
func (c *Client) EmailHeadsAuth(ctx context.Context, accountID string, ids []string) ([]Email, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	props := append(append([]string{}, headProperties...), authProperties...)
	var list []Email
	err := c.getInto(ctx, "Email", map[string]any{"accountId": accountID, "ids": ids, "properties": props}, &list)
	return list, err
}

// EmailVouching reads only what says whether the engine vouches for each
// message's sender: its From, its keywords, its Authentication-Results and
// whether it has a Received header at all.
func (c *Client) EmailVouching(ctx context.Context, accountID string, ids []string) ([]Email, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var list []Email
	err := c.getInto(ctx, "Email", map[string]any{"accountId": accountID, "ids": ids,
		"properties": []string{"id", "from", "keywords", "header:Authentication-Results:asText:all", "header:Received"}}, &list)
	return list, err
}

// maxBodyValue is the most of each text part read; a longer one is cut.
const maxBodyValue = 4 << 20

// EmailHeads reads messages without their bodies. Ids the engine does not have
// are left out.
func (c *Client) EmailHeads(ctx context.Context, accountID string, ids []string) ([]Email, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var list []Email
	err := c.getInto(ctx, "Email", map[string]any{"accountId": accountID, "ids": ids, "properties": headProperties}, &list)
	return list, err
}

// EmailBodies reads messages with their text, HTML and attachments.
func (c *Client) EmailBodies(ctx context.Context, accountID string, ids []string) ([]Email, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	props := append(append([]string{}, headProperties...), "htmlBody", "textBody", "attachments", "bodyValues")
	props = append(props, authProperties...)
	var list []Email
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

// ErrAnchorGone is a page asked for after a message that is no longer in
// the list.
var ErrAnchorGone = errors.New("mailhost: the message the page starts after is gone")

// ConversationPage is one page of a folder's conversations: the newest
// message of each, newest first.
type ConversationPage struct {
	Newest []Email
	// More says whether another page follows.
	More bool
}

// Conversations is up to limit conversations matching filter (a JMAP
// Email/query filter), each by its newest matching message, newest first,
// starting after the message after, or else at position.
func (c *Client) Conversations(ctx context.Context, accountID string, filter map[string]any, after string, position, limit int) (*ConversationPage, error) {
	q := map[string]any{
		"accountId":       accountID,
		"filter":          filter,
		"sort":            []map[string]any{{"property": "receivedAt", "isAscending": false}},
		"collapseThreads": true,
		"limit":           limit + 1,
	}
	if after != "" {
		q["anchor"] = after
		q["anchorOffset"] = 1
	} else if position > 0 {
		q["position"] = position
	}
	replies, err := c.do(ctx,
		call{"Email/query", q, "q"},
		call{"Email/get", map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": headProperties,
		}, "g"},
	)
	if err != nil {
		var me *MethodError
		if errors.As(err, &me) && me.Type == "anchorNotFound" {
			return nil, ErrAnchorGone
		}
		return nil, err
	}
	var ids struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(replies[0].Args, &ids); err != nil {
		return nil, err
	}
	var got struct {
		List []Email `json:"list"`
	}
	if err := json.Unmarshal(replies[1].Args, &got); err != nil {
		return nil, err
	}
	byID := map[string]Email{}
	for _, e := range got.List {
		byID[e.ID] = e
	}
	page := &ConversationPage{}
	for _, id := range ids.IDs {
		if e, ok := byID[id]; ok {
			page.Newest = append(page.Newest, e)
		}
	}
	if len(page.Newest) > limit {
		page.Newest, page.More = page.Newest[:limit], true
	}
	return page, nil
}

// ThreadEmailIDs is the message ids of each thread, oldest first.
func (c *Client) ThreadEmailIDs(ctx context.Context, accountID string, threadIDs []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(threadIDs) == 0 {
		return out, nil
	}
	var list []struct {
		ID       string   `json:"id"`
		EmailIDs []string `json:"emailIds"`
	}
	if err := c.getInto(ctx, "Thread", map[string]any{"accountId": accountID, "ids": threadIDs}, &list); err != nil {
		return nil, err
	}
	for _, t := range list {
		out[t.ID] = t.EmailIDs
	}
	return out, nil
}

// EmailIDs is the ids of up to limit messages matching filter, newest first.
func (c *Client) EmailIDs(ctx context.Context, accountID string, filter map[string]any, limit int) ([]string, error) {
	replies, err := c.do(ctx, call{"Email/query", map[string]any{
		"accountId": accountID,
		"filter":    filter,
		"sort":      []map[string]any{{"property": "receivedAt", "isAscending": false}},
		"limit":     limit,
	}, "q"})
	if err != nil {
		return nil, err
	}
	var res struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, err
	}
	return res.IDs, nil
}

// UpdateEmails applies one patch (JMAP patch paths, such as "keywords/$seen")
// to each message.
func (c *Client) UpdateEmails(ctx context.Context, accountID string, ids []string, patch map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	update := map[string]any{}
	for _, id := range ids {
		update[id] = patch
	}
	_, err := c.set(ctx, "Email/set", map[string]any{"accountId": accountID, "update": update})
	return err
}

// UpdateEach applies each message's own patch and answers the ids the engine
// changed. A message it no longer has is skipped rather than failing the
// rest; any other refusal is an error.
func (c *Client) UpdateEach(ctx context.Context, accountID string, patches map[string]map[string]any) ([]string, error) {
	if len(patches) == 0 {
		return nil, nil
	}
	update := map[string]any{}
	for id, p := range patches {
		update[id] = p
	}
	replies, err := c.do(ctx, call{"Email/set", map[string]any{"accountId": accountID, "update": update}, "0"})
	if err != nil {
		return nil, err
	}
	var res setResult
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, fmt.Errorf("mailhost: reading Email/set: %w", err)
	}
	done := make([]string, 0, len(res.Updated))
	for id := range res.Updated {
		done = append(done, id)
	}
	for _, e := range res.NotUpdated {
		if e.Type != "notFound" {
			return done, e.err("Email/set")
		}
	}
	return done, nil
}

// FindByMessageID is the message whose Message-ID is messageID among the
// account's newest scan messages, or nil. The engine's Email/query does not
// filter on Message-ID, so the newest are read, their ids and Message-IDs
// only.
func (c *Client) FindByMessageID(ctx context.Context, accountID, messageID string, scan int) (string, error) {
	want := strings.Trim(strings.TrimSpace(messageID), "<>")
	replies, err := c.do(ctx,
		call{"Email/query", map[string]any{
			"accountId": accountID,
			"sort":      []map[string]any{{"property": "receivedAt", "isAscending": false}},
			"limit":     scan,
		}, "q"},
		call{"Email/get", map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": []string{"id", "messageId"},
		}, "g"},
	)
	if err != nil {
		return "", err
	}
	var got struct {
		List []struct {
			ID        string   `json:"id"`
			MessageID []string `json:"messageId"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[1].Args, &got); err != nil {
		return "", err
	}
	for _, e := range got.List {
		for _, m := range e.MessageID {
			if want != "" && strings.EqualFold(m, want) {
				return e.ID, nil
			}
		}
	}
	return "", nil
}

// DestroyEmails deletes messages for good.
func (c *Client) DestroyEmails(ctx context.Context, accountID string, ids []string) error {
	return c.destroy(ctx, "Email", ids, accountID)
}

// Blob is the bytes of a message or an attachment, streamed from the engine.
type Blob struct {
	Body io.ReadCloser
	Type string
	Size int64
}

// Download streams a blob of an account.
func (c *Client) Download(ctx context.Context, accountID, blobID, name, typ string) (*Blob, error) {
	if name == "" {
		name = "file"
	}
	if typ == "" {
		typ = "application/octet-stream"
	}
	u := fmt.Sprintf("%s/jmap/download/%s/%s/%s?accept=%s", c.url,
		url.PathEscape(accountID), url.PathEscape(blobID), url.PathEscape(name), url.QueryEscape(typ))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(EngineUser, c.secret)
	// A large attachment takes longer than the client's timeout for
	// ordinary answers; the caller's context bounds it.
	resp, err := (&http.Client{Transport: c.http.Transport}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return &Blob{Body: resp.Body, Type: resp.Header.Get("Content-Type"), Size: resp.ContentLength}, nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		_ = resp.Body.Close()
		return nil, ErrNotFound
	case resp.StatusCode >= 500:
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: download answered %d", ErrUnavailable, resp.StatusCode)
	default:
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("mailhost: download answered %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
}

// BlobHead is the first n bytes of a blob, or all of it when shorter: enough
// to tell what a file really is.
func (c *Client) BlobHead(ctx context.Context, accountID, blobID string, n int) ([]byte, error) {
	u := fmt.Sprintf("%s/jmap/download/%s/%s/head?accept=application/octet-stream", c.url, url.PathEscape(accountID), url.PathEscape(blobID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(EngineUser, c.secret)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", n-1))
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent:
		return io.ReadAll(io.LimitReader(resp.Body, int64(n)))
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		return nil, ErrNotFound
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("%w: download answered %d", ErrUnavailable, resp.StatusCode)
	}
	return nil, fmt.Errorf("mailhost: download answered %d", resp.StatusCode)
}
