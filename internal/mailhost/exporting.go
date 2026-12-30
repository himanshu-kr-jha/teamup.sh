package mailhost

import (
	"context"
	"encoding/json"
)

// What stage 10's export reads of each message of a folder: where its bytes
// are (the blob), its Message-ID, when it was received, its keywords and
// every folder it is in. The bytes themselves are read with Download.
//
// A folder is listed first, by ids only, and the messages are read by those
// ids afterwards: reading a page of messages by position would skip one for
// each message deleted or moved meanwhile.

var exportProperties = []string{"id", "blobId", "messageId", "receivedAt", "keywords", "mailboxIds"}

// ExportIDs is up to limit ids of the folder's messages from position on,
// oldest first, how many the folder holds in all, and the state of the
// query, which changes when the folder does.
func (c *Client) ExportIDs(ctx context.Context, accountID, folderID string, position, limit int) (ids []string, total int, state string, err error) {
	replies, err := c.do(ctx, call{"Email/query", map[string]any{
		"accountId":      accountID,
		"filter":         map[string]any{"inMailbox": folderID},
		"sort":           []map[string]any{{"property": "receivedAt", "isAscending": true}},
		"position":       position,
		"limit":          limit,
		"calculateTotal": true,
	}, "q"})
	if err != nil {
		return nil, 0, "", err
	}
	var qr struct {
		IDs        []string `json:"ids"`
		Total      int      `json:"total"`
		QueryState string   `json:"queryState"`
	}
	if err := json.Unmarshal(replies[0].Args, &qr); err != nil {
		return nil, 0, "", err
	}
	return qr.IDs, qr.Total, qr.QueryState, nil
}

// ExportEmails is what an export reads of the messages with these ids. One
// that has gone since it was listed is left out.
func (c *Client) ExportEmails(ctx context.Context, accountID string, ids []string) ([]Email, error) {
	replies, err := c.do(ctx, call{"Email/get", map[string]any{
		"accountId":  accountID,
		"ids":        ids,
		"properties": exportProperties,
	}, "g"})
	if err != nil {
		return nil, err
	}
	var gr struct {
		List []Email `json:"list"`
	}
	if err := json.Unmarshal(replies[0].Args, &gr); err != nil {
		return nil, err
	}
	return gr.List, nil
}
