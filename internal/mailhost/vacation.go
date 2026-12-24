package mailhost

import (
	"context"
	"encoding/json"
	"time"
)

// Vacation is an account's automatic reply as a person sets it: the engine
// answers each sender once in a while (at most once in 7 days, never to
// mailing lists or bulk mail) between From and To, by its own clock. A zero
// time leaves that end open.
type Vacation struct {
	Enabled bool
	Subject string
	Text    string
	From    time.Time
	To      time.Time
}

// SetVacationWindow sets the account's whole vacation response (the
// account's own JMAP singleton), acting for the account. Turning it off
// keeps the words, so a later change finds them.
func (c *Client) SetVacationWindow(ctx context.Context, accountID string, v Vacation) error {
	date := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t.UTC().Format("2006-01-02T15:04:05Z")
	}
	replies, err := c.do(ctx, call{"VacationResponse/set", map[string]any{
		"accountId": accountID,
		"update": map[string]any{"singleton": map[string]any{
			"isEnabled": v.Enabled, "subject": v.Subject, "textBody": v.Text,
			"fromDate": date(v.From), "toDate": date(v.To),
		}},
	}, "v"})
	if err != nil {
		return err
	}
	var res struct {
		NotUpdated map[string]setError `json:"notUpdated"`
	}
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return err
	}
	for _, e := range res.NotUpdated {
		return e.err("VacationResponse/set")
	}
	return nil
}
