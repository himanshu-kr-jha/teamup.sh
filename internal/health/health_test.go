package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/calls"
	"github.com/teamup/teamup/internal/health/tally"
	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
)

// fakeMailer keeps what it was asked to send.
type fakeMailer struct {
	mu         sync.Mutex
	sent       []mail.Message
	configured bool
	// fail, when set, is what every send answers, as a mail server that is down.
	fail error
}

func (m *fakeMailer) Send(_ context.Context, _ uuid.UUID, msg mail.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.sent = append(m.sent, msg)
	return nil
}

func (m *fakeMailer) Configured(context.Context, uuid.UUID) bool { return m.configured }

func (m *fakeMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

type env struct {
	db     *pgxpool.Pool
	org    *testsupport.Org
	other  *testsupport.Org
	member uuid.UUID
	mailer *fakeMailer
	now    time.Time
	mailOn bool
	svc    *Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testsupport.DB(t)
	testsupport.Truncate(t, db)
	e := &env{db: db, mailer: &fakeMailer{configured: true}}
	e.org = testsupport.SeedOrg(t, db)
	e.other = testsupport.SeedOrg(t, db)
	e.member = testsupport.SeedUser(t, db, e.org, "member-"+uuid.NewString()[:6]+"@example.test", "member")
	// A Monday at 10:00 UTC; the owner's zone is UTC.
	e.now = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)
	e.svc = e.service()
	return e
}

func (e *env) service() *Service {
	return New(Deps{
		DB: e.db, Quota: quota.NewService(e.db), Mailer: e.mailer, BaseURL: "https://teamup.example",
		MailOn: func() bool { return e.mailOn },
		Disk:   func() (uint64, uint64, error) { return 100, 5, nil },
		Standups: func(context.Context, uuid.UUID, uuid.UUID, time.Time, time.Time) ([]calls.StandupRate, error) {
			return []calls.StandupRate{{ID: uuid.New(), Name: "Platform stand-up", Present: 6, Expected: 10}}, nil
		},
		Logger: zerolog.Nop(),
		Now:    func() time.Time { return e.now },
	})
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.db.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) signedIn(t *testing.T, user uuid.UUID, at time.Time) {
	t.Helper()
	e.exec(t, `INSERT INTO refresh_tokens (user_id, session_id, token_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $4)`, user, uuid.NewString(), uuid.NewString(), at)
}

func (e *env) router(user uuid.UUID, orgID uuid.UUID, role string, perms ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", orgID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{role})
		if perms != nil {
			c.Set("user_permissions", perms)
		}
		c.Next()
	})
	RegisterRoutes(api, e.svc)
	return r
}

func call(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestTheReportCountsTheLastSevenDays(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// The owner used TeamUp yesterday; the member last did 10 days ago; a
	// third person was invited and never came; a fourth in another
	// organization never came either and is not counted.
	e.signedIn(t, e.org.OwnerID, e.now.Add(-24*time.Hour))
	e.signedIn(t, e.member, e.now.Add(-10*24*time.Hour))
	testsupport.SeedUser(t, e.db, e.org, "never@example.test", "member")
	testsupport.SeedUser(t, e.db, e.other, "elsewhere@example.test", "member")

	// One overdue task and one stale one in a project, one overdue in none,
	// and a done overdue task that does not count. Another organization's
	// overdue task does not count.
	project := uuid.New()
	e.exec(t, `INSERT INTO projects (id, org_id, name, key) VALUES ($1, $2, 'Photon', 'PHO')`, project, e.org.ID)
	e.exec(t, `INSERT INTO tasks (org_id, project_id, reporter_id, title, due_date, updated_at) VALUES
		($1, $2, $3, 'late', $4, $5),
		($1, $2, $3, 'forgotten', NULL, $6),
		($1, NULL, $3, 'late too', $4, $5)`,
		e.org.ID, project, e.org.OwnerID, e.now.Add(-48*time.Hour), e.now, e.now.Add(-20*24*time.Hour))
	e.exec(t, `INSERT INTO tasks (org_id, reporter_id, title, status, due_date, updated_at) VALUES ($1, $2, 'done', 'done', $3, $4)`,
		e.org.ID, e.org.OwnerID, e.now.Add(-48*time.Hour), e.now)
	e.exec(t, `INSERT INTO projects (id, org_id, name, key) VALUES ($1, $2, 'Else', 'ELS')`, uuid.New(), e.other.ID)
	e.exec(t, `INSERT INTO tasks (org_id, reporter_id, title, due_date) VALUES ($1, $2, 'theirs', $3)`,
		e.other.ID, e.other.OwnerID, e.now.Add(-48*time.Hour))

	// A leave request waiting 3 days counts; one from yesterday does not.
	e.exec(t, `INSERT INTO leave_periods (org_id, user_id, starts_on, status, created_at) VALUES
		($1, $2, '2027-01-11', 'pending', $3), ($1, $2, '2027-01-12', 'pending', $4)`,
		e.org.ID, e.member, e.now.Add(-72*time.Hour), e.now.Add(-24*time.Hour))

	// Failures, only this organization's and this week's.
	tally.Count(ctx, e.db, e.org.ID, tally.Push)
	tally.Count(ctx, e.db, e.org.ID, tally.Email)
	tally.Count(ctx, e.db, e.org.ID, tally.Mail)
	tally.Count(ctx, e.db, e.other.ID, tally.Push)

	r, err := e.svc.Build(ctx, e.org.ID, e.org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if r.People.NotSignedInCount != 1 || r.People.NotSignedIn[0].ID != e.member {
		t.Errorf("not signed in = %+v, want only the member", r.People.NotSignedIn)
	}
	if r.People.NeverJoinedCount != 1 || r.People.NeverJoined[0].Email != "never@example.test" {
		t.Errorf("never joined = %+v, want only never@", r.People.NeverJoined)
	}
	if r.Tasks.Overdue != 2 || r.Tasks.Stale != 1 {
		t.Errorf("tasks = %d overdue, %d stale; want 2 and 1", r.Tasks.Overdue, r.Tasks.Stale)
	}
	if len(r.Tasks.Projects) != 2 || r.Tasks.Projects[0].Key != "PHO" || r.Tasks.Projects[0].Link != "/tasks?view=all&projects=PHO" {
		t.Errorf("projects = %+v, want Photon first, then no project", r.Tasks.Projects)
	}
	if r.LeaveCount != 1 || r.Leave[0].StartsOn != "2027-01-11" {
		t.Errorf("leave = %+v, want only the request from 3 days ago", r.Leave)
	}
	if r.PushFailed != 1 || r.EmailFailed != 1 {
		t.Errorf("push %d email %d, want 1 and 1", r.PushFailed, r.EmailFailed)
	}
	if r.Mail != nil {
		t.Errorf("mail = %+v, want nothing on a server without Mail", r.Mail)
	}
	if len(r.Standups) != 1 || r.Standups[0].Rate == nil || *r.Standups[0].Rate != 60 {
		t.Errorf("stand-ups = %+v, want one at 60%%", r.Standups)
	}
	if r.Server.DiskTotalBytes == nil || r.Server.DatabaseBytes == nil {
		t.Errorf("server = %+v, want the disk and the database", r.Server)
	}
	keys := map[string]bool{}
	for _, l := range r.Lines {
		keys[strings.SplitN(l.Key, ":", 2)[0]] = true
		if l.Link == "" {
			t.Errorf("line %q links nowhere", l.Text)
		}
	}
	for _, k := range []string{"disk", "leave", "overdue", "stale", "standup", "never_joined", "not_signed_in", "email", "push"} {
		if !keys[k] {
			t.Errorf("no %s line in %+v", k, r.Lines)
		}
	}
	if keys["mail"] {
		t.Error("a Mail line on a server without Mail")
	}

	e.mailOn = true
	r, err = e.svc.Build(ctx, e.org.ID, e.org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Mail == nil || r.Mail.Failed != 1 {
		t.Errorf("mail = %+v, want 1 failed once Mail is on", r.Mail)
	}
}

func TestOnlyAdministratorsReadTheirOwnOrganization(t *testing.T) {
	e := newEnv(t)
	// A member is refused everything.
	member := e.router(e.member, e.org.ID, "member", []string{}...)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/org/health"},
		{http.MethodGet, "/api/org/health/settings"},
		{http.MethodPut, "/api/org/health/settings"},
		{http.MethodPost, "/api/org/health/send"},
	} {
		if w := call(t, member, c.method, c.path, SettingsInput{EmailOn: false, Weekday: 1, Time: "09:00"}); w.Code != http.StatusForbidden {
			t.Errorf("member %s %s = %d, want 403", c.method, c.path, w.Code)
		}
	}

	// An administrator reads their own organization only: the numbers are
	// the session's organization's, whatever else is in the database.
	testsupport.SeedUser(t, e.db, e.other, "elsewhere@example.test", "member")
	admin := e.router(e.org.OwnerID, e.org.ID, "owner")
	w := call(t, admin, http.MethodGet, "/api/org/health", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin = %d: %s", w.Code, w.Body.String())
	}
	var r Report
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	for _, p := range append(r.People.NeverJoined, r.People.NotSignedIn...) {
		if p.Email == "elsewhere@example.test" {
			t.Error("another organization's person is in the report")
		}
	}

	// An administrator of the other organization changing settings changes theirs, not ours.
	otherAdmin := e.router(e.other.OwnerID, e.other.ID, "owner")
	if w := call(t, otherAdmin, http.MethodPut, "/api/org/health/settings", SettingsInput{EmailOn: false, Weekday: 3, Time: "07:30"}); w.Code != http.StatusOK {
		t.Fatalf("other admin = %d: %s", w.Code, w.Body.String())
	}
	st, err := e.svc.Settings(context.Background(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !st.EmailOn || st.Weekday != 1 || st.Time != "09:00" {
		t.Errorf("ours = %+v, want the defaults still", st)
	}
}

func TestSettingsAreCheckedSavedAndAudited(t *testing.T) {
	e := newEnv(t)
	admin := e.router(e.org.OwnerID, e.org.ID, "owner")
	for _, bad := range []SettingsInput{{Weekday: 7, Time: "09:00"}, {Weekday: 1, Time: "9am"}, {Weekday: 1, Time: "24:00"}} {
		if w := call(t, admin, http.MethodPut, "/api/org/health/settings", bad); w.Code != http.StatusBadRequest {
			t.Errorf("%+v = %d, want 400", bad, w.Code)
		}
	}
	w := call(t, admin, http.MethodPut, "/api/org/health/settings", SettingsInput{EmailOn: false, Weekday: 5, Time: "16:45"})
	if w.Code != http.StatusOK {
		t.Fatalf("save = %d: %s", w.Code, w.Body.String())
	}
	var st Settings
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.EmailOn || st.Weekday != 5 || st.Time != "16:45" || st.TimeZone != "UTC" {
		t.Errorf("saved = %+v", st)
	}
	var n int
	if err := e.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE org_id = $1 AND action = 'org.health_email_updated' AND user_id = $2`,
		e.org.ID, e.org.OwnerID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("audit rows = %d, want 1", n)
	}
}

func TestTheWeeklyEmailIsDueOnTheDayFromItsTime(t *testing.T) {
	kolkata, _ := time.LoadLocation("Asia/Kolkata")
	monday9 := time.Date(2027, 1, 4, 9, 0, 0, 0, kolkata)
	cases := []struct {
		now  time.Time
		want bool
	}{
		{monday9.Add(-time.Minute), false},
		{monday9, true},
		{monday9.Add(10 * time.Hour), true},
		{monday9.Add(24 * time.Hour), false},
	}
	for _, c := range cases {
		week, ok := due(c.now.UTC(), kolkata, 1, "09:00")
		if ok != c.want {
			t.Errorf("due at %v = %v, want %v", c.now, ok, c.want)
		}
		if ok && week != "2027-01-04" {
			t.Errorf("week = %s, want 2027-01-04", week)
		}
	}
	// The week is named by its Monday whatever the day, so moving the day
	// within a week does not send it twice. Sunday closes the week.
	for _, c := range []struct {
		at      time.Time
		weekday int
	}{
		{time.Date(2027, 1, 6, 9, 30, 0, 0, kolkata), 3},
		{time.Date(2027, 1, 10, 9, 30, 0, 0, kolkata), 0},
	} {
		week, ok := due(c.at.UTC(), kolkata, c.weekday, "09:00")
		if !ok || week != "2027-01-04" {
			t.Errorf("due on %s = %s, %v; want the week of 2027-01-04", c.at.Weekday(), week, ok)
		}
	}
}

func TestMovingTheDayDoesNotSendTheWeekTwice(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 2 {
		t.Fatalf("sent %d on Monday, want 2", got)
	}
	// After Monday's email an administrator moves it to Wednesday.
	e.exec(t, `INSERT INTO org_health_settings (org_id, weekday) VALUES ($1, 3)`, e.org.ID)
	e.now = e.now.Add(48 * time.Hour)
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 2 {
		t.Errorf("sent %d by Wednesday, want still 2: the week already had its email", got)
	}
	// The next Wednesday it goes.
	e.now = e.now.Add(7 * 24 * time.Hour)
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 3 {
		t.Errorf("sent %d the next Wednesday, want 3", got)
	}
}

func TestAWeekNobodyGotIsTriedAgain(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mailer.fail = errors.New("mail server down")
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	e.mailer.fail = nil
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 2 {
		t.Errorf("sent %d once mail came back, want 2 (one per organization)", got)
	}
	st, err := e.svc.Settings(ctx, e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastSent == nil {
		t.Error("the settings do not say when it last went")
	}
}

func TestTwoServersSendTheWeekOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Two servers, one database, one mailer counting what both send.
	a, b := e.service(), e.service()
	var wg sync.WaitGroup
	for _, s := range []*Service{a, b, a, b} {
		wg.Add(1)
		go func(s *Service) {
			defer wg.Done()
			if _, err := s.SweepWeekly(ctx); err != nil {
				t.Error(err)
			}
		}(s)
	}
	wg.Wait()
	// The organization has one administrator, its owner; the other
	// organization has its own. Each gets one email.
	if got := e.mailer.count(); got != 2 {
		t.Fatalf("sent %d emails, want 2 (one per organization's owner)", got)
	}
	for _, m := range e.mailer.sent {
		if !strings.Contains(m.Subject, "health check") || !strings.Contains(m.Body, "https://teamup.example/organization?tab=health") {
			t.Errorf("email = %q / %q", m.Subject, m.Body)
		}
		if m.To == "" || strings.Contains(m.To, "member-") {
			t.Errorf("sent to %q, want only administrators", m.To)
		}
	}
	// Later the same day nothing goes again.
	e.now = e.now.Add(3 * time.Hour)
	if _, err := a.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 2 {
		t.Errorf("sent %d, want still 2", got)
	}
	st, err := a.Settings(ctx, e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastSent == nil {
		t.Error("the settings do not say when it last went")
	}
}

func TestSwitchedOffOrUnsendableItWaits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.exec(t, `INSERT INTO org_health_settings (org_id, email_on) VALUES ($1, FALSE)`, e.org.ID)
	e.exec(t, `INSERT INTO org_health_settings (org_id, weekday) VALUES ($1, 3)`, e.other.ID)
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 0 {
		t.Fatalf("sent %d, want none: one is off, the other is on Wednesdays", got)
	}

	// Mail not set up: the week is not claimed, so it goes once it is.
	e.exec(t, `UPDATE org_health_settings SET email_on = TRUE WHERE org_id = $1`, e.org.ID)
	e.mailer.configured = false
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	e.mailer.configured = true
	if _, err := e.svc.SweepWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.mailer.count(); got != 1 {
		t.Errorf("sent %d, want 1 once mail works", got)
	}
}

func TestTheSettingsSayWhetherEmailCanGoOut(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st, err := e.svc.Settings(ctx, e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !st.CanSend {
		t.Error("with email set up the settings say it cannot go out")
	}
	e.mailer.configured = false
	if st, err = e.svc.Settings(ctx, e.org.ID); err != nil {
		t.Fatal(err)
	}
	if st.CanSend {
		t.Error("without email set up the settings say it can go out")
	}
}

func TestSendNowNeedsMail(t *testing.T) {
	e := newEnv(t)
	admin := e.router(e.org.OwnerID, e.org.ID, "owner")
	e.mailer.configured = false
	if w := call(t, admin, http.MethodPost, "/api/org/health/send", nil); w.Code != http.StatusBadRequest {
		t.Errorf("without mail = %d, want 400", w.Code)
	}
	e.mailer.configured = true
	if w := call(t, admin, http.MethodPost, "/api/org/health/send", nil); w.Code != http.StatusNoContent {
		t.Fatalf("send = %d: %s", w.Code, w.Body.String())
	}
	if e.mailer.count() != 1 || e.mailer.sent[0].To != e.org.OwnerMail {
		t.Errorf("sent = %+v, want one to the owner", e.mailer.sent)
	}
}
