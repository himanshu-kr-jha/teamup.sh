package virusscan_test

// AV-15: the virus scanner's monitor (.scratch/mail/spec.md, section 11,
// "When the scanner is down"; .scratch/mail/stage-11-test-contract.md). It
// runs in the test (Monitor.RunOnce) with the test's clock, so 10 minutes and
// 3 days are moved, not waited for; what it wrote is read from
// virus_scanner_state, and who was told from the notifications table.
// virusscantest.Fake stands in for clamd, and a listener of the test's own
// for the milter, except in TestMonitorSeesTheTestScanner, which looks at the
// test services' real clamd and clamav-milter.

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/notifications"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
	"github.com/teamup/teamup/internal/virusscan"
)

const (
	stoppedTitle = "Virus scanning has stopped"
	backTitle    = "Virus scanning is working again"
	staleTitle   = "Virus signatures are out of date"
)

// milterPort is a port that answers like the milter's, or not, on demand.
type milterPort struct {
	t    *testing.T
	addr string
	ln   net.Listener
}

func openMilterPort(t *testing.T) *milterPort {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &milterPort{t: t, addr: ln.Addr().String(), ln: ln}
	go m.accept(ln)
	t.Cleanup(func() { _ = m.ln.Close() })
	return m
}

func (m *milterPort) accept(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_ = c.Close()
	}
}

// close stops answering; open answers again, on the same port.
func (m *milterPort) close() { _ = m.ln.Close() }

func (m *milterPort) open() {
	m.t.Helper()
	ln, err := net.Listen("tcp", m.addr)
	if err != nil {
		m.t.Fatal(err)
	}
	m.ln = ln
	go m.accept(ln)
}

type monitorWorld struct {
	t       *testing.T
	pool    *pgxpool.Pool
	fake    *virusscantest.Fake
	milter  *milterPort
	now     time.Time
	org     *testsupport.Org
	admin   uuid.UUID // the system admin role, which holds mail.manage (the owner holds "*")
	postman uuid.UUID // a custom role holding mail.manage
	member  uuid.UUID
	setup   *mailsetup.Service
}

// newMonitorWorld is an organization with its owner, an admin, a holder of
// mail.manage through a role of its own and a plain member; the scanner and
// the milter answering; and nothing the monitor wrote before.
func newMonitorWorld(t *testing.T) *monitorWorld {
	t.Helper()
	pool := testsupport.DB(t)
	ctx := context.Background()
	for _, table := range []string{"virus_scanner_state", "notifications"} {
		if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	w := &monitorWorld{t: t, pool: pool, fake: &virusscantest.Fake{}, milter: openMilterPort(t),
		now: time.Date(2026, 12, 31, 14, 5, 0, 0, time.UTC)}
	w.fake.SetVersion(virusscan.Version{Engine: "1.4.7", Database: "28210", Published: w.now.Add(-6 * time.Hour)})
	w.org = testsupport.SeedOrg(t, pool)
	w.admin = testsupport.SeedUser(t, pool, w.org, "ada-"+uuid.NewString()[:8]+"@example.test", "admin")
	w.member = testsupport.SeedUser(t, pool, w.org, "sam-"+uuid.NewString()[:8]+"@example.test", "member")
	w.postman = testsupport.SeedUser(t, pool, w.org, "pat-"+uuid.NewString()[:8]+"@example.test", "member")
	role := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO roles (id, org_id, name, permissions) VALUES ($1, $2, 'Postmaster', '["mail.manage"]')`, role, w.org.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, w.postman, role); err != nil {
		t.Fatal(err)
	}
	setup, err := mailsetup.NewService(pool, nil, mailsetup.Config{Milter: "clamav:7357", ScannerOn: true}, "monitor-test-secret-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	setup.SetNotifier(notifications.NewService(pool, nil, notifications.Config{}))
	w.setup = setup
	return w
}

// monitor is a monitor of the world's scanner and milter on the world's clock.
func (w *monitorWorld) monitor() *virusscan.Monitor {
	return virusscan.NewMonitor(w.pool, w.fake, virusscan.MonitorOptions{
		Milter:  w.milter.addr,
		Tell:    w.setup.TellVirusScanning,
		Now:     func() time.Time { return w.now },
		Timeout: 2 * time.Second,
	})
}

func (w *monitorWorld) run(m *virusscan.Monitor) {
	w.t.Helper()
	if err := m.RunOnce(context.Background()); err != nil {
		w.t.Fatalf("the monitor's look: %v", err)
	}
}

type told struct {
	user        uuid.UUID
	title, body string
	kind, url   string
}

// told is every notification of the monitor's kind, oldest first.
func (w *monitorWorld) told() []told {
	w.t.Helper()
	rows, err := w.pool.Query(context.Background(), `
		SELECT user_id, title, body, type, COALESCE(data->>'url', '') FROM notifications
		WHERE type = $1 AND org_id = $2 ORDER BY created_at, title`, mailsetup.VirusNotificationKind, w.org.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []told
	for rows.Next() {
		var n told
		if err := rows.Scan(&n.user, &n.title, &n.body, &n.kind, &n.url); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// toldEach says each of the mail administrators got exactly one notification
// titled title, and nobody else got one.
func (w *monitorWorld) toldEach(title string) []told {
	w.t.Helper()
	var got []told
	per := map[uuid.UUID]int{}
	for _, n := range w.told() {
		if n.title == title {
			got = append(got, n)
			per[n.user]++
		}
	}
	for who, name := range map[uuid.UUID]string{w.org.OwnerID: "the owner (\"*\")", w.admin: "an admin", w.postman: "a holder of mail.manage through a role of its own"} {
		if per[who] != 1 {
			w.t.Errorf("%s has one %q, got %d", name, title, per[who])
		}
	}
	if per[w.member] != 0 {
		w.t.Errorf("a member without mail.manage is told nothing, got %d %q", per[w.member], title)
	}
	for _, n := range got {
		if n.url != "/admin?tab=mail" {
			w.t.Errorf("%q opens Organization, Mail, got %q", title, n.url)
		}
	}
	return got
}

func (w *monitorWorld) state() (answering, milter bool, checked *time.Time, downSince *time.Time) {
	w.t.Helper()
	if err := w.pool.QueryRow(context.Background(), `SELECT answering, milter_answering, checked_at, down_since FROM virus_scanner_state`).
		Scan(&answering, &milter, &checked, &downSince); err != nil {
		w.t.Fatal(err)
	}
	return
}

func TestMonitorAlertsAfterTenMinutes(t *testing.T) {
	w := newMonitorWorld(t)
	m := w.monitor()
	w.run(m)
	if answering, milter, checked, _ := w.state(); !answering || !milter || checked == nil || !checked.Equal(w.now) {
		t.Fatalf("with both answering, the monitor writes so, at its look: %v %v %v", answering, milter, checked)
	}

	w.fake.Down(true)
	start := w.now
	for minute := 1; minute <= 10; minute++ {
		w.now = start.Add(time.Duration(minute) * time.Minute)
		w.run(m)
	}
	if n := w.told(); len(n) != 0 {
		t.Fatalf("down 9 minutes tells nobody yet, got %+v", n)
	}
	if answering, _, _, since := w.state(); answering || since == nil || !since.Equal(start.Add(time.Minute)) {
		t.Errorf("the state says not answering since the first look that found it so: %v %v", answering, since)
	}

	w.now = start.Add(11 * time.Minute)
	w.run(m)
	for _, n := range w.toldEach(stoppedTitle) {
		want := "Mail from outside is waiting at the senders' servers and uploads are refused until it answers again. Down since 14:06."
		if n.body != want {
			t.Errorf("the notice says\n %q\nwant\n %q", n.body, want)
		}
	}

	// One outage notifies once, however long it lasts.
	for minute := 12; minute <= 60; minute += 4 {
		w.now = start.Add(time.Duration(minute) * time.Minute)
		w.run(m)
	}
	w.toldEach(stoppedTitle)
	if n := len(w.told()); n != 3 {
		t.Errorf("an hour down is still one notice each, got %d in all", n)
	}
}

func TestMonitorAlertsOnceBack(t *testing.T) {
	w := newMonitorWorld(t)
	m := w.monitor()
	w.fake.Down(true)
	w.run(m)
	w.now = w.now.Add(10 * time.Minute)
	w.run(m)
	w.toldEach(stoppedTitle)

	w.fake.Down(false)
	w.now = w.now.Add(30 * time.Second)
	w.run(m)
	for _, n := range w.toldEach(backTitle) {
		if !strings.Contains(n.body, "14:05") || !strings.Contains(n.body, "14:15") {
			t.Errorf("the notice says when it was down: %q", n.body)
		}
	}
	if answering, _, _, since := w.state(); !answering || since != nil {
		t.Errorf("answering again, nothing is down: %v %v", answering, since)
	}
	w.now = w.now.Add(30 * time.Second)
	w.run(m)
	w.toldEach(backTitle)

	// An outage shorter than 10 minutes tells nobody, coming or going.
	w.fake.Down(true)
	w.now = w.now.Add(time.Minute)
	w.run(m)
	w.now = w.now.Add(5 * time.Minute)
	w.run(m)
	w.fake.Down(false)
	w.now = w.now.Add(time.Minute)
	w.run(m)
	if n := len(w.told()); n != 6 {
		t.Errorf("a short outage tells nobody: %d notifications, want the 6 before", n)
	}

	// The milter down is the scanner down too: mail from outside waits.
	w.milter.close()
	w.now = w.now.Add(time.Minute)
	w.run(m)
	if _, milter, _, since := w.state(); milter || since == nil {
		t.Errorf("with the milter's port closed, the monitor says so: %v %v", milter, since)
	}
	w.now = w.now.Add(10 * time.Minute)
	w.run(m)
	if got := len(w.told()); got != 9 {
		t.Errorf("the milter down 10 minutes tells each administrator once: %d notifications, want 9", got)
	}
	w.milter.open()
	w.now = w.now.Add(time.Minute)
	w.run(m)
	if _, milter, _, since := w.state(); !milter || since != nil {
		t.Errorf("with the milter back, nothing is down: %v %v", milter, since)
	}
}

func TestMonitorStaleSignatures(t *testing.T) {
	w := newMonitorWorld(t)
	m := w.monitor()
	w.fake.SetVersion(virusscan.Version{Engine: "1.4.7", Database: "28210", Published: w.now.Add(-71 * time.Hour)})
	w.run(m)
	if n := w.told(); len(n) != 0 {
		t.Fatalf("signatures under 3 days old tell nobody, got %+v", n)
	}
	var engine, database string
	var date *time.Time
	if err := w.pool.QueryRow(context.Background(), `SELECT engine_version, database_version, database_date FROM virus_scanner_state`).Scan(&engine, &database, &date); err != nil {
		t.Fatal(err)
	}
	if engine != "1.4.7" || database != "28210" || date == nil || !date.Equal(w.now.Add(-71*time.Hour)) {
		t.Errorf("the state keeps what VERSION said: %q %q %v", engine, database, date)
	}

	w.fake.SetVersion(virusscan.Version{Engine: "1.4.7", Database: "28210", Published: w.now.Add(-4 * 24 * time.Hour)})
	w.now = w.now.Add(time.Minute) // a look of its own: one at the same instant is the same look
	w.run(m)
	for _, n := range w.toldEach(staleTitle) {
		if !strings.Contains(n.body, "27 December 2026") {
			t.Errorf("the notice names the signatures' date: %q", n.body)
		}
	}
	w.now = w.now.Add(time.Hour)
	w.run(m)
	w.toldEach(staleTitle)

	// Fresh signatures, and later old ones again: told again.
	w.fake.SetVersion(virusscan.Version{Engine: "1.4.7", Database: "28211", Published: w.now.Add(-time.Hour)})
	w.now = w.now.Add(time.Minute) // a look of its own: one at the same instant is the same look
	w.run(m)
	w.now = w.now.Add(5 * 24 * time.Hour)
	w.run(m)
	if n := len(w.told()); n != 6 {
		t.Errorf("signatures out of date again are told again: %d notifications, want 6", n)
	}

	// The test database has no date, and is never out of date.
	w2 := newMonitorWorld(t)
	w2.fake.SetVersion(virusscan.Version{Engine: "1.4.7"})
	m2 := w2.monitor()
	w2.run(m2)
	w2.now = w2.now.Add(30 * 24 * time.Hour)
	w2.run(m2)
	if n := w2.told(); len(n) != 0 {
		t.Errorf("signatures without a date tell nobody, got %+v", n)
	}
}

func TestMonitorOneInstance(t *testing.T) {
	w := newMonitorWorld(t)
	a, b := w.monitor(), w.monitor()
	w.fake.Down(true)
	both := func() {
		var wg sync.WaitGroup
		for _, m := range []*virusscan.Monitor{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := m.RunOnce(context.Background()); err != nil {
					t.Errorf("a monitor's look: %v", err)
				}
			}()
		}
		wg.Wait()
	}
	both()
	w.now = w.now.Add(10 * time.Minute)
	both()
	w.now = w.now.Add(time.Minute)
	both()
	w.toldEach(stoppedTitle)
	w.fake.Down(false)
	w.now = w.now.Add(time.Minute)
	both()
	w.toldEach(backTitle)
	w.fake.SetVersion(virusscan.Version{Engine: "1.4.7", Database: "28210", Published: w.now.Add(-5 * 24 * time.Hour)})
	w.now = w.now.Add(time.Minute) // a look of its own: one at the same instant is the same look
	both()
	w.now = w.now.Add(time.Minute) // a look of its own: one at the same instant is the same look
	both()
	w.toldEach(staleTitle)

	// A count is kept a year, the card reading 30 days of it.
	for _, age := range []time.Duration{366 * 24 * time.Hour, 364 * 24 * time.Hour} {
		if _, err := w.pool.Exec(context.Background(), `INSERT INTO virus_blocks (org_id, source, created_at) VALUES ($1, 'chat', $2)`, w.org.ID, w.now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := a.PruneBlocks(context.Background()); err != nil || n != 1 {
		t.Errorf("a count over a year old is pruned, and only it: %d %v", n, err)
	}
}

// The monitor of a server as production sets it up, against the test
// services' clamd and the milter's port as this machine reaches it
// (TEAMUP_TEST_CLAMAV_MILTER_CHECK): both answer, VERSION has no database
// with the test signature alone, and "Turn on mailboxes" then finds the
// scanner seen.
func TestMonitorSeesTheTestScanner(t *testing.T) {
	pool := testsupport.DB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM virus_scanner_state`); err != nil {
		t.Fatal(err)
	}
	clamd := virusscantest.Clamd(t)
	m := virusscan.NewMonitor(pool, clamd, virusscan.MonitorOptions{Milter: virusscantest.MilterCheck(t)})
	if err := m.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var answering, milter bool
	var engine, database *string
	var date, checked *time.Time
	if err := pool.QueryRow(ctx, `SELECT answering, milter_answering, engine_version, database_version, database_date, checked_at FROM virus_scanner_state`).
		Scan(&answering, &milter, &engine, &database, &date, &checked); err != nil {
		t.Fatal(err)
	}
	if !answering || !milter {
		t.Errorf("the test clamd and milter answer: clamd %v, milter %v", answering, milter)
	}
	if engine == nil || *engine != "1.4.7" || database != nil || date != nil {
		t.Errorf("VERSION of the test database is the engine alone: %v %v %v", engine, database, date)
	}
	if checked == nil || time.Since(*checked) > time.Minute {
		t.Errorf("the look is written with its time: %v", checked)
	}
	setup, err := mailsetup.NewService(pool, nil, mailsetup.Config{Milter: "clamav:7357", ScannerOn: true, RequireScanner: true}, "monitor-test-secret-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if err := setup.ScannerNeeded(ctx); err != nil {
		t.Errorf("with the monitor's look a moment ago, turning mailboxes on does not wait for the scanner: %v", err)
	}

	// A server whose milter the monitor cannot reach is not seen answering.
	closed := openMilterPort(t)
	closed.close()
	m = virusscan.NewMonitor(pool, clamd, virusscan.MonitorOptions{Milter: closed.addr, Timeout: 2 * time.Second})
	if err := m.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := setup.ScannerNeeded(ctx); err == nil {
		t.Errorf("with the milter not answering, turning mailboxes on waits for the scanner")
	}
}

// A scan that finds the scanner not answering makes the monitor look at
// once, rather than at its next turn, so the state and its notice do not
// wait for it; a scan the caller cancelled does not.
func TestFailedScanWakesTheMonitor(t *testing.T) {
	pool := testsupport.DB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := pool.Exec(ctx, `DELETE FROM virus_scanner_state`); err != nil {
		t.Fatal(err)
	}
	fake := &virusscantest.Fake{}
	fake.SetVersion(virusscan.Version{Engine: "1.4.7"})
	m := virusscan.NewMonitor(pool, fake, virusscan.MonitorOptions{Every: time.Hour, Timeout: 2 * time.Second})
	if virusscan.Enabled(virusscan.NewMonitor(pool, virusscan.Off, virusscan.MonitorOptions{}).Scanner()) {
		t.Errorf("the monitor's scanner of a server without one is Off")
	}
	answering := func() bool {
		var a bool
		if err := pool.QueryRow(ctx, `SELECT answering FROM virus_scanner_state`).Scan(&a); err != nil {
			return false
		}
		return a
	}
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	wait := func(want bool, what string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for answering() != want {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	wait(true, "the monitor looks as soon as it runs")

	scanner := m.Scanner()
	fake.Down(true)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err := scanner.Scan(cancelled, strings.NewReader("hello"), 5); err == nil {
		t.Fatal("a scan while the fake is down fails")
	}
	time.Sleep(time.Second)
	if !answering() {
		t.Errorf("a scan the caller cancelled is not the scanner down")
	}
	if _, err := scanner.Scan(ctx, strings.NewReader("hello"), 5); !errors.Is(err, virusscan.ErrUnavailable) {
		t.Fatalf("a scan while the fake is down is ErrUnavailable, got %v", err)
	}
	wait(false, "a scan the scanner did not answer makes the monitor look at once, an hour before its turn")
	cancel()
	<-done
}

// failingFor is the notifications service, failing for one organization.
type failingFor struct {
	*notifications.Service
	org uuid.UUID
}

func (f failingFor) NotifyMany(ctx context.Context, orgID uuid.UUID, users []uuid.UUID, kind, title, body string, data map[string]any) error {
	if orgID == f.org {
		return errors.New("the notifications table is not answering for this organization")
	}
	return f.Service.NotifyMany(ctx, orgID, users, kind, title, body, data)
}

// An organization that cannot be told does not stop the others being told,
// and nobody is told twice for it at the next looks: the state is written
// before anybody is told.
func TestMonitorTellsPastAFailingOrganization(t *testing.T) {
	w := newMonitorWorld(t)
	broken := testsupport.SeedOrg(t, w.pool)
	w.setup.SetNotifier(failingFor{Service: notifications.NewService(w.pool, nil, notifications.Config{}), org: broken.ID})
	m := w.monitor()
	w.fake.Down(true)
	w.run(m)
	w.now = w.now.Add(10 * time.Minute)
	w.run(m)
	w.toldEach(stoppedTitle)
	for range 3 {
		w.now = w.now.Add(30 * time.Second)
		w.run(m)
	}
	w.toldEach(stoppedTitle)
	var brokenTold int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE org_id = $1`, broken.ID).Scan(&brokenTold); err != nil {
		t.Fatal(err)
	}
	if brokenTold != 0 {
		t.Errorf("the organization that could not be told has nothing, got %d", brokenTold)
	}
}
