package mailimport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/safedial"
)

// The source "any other IMAP server, with its password" (slice 10a): folders
// with RFC 6154 attributes or the usual names map to roles, everything else
// goes under "Imported from <host>", flags become keywords and INTERNALDATE
// the date. Spam never comes; Trash only when asked.

// dialTimeout bounds connecting and signing in.
const dialTimeout = 30 * time.Second

// idleTimeout is how long the old server may stay silent, in either
// direction, before the run gives up on it with a retryable error. It counts
// from the last byte moved, so a slow but moving copy is not cut short.
const idleTimeout = 5 * time.Minute

// idleConn moves the connection's deadline forward on every read and write,
// so a server that stops answering ends the call instead of hanging it.
type idleConn struct {
	net.Conn
	idle atomic.Int64 // a time.Duration; the reader goroutine reads it
}

func (c *idleConn) Read(b []byte) (int, error) {
	_ = c.SetDeadline(time.Now().Add(time.Duration(c.idle.Load())))
	return c.Conn.Read(b)
}

func (c *idleConn) Write(b []byte) (int, error) {
	_ = c.SetDeadline(time.Now().Add(time.Duration(c.idle.Load())))
	return c.Conn.Write(b)
}

// fetchBatch is how many messages' sizes and flags are read at once.
const fetchBatch = 200

// imapConn is a signed-in connection to the old server.
type imapConn struct {
	c    *imapclient.Client
	host string
}

// dialIMAP connects to host:port over TLS (implicit, or STARTTLS on 143)
// through safedial, checks the certificate against host, and signs in.
func (s *Service) dialIMAP(ctx context.Context, host string, port int, user, password string) (*imapConn, error) {
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	dialed, err := (&safedial.Dialer{Timeout: dialTimeout}).DialContext(dctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		if errors.Is(err, safedial.ErrBlocked) {
			return nil, &sourceError{state: StateFailed, sentence: SentenceBlocked(host)}
		}
		return nil, &dialError{sentence: SentenceUnreachable(host, port), err: err}
	}
	idle := idleTimeout
	if s.Endpoints.IdleTimeout > 0 {
		idle = s.Endpoints.IdleTimeout
	}
	// Every read and write, signing in and copying alike, has a deadline.
	ic := &idleConn{Conn: dialed}
	ic.idle.Store(int64(min(idle, dialTimeout)))
	var raw net.Conn = ic
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: s.Endpoints.RootCAs}
	opts := &imapclient.Options{TLSConfig: cfg}
	startTLS := s.Endpoints.StartTLSPort
	if startTLS == 0 {
		startTLS = 143
	}
	var c *imapclient.Client
	if port == startTLS {
		c, err = imapclient.NewStartTLS(raw, opts)
		if err != nil {
			_ = raw.Close()
			return nil, tlsRefusal(host, err)
		}
	} else {
		conn := tls.Client(raw, cfg)
		if err := conn.HandshakeContext(dctx); err != nil {
			_ = raw.Close()
			return nil, tlsRefusal(host, err)
		}
		c = imapclient.New(conn, opts)
		if err := c.WaitGreeting(); err != nil {
			_ = c.Close()
			return nil, &dialError{sentence: SentenceUnreachable(host, port), err: err}
		}
	}
	if err := c.Login(user, password).Wait(); err != nil {
		_ = c.Close()
		var ie *imap.Error
		if errors.As(err, &ie) {
			return nil, &sourceError{state: StateNeedsYou, sentence: SentencePasswordRefused}
		}
		return nil, &dialError{sentence: SentenceUnreachable(host, port), err: err}
	}
	// Signed in: from here the idle deadline is the long one.
	ic.idle.Store(int64(idle))
	return &imapConn{c: c, host: host}, nil
}

// dialError is a connection that failed in a way worth trying again.
type dialError struct {
	sentence string
	err      error
}

func (e *dialError) Error() string { return e.sentence + " (" + e.err.Error() + ")" }

// tlsRefusal says in words why a TLS connection was not made.
func tlsRefusal(host string, err error) error {
	var host509 x509.HostnameError
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var rec tls.RecordHeaderError
	switch {
	case errors.As(err, &host509):
		return &sourceError{state: StateFailed, sentence: SentenceBadCertificate(host)}
	case errors.As(err, &unknown), errors.As(err, &invalid):
		return &sourceError{state: StateFailed, sentence: SentenceUntrusted}
	case errors.As(err, &rec), strings.Contains(strings.ToLower(err.Error()), "starttls"):
		return &sourceError{state: StateFailed, sentence: SentenceNotTLS}
	default:
		var ve *tls.CertificateVerificationError
		if errors.As(err, &ve) {
			return &sourceError{state: StateFailed, sentence: SentenceUntrusted}
		}
		return &sourceError{state: StateFailed, sentence: SentenceNotTLS}
	}
}

func (c *imapConn) close() {
	_ = c.c.Logout().Wait()
	_ = c.c.Close()
}

// sourceFolder is a folder of the old server the import reads, and where it
// goes: a role, or a path of folders under "Imported from <host>".
type sourceFolder struct {
	name string
	role string
	path []string
}

// plan lists the old server's folders and says which are read and where
// each goes.
func (c *imapConn) plan(ctx context.Context, opts Options) ([]sourceFolder, error) {
	lo := &imap.ListOptions{}
	if c.c.Caps().Has(imap.CapSpecialUse) && (c.c.Caps().Has(imap.CapListExtended) || c.c.Caps().Has(imap.CapIMAP4rev2)) {
		lo.ReturnSpecialUse = true
	}
	list, err := c.c.List("", "*", lo).Collect()
	if err != nil {
		return nil, err
	}
	var out []sourceFolder
	for _, l := range list {
		if slices.Contains(l.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(l.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		role := roleOf(l)
		switch role {
		case "junk", "skip":
			continue
		case "trash":
			if !opts.Trash {
				continue
			}
		}
		f := sourceFolder{name: l.Mailbox, role: role}
		if role == "" {
			f.path = append([]string{"Imported from " + strings.ToLower(c.host)}, segments(l.Mailbox, l.Delim)...)
		}
		out = append(out, f)
	}
	// INBOX first, then the rest by name, so a rerun reads in the same order.
	slices.SortStableFunc(out, func(a, b sourceFolder) int {
		if (a.role == "inbox") != (b.role == "inbox") {
			if a.role == "inbox" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	return out, nil
}

func segments(name string, delim rune) []string {
	if delim == 0 {
		return []string{name}
	}
	var out []string
	for _, p := range strings.Split(name, string(delim)) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// roleOf is the role a folder maps to: by its RFC 6154 attribute, or by the
// usual names; "skip" for virtual folders that would only repeat mail.
func roleOf(l *imap.ListData) string {
	for _, a := range l.Attrs {
		switch a {
		case imap.MailboxAttrSent:
			return "sent"
		case imap.MailboxAttrDrafts:
			return "drafts"
		case imap.MailboxAttrArchive:
			return "archive"
		case imap.MailboxAttrTrash:
			return "trash"
		case imap.MailboxAttrJunk:
			return "junk"
		case imap.MailboxAttrAll, imap.MailboxAttrFlagged:
			return "skip"
		}
	}
	name := l.Mailbox
	if strings.EqualFold(name, "INBOX") {
		return "inbox"
	}
	if l.Delim != 0 {
		prefix := "INBOX" + string(l.Delim)
		if len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			name = name[len(prefix):]
		}
	}
	return usualRole(name)
}

// usualRole is the role a folder's usual name says, or "": the names IMAP
// servers, mail apps and their exports give Sent, Drafts, Archive, Trash
// and Junk.
func usualRole(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "sent", "sent items", "sent messages", "sent mail":
		return "sent"
	case "drafts", "draft":
		return "drafts"
	case "archive", "archives":
		return "archive"
	case "trash", "deleted items", "deleted messages", "bin":
		return "trash"
	case "junk", "spam", "junk e-mail", "junk email", "bulk mail":
		return "junk"
	}
	return ""
}

// estimate counts the messages and bytes in the folders an import reads.
func (c *imapConn) estimate(ctx context.Context, folders []sourceFolder) (int, int64, error) {
	count, size := 0, int64(0)
	for _, f := range folders {
		sel, err := c.c.Select(f.name, &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return 0, 0, err
		}
		if sel.NumMessages == 0 {
			continue
		}
		var all imap.SeqSet
		all.AddRange(1, 0)
		msgs, err := c.c.Fetch(all, &imap.FetchOptions{RFC822Size: true}).Collect()
		if err != nil {
			return 0, 0, err
		}
		for _, m := range msgs {
			count++
			size += m.RFC822Size
		}
	}
	return count, size, nil
}

// keywordsOf are a message's IMAP flags as JMAP keywords.
func keywordsOf(flags []imap.Flag) []string {
	var out []string
	for _, f := range flags {
		switch strings.ToLower(string(f)) {
		case `\seen`:
			out = append(out, "$seen")
		case `\flagged`:
			out = append(out, "$flagged")
		case `\answered`:
			out = append(out, "$answered")
		case `\draft`:
			out = append(out, "$draft")
		case "$forwarded":
			out = append(out, "$forwarded")
		}
	}
	return out
}

// runIMAP reads every planned folder from its cursor and writes what is new.
func (s *Service) runIMAP(ctx context.Context, r *run) error {
	var sec secret
	if err := s.secrets.Open(r.sealed, &sec); err != nil || sec.Password == "" {
		return &sourceError{state: StateNeedsYou, sentence: SentencePasswordRefused}
	}
	c, err := s.dialIMAP(ctx, r.host, r.port, r.address, sec.Password)
	if err != nil {
		return err
	}
	defer c.close()
	folders, err := c.plan(ctx, r.options)
	if err != nil {
		return err
	}
	targets, err := s.targets(ctx, r, folders)
	if err != nil {
		return err
	}
	for _, f := range folders {
		if err := s.readFolder(ctx, r, c, f, targets[f.name]); err != nil {
			return err
		}
	}
	return nil
}

// cursor is a folder's place in an import.
type cursor struct {
	validity *int64
	lastUID  *int64
}

// targets makes (or finds again) each planned folder's row, with the
// engine's folders it goes into.
func (s *Service) targets(ctx context.Context, r *run, folders []sourceFolder) (map[string][]string, error) {
	out := map[string][]string{}
	var engineFolders []mailhost.Folder
	for _, f := range folders {
		var ids []string
		err := s.db.QueryRow(ctx, `SELECT target_ids FROM mail_import_folders WHERE import_id = $1 AND source_name = $2`, r.id, f.name).Scan(&ids)
		if err == nil && len(ids) > 0 {
			out[f.name] = ids
			continue
		}
		if engineFolders == nil {
			if engineFolders, err = s.engine.Folders(ctx, r.accountID); err != nil {
				return nil, err
			}
		}
		id, made, err := s.targetFolder(ctx, r.accountID, engineFolders, f)
		if err != nil {
			return nil, err
		}
		engineFolders = append(engineFolders, made...)
		if _, err := s.db.Exec(ctx, `INSERT INTO mail_import_folders (import_id, source_name, target_ids) VALUES ($1, $2, $3)
			ON CONFLICT (import_id, source_name) DO UPDATE SET target_ids = EXCLUDED.target_ids`, r.id, f.name, []string{id}); err != nil {
			return nil, err
		}
		out[f.name] = []string{id}
	}
	return out, nil
}

// targetFolder is the engine's folder a source folder goes into, made when
// it is not there yet; made lists the folders it made.
func (s *Service) targetFolder(ctx context.Context, accountID string, have []mailhost.Folder, f sourceFolder) (string, []mailhost.Folder, error) {
	if f.role != "" {
		for _, x := range have {
			if x.Role == f.role {
				return x.ID, nil, nil
			}
		}
		if f.role == "archive" {
			// As the mail screens do: a top-level Archive a mail app made,
			// given the role, or a new one.
			for _, x := range have {
				if x.Role == "" && x.ParentID == "" && strings.EqualFold(strings.TrimSpace(x.Name), "Archive") {
					if err := s.engine.SetFolderRole(ctx, accountID, x.ID, "archive"); err != nil {
						return "", nil, err
					}
					return x.ID, nil, nil
				}
			}
		}
		id, err := s.engine.MakeFolder(ctx, accountID, roleName(f.role), f.role)
		if err != nil {
			return "", nil, err
		}
		return id, []mailhost.Folder{{ID: id, Name: roleName(f.role), Role: f.role}}, nil
	}
	parent := ""
	var made []mailhost.Folder
	for _, name := range f.path {
		found := ""
		for _, x := range append(have, made...) {
			if x.ParentID == parent && x.Name == name {
				found = x.ID
				break
			}
		}
		if found == "" {
			id, err := s.engine.MakeFolderUnder(ctx, accountID, name, parent)
			if err != nil {
				return "", nil, err
			}
			made = append(made, mailhost.Folder{ID: id, Name: name, ParentID: parent})
			found = id
		}
		parent = found
	}
	return parent, made, nil
}

func roleName(role string) string {
	switch role {
	case "inbox":
		return "Inbox"
	case "sent":
		return "Sent"
	case "drafts":
		return "Drafts"
	case "archive":
		return "Archive"
	case "trash":
		return "Trash"
	}
	return role
}

// readFolder writes what is new in one folder since its cursor. A changed
// UIDVALIDITY reads the folder again from the start; the keys keep it from
// writing anything twice.
func (s *Service) readFolder(ctx context.Context, r *run, c *imapConn, f sourceFolder, targets []string) error {
	var cur cursor
	if err := s.db.QueryRow(ctx, `SELECT validity, last_uid FROM mail_import_folders WHERE import_id = $1 AND source_name = $2`,
		r.id, f.name).Scan(&cur.validity, &cur.lastUID); err != nil {
		return err
	}
	sel, err := c.c.Select(f.name, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return err
	}
	last := int64(0)
	if cur.lastUID != nil {
		last = *cur.lastUID
	}
	if cur.validity == nil || *cur.validity != int64(sel.UIDValidity) {
		last = 0
		if _, err := s.db.Exec(ctx, `UPDATE mail_import_folders SET validity = $3, last_uid = 0 WHERE import_id = $1 AND source_name = $2`,
			r.id, f.name, int64(sel.UIDValidity)); err != nil {
			return err
		}
	}
	if sel.NumMessages == 0 {
		return nil
	}
	var after imap.UIDSet
	after.AddRange(imap.UID(last+1), 0)
	found, err := c.c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{after}}, nil).Wait()
	if err != nil {
		return err
	}
	var uids []imap.UID
	for _, u := range found.AllUIDs() {
		if int64(u) > last {
			uids = append(uids, u)
		}
	}
	slices.Sort(uids)
	for start := 0; start < len(uids); start += fetchBatch {
		batch := uids[start:min(start+fetchBatch, len(uids))]
		var set imap.UIDSet
		for _, u := range batch {
			set.AddNum(u)
		}
		metas, err := c.c.Fetch(set, &imap.FetchOptions{UID: true, Flags: true, InternalDate: true, RFC822Size: true, Envelope: true}).Collect()
		if err != nil {
			return err
		}
		slices.SortFunc(metas, func(a, b *imapclient.FetchMessageBuffer) int { return int(a.UID) - int(b.UID) })
		for _, meta := range metas {
			if err := ctx.Err(); err != nil {
				return err
			}
			m := message{size: meta.RFC822Size, receivedAt: meta.InternalDate, keywords: keywordsOf(meta.Flags),
				folder: f.name, targets: targets, uid: uint32(meta.UID)}
			if meta.Envelope != nil {
				m.subject = cut(meta.Envelope.Subject, subjectKept)
			}
			if meta.RFC822Size <= MaxMessageBytes {
				raw, err := c.body(meta.UID)
				if err != nil {
					return err
				}
				m.raw, m.size = raw, int64(len(raw))
				if m.size > MaxMessageBytes {
					m.raw = nil
				}
			}
			if err := s.write(ctx, r, m); err != nil {
				return err
			}
		}
	}
	return nil
}

// body reads one message whole.
func (c *imapConn) body(uid imap.UID) ([]byte, error) {
	var set imap.UIDSet
	set.AddNum(uid)
	section := &imap.FetchItemBodySection{Peek: true}
	msgs, err := c.c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, errors.New("mailimport: the old server did not send the message")
	}
	return msgs[0].FindBodySection(section), nil
}
