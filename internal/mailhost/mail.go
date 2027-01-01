package mailhost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Mail over JMAP, acting for an account by naming its accountId in each
// request (ADR 0005). Stage 1 needs only enough to prove that this works
// (the facts tests) and to send the relay's test message; the stages that
// read and write mail in TeamUp's screens add the rest here.

// EmailSummary is the little about one message the facts tests read.
type EmailSummary struct {
	ID      string
	Subject string
	From    string
	Mailbox string // the role of a mailbox it is in, such as "inbox" or "junk"
}

// Emails is the messages in an account, newest first, at most limit.
func (c *Client) Emails(ctx context.Context, accountID string, limit int) ([]EmailSummary, error) {
	replies, err := c.do(ctx,
		call{"Mailbox/get", map[string]any{"accountId": accountID, "ids": nil, "properties": []string{"id", "role"}}, "m"},
		call{"Email/query", map[string]any{"accountId": accountID, "sort": []map[string]any{{"property": "receivedAt", "isAscending": false}}, "limit": limit}, "q"},
		call{"Email/get", map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": []string{"id", "subject", "from", "mailboxIds"},
		}, "g"},
	)
	if err != nil {
		return nil, err
	}
	var boxes struct {
		List []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[0].Args, &boxes); err != nil {
		return nil, err
	}
	role := map[string]string{}
	for _, b := range boxes.List {
		role[b.ID] = b.Role
	}
	var got struct {
		List []struct {
			ID      string `json:"id"`
			Subject string `json:"subject"`
			From    []struct {
				Email string `json:"email"`
			} `json:"from"`
			MailboxIDs map[string]bool `json:"mailboxIds"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[2].Args, &got); err != nil {
		return nil, err
	}
	out := make([]EmailSummary, 0, len(got.List))
	for _, e := range got.List {
		s := EmailSummary{ID: e.ID, Subject: e.Subject}
		if len(e.From) > 0 {
			s.From = e.From[0].Email
		}
		for id := range e.MailboxIDs {
			s.Mailbox = role[id]
		}
		out = append(out, s)
	}
	return out, nil
}

// Send writes a plain-text message from one of an account's own addresses
// and hands it to the engine to deliver, as that account.
func (c *Client) Send(ctx context.Context, accountID, from, to, subject, text string) error {
	replies, err := c.do(ctx,
		call{"Identity/get", map[string]any{"accountId": accountID, "ids": nil}, "i"},
		call{"Mailbox/get", map[string]any{"accountId": accountID, "ids": nil, "properties": []string{"id", "role"}}, "m"},
	)
	if err != nil {
		return err
	}
	var ids struct {
		List []struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[0].Args, &ids); err != nil {
		return err
	}
	identity := ""
	for _, i := range ids.List {
		if strings.EqualFold(i.Email, from) {
			identity = i.ID
		}
	}
	if identity == "" {
		return fmt.Errorf("mailhost: account %s cannot send as %s", accountID, from)
	}
	var boxes struct {
		List []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"list"`
	}
	if err := json.Unmarshal(replies[1].Args, &boxes); err != nil {
		return err
	}
	drafts := ""
	for _, b := range boxes.List {
		if b.Role == "drafts" {
			drafts = b.ID
		}
	}
	if drafts == "" {
		return fmt.Errorf("mailhost: account %s has no Drafts mailbox", accountID)
	}
	replies, err = c.do(ctx,
		call{"Email/set", map[string]any{"accountId": accountID, "create": map[string]any{"e": map[string]any{
			"mailboxIds": map[string]bool{drafts: true},
			"keywords":   map[string]bool{"$seen": true},
			"from":       []map[string]string{{"email": from}},
			"to":         []map[string]string{{"email": to}},
			"subject":    subject,
			"bodyValues": map[string]any{"t": map[string]any{"value": text}},
			"textBody":   []map[string]string{{"partId": "t", "type": "text/plain"}},
		}}}, "e"},
		call{"EmailSubmission/set", map[string]any{
			"accountId": accountID,
			"create":    map[string]any{"s": map[string]any{"identityId": identity, "emailId": "#e"}},
			// Nothing TeamUp sends this way is kept in the account.
			"onSuccessDestroyEmail": []string{"#s"},
		}, "s"},
	)
	if err != nil {
		return err
	}
	for i, method := range []string{"Email/set", "EmailSubmission/set"} {
		var res setResult
		if err := json.Unmarshal(replies[i].Args, &res); err != nil {
			return err
		}
		for _, e := range res.NotCreated {
			return e.err(method)
		}
	}
	return nil
}
