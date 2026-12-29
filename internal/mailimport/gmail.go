package mailimport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/jackc/pgx/v5"
	"github.com/teamup/teamup/internal/mailhost"
)

// The source "Gmail over IMAP" (slice 10b, the spec's "Folders and labels"):
// "[Gmail]/All Mail" is read once, found by its \All attribute and never by
// its translated name, with each message's X-GM-LABELS, and a message with
// several labels is written once into several folders. Spam is never read;
// Trash only when the person ticks "Also bring Trash".

const (
	// gmailTopFolder is the folder user labels go under.
	gmailTopFolder = "Imported from Gmail"
	// gmailAllMailRow and gmailTrashRow name the source folders' cursors.
	gmailAllMailRow = "All Mail"
	gmailTrashRow   = "Trash"
	// DefaultGmailDailyBytes is how much one Google account is read from in
	// a window of 24 hours: under Google's 2,500 MB, leaving the person's
	// own devices some room.
	DefaultGmailDailyBytes int64 = 2400 * 1024 * 1024
	// gmailWindow is the length of Google's daily window.
	gmailWindow = 24 * time.Hour
	// gmailRange is how many UIDs of All Mail are listed at once.
	gmailRange = 500
)

// SentenceGoogleLimit is the pause Google's daily limit makes.
func SentenceGoogleLimit(at time.Time) string {
	return "Paused by Google's daily limit, continues at " + at.UTC().Format("15:04") + " UTC."
}

// placement is where a Gmail message goes: the roles it is in, the user
// labels it carries, and whether it is starred.
type placement struct {
	roles   []string
	user    []string
	flagged bool
}

// gmailPlace maps a message's labels to folders: \Inbox to Inbox, \Sent to
// Sent, \Draft to Drafts, and Archive for a message with none of those, which
// is how Gmail's archived mail looks. \Starred is a flag; \Important and the
// categories make no folder; every user label is a folder of its own.
func gmailPlace(labels []string) placement {
	var p placement
	has := map[string]bool{}
	for _, l := range labels {
		if strings.HasPrefix(l, `\`) {
			switch strings.ToLower(l) {
			case `\inbox`:
				has["inbox"] = true
			case `\sent`:
				has["sent"] = true
			case `\draft`, `\drafts`:
				has["drafts"] = true
			case `\starred`:
				p.flagged = true
			}
			continue
		}
		low := strings.ToLower(strings.TrimSpace(l))
		if low == "" || strings.HasPrefix(low, "category ") || strings.HasPrefix(low, "[imap]") {
			continue
		}
		if !slices.Contains(p.user, l) {
			p.user = append(p.user, l)
		}
	}
	for _, role := range []string{"inbox", "sent", "drafts"} {
		if has[role] {
			p.roles = append(p.roles, role)
		}
	}
	if len(p.roles) == 0 {
		p.roles = []string{"archive"}
	}
	return p
}

// gmailSource is what a Gmail import reads: All Mail, and Trash when asked.
type gmailSource struct {
	all, trash *gmFolder
}

func (c *gmConn) plan(opts Options) (gmailSource, error) {
	list, err := c.list()
	if err != nil {
		return gmailSource{}, err
	}
	var src gmailSource
	for i := range list {
		f := &list[i]
		if f.has(`\Noselect`) || f.has(`\NonExistent`) {
			continue
		}
		switch {
		case f.has(`\All`):
			src.all = f
		case f.has(`\Trash`) && opts.Trash:
			src.trash = f
		}
	}
	if src.all == nil {
		return src, &sourceError{state: StateFailed,
			sentence: "Gmail did not list All Mail; check that IMAP is turned on in the account's Gmail settings."}
	}
	return src, nil
}

// estimateGmail counts the messages and bytes an import will read.
func (c *gmConn) estimate(src gmailSource) (int, int64, error) {
	count, size := 0, int64(0)
	for _, f := range []*gmFolder{src.all, src.trash} {
		if f == nil {
			continue
		}
		sel, err := c.examine(f.raw)
		if err != nil {
			return 0, 0, err
		}
		if sel.exists == 0 {
			continue
		}
		if err := c.fetch("1:*", "UID RFC822.SIZE", func(m gmMessage) error {
			count++
			size += m.size
			return nil
		}); err != nil {
			return 0, 0, err
		}
	}
	return count, size, nil
}

// gmailFolders finds or makes the engine's folders a Gmail message goes
// into, as the run meets them.
type gmailFolders struct {
	s         *Service
	accountID string
	have      []mailhost.Folder
	loaded    bool
	cache     map[string]string
}

func (g *gmailFolders) resolve(ctx context.Context, key string, f sourceFolder) (string, error) {
	if id, ok := g.cache[key]; ok {
		return id, nil
	}
	if !g.loaded {
		have, err := g.s.engine.Folders(ctx, g.accountID)
		if err != nil {
			return "", err
		}
		g.have, g.loaded = have, true
	}
	id, made, err := g.s.targetFolder(ctx, g.accountID, g.have, f)
	if err != nil {
		return "", err
	}
	g.have = append(g.have, made...)
	g.cache[key] = id
	return id, nil
}

// targets are the engine's folders a placement goes into.
func (g *gmailFolders) targets(ctx context.Context, p placement) ([]string, error) {
	var out []string
	for _, role := range p.roles {
		id, err := g.resolve(ctx, "role:"+role, sourceFolder{role: role})
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	for _, label := range p.user {
		path := append([]string{gmailTopFolder}, segments(label, '/')...)
		id, err := g.resolve(ctx, "label:"+label, sourceFolder{path: path})
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// runGmail reads All Mail (and Trash when asked) from its cursor.
func (s *Service) runGmail(ctx context.Context, r *run) error {
	var sec secret
	if err := s.secrets.Open(r.sealed, &sec); err != nil || sec.Password == "" {
		return &sourceError{state: StateNeedsYou, sentence: SentenceGmailRefused}
	}
	return s.runGmailWith(ctx, r, func(ctx context.Context) (*gmConn, time.Time, error) {
		c, err := s.dialGmail(ctx, r.address, sec.Password)
		return c, time.Time{}, err
	})
}

// gmDial signs in to Gmail; a non-zero time is when its access token
// expires, before which the session signs in again.
type gmDial func(ctx context.Context) (*gmConn, time.Time, error)

// gmSession is a Gmail connection that signs in again with a new token
// before its token expires, and opens the folder it was reading again.
type gmSession struct {
	c       *gmConn
	dial    gmDial
	expires time.Time
	folder  string
	now     func() time.Time
}

// tokenRenewBefore is how long before a token expires it is renewed.
const tokenRenewBefore = 5 * time.Minute

// fresh renews the session's sign-in when its token is about to expire.
func (g *gmSession) fresh(ctx context.Context) error {
	if g.expires.IsZero() || g.now().Before(g.expires.Add(-tokenRenewBefore)) {
		return nil
	}
	g.c.close()
	c, exp, err := g.dial(ctx)
	if err != nil {
		// The old connection is closed; a later close of it is harmless.
		return err
	}
	g.c, g.expires = c, exp
	if g.folder != "" {
		if _, err := c.examine(g.folder); err != nil {
			return err
		}
	}
	return nil
}

// runGmailWith reads All Mail (and Trash when asked) from its cursor over
// the connections dial makes.
func (s *Service) runGmailWith(ctx context.Context, r *run, dial gmDial) error {
	// An account whose window is used up is not signed in to at all.
	if err := s.gmailBudget(ctx, r); err != nil {
		return err
	}
	c, exp, err := dial(ctx)
	if err != nil {
		return s.gmailFailure(ctx, r, err)
	}
	sess := &gmSession{c: c, dial: dial, expires: exp, now: s.Now}
	defer func() { sess.c.close() }()
	src, err := c.plan(r.options)
	if err != nil {
		return err
	}
	if r.needsEstimate {
		count, size, err := c.estimate(src)
		if err != nil {
			return s.gmailFailure(ctx, r, err)
		}
		if err := s.setEstimate(ctx, r, count, size); err != nil {
			return err
		}
	}
	folders := &gmailFolders{s: s, accountID: r.accountID, cache: map[string]string{}}
	if err := s.readGmailFolder(ctx, r, sess, folders, src.all, gmailAllMailRow, nil); err != nil {
		return s.gmailFailure(ctx, r, err)
	}
	if src.trash != nil {
		if err := s.readGmailFolder(ctx, r, sess, folders, src.trash, gmailTrashRow, &placement{roles: []string{"trash"}}); err != nil {
			return s.gmailFailure(ctx, r, err)
		}
	}
	return nil
}

// setEstimate records what a bulk import's first run counted, and tells
// whoever started it when that is more than the mailbox has room for
// (owner decision 7: the copy goes on and stops when the mailbox is full).
func (s *Service) setEstimate(ctx context.Context, r *run, count int, size int64) error {
	tag, err := s.db.Exec(ctx, `UPDATE mail_imports SET estimate_count = $2, estimate_bytes = $3 WHERE id = $1 AND estimate_count IS NULL`,
		r.id, count, size)
	r.needsEstimate = false
	if err != nil || tag.RowsAffected() == 0 || size <= 0 || r.startedBy == nil || *r.startedBy == r.ownerID || s.notes == nil {
		return err
	}
	free, err := s.freeBytes(ctx, r.orgID, r.ownerID)
	if err != nil || free == nil || size <= *free {
		return err
	}
	body := fmt.Sprintf("The old mail of %s for %s is about %s, more than the %s left in the mailbox. The copy goes on and stops when it is full; raise the mail limit in Organization, Mail to make room.",
		r.address, s.ownerName(ctx, r), sizeWords(size), sizeWords(*free))
	if err := s.notes.Notify(ctx, r.orgID, *r.startedBy, SentenceNotifyKind, SentenceOverRoomTitle, body, map[string]any{"importId": r.id}); err != nil {
		s.logger.Warn().Err(err).Msg("mail import: could not tell the administrator about the room")
	}
	return nil
}

// sizeWords is a size in bytes as a person reads it.
func sizeWords(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// gmailFailure turns Gmail's "bandwidth exceeded" into a pause of 24 hours
// and leaves other errors as they are.
func (s *Service) gmailFailure(ctx context.Context, r *run, err error) error {
	if ctx.Err() != nil {
		// The connection was closed under a cancelled run: stopped, not failed.
		return ctx.Err()
	}
	var no *gmNo
	if !errors.As(err, &no) || !no.limitAnswer() {
		return err
	}
	now := s.Now()
	if _, e := s.db.Exec(ctx, `INSERT INTO mail_import_windows (source_address, window_start, bytes) VALUES ($1, $2, $3)
		ON CONFLICT (source_address) DO UPDATE SET window_start = $2, bytes = GREATEST(mail_import_windows.bytes, $3)`,
		windowKey(r.address), now, s.gmailLimit()); e != nil {
		return e
	}
	until := now.Add(gmailWindow)
	return &sourceError{state: StatePaused, sentence: SentenceGoogleLimit(until), resumeAt: &until}
}

// windowKey is the Google account an address names, so that two spellings of
// one account share its window: Gmail ignores dots and a +tag in its own
// addresses, and googlemail.com is gmail.com. A Workspace address is kept as
// it is written, lower case.
func windowKey(address string) string {
	a := strings.ToLower(strings.TrimSpace(address))
	local, domain, ok := strings.Cut(a, "@")
	if !ok || (domain != "gmail.com" && domain != "googlemail.com") {
		return a
	}
	local, _, _ = strings.Cut(local, "+")
	return strings.ReplaceAll(local, ".", "") + "@gmail.com"
}

func (s *Service) gmailLimit() int64 {
	if s.GmailDailyBytes > 0 {
		return s.GmailDailyBytes
	}
	return DefaultGmailDailyBytes
}

// gmailBudget answers a pause when the account has been read up to its daily
// limit in the window that is open.
func (s *Service) gmailBudget(ctx context.Context, r *run) error {
	var start time.Time
	var used int64
	err := s.db.QueryRow(ctx, `SELECT window_start, bytes FROM mail_import_windows WHERE source_address = $1`,
		windowKey(r.address)).Scan(&start, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	until := start.Add(gmailWindow)
	if !until.After(s.Now()) || used < s.gmailLimit() {
		return nil
	}
	return &sourceError{state: StatePaused, sentence: SentenceGoogleLimit(until), resumeAt: &until}
}

// gmailSpend counts bytes read from the account in its window, opening a new
// window at the first byte after the last one ended.
func (s *Service) gmailSpend(ctx context.Context, r *run, n int64) error {
	_, err := s.db.Exec(ctx, `INSERT INTO mail_import_windows (source_address, window_start, bytes) VALUES ($1, $2, $3)
		ON CONFLICT (source_address) DO UPDATE SET
			window_start = CASE WHEN mail_import_windows.window_start + interval '24 hours' <= $2 THEN $2 ELSE mail_import_windows.window_start END,
			bytes = CASE WHEN mail_import_windows.window_start + interval '24 hours' <= $2 THEN $3 ELSE mail_import_windows.bytes + $3 END`,
		windowKey(r.address), s.Now(), n)
	return err
}

// readGmailFolder writes what is new in one Gmail folder since its cursor.
// fixed, when set, is where every message of the folder goes (Trash); in
// All Mail each message's labels say.
func (s *Service) readGmailFolder(ctx context.Context, r *run, sess *gmSession, folders *gmailFolders, f *gmFolder, row string, fixed *placement) error {
	if _, err := s.db.Exec(ctx, `INSERT INTO mail_import_folders (import_id, source_name, target_ids) VALUES ($1, $2, '{}')
		ON CONFLICT (import_id, source_name) DO NOTHING`, r.id, row); err != nil {
		return err
	}
	var validity, lastUID *int64
	if err := s.db.QueryRow(ctx, `SELECT validity, last_uid FROM mail_import_folders WHERE import_id = $1 AND source_name = $2`,
		r.id, row).Scan(&validity, &lastUID); err != nil {
		return err
	}
	if err := sess.fresh(ctx); err != nil {
		return err
	}
	sel, err := sess.c.examine(f.raw)
	if err != nil {
		return err
	}
	sess.folder = f.raw
	last := int64(0)
	if lastUID != nil {
		last = *lastUID
	}
	if validity == nil || *validity != sel.validity {
		last = 0
		if _, err := s.db.Exec(ctx, `UPDATE mail_import_folders SET validity = $3, last_uid = 0 WHERE import_id = $1 AND source_name = $2`,
			r.id, row, sel.validity); err != nil {
			return err
		}
	}
	if sel.exists == 0 {
		return nil
	}
	hi := sel.next - 1
	if sel.next <= 0 {
		// No UIDNEXT: the highest UID past the cursor says how far to read.
		if hi, err = sess.c.highestUID(last + 1); err != nil {
			return err
		}
	}
	if hi < last+1 {
		return nil
	}
	for from := last + 1; from <= hi; from += gmailRange {
		to := min(from+gmailRange-1, hi)
		var metas []gmMessage
		if err := sess.fresh(ctx); err != nil {
			return err
		}
		if err := sess.c.fetch(strconv.FormatInt(from, 10)+":"+strconv.FormatInt(to, 10), "UID FLAGS INTERNALDATE RFC822.SIZE X-GM-LABELS",
			func(m gmMessage) error {
				if m.uid >= from && m.uid <= to {
					metas = append(metas, m)
				}
				return nil
			}); err != nil {
			return err
		}
		sort.Slice(metas, func(i, j int) bool { return metas[i].uid < metas[j].uid })
		for _, meta := range metas {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := sess.fresh(ctx); err != nil {
				return err
			}
			if err := s.writeGmail(ctx, r, sess.c, folders, row, meta, fixed); err != nil {
				return err
			}
		}
	}
	return nil
}

// highestUID is the highest UID in the folder from from on, or from-1 when
// there is none ("n:*" answers the last message even below n).
func (c *gmConn) highestUID(from int64) (int64, error) {
	hi := from - 1
	err := c.fetch(strconv.FormatInt(from, 10)+":*", "UID", func(m gmMessage) error {
		hi = max(hi, m.uid)
		return nil
	})
	return hi, err
}

// gmailFetchTries is how often a message Gmail will not serve is asked for
// before it is listed as unreadable and the import goes past it.
const gmailFetchTries = 3

// gmailBody reads one message's body. unservable is Gmail answering no
// message, or refusing it other than for its limit, on every try.
func (c *gmConn) gmailBody(uid string) (m gmMessage, unservable bool, err error) {
	for range gmailFetchTries {
		var got *gmMessage
		err = c.fetch(uid, "UID BODY.PEEK[]", func(b gmMessage) error { got = &b; return nil })
		var no *gmNo
		switch {
		case errors.As(err, &no) && !no.limitAnswer():
			continue
		case err != nil:
			return gmMessage{}, false, err
		case got == nil || (got.body == nil && got.over == 0):
			continue
		}
		return *got, false, nil
	}
	return gmMessage{}, true, nil
}

// writeGmail reads one message's body and writes it.
func (s *Service) writeGmail(ctx context.Context, r *run, c *gmConn, folders *gmailFolders, row string, meta gmMessage, fixed *placement) error {
	p := gmailPlace(meta.labels)
	if fixed != nil {
		p = *fixed
	}
	targets, err := folders.targets(ctx, p)
	if err != nil {
		return err
	}
	keywords := keywordsOf(imapFlags(meta.flags))
	if p.flagged && !slices.Contains(keywords, "$flagged") {
		keywords = append(keywords, "$flagged")
	}
	m := message{size: meta.size, receivedAt: meta.date, keywords: keywords, folder: row, targets: targets, uid: uint32(meta.uid)}
	uid := strconv.FormatInt(meta.uid, 10)
	if meta.size <= MaxMessageBytes {
		if err := s.gmailBudget(ctx, r); err != nil {
			return err
		}
		b, unservable, err := c.gmailBody(uid)
		if err != nil {
			return err
		}
		read := int64(len(b.body)) + b.over
		if err := s.gmailSpend(ctx, r, read); err != nil {
			return err
		}
		switch {
		case unservable:
			m.unreadable = true
		case b.over > 0 || read > MaxMessageBytes:
			// Larger than Gmail said: not kept, listed as too large.
			m.size = read
		default:
			m.raw, m.size = b.body, read
		}
	}
	if m.raw == nil {
		// Listed for the person with its subject, read from the header alone.
		if err := c.fetch(uid, "UID BODY.PEEK[HEADER.FIELDS (SUBJECT)]", func(b gmMessage) error {
			m.subject = subjectOf(b.header)
			return nil
		}); err != nil && !m.unreadable {
			return err
		}
	}
	return s.write(ctx, r, m)
}

// imapFlags are IMAP flags as the library's type, so keywordsOf reads them.
func imapFlags(flags []string) []imap.Flag {
	out := make([]imap.Flag, len(flags))
	for i, f := range flags {
		out[i] = imap.Flag(f)
	}
	return out
}
