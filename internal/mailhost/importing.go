package mailhost

import (
	"context"
	"encoding/json"
	"time"
)

// What stage 10's importer reads of the messages already in an account: just
// enough to tell whether a message it is bringing is one of them.

// KeyFields is what a message's import key is made of, as the engine has it:
// its Message-ID (without angle brackets) and its Date header as written.
type KeyFields struct {
	ID         string    `json:"id"`
	MessageID  []string  `json:"messageId"`
	DateHeader *string   `json:"header:Date"`
	Size       int64     `json:"size"`
	ReceivedAt time.Time `json:"receivedAt"`
}

var keyProperties = []string{"id", "messageId", "header:Date", "size", "receivedAt"}

// KeyFieldsPage is up to limit messages matching filter from position on,
// oldest first, and how many match in all.
func (c *Client) KeyFieldsPage(ctx context.Context, accountID string, filter map[string]any, position, limit int) ([]KeyFields, int, error) {
	q := map[string]any{
		"accountId":      accountID,
		"sort":           []map[string]any{{"property": "receivedAt", "isAscending": true}},
		"position":       position,
		"limit":          limit,
		"calculateTotal": true,
	}
	if filter != nil {
		q["filter"] = filter
	}
	replies, err := c.do(ctx,
		call{"Email/query", q, "q"},
		call{"Email/get", map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": keyProperties,
		}, "g"})
	if err != nil {
		return nil, 0, err
	}
	var qr struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(replies[0].Args, &qr); err != nil {
		return nil, 0, err
	}
	var gr struct {
		List []KeyFields `json:"list"`
	}
	if err := json.Unmarshal(replies[1].Args, &gr); err != nil {
		return nil, 0, err
	}
	return gr.List, qr.Total, nil
}

// ReceivedWithin is the messages of the account received in the second at
// at (IE-4: Email/query with after and before one second apart), with their
// key fields.
func (c *Client) ReceivedWithin(ctx context.Context, accountID string, at time.Time) ([]KeyFields, error) {
	at = at.UTC().Truncate(time.Second)
	list, _, err := c.KeyFieldsPage(ctx, accountID, map[string]any{
		"after":  at.Format(time.RFC3339),
		"before": at.Add(time.Second).Format(time.RFC3339),
	}, 0, 50)
	return list, err
}
