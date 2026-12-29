package mailimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The source "Microsoft 365 through the organization's connection" (slice
// 10d, the spec's "Sources"): the organization's own single-tenant app with
// the application permission Mail.Read signs in with client credentials and
// reads each old mailbox through Graph: the folders, by well-known name for
// the standard ones, each folder's messages with delta queries (whose link
// is the folder's resumable cursor), and each message's MIME at $value.
// A 429 waits out its Retry-After; ten in a row pause the import an hour.

const (
	graphRoot      = "https://graph.microsoft.com"
	microsoftLogin = "https://login.microsoftonline.com"
	// GraphScope is the one scope a client credentials token asks for.
	GraphScope = "https://graph.microsoft.com/.default"
	// microsoftTopFolder is the folder custom folders go under.
	microsoftTopFolder = "Imported from Microsoft"
	// graphInFlight is the most requests to one mailbox at once (Graph
	// allows 4 per app and mailbox).
	graphInFlight = 4
	// graphThrottledInARow throttled answers in a row pause the import for
	// graphPause.
	graphThrottledInARow = 10
	graphPause           = time.Hour
	// graphPageSize is how many messages a delta page asks for.
	graphPageSize = 50
	// graphDefaultRetry is the wait when a 429 names none.
	graphDefaultRetry = 30 * time.Second
)

// Sentences of the Microsoft source.
const (
	SentenceMicrosoftKey = "Copy the tenant ID, the application ID and a client secret from the app registration in the Entra admin center."
	sentenceGraphDown    = "Could not reach Microsoft Graph."
)

// SentenceMicrosoftRefused is a client secret Microsoft would not take.
func SentenceMicrosoftRefused(address string) string {
	return "Microsoft refused the organization's connection for " + address + "; check the app registration in the Entra admin center."
}

// SentenceMicrosoftNoMailbox is an old address Graph would not read.
func SentenceMicrosoftNoMailbox(address string) string {
	return "Microsoft did not let the connection read " + address + "; check the address and the app's Mail.Read permission."
}

// SentenceMicrosoftLimit is the pause Microsoft's throttling makes.
func SentenceMicrosoftLimit(at time.Time) string {
	return "Paused by Microsoft's limits, continues at " + at.UTC().Format("15:04") + " UTC."
}

var (
	guidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	tenantPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,62}\.)*[A-Za-z0-9-]{1,63}$`)
)

// msKey is a Microsoft 365 connection's app registration.
type msKey struct {
	TenantID     string `json:"tenantId"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
}

// parseMicrosoftKey checks the tenant (a GUID or a domain), the
// application id (a GUID) and that a secret was given.
func parseMicrosoftKey(raw json.RawMessage) (*msKey, error) {
	var k msKey
	if err := json.Unmarshal(raw, &k); err != nil {
		return nil, bad(SentenceMicrosoftKey)
	}
	k.TenantID, k.ClientID, k.ClientSecret = strings.TrimSpace(k.TenantID), strings.TrimSpace(k.ClientID), strings.TrimSpace(k.ClientSecret)
	tenantOK := guidPattern.MatchString(k.TenantID) || tenantPattern.MatchString(k.TenantID)
	if len(k.TenantID) > 253 || !tenantOK || !guidPattern.MatchString(k.ClientID) || k.ClientSecret == "" || len(k.ClientSecret) > 512 {
		return nil, bad(SentenceMicrosoftKey)
	}
	return &k, nil
}

// graphClient reads one old mailbox through Graph.
type graphClient struct {
	s         *Service
	key       *msKey
	address   string
	token     string
	expires   time.Time
	sem       chan struct{}
	throttled int
}

func (s *Service) graph(key *msKey, address string) *graphClient {
	return &graphClient{s: s, key: key, address: address, sem: make(chan struct{}, graphInFlight)}
}

func (g *graphClient) root() string {
	if g.s.Endpoints.GraphURL != "" {
		return strings.TrimSuffix(g.s.Endpoints.GraphURL, "/")
	}
	return graphRoot
}

// user is the mailbox's Graph path.
func (g *graphClient) user() string {
	return g.root() + "/v1.0/users/" + url.PathEscape(g.address)
}

// ownLink is whether a link Graph gave (or the database kept) is Graph's.
func (g *graphClient) ownLink(link string) bool {
	return strings.HasPrefix(link, g.root()+"/v1.0/")
}

// signIn gets a token with the client credentials.
func (g *graphClient) signIn(ctx context.Context) error {
	login := microsoftLogin
	if g.s.Endpoints.MicrosoftLoginURL != "" {
		login = strings.TrimSuffix(g.s.Endpoints.MicrosoftLoginURL, "/")
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	now := g.s.Now()
	code, err := g.s.postForm(ctx, login+"/"+url.PathEscape(g.key.TenantID)+"/oauth2/v2.0/token", url.Values{
		"client_id": {g.key.ClientID}, "client_secret": {g.key.ClientSecret}, "scope": {GraphScope},
		"grant_type": {"client_credentials"}}, &out)
	switch {
	case err != nil:
		return &dialError{sentence: "Could not reach Microsoft to sign in.", err: err}
	case code == http.StatusBadRequest, code == http.StatusUnauthorized, code == http.StatusForbidden:
		return &sourceError{state: StateNeedsYou, sentence: SentenceMicrosoftRefused(g.address)}
	case code != http.StatusOK || out.AccessToken == "":
		return &dialError{sentence: "Could not reach Microsoft to sign in.", err: errors.New("the token endpoint answered " + http.StatusText(code))}
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	g.token, g.expires = out.AccessToken, now.Add(time.Duration(out.ExpiresIn)*time.Second)
	return nil
}

// graphStatus is a Graph answer that is neither a success nor a wait.
type graphStatus struct{ code int }

func (e *graphStatus) Error() string { return "Graph answered " + strconv.Itoa(e.code) }

// releasing gives the request's place back when its body is closed.
type releasing struct {
	io.ReadCloser
	release func()
}

func (r *releasing) Close() error {
	err := r.ReadCloser.Close()
	if r.release != nil {
		r.release()
		r.release = nil
	}
	return err
}

// get sends a GET to Graph and answers a 200's response, whose body the
// caller closes. At most graphInFlight are in flight; a 429 or 503 waits
// out its Retry-After, ten in a row pause the import; a 401 signs in again
// once.
func (g *graphClient) get(ctx context.Context, u string) (*http.Response, error) {
	renewed := false
	for {
		if g.token == "" || !g.s.Now().Before(g.expires.Add(-tokenRenewBefore)) {
			if err := g.signIn(ctx); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+g.token)
		req.Header.Set("Prefer", "odata.maxpagesize="+strconv.Itoa(graphPageSize))
		select {
		case g.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		release := func() { <-g.sem }
		resp, err := g.s.httpClient().Do(req)
		if err != nil {
			release()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &dialError{sentence: sentenceGraphDown, err: err}
		}
		if resp.StatusCode == http.StatusOK {
			g.throttled = 0
			resp.Body = &releasing{ReadCloser: resp.Body, release: release}
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		release()
		switch resp.StatusCode {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			g.throttled++
			if g.throttled >= graphThrottledInARow {
				at := g.s.Now().Add(graphPause)
				return nil, &sourceError{state: StatePaused, sentence: SentenceMicrosoftLimit(at), resumeAt: &at}
			}
			wait := graphDefaultRetry
			if n, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && n >= 0 {
				wait = min(time.Duration(n)*time.Second, 10*time.Minute)
			}
			if err := g.s.Sleep(ctx, wait); err != nil {
				return nil, err
			}
		case http.StatusUnauthorized:
			if renewed {
				return nil, &sourceError{state: StateNeedsYou, sentence: SentenceMicrosoftRefused(g.address)}
			}
			renewed, g.token = true, ""
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
			return nil, &graphStatus{code: resp.StatusCode}
		default:
			return nil, &dialError{sentence: sentenceGraphDown, err: &graphStatus{code: resp.StatusCode}}
		}
	}
}

// getJSON reads a Graph answer into out.
func (g *graphClient) getJSON(ctx context.Context, u string, out any) error {
	resp, err := g.get(ctx, u)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out); err != nil {
		return &dialError{sentence: sentenceGraphDown, err: err}
	}
	return nil
}

// graphFolder is a mailFolder as Graph answers it.
type graphFolder struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	ChildFolderCount int    `json:"childFolderCount"`
	TotalItemCount   int    `json:"totalItemCount"`
}

// msFolder is a folder an import reads: its cursor's row name, its role or
// its path under "Imported from Microsoft", and how many messages it holds.
type msFolder struct {
	id    string
	row   string
	role  string
	path  []string
	total int
}

// msRoles are the well-known folders with a role; msSkipped are never read.
var (
	msRoles   = map[string]string{"inbox": "inbox", "sentitems": "sent", "drafts": "drafts", "archive": "archive", "deleteditems": "trash"}
	msSkipped = []string{"junkemail", "outbox", "conversationhistory", "syncissues"}
)

// folders lists a folder list and all its pages.
func (g *graphClient) folders(ctx context.Context, u string) ([]graphFolder, error) {
	var out []graphFolder
	for u != "" {
		var page struct {
			Value []graphFolder `json:"value"`
			Next  string        `json:"@odata.nextLink"`
		}
		if err := g.getJSON(ctx, u, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Value...)
		u = ""
		if page.Next != "" && g.ownLink(page.Next) {
			u = page.Next
		}
	}
	return out, nil
}

// plan lists the mailbox's folders and says which are read and where each
// goes: the well-known ones to their roles, Junk and the like never,
// Deleted Items only when Trash is ticked, and the rest under "Imported
// from Microsoft" by their names.
func (g *graphClient) plan(ctx context.Context, opts Options) ([]msFolder, error) {
	top, err := g.folders(ctx, g.user()+"/mailFolders?$top=100")
	if err != nil {
		var gs *graphStatus
		if errors.As(err, &gs) {
			return nil, &sourceError{state: StateNeedsYou, sentence: SentenceMicrosoftNoMailbox(g.address)}
		}
		return nil, err
	}
	known := map[string]string{}
	for _, name := range append([]string{"inbox", "sentitems", "drafts", "archive", "deleteditems"}, msSkipped...) {
		var f graphFolder
		err := g.getJSON(ctx, g.user()+"/mailFolders/"+name+"?$select=id", &f)
		var gs *graphStatus
		switch {
		case errors.As(err, &gs):
			continue // the mailbox has no such folder
		case err != nil:
			return nil, err
		}
		known[f.ID] = name
	}
	var out []msFolder
	rows := map[string]bool{}
	var walk func(list []graphFolder, parent []string, role string) error
	walk = func(list []graphFolder, parent []string, role string) error {
		for _, f := range list {
			name := strings.TrimSpace(f.DisplayName)
			if name == "" {
				name = "Folder"
			}
			wk := known[f.ID]
			if wk != "" && slicesContains(msSkipped, wk) {
				continue
			}
			if wk == "deleteditems" && !opts.Trash {
				continue
			}
			path := append(append([]string{}, parent...), name)
			mf := msFolder{id: f.ID, total: f.TotalItemCount}
			switch {
			case role == "trash":
				mf.role = "trash" // all of Deleted Items goes to Trash
			case parent == nil && msRoles[wk] != "":
				mf.role = msRoles[wk]
			default:
				mf.path = append([]string{microsoftTopFolder}, path...)
			}
			mf.row = strings.Join(path, "/")
			for n := 2; rows[mf.row]; n++ {
				mf.row = strings.Join(path, "/") + " (" + strconv.Itoa(n) + ")"
			}
			rows[mf.row] = true
			out = append(out, mf)
			if f.ChildFolderCount > 0 {
				children, err := g.folders(ctx, g.user()+"/mailFolders/"+url.PathEscape(f.ID)+"/childFolders?$top=100")
				if err != nil {
					return err
				}
				childRole := ""
				if mf.role == "trash" {
					childRole = "trash"
				}
				if err := walk(children, path, childRole); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(top, nil, ""); err != nil {
		return nil, err
	}
	return out, nil
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// graphMessage is a message as a delta page lists it.
type graphMessage struct {
	ID       string          `json:"id"`
	Subject  string          `json:"subject"`
	Received time.Time       `json:"receivedDateTime"`
	IsRead   bool            `json:"isRead"`
	IsDraft  bool            `json:"isDraft"`
	Removed  json.RawMessage `json:"@removed"`
	Flag     struct {
		Status string `json:"flagStatus"`
	} `json:"flag"`
}

// runMicrosoft reads one old mailbox through the organization's connection.
func (s *Service) runMicrosoft(ctx context.Context, r *run) error {
	sec, err := s.connectionFor(ctx, r)
	if err != nil {
		return err
	}
	if sec.Microsoft == nil {
		return &sourceError{state: StateNeedsYou, sentence: SentenceConnectionRemoved}
	}
	g := s.graph(sec.Microsoft, r.address)
	list, err := g.plan(ctx, r.options)
	if err != nil {
		return err
	}
	if r.needsEstimate {
		count := 0
		for _, f := range list {
			count += f.total
		}
		if err := s.setEstimate(ctx, r, count, 0); err != nil {
			return err
		}
	}
	folders := &gmailFolders{s: s, accountID: r.accountID, cache: map[string]string{}}
	for _, f := range list {
		if err := s.readMicrosoftFolder(ctx, r, g, folders, f); err != nil {
			return err
		}
	}
	return nil
}

// readMicrosoftFolder writes what is new in one folder since its delta link.
// The link kept is the next page's, so a run stopped mid-way carries on from
// the page it was in; at the end it is the delta link, which Catch up reads.
func (s *Service) readMicrosoftFolder(ctx context.Context, r *run, g *graphClient, folders *gmailFolders, f msFolder) error {
	row, stored, err := s.microsoftRow(ctx, r, f)
	if err != nil {
		return err
	}
	target, err := folders.resolve(ctx, "ms:"+f.id, sourceFolder{role: f.role, path: f.path})
	if err != nil {
		return err
	}
	fresh := g.user() + "/mailFolders/" + url.PathEscape(f.id) + "/messages/delta?$select=subject,receivedDateTime,isRead,isDraft,flag"
	link := fresh
	if stored != nil && g.ownLink(*stored) {
		link = *stored
	}
	restarted := link == fresh
	for {
		var page struct {
			Value []graphMessage `json:"value"`
			Next  string         `json:"@odata.nextLink"`
			Delta string         `json:"@odata.deltaLink"`
		}
		if err := g.getJSON(ctx, link, &page); err != nil {
			var gs *graphStatus
			if !errors.As(err, &gs) || (gs.code != http.StatusNotFound && gs.code != http.StatusGone) {
				return err
			}
			if !restarted {
				// Graph no longer knows the cursor (410 for an expired delta
				// token): read the folder again from the start; the keys
				// keep anything from coming twice.
				restarted, link = true, fresh
				if _, err := s.db.Exec(ctx, `UPDATE mail_import_folders SET delta_link = NULL WHERE import_id = $1 AND source_name = $2`,
					r.id, row); err != nil {
					return err
				}
				continue
			}
			if gs.code == http.StatusNotFound {
				return nil // the folder went away since it was listed
			}
			return &dialError{sentence: sentenceGraphDown, err: err}
		}
		for _, m := range page.Value {
			if len(m.Removed) > 0 || m.ID == "" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.writeMicrosoft(ctx, r, g, row, target, m); err != nil {
				return err
			}
		}
		next := page.Next
		if next == "" {
			next = page.Delta
		}
		if next == "" || !g.ownLink(next) {
			return &dialError{sentence: sentenceGraphDown, err: fmt.Errorf("mailimport: no link to carry on from in %s", row)}
		}
		if _, err := s.db.Exec(ctx, `UPDATE mail_import_folders SET delta_link = $3, target_ids = ARRAY[$4::text]
			WHERE import_id = $1 AND source_name = $2`, r.id, row, next, target); err != nil {
			return err
		}
		if page.Next == "" {
			return nil
		}
		link = page.Next
	}
}

// microsoftRow is the cursor row of a Microsoft folder, found by its Graph
// id whatever the folder is called now; a folder seen for the first time
// gets a row under its name, or its name with " (2)" when another folder
// has that one.
func (s *Service) microsoftRow(ctx context.Context, r *run, f msFolder) (string, *string, error) {
	var row string
	var stored *string
	err := s.db.QueryRow(ctx, `SELECT source_name, delta_link FROM mail_import_folders WHERE import_id = $1 AND source_id = $2`,
		r.id, f.id).Scan(&row, &stored)
	if err == nil {
		return row, stored, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	base := f.row
	for n := 1; ; n++ {
		row = base
		if n > 1 {
			row = base + " (" + strconv.Itoa(n) + ")"
		}
		tag, err := s.db.Exec(ctx, `INSERT INTO mail_import_folders (import_id, source_name, source_id, target_ids) VALUES ($1, $2, $3, '{}')
			ON CONFLICT (import_id, source_name) DO NOTHING`, r.id, row, f.id)
		if err != nil {
			return "", nil, err
		}
		if tag.RowsAffected() == 1 {
			return row, nil, nil
		}
	}
}

// writeMicrosoft reads one message's MIME and writes it.
func (s *Service) writeMicrosoft(ctx context.Context, r *run, g *graphClient, row, target string, gm graphMessage) error {
	var keywords []string
	if gm.IsRead {
		keywords = append(keywords, "$seen")
	}
	if strings.EqualFold(gm.Flag.Status, "flagged") {
		keywords = append(keywords, "$flagged")
	}
	if gm.IsDraft {
		keywords = append(keywords, "$draft")
	}
	m := message{receivedAt: gm.Received, keywords: keywords, folder: row, targets: []string{target}}
	resp, err := g.value(ctx, gm.ID)
	if err != nil {
		var gs *graphStatus
		switch {
		case errors.As(err, &gs) && gs.code == http.StatusNotFound:
			return nil // deleted at the old side since it was listed
		case errors.Is(err, errGraphUnservable):
			// Listed with its subject, and the import goes on.
			m.unreadable, m.subject = true, cut(gm.Subject, subjectKept)
			return s.write(ctx, r, m)
		}
		return err
	}
	if resp.ContentLength > MaxMessageBytes {
		_ = resp.Body.Close()
		m.size, m.subject = resp.ContentLength, cut(gm.Subject, subjectKept)
		return s.write(ctx, r, m)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxMessageBytes+1))
	_ = resp.Body.Close()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &dialError{sentence: sentenceGraphDown, err: err}
	}
	m.raw, m.size = raw, int64(len(raw))
	if m.size > MaxMessageBytes {
		m.raw, m.subject = nil, cut(gm.Subject, subjectKept)
	}
	return s.write(ctx, r, m)
}

// graphValueTries is how often a message's $value that Graph fails to serve
// (a 5xx) is asked for before the message is listed as unreadable.
const graphValueTries = 3

var errGraphUnservable = errors.New("mailimport: Graph will not serve the message")

// value opens one message's MIME. errGraphUnservable is Graph refusing it
// (400 or 403), or failing it on every try.
func (g *graphClient) value(ctx context.Context, id string) (*http.Response, error) {
	u := g.user() + "/messages/" + url.PathEscape(id) + "/$value"
	for try := 1; ; try++ {
		resp, err := g.get(ctx, u)
		if err == nil {
			return resp, nil
		}
		var gs *graphStatus
		var de *dialError
		switch {
		case errors.As(err, &gs) && (gs.code == http.StatusBadRequest || gs.code == http.StatusForbidden):
			return nil, errGraphUnservable
		case errors.As(err, &de) && errors.As(de.err, &gs) && gs.code >= 500:
			if try >= graphValueTries {
				return nil, errGraphUnservable
			}
			if err := g.s.Sleep(ctx, time.Duration(try)*time.Second); err != nil {
				return nil, err
			}
		default:
			return nil, err
		}
	}
}

// checkMicrosoft reads an old mailbox's folders and counts, for the start
// screen and the connection's Test.
func (s *Service) checkMicrosoft(ctx context.Context, k *msKey, address string, opts Options) (*ConnectionCheck, error) {
	list, err := s.graph(k, address).plan(ctx, opts)
	if err != nil {
		return nil, err
	}
	check := &ConnectionCheck{OK: true, Folders: []CheckedFolder{}}
	for _, f := range list {
		check.Count += f.total
		check.Folders = append(check.Folders, CheckedFolder{Name: f.row, Count: f.total})
	}
	return check, nil
}
