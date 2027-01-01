// Package mailhost is TeamUp's client for the mail engine, Stalwart, and
// nothing else.
//
// Stalwart runs unmodified in its own container (ADR 0002). TeamUp drives it
// only over its HTTP API: management through JMAP methods in the
// urn:stalwart:jmap capability (x:Domain/set, x:Account/get and so on), mail
// through standard JMAP naming the account it acts for (ADR 0005), and the
// engine's events through signed webhooks (events.go).
//
// This package knows Stalwart's words and no TeamUp rule: who may do what is
// decided by the callers (internal/mailsetup, and the stages after it), so a
// later change of engine is contained here.
//
// It acts as one engine account, teamup-engine, which Stalwart knows as its
// recovery administrator (STALWART_RECOVERY_ADMIN=teamup-engine:<secret>), and
// signs in with HTTP Basic over the compose network only.
package mailhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// EngineUser is the account TeamUp signs in to the engine as.
const EngineUser = "teamup-engine"

// The capabilities every request names. urn:stalwart:jmap carries the x:
// management methods.
var using = []string{
	"urn:ietf:params:jmap:core",
	"urn:ietf:params:jmap:mail",
	"urn:ietf:params:jmap:submission",
	"urn:ietf:params:jmap:blob",
	"urn:ietf:params:jmap:vacationresponse",
	"urn:stalwart:jmap",
}

var (
	// ErrNotFound is an object the engine does not have.
	ErrNotFound = errors.New("mailhost: not found in the mail engine")
	// ErrUnavailable is an engine that cannot be reached or answers with a
	// server error. Callers keep their change and try again later.
	ErrUnavailable = errors.New("mailhost: the mail engine is unavailable")
	// ErrOverQuota is an account whose storage is full: the engine refused
	// to keep one more message in it (IE-2).
	ErrOverQuota = errors.New("mailhost: the account's storage is full")
)

// MethodError is a JMAP method or SetError the engine answered with, such as
// {"type": "objectIsLinked"}.
type MethodError struct {
	Method      string
	Type        string
	Description string
}

// Is makes an overQuota refusal match ErrOverQuota.
func (e *MethodError) Is(target error) bool {
	return target == ErrOverQuota && e.Type == "overQuota"
}

func (e *MethodError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("mailhost: %s: %s: %s", e.Method, e.Type, e.Description)
	}
	return fmt.Sprintf("mailhost: %s: %s", e.Method, e.Type)
}

// Client talks to one Stalwart.
type Client struct {
	url    string
	secret string
	http   *http.Client
	// listsLoaded says the engine was told to read its lookup lists again
	// since this client began (spam.go, applyTrustedDomains).
	listsLoaded atomic.Bool
}

// New is a client for the engine at url (such as http://stalwart:8080),
// signing in as teamup-engine with secret.
func New(url, secret string) *Client {
	return &Client{
		url:    strings.TrimSuffix(url, "/"),
		secret: secret,
		http:   &http.Client{Timeout: 30 * time.Second},
	}
}

// URL is where the engine is, for logs.
func (c *Client) URL() string { return c.url }

// Ready says whether the engine answers and is ready for work.
func (c *Client) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+"/healthz/ready", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: readiness answered %d", ErrUnavailable, resp.StatusCode)
	}
	return nil
}

// Ping is Ready, for the readiness probe.
func (c *Client) Ping(ctx context.Context) error { return c.Ready(ctx) }

// call is one method of a JMAP request.
type call struct {
	Name string
	Args any
	ID   string
}

func (m call) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{m.Name, m.Args, m.ID})
}

// reply is one method's response.
type reply struct {
	Name string
	Args json.RawMessage
	ID   string
}

func (r *reply) UnmarshalJSON(b []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	if len(parts) != 3 {
		return fmt.Errorf("mailhost: a method response has %d parts", len(parts))
	}
	if err := json.Unmarshal(parts[0], &r.Name); err != nil {
		return err
	}
	r.Args = parts[1]
	return json.Unmarshal(parts[2], &r.ID)
}

// do sends one JMAP request and answers its method responses in order. A
// method that answered "error" is returned as a *MethodError.
func (c *Client) do(ctx context.Context, calls ...call) ([]reply, error) {
	return c.doUsing(ctx, using, calls...)
}

// doUsing is do naming the capabilities given.
func (c *Client) doUsing(ctx context.Context, capabilities []string, calls ...call) ([]reply, error) {
	body, err := json.Marshal(map[string]any{"using": capabilities, "methodCalls": calls})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/jmap/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(EngineUser, c.secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: reading the answer: %v", ErrUnavailable, err)
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: %d %s", ErrUnavailable, resp.StatusCode, firstLine(raw))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mailhost: the engine answered %d: %s", resp.StatusCode, firstLine(raw))
	}
	var out struct {
		MethodResponses []reply `json:"methodResponses"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("mailhost: reading the answer: %w", err)
	}
	for i, r := range out.MethodResponses {
		if r.Name == "error" {
			var e struct {
				Type        string `json:"type"`
				Description string `json:"description"`
			}
			_ = json.Unmarshal(r.Args, &e)
			name := ""
			if i < len(calls) {
				name = calls[i].Name
			}
			return nil, &MethodError{Method: name, Type: e.Type, Description: e.Description}
		}
	}
	// A method can add a response of its own (EmailSubmission/set's
	// onSuccessDestroyEmail answers with an extra Email/set), never fewer.
	if len(out.MethodResponses) < len(calls) {
		return nil, fmt.Errorf("mailhost: %d calls got %d answers", len(calls), len(out.MethodResponses))
	}
	return out.MethodResponses, nil
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// setResult is the part of a /set answer this package reads.
type setResult struct {
	Created      map[string]json.RawMessage `json:"created"`
	Updated      map[string]json.RawMessage `json:"updated"`
	Destroyed    []string                   `json:"destroyed"`
	NotCreated   map[string]setError        `json:"notCreated"`
	NotUpdated   map[string]setError        `json:"notUpdated"`
	NotDestroyed map[string]setError        `json:"notDestroyed"`
}

type setError struct {
	Type             string `json:"type"`
	Description      string `json:"description"`
	ValidationErrors []struct {
		Type     string `json:"type"`
		Property string `json:"property"`
	} `json:"validationErrors"`
}

func (e setError) err(method string) error {
	if e.Type == "notFound" {
		return fmt.Errorf("%w: %s", ErrNotFound, method)
	}
	desc := e.Description
	for _, v := range e.ValidationErrors {
		desc = strings.TrimSpace(desc + " " + v.Property + ": " + v.Type)
	}
	return &MethodError{Method: method, Type: e.Type, Description: desc}
}

// set runs one /set and answers the created object's server-set fields, or
// the error of whatever it refused.
func (c *Client) set(ctx context.Context, method string, args map[string]any) (setResult, error) {
	replies, err := c.do(ctx, call{method, args, "0"})
	if err != nil {
		return setResult{}, err
	}
	var res setResult
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return setResult{}, fmt.Errorf("mailhost: reading %s: %w", method, err)
	}
	for _, e := range res.NotCreated {
		return res, e.err(method)
	}
	for _, e := range res.NotUpdated {
		return res, e.err(method)
	}
	for _, e := range res.NotDestroyed {
		return res, e.err(method)
	}
	return res, nil
}

// create makes one object and answers its id.
func (c *Client) create(ctx context.Context, typ string, obj map[string]any, accountID string) (string, json.RawMessage, error) {
	args := map[string]any{"create": map[string]any{"n": obj}}
	if accountID != "" {
		args["accountId"] = accountID
	}
	res, err := c.set(ctx, typ+"/set", args)
	if err != nil {
		return "", nil, err
	}
	raw, ok := res.Created["n"]
	if !ok {
		return "", nil, fmt.Errorf("mailhost: %s/set made nothing", typ)
	}
	var made struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &made); err != nil || made.ID == "" {
		return "", nil, fmt.Errorf("mailhost: %s/set answered no id", typ)
	}
	return made.ID, raw, nil
}

// update patches one object (a singleton's id is "singleton").
func (c *Client) update(ctx context.Context, typ, id string, patch map[string]any) error {
	_, err := c.set(ctx, typ+"/set", map[string]any{"update": map[string]any{id: patch}})
	return err
}

// destroy removes objects; one already gone is not an error.
func (c *Client) destroy(ctx context.Context, typ string, ids []string, accountID string) error {
	if len(ids) == 0 {
		return nil
	}
	args := map[string]any{"destroy": ids}
	if accountID != "" {
		args["accountId"] = accountID
	}
	_, err := c.set(ctx, typ+"/set", args)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// get reads objects as generic maps. Nil ids reads them all.
func (c *Client) get(ctx context.Context, typ string, ids []string, accountID string) ([]map[string]any, error) {
	args := map[string]any{"ids": ids}
	if accountID != "" {
		args["accountId"] = accountID
	}
	var list []map[string]any
	if err := c.getInto(ctx, typ, args, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (c *Client) getInto(ctx context.Context, typ string, args map[string]any, list any) error {
	replies, err := c.do(ctx, call{typ + "/get", args, "0"})
	if err != nil {
		return err
	}
	var res struct {
		List json.RawMessage `json:"list"`
	}
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return fmt.Errorf("mailhost: reading %s/get: %w", typ, err)
	}
	if len(res.List) == 0 {
		res.List = json.RawMessage("[]")
	}
	return json.Unmarshal(res.List, list)
}

// query answers the ids of the objects matching filter.
func (c *Client) query(ctx context.Context, typ string, filter map[string]any, accountID string) ([]string, error) {
	args := map[string]any{}
	if filter != nil {
		args["filter"] = filter
	}
	if accountID != "" {
		args["accountId"] = accountID
	}
	replies, err := c.do(ctx, call{typ + "/query", args, "0"})
	if err != nil {
		return nil, err
	}
	var res struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(replies[0].Args, &res); err != nil {
		return nil, fmt.Errorf("mailhost: reading %s/query: %w", typ, err)
	}
	return res.IDs, nil
}

// Singleton reads one of the engine's settings objects, such as x:Email, as
// a generic map. For tests that put the server's settings back afterwards.
func (c *Client) Singleton(ctx context.Context, typ string) (map[string]any, error) {
	list, err := c.get(ctx, typ, []string{"singleton"}, "")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, typ)
	}
	delete(list[0], "id")
	return list[0], nil
}

// SetSingleton patches one of the engine's settings objects and reloads the
// engine's settings, so the change takes effect at once.
func (c *Client) SetSingleton(ctx context.Context, typ string, patch map[string]any) error {
	if err := c.update(ctx, typ, "singleton", patch); err != nil {
		return err
	}
	return c.Reload(ctx)
}

// Reload asks the engine to read its settings again. A setting written
// through the API takes effect only after this; listeners need a restart.
func (c *Client) Reload(ctx context.Context) error {
	_, _, err := c.create(ctx, "x:Action", map[string]any{"@type": "ReloadSettings"}, "")
	return err
}

// ObjectIDs is the ids of every object of a type, such as x:WebHook. For
// tests that put the server's settings back afterwards.
func (c *Client) ObjectIDs(ctx context.Context, typ string) ([]string, error) {
	var list []struct {
		ID string `json:"id"`
	}
	if err := c.getInto(ctx, typ, map[string]any{"ids": nil, "properties": []string{"id"}}, &list); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, o := range list {
		out = append(out, o.ID)
	}
	return out, nil
}

// Destroy removes objects of a type; ones already gone are not an error.
func (c *Client) Destroy(ctx context.Context, typ string, ids []string) error {
	return c.destroy(ctx, typ, ids, "")
}
