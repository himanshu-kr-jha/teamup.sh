// Package graphtest is a fake of Microsoft's identity platform and of the
// Microsoft Graph mail routes TeamUp calls, for the stage 10 tests (slice
// 10d): the client credentials token, mailFolders by id and by well-known
// name with their child folders, messages/delta in pages with
// @odata.nextLink and @odata.deltaLink, and each message's MIME at $value.
// Knobs answer 429 with Retry-After, refuse the secret, and count the
// requests in flight.
package graphtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test app registration.
const (
	Tenant   = "11111111-2222-3333-4444-555555555555"
	ClientID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	Secret   = "test~client~secret~0123456789"
	// Scope is the one scope a client credentials request may ask for.
	Scope = "https://graph.microsoft.com/.default"
	// User is the old mailbox the fake holds.
	User = "asha.old@old-org.test"
)

// Folder is one mail folder.
type Folder struct {
	ID, Name, Parent, WellKnown string
	msgs                        []Message
}

// Message is one message in a folder.
type Message struct {
	ID       string
	Raw      []byte
	Received time.Time
	IsRead   bool
	Flagged  bool
	Subject  string
}

// Server is a running fake: identity platform and Graph on one address.
type Server struct {
	// URL is the base of both: tokens at URL/<tenant>/oauth2/v2.0/token,
	// Graph at URL/v1.0/.
	URL string
	// Client trusts its certificate.
	Client *http.Client

	mu        sync.Mutex
	secret    string
	users     map[string]bool
	folders   []*Folder
	tokens    map[string]bool
	n         int
	page      int
	throttle  int
	retry     string
	inFlight  int
	maxFlight int
	requests  []string
	tokenAsks []url.Values
	// tokenCode, when set, answers every delta request that carries a
	// token with it, as Graph answers 410 for a delta token it has dropped.
	tokenCode int
	// failValue answers a message's $value with the code it names.
	failValue map[string]int
}

// Start runs a fake until the test ends, with the standard folders of a
// Microsoft 365 mailbox and User's mailbox.
func Start(t testing.TB) *Server {
	t.Helper()
	s := &Server{secret: Secret, users: map[string]bool{User: true}, tokens: map[string]bool{}, page: 2}
	for _, f := range [][2]string{{"inbox", "Inbox"}, {"sentitems", "Sent Items"}, {"drafts", "Drafts"},
		{"archive", "Archive"}, {"deleteditems", "Deleted Items"}, {"junkemail", "Junk Email"}, {"outbox", "Outbox"}} {
		s.folders = append(s.folders, &Folder{ID: "folder-" + f[0], Name: f[1], WellKnown: f[0]})
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	s.URL, s.Client = srv.URL, srv.Client()
	return s
}

// AddUser adds another old mailbox (they all hold the same folders).
func (s *Server) AddUser(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[strings.ToLower(address)] = true
}

// AddFolder makes a folder under parent (an id, or "" for the top) and
// answers its id.
func (s *Server) AddFolder(parent, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := fmt.Sprintf("folder-%d-%s", len(s.folders), strings.ToLower(strings.ReplaceAll(name, " ", "")))
	s.folders = append(s.folders, &Folder{ID: id, Name: name, Parent: parent})
	return id
}

// Add puts a message in a folder (an id or a well-known name) and answers
// its id.
func (s *Server) Add(folder string, m Message) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.folder(folder)
	s.n++
	m.ID = fmt.Sprintf("AAMkAG-%d==", s.n)
	f.msgs = append(f.msgs, m)
	return m.ID
}

// RenameFolder gives a folder (an id) a new display name.
func (s *Server) RenameFolder(id, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folder(id).Name = name
}

// RefuseTokens answers every delta request that carries a token with code
// (410 for a delta token Graph has dropped, 404 for one it no longer
// knows); 0 takes them again.
func (s *Server) RefuseTokens(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenCode = code
}

// FailValue answers the $value of a message (an id) with code every time.
func (s *Server) FailValue(id string, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failValue == nil {
		s.failValue = map[string]int{}
	}
	s.failValue[id] = code
}

// SetSecret changes the client secret it takes.
func (s *Server) SetSecret(secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secret = secret
}

// SetPageSize sets how many messages a delta page holds.
func (s *Server) SetPageSize(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.page = n
}

// Throttle answers the next n Graph requests 429 with Retry-After.
func (s *Server) Throttle(n int, retryAfter string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.throttle, s.retry = n, retryAfter
}

// MaxInFlight is the most Graph requests it ever had at once.
func (s *Server) MaxInFlight() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxFlight
}

// Requests is every Graph request's path and query, in order.
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// ResetRequests forgets the requests so far.
func (s *Server) ResetRequests() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = nil
}

// TokenAsks is every token request's form, in order.
func (s *Server) TokenAsks() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]url.Values(nil), s.tokenAsks...)
}

func (s *Server) folder(idOrName string) *Folder {
	for _, f := range s.folders {
		if f.ID == idOrName || (f.WellKnown != "" && strings.EqualFold(f.WellKnown, idOrName)) {
			return f
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func graphError(w http.ResponseWriter, code int, c, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]string{"code": c, "message": msg}})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
		s.token(w, r)
		return
	}
	s.mu.Lock()
	s.inFlight++
	s.maxFlight = max(s.maxFlight, s.inFlight)
	s.requests = append(s.requests, r.URL.RequestURI())
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inFlight--
		s.mu.Unlock()
	}()
	// Long enough that requests sent at once overlap here.
	time.Sleep(2 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
		graphError(w, http.StatusUnauthorized, "InvalidAuthenticationToken", "Access token is empty.")
		return
	}
	if s.throttle > 0 {
		s.throttle--
		w.Header().Set("Retry-After", s.retry)
		graphError(w, http.StatusTooManyRequests, "ApplicationThrottled", "Application is over its MailboxConcurrency limit.")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/v1.0/users/"), "/")
	if len(parts) < 2 || !strings.HasPrefix(r.URL.Path, "/v1.0/users/") {
		graphError(w, http.StatusNotFound, "BadRequest", "Resource not found for the segment.")
		return
	}
	user, _ := url.PathUnescape(parts[0])
	if !s.users[strings.ToLower(user)] {
		graphError(w, http.StatusNotFound, "ErrorInvalidUser", "The requested user '"+user+"' is invalid.")
		return
	}
	for i := range parts {
		parts[i], _ = url.PathUnescape(parts[i])
	}
	switch {
	case len(parts) == 2 && parts[1] == "mailFolders":
		s.listFolders(w, "")
	case len(parts) == 3 && parts[1] == "mailFolders":
		f := s.folder(parts[2])
		if f == nil {
			graphError(w, http.StatusNotFound, "ErrorItemNotFound", "The specified object was not found in the store.")
			return
		}
		writeJSON(w, http.StatusOK, s.folderJSON(f))
	case len(parts) == 4 && parts[1] == "mailFolders" && parts[3] == "childFolders":
		s.listFolders(w, parts[2])
	case len(parts) == 5 && parts[1] == "mailFolders" && parts[3] == "messages" && parts[4] == "delta":
		s.delta(w, r, parts[2])
	case len(parts) == 4 && parts[1] == "messages" && parts[3] == "$value":
		if code := s.failValue[parts[2]]; code != 0 {
			graphError(w, code, "ErrorInternalServerError", "The message cannot be read.")
			return
		}
		for _, f := range s.folders {
			for _, m := range f.msgs {
				if m.ID == parts[2] {
					w.Header().Set("Content-Type", "text/plain")
					_, _ = w.Write(m.Raw)
					return
				}
			}
		}
		graphError(w, http.StatusNotFound, "ErrorItemNotFound", "The specified object was not found in the store.")
	default:
		graphError(w, http.StatusNotFound, "BadRequest", "Resource not found for the segment.")
	}
}

func (s *Server) folderJSON(f *Folder) map[string]any {
	children := 0
	for _, c := range s.folders {
		if c.Parent == f.ID {
			children++
		}
	}
	return map[string]any{"id": f.ID, "displayName": f.Name, "parentFolderId": f.Parent,
		"childFolderCount": children, "totalItemCount": len(f.msgs), "unreadItemCount": 0}
}

func (s *Server) listFolders(w http.ResponseWriter, parent string) {
	out := []map[string]any{}
	for _, f := range s.folders {
		if f.Parent == parent {
			out = append(out, s.folderJSON(f))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": out})
}

func (s *Server) delta(w http.ResponseWriter, r *http.Request, folder string) {
	f := s.folder(folder)
	if f == nil {
		graphError(w, http.StatusNotFound, "ErrorItemNotFound", "The specified object was not found in the store.")
		return
	}
	from := 0
	for _, k := range []string{"$skiptoken", "$deltatoken"} {
		if v := r.URL.Query().Get(k); v != "" {
			if s.tokenCode != 0 {
				graphError(w, s.tokenCode, "SyncStateNotFound", "The sync state generation is not found.")
				return
			}
			from, _ = strconv.Atoi(v)
		}
	}
	from = min(from, len(f.msgs))
	to := min(from+s.page, len(f.msgs))
	var value []map[string]any
	for _, m := range f.msgs[from:to] {
		status := "notFlagged"
		if m.Flagged {
			status = "flagged"
		}
		value = append(value, map[string]any{"id": m.ID, "subject": m.Subject, "isRead": m.IsRead,
			"receivedDateTime": m.Received.UTC().Format(time.RFC3339), "flag": map[string]string{"flagStatus": status}})
	}
	if value == nil {
		value = []map[string]any{}
	}
	body := map[string]any{"value": value}
	base := s.URL + r.URL.EscapedPath()
	if to < len(f.msgs) {
		body["@odata.nextLink"] = base + "?%24skiptoken=" + strconv.Itoa(to)
	} else {
		body["@odata.deltaLink"] = base + "?%24deltatoken=" + strconv.Itoa(to)
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenAsks = append(s.tokenAsks, r.PostForm)
	f := r.PostForm
	switch {
	case r.URL.Path != "/"+Tenant+"/oauth2/v2.0/token":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request",
			"error_description": "AADSTS90002: Tenant not found."})
	case f.Get("grant_type") != "client_credentials" || f.Get("scope") != Scope:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_scope",
			"error_description": "AADSTS1002012: The provided value for scope is not valid."})
	case f.Get("client_id") != ClientID || f.Get("client_secret") != s.secret:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client",
			"error_description": "AADSTS7000215: Invalid client secret provided."})
	default:
		s.n++
		tok := fmt.Sprintf("eyJ0eXAi.graph-token-%d", s.n)
		s.tokens[tok] = true
		writeJSON(w, http.StatusOK, map[string]any{"token_type": "Bearer", "expires_in": 3599, "access_token": tok})
	}
}
