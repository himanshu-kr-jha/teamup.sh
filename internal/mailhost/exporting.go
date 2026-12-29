package mailhost

import (
	"context"
	"encoding/json"
)

// What stage 10's export reads of each message of a folder: where its bytes
// are (the blob), its Message-ID, when it was received, its keywords and
// every folder it is in. The bytes themselves are read with Download.

var exportProperties = []string{"id", "blobId", "messageId", "receivedAt", "keywords", "mailboxIds"}

// ExportPage is up to limit messages of the folder from position on, oldest
// first, and how many the folder holds in all.
func (c *Client) ExportPage(ctx context.Context, accountID, folderID string, position, limit int) ([]Email, int, error) {
	replies, err := c.do(ctx,
		call{"Email/query", map[string]any{
			"accountId":      accountID,
			"filter":         map[string]any{"inMailbox": folderID},
			"sort":           []map[string]any{{"property": "receivedAt", "isAscending": true}},
			"position":       position,
			"limit":          limit,
			"calculateTotal": true,
		}, "q"},
		call{"Email/get", map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": exportProperties,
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
		List []Email `json:"list"`
	}
	if err := json.Unmarshal(replies[1].Args, &gr); err != nil {
		return nil, 0, err
	}
	return gr.List, qr.Total, nil
}
