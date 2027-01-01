package mailhost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// What stage 8 asks of the engine for a leaver whose new mail is forwarded:
// a Sieve script of the account's own (JMAP Sieve, RFC 9661) that redirects a
// copy of each new message to the receiver and answers each sender once with
// the leaver's automatic reply.
//
// The engine runs one active script per account. Its vacation response is
// the generated script named "managed" (S-12); activating this script makes
// it the active one instead, so the leaver's own out-of-office (if any) stops
// while the forward runs, and the forward's own vacation command answers the
// senders. Removing the script leaves the account with no active script.

// LeaverScript is the name of the account's script while its mail is
// forwarded.
const LeaverScript = "teamup-leaver"

// sieveUsing is the capabilities a Sieve request names.
var sieveUsing = []string{"urn:ietf:params:jmap:core", "urn:ietf:params:jmap:sieve"}

// LeaverForward is what a leaver's account does with new mail: a copy goes to
// To, and each sender gets Text once in Days days.
type LeaverForward struct {
	To      string
	Subject string
	Text    string
	Days    int
}

// sieveString quotes s as a Sieve string.
func sieveString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// LeaverContents is the script for f.
func LeaverContents(f LeaverForward) string {
	days := f.Days
	if days < 1 {
		days = 1
	}
	var b strings.Builder
	b.WriteString("require [\"copy\", \"vacation\", \"spamtest\", \"relational\", \"comparator-i;ascii-numeric\"];\n")
	// Spam is kept, as the engine's own filter files it, never passed on
	// nor answered. Found against v1.3.1: the user script runs before the
	// filter's X-Spam-Status header is on the message, so a header test
	// passes spam on and answers spammers; the spamtest extension (RFC 3685)
	// sees the filter's verdict (a spam verdict scores 5 or more of 10).
	b.WriteString("if not spamtest :value \"ge\" :comparator \"i;ascii-numeric\" \"5\" {\n")
	fmt.Fprintf(&b, "  redirect :copy %s;\n", sieveString(f.To))
	fmt.Fprintf(&b, "  vacation :days %d :subject %s %s;\n", days, sieveString(f.Subject), sieveString(f.Text))
	b.WriteString("}\n")
	return b.String()
}

// sieveScript is a script as SieveScript/get answers it.
type sieveScript struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BlobID   string `json:"blobId"`
	IsActive bool   `json:"isActive"`
}

// sieveDo is do with the Sieve capability.
func (c *Client) sieveDo(ctx context.Context, method string, args map[string]any) (json.RawMessage, error) {
	replies, err := c.doUsing(ctx, sieveUsing, call{method, args, "0"})
	if err != nil {
		return nil, err
	}
	return replies[0].Args, nil
}

func (c *Client) sieveScripts(ctx context.Context, accountID string) ([]sieveScript, error) {
	raw, err := c.sieveDo(ctx, "SieveScript/get", map[string]any{"accountId": accountID, "ids": nil})
	if err != nil {
		return nil, err
	}
	var res struct {
		List []sieveScript `json:"list"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mailhost: reading SieveScript/get: %w", err)
	}
	return res.List, nil
}

func (c *Client) sieveSet(ctx context.Context, args map[string]any) (setResult, error) {
	raw, err := c.sieveDo(ctx, "SieveScript/set", args)
	if err != nil {
		return setResult{}, err
	}
	var res setResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return setResult{}, fmt.Errorf("mailhost: reading SieveScript/set: %w", err)
	}
	for _, e := range res.NotCreated {
		return res, e.err("SieveScript/set")
	}
	for _, e := range res.NotUpdated {
		return res, e.err("SieveScript/set")
	}
	for _, e := range res.NotDestroyed {
		return res, e.err("SieveScript/set")
	}
	return res, nil
}

// SetLeaverForward makes the account's active script forward and answer as f
// says, writing it again only when it differs; nil removes the script, so
// the account keeps its mail and does nothing else.
func (c *Client) SetLeaverForward(ctx context.Context, accountID string, f *LeaverForward) error {
	scripts, err := c.sieveScripts(ctx, accountID)
	if err != nil {
		return err
	}
	var have *sieveScript
	for i := range scripts {
		if scripts[i].Name == LeaverScript {
			have = &scripts[i]
		}
	}
	if f == nil {
		if have == nil {
			return nil
		}
		if have.IsActive {
			if _, err := c.sieveSet(ctx, map[string]any{"accountId": accountID, "onSuccessDeactivateScript": true}); err != nil {
				return err
			}
		}
		_, err := c.sieveSet(ctx, map[string]any{"accountId": accountID, "destroy": []string{have.ID}})
		return err
	}
	contents := LeaverContents(*f)
	if have != nil && have.IsActive {
		blob, err := c.Download(ctx, accountID, have.BlobID, LeaverScript, "application/sieve")
		if err == nil {
			raw, rerr := io.ReadAll(io.LimitReader(blob.Body, 64<<10))
			_ = blob.Body.Close()
			if rerr == nil && string(raw) == contents {
				return nil
			}
		}
	}
	up, err := c.Upload(ctx, accountID, strings.NewReader(contents), "application/sieve")
	if err != nil {
		return err
	}
	if have == nil {
		_, err = c.sieveSet(ctx, map[string]any{
			"accountId":               accountID,
			"create":                  map[string]any{"s": map[string]any{"name": LeaverScript, "blobId": up.BlobID}},
			"onSuccessActivateScript": "#s",
		})
		return err
	}
	_, err = c.sieveSet(ctx, map[string]any{
		"accountId":               accountID,
		"update":                  map[string]any{have.ID: map[string]any{"blobId": up.BlobID}},
		"onSuccessActivateScript": have.ID,
	})
	return err
}

// LeaverForwardActive says whether the account's leaver script is there and
// active.
func (c *Client) LeaverForwardActive(ctx context.Context, accountID string) (bool, error) {
	scripts, err := c.sieveScripts(ctx, accountID)
	if err != nil {
		return false, err
	}
	for _, s := range scripts {
		if s.Name == LeaverScript {
			return s.IsActive, nil
		}
	}
	return false, nil
}
