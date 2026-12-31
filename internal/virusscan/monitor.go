package virusscan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The monitor (spec, section 11, "When the scanner is down"): one look every
// 30 seconds at clamd (PING and VERSION) and at the milter's port, written to
// virus_scanner_state, the one row the admin card and "Turn on mailboxes"
// read. Down for 10 minutes, the people to tell are told once; once it
// answers again, once more; signatures more than 3 days old, once.

// The monitor's timings.
const (
	// MonitorEvery is how often it looks. "Turn on mailboxes" takes a look
	// under 2 minutes old as now (mailsetup.ScannerSeenWithin).
	MonitorEvery = 30 * time.Second
	// DownAlertAfter is how long the scanner is down before anybody is told.
	DownAlertAfter = 10 * time.Minute
	// StaleAfter is how old the signatures may be before anybody is told.
	StaleAfter = 3 * 24 * time.Hour
	// BlocksKept is how long a count of something blocked is kept; the card
	// reads 30 days.
	BlocksKept = 365 * 24 * time.Hour
)

// What a notice says.
const (
	NoticeStopped = "stopped" // down for DownAlertAfter
	NoticeBack    = "back"    // answering again after a NoticeStopped
	NoticeStale   = "stale"   // the signatures are older than StaleAfter
)

// Notice is something the monitor tells the people to tell.
type Notice struct {
	Kind string
	// At is the look that found it.
	At time.Time
	// Since is when the scanner stopped answering (NoticeStopped, NoticeBack).
	Since time.Time
	// Published is the signatures' date (NoticeStale).
	Published time.Time
}

// MonitorOptions are a monitor's settings; the zero value of each is its
// production default.
type MonitorOptions struct {
	// Milter is the address this server opens to see clamav-milter answers
	// (TEAMUP_CLAMAV_MILTER_CHECK, else TEAMUP_CLAMAV_MILTER); empty is a
	// server with no milter, where only clamd is looked at.
	Milter string
	// Tell gives a notice to the people to tell; nil tells nobody.
	Tell func(context.Context, Notice) error
	// Now is the clock.
	Now func() time.Time
	// Every is how often Run looks (MonitorEvery).
	Every time.Duration
	// Timeout bounds each part of a look: PING with VERSION, and opening the
	// milter's port (10 seconds).
	Timeout time.Duration
	// OnError hears what Run could not do.
	OnError func(error)
}

// Monitor watches one server's scanner. Several servers sharing a database
// may each run one: a look is written under an advisory lock, and a notice
// is decided in the same transaction, so each is sent once.
type Monitor struct {
	db      *pgxpool.Pool
	scanner Scanner
	o       MonitorOptions
	wake    chan struct{}
}

// NewMonitor is a monitor of scanner, writing to db.
func NewMonitor(db *pgxpool.Pool, scanner Scanner, o MonitorOptions) *Monitor {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Every <= 0 {
		o.Every = MonitorEvery
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	if scanner == nil {
		scanner = Off
	}
	return &Monitor{db: db, scanner: scanner, o: o, wake: make(chan struct{}, 1)}
}

// SetTell sets who is told the monitor's notices, before Run.
func (m *Monitor) SetTell(tell func(context.Context, Notice) error) { m.o.Tell = tell }

// Scanner is the monitor's scanner for everything else to scan with: a scan
// it does not answer makes the monitor look at once, so the state does not
// wait for the next turn. A server without a scanner gets Off.
func (m *Monitor) Scanner() Scanner {
	if !Enabled(m.scanner) {
		return Off
	}
	return watched{Scanner: m.scanner, m: m}
}

type watched struct {
	Scanner
	m *Monitor
}

func (w watched) Scan(ctx context.Context, r io.Reader, size int64) (Verdict, error) {
	v, err := w.Scanner.Scan(ctx, r, size)
	// The caller's own cancellation is not the scanner being down.
	if err != nil && errors.Is(err, ErrUnavailable) && ctx.Err() == nil &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		select {
		case w.m.wake <- struct{}{}:
		default:
		}
	}
	return v, err
}

// lockKey keeps one look at a time across every server on the database.
const lockKey = "teamup virus scanner monitor"

type look struct {
	clamd   bool
	version Version
	milter  bool
}

func (m *Monitor) look(ctx context.Context) look {
	var l look
	cctx, cancel := context.WithTimeout(ctx, m.o.Timeout)
	if m.scanner.Ping(cctx) == nil {
		if v, err := m.scanner.Version(cctx); err == nil {
			l.clamd, l.version = true, v
		}
	}
	cancel()
	if m.o.Milter != "" {
		mctx, cancel := context.WithTimeout(ctx, m.o.Timeout)
		var d net.Dialer
		if c, err := d.DialContext(mctx, "tcp", m.o.Milter); err == nil {
			l.milter = true
			_ = c.Close()
		}
		cancel()
	}
	return l
}

// RunOnce looks once, writes what it saw, and tells what is to be told. A
// server without a scanner has nothing to look at.
//
// The state is the server's one scanner, shared by every server on the
// database: a look is written only when it is newer than the one stored,
// and what is to be told is decided in the same transaction and told after
// it commits, so each notice goes out once whatever happens to the telling.
func (m *Monitor) RunOnce(ctx context.Context) error {
	if !Enabled(m.scanner) {
		return nil
	}
	// A look never outlasts two turns, however the database or the scanner hangs.
	ctx, cancel := context.WithTimeout(ctx, 2*m.o.Every)
	defer cancel()
	saw := m.look(ctx)
	notices, err := m.write(ctx, saw, m.o.Now())
	if err != nil {
		return err
	}
	var failed []error
	if m.o.Tell != nil {
		for _, n := range notices {
			if err := m.o.Tell(ctx, n); err != nil {
				failed = append(failed, fmt.Errorf("tell that virus scanning is %s: %w", n.Kind, err))
			}
		}
	}
	return errors.Join(failed...)
}

// write keeps what the look saw and answers what is to be told.
func (m *Monitor) write(ctx context.Context, saw look, now time.Time) ([]Notice, error) {
	tx, err := m.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// Another server's look that hangs holding the lock is not waited for long.
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO virus_scanner_state (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING`); err != nil {
		return nil, err
	}
	var (
		checked, downSince, toldDown, published, toldStale *time.Time
		engine, database                                   *string
	)
	if err := tx.QueryRow(ctx, `
		SELECT checked_at, down_since, told_down_at, engine_version, database_version, database_date, told_stale_at
		FROM virus_scanner_state FOR UPDATE`).Scan(&checked, &downSince, &toldDown, &engine, &database, &published, &toldStale); err != nil {
		return nil, err
	}
	// Another server already wrote a look as new as this one.
	if checked != nil && !checked.Before(now) {
		return nil, nil
	}

	var notices []Notice
	working := saw.clamd && (m.o.Milter == "" || saw.milter)
	if working {
		if downSince != nil && toldDown != nil {
			notices = append(notices, Notice{Kind: NoticeBack, At: now, Since: *downSince})
		}
		downSince, toldDown = nil, nil
	} else {
		if downSince == nil {
			downSince = &now
		}
		if toldDown == nil && now.Sub(*downSince) >= DownAlertAfter {
			notices = append(notices, Notice{Kind: NoticeStopped, At: now, Since: *downSince})
			toldDown = &now
		}
	}
	if saw.clamd {
		engine, database, published = orNil(saw.version.Engine), orNil(saw.version.Database), nil
		if !saw.version.Published.IsZero() {
			p := saw.version.Published
			published = &p
		}
		if published != nil && now.Sub(*published) > StaleAfter {
			if toldStale == nil {
				notices = append(notices, Notice{Kind: NoticeStale, At: now, Published: *published})
				toldStale = &now
			}
		} else {
			toldStale = nil
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE virus_scanner_state SET checked_at = $1, answering = $2, milter_answering = $3, down_since = $4,
		       told_down_at = $5, engine_version = $6, database_version = $7, database_date = $8, told_stale_at = $9`,
		now, saw.clamd, saw.milter, downSince, toldDown, engine, database, published, toldStale); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return notices, nil
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return &s
}

// PruneBlocks deletes the counts of what was blocked more than BlocksKept
// ago, and answers how many.
func (m *Monitor) PruneBlocks(ctx context.Context) (int64, error) {
	tag, err := m.db.Exec(ctx, `DELETE FROM virus_blocks WHERE created_at < $1`, m.o.Now().Add(-BlocksKept))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// wakeGap is the least time between two looks a failing scan asks for, so a
// flood of refused uploads does not become a flood of looks.
const wakeGap = 5 * time.Second

// Run looks every MonitorEvery, and at once when a scan finds the scanner
// not answering, until ctx ends; and once a day prunes old counts. A server
// without a scanner returns at once.
func (m *Monitor) Run(ctx context.Context) {
	if !Enabled(m.scanner) {
		return
	}
	fail := func(err error) {
		if err != nil && ctx.Err() == nil && m.o.OnError != nil {
			m.o.OnError(err)
		}
	}
	ticker := time.NewTicker(m.o.Every)
	defer ticker.Stop()
	var pruned, last time.Time
	for {
		last = time.Now()
		fail(m.RunOnce(ctx))
		if time.Since(pruned) >= 24*time.Hour {
			_, err := m.PruneBlocks(ctx)
			fail(err)
			pruned = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
			if gap := wakeGap - time.Since(last); gap > 0 {
				t := time.NewTimer(gap)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
		}
	}
}
