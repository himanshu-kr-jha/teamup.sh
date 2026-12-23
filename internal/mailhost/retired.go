package mailhost

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// What stage 5 asks of the engine for addresses that are no longer in use
// (a deleted team's) and for the automatic reply of noreply@.
//
// Found against v1.3.1: a Sieve script the engine runs at the RCPT stage
// (x:SieveSystemScript, named by x:MtaStageRcpt.script) may `reject` a
// recipient with a sentence of its own, and the sender sees exactly that
// sentence ("503 5.5.3 This address is no longer in use."), before the engine
// looks the recipient up. One script holds every retired address.

// RetiredScript is the name of the system script that refuses retired
// addresses.
const RetiredScript = "teamup-retired"

// RetiredSentence is what the sender is told.
const RetiredSentence = "This address is no longer in use."

var quoted = regexp.MustCompile(`"([^"]+)"`)

func retiredContents(addresses []string) string {
	var b strings.Builder
	b.WriteString("require [\"envelope\", \"reject\"];\n")
	if len(addresses) > 0 {
		b.WriteString("if envelope :is \"to\" [\n")
		for i, a := range addresses {
			sep := ","
			if i == len(addresses)-1 {
				sep = ""
			}
			fmt.Fprintf(&b, "  %q%s\n", a, sep)
		}
		fmt.Fprintf(&b, "] {\n  reject %q;\n}\n", RetiredSentence)
	}
	return b.String()
}

// retiredIn is the addresses a script's text refuses, as written by
// retiredContents.
func retiredIn(contents string) []string {
	i := strings.Index(contents, "[\n")
	j := strings.Index(contents, "] {")
	if i < 0 || j < i {
		return nil
	}
	var out []string
	for _, m := range quoted.FindAllStringSubmatch(contents[i:j], -1) {
		out = append(out, m[1])
	}
	return out
}

// SetRetired makes the engine refuse the addresses in add with
// RetiredSentence, and stop refusing the ones in remove. Addresses already
// refused stay refused, so changes from two servers or two tests never undo
// one another. The script is made and switched on the first time.
func (c *Client) SetRetired(ctx context.Context, add, remove []string) error {
	var scripts []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Contents string `json:"contents"`
		IsActive bool   `json:"isActive"`
	}
	if err := c.getInto(ctx, "x:SieveSystemScript", map[string]any{"ids": nil}, &scripts); err != nil {
		return err
	}
	id, have, active := "", []string{}, false
	for _, s := range scripts {
		if s.Name == RetiredScript {
			id, have, active = s.ID, retiredIn(s.Contents), s.IsActive
		}
	}
	set := map[string]bool{}
	for _, a := range have {
		set[strings.ToLower(a)] = true
	}
	for _, a := range add {
		set[strings.ToLower(a)] = true
	}
	for _, a := range remove {
		delete(set, strings.ToLower(a))
	}
	want := make([]string, 0, len(set))
	for a := range set {
		want = append(want, a)
	}
	sort.Strings(want)
	switch {
	case id == "":
		var err error
		id, _, err = c.create(ctx, "x:SieveSystemScript", map[string]any{
			"name": RetiredScript, "contents": retiredContents(want), "isActive": true,
			"description": "Addresses TeamUp refuses: a deleted team's.",
		}, "")
		if err != nil {
			return err
		}
	case !slices.Equal(want, have) || !active:
		if err := c.update(ctx, "x:SieveSystemScript", id, map[string]any{"contents": retiredContents(want), "isActive": true}); err != nil {
			return err
		}
	}
	rcpt, err := c.Singleton(ctx, "x:MtaStageRcpt")
	if err != nil {
		return err
	}
	expr := "'" + RetiredScript + "'"
	if cur, _ := rcpt["script"].(map[string]any); fmt.Sprint(cur["else"]) != expr {
		return c.SetSingleton(ctx, "x:MtaStageRcpt", map[string]any{"script": map[string]any{"match": map[string]any{}, "else": expr}})
	}
	return c.Reload(ctx)
}

// RetiredAddresses is what the engine refuses now.
func (c *Client) RetiredAddresses(ctx context.Context) ([]string, error) {
	var scripts []struct {
		Name     string `json:"name"`
		Contents string `json:"contents"`
	}
	if err := c.getInto(ctx, "x:SieveSystemScript", map[string]any{"ids": nil}, &scripts); err != nil {
		return nil, err
	}
	for _, s := range scripts {
		if s.Name == RetiredScript {
			return retiredIn(s.Contents), nil
		}
	}
	return nil, nil
}

// SetVacation turns on an account's automatic reply: the engine answers each
// sender once, with subject and text, whenever mail arrives. It acts for the
// account (the vacation response is the account's own JMAP object).
func (c *Client) SetVacation(ctx context.Context, accountID, subject, text string) error {
	replies, err := c.do(ctx, call{"VacationResponse/set", map[string]any{
		"accountId": accountID,
		"update": map[string]any{"singleton": map[string]any{
			"isEnabled": true, "subject": subject, "textBody": text, "fromDate": nil, "toDate": nil,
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
