package quota

// Usage, quotas and the organization's settings against the test database.
// Written before the build, from .scratch/drive/spec.md section 1; names the
// spec does not fix are in .scratch/drive/stage-1-test-contract.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ── fixture ───────────────────────────────────────────────────────────────

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	org  *testsupport.Org
	svc  *Service
	// Ann and Bob are ordinary members; Hal holds storage.manage through the
	// admin role; Mo has members.manage only.
	ann, bob, hal, mo uuid.UUID
	channel           uuid.UUID
	call              uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testsupport.DB(t)
	e := &env{t: t, pool: pool, org: testsupport.SeedOrg(t, pool)}
	e.svc = NewService(pool)
	e.ann = e.person("Ann Archer", "member")
	e.bob = e.person("Bob Baker", "member")
	e.hal = e.person("Hal Admin", "admin")
	e.mo = e.person("Mo Members", "member")
	e.channel = testsupport.SeedChannel(t, pool, e.org, "general", e.org.OwnerID, e.ann, e.bob, e.hal, e.mo)
	e.call = e.seedCall()
	return e
}

func (e *env) ctx() context.Context { return context.Background() }

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) person(name, role string) uuid.UUID {
	e.t.Helper()
	email := strings.ToLower(strings.ReplaceAll(name, " ", ".")) + "-" + uuid.NewString()[:6] + "@example.test"
	id := testsupport.SeedUser(e.t, e.pool, e.org, email, role)
	e.exec(`UPDATE users SET name = $1 WHERE id = $2`, name, id)
	return id
}

func (e *env) seedCall() uuid.UUID {
	e.t.Helper()
	id := uuid.New()
	e.exec(`INSERT INTO calls (id, org_id, room_name, call_type, status, created_by)
		VALUES ($1, $2, $3, 'video', 'active', $4)`, id, e.org.ID, "room-"+id.String(), e.org.OwnerID)
	return id
}

var keySeq struct {
	sync.Mutex
	n int
}

func nextKey(prefix string) string {
	keySeq.Lock()
	defer keySeq.Unlock()
	keySeq.n++
	return fmt.Sprintf("%s/%06d-%s", prefix, keySeq.n, uuid.NewString()[:8])
}

// chatFile stores a chat file of size bytes uploaded by who; sent says whether
// it went with a message. Returns the attachment and its message (nil if unsent).
func (e *env) chatFile(who uuid.UUID, size int64, sent bool) (uuid.UUID, *uuid.UUID) {
	e.t.Helper()
	var msg *uuid.UUID
	if sent {
		id := uuid.New()
		e.exec(`INSERT INTO messages (id, org_id, channel_id, user_id, content, created_at)
			VALUES ($1, $2, $3, $4, 'here', NOW())`, id, e.org.ID, e.channel, who)
		msg = &id
	}
	var att uuid.UUID
	key := nextKey("org-" + e.org.ID.String() + "/chat/" + e.channel.String())
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, message_id)
		VALUES ($1, $2, 'chat', $3, $4, 'file.bin', 'application/octet-stream', $5, $6) RETURNING id
	`, e.org.ID, who, e.channel.String(), key, size, msg).Scan(&att); err != nil {
		e.t.Fatalf("seed chat file: %v", err)
	}
	return att, msg
}

// taskFile stores a file of size bytes on a new task's comment, uploaded by who.
func (e *env) taskFile(who uuid.UUID, size int64) (attachment, task uuid.UUID) {
	e.t.Helper()
	task = uuid.New()
	e.exec(`INSERT INTO tasks (id, org_id, reporter_id, title, status, priority, created_at)
		VALUES ($1, $2, $3, 'Task', 'todo', 'medium', NOW())`, task, e.org.ID, who)
	comment := uuid.New()
	e.exec(`INSERT INTO task_comments (id, task_id, user_id, content, created_at) VALUES ($1, $2, $3, 'see file', NOW())`, comment, task, who)
	key := nextKey("org-" + e.org.ID.String() + "/tasks/" + task.String())
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, comment_id)
		VALUES ($1, $2, 'tasks', $3, $4, 'spec.pdf', 'application/pdf', $5, $6) RETURNING id
	`, e.org.ID, who, task.String(), key, size, comment).Scan(&attachment); err != nil {
		e.t.Fatalf("seed task file: %v", err)
	}
	return attachment, task
}

// meetingFile stores a file sent in the meeting's chat by a member.
func (e *env) meetingFile(who uuid.UUID, size int64) uuid.UUID {
	e.t.Helper()
	msg := uuid.New()
	e.exec(`INSERT INTO call_messages (id, call_id, sender_user_id, sender_name, content) VALUES ($1, $2, $3, 'Member', '')`, msg, e.call, who)
	var id uuid.UUID
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO call_message_files (org_id, call_id, message_id, uploaded_by_user, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, $3, $4, $5, 'deck.pdf', 'application/pdf', $6) RETURNING id
	`, e.org.ID, e.call, msg, who, nextKey("org-"+e.org.ID.String()+"/meetings/"+e.call.String()), size).Scan(&id); err != nil {
		e.t.Fatalf("seed meeting file: %v", err)
	}
	return id
}

// guestFile stores a file a guest sent in the meeting's chat.
func (e *env) guestFile(size int64) uuid.UUID {
	e.t.Helper()
	guest, msg := uuid.New(), uuid.New()
	e.exec(`INSERT INTO call_guests (id, call_id, name) VALUES ($1, $2, 'Pat Partner')`, guest, e.call)
	e.exec(`INSERT INTO call_messages (id, call_id, sender_guest_id, sender_name, content) VALUES ($1, $2, $3, 'Pat Partner', '')`, msg, e.call, guest)
	var id uuid.UUID
	if err := e.pool.QueryRow(e.ctx(), `
		INSERT INTO call_message_files (org_id, call_id, message_id, uploaded_by_guest, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, $3, $4, $5, 'notes.txt', 'text/plain', $6) RETURNING id
	`, e.org.ID, e.call, msg, guest, nextKey("org-"+e.org.ID.String()+"/meetings/"+e.call.String()), size).Scan(&id); err != nil {
		e.t.Fatalf("seed guest file: %v", err)
	}
	return id
}

func (e *env) used(who uuid.UUID) int64 {
	e.t.Helper()
	n, err := e.svc.Used(e.ctx(), e.org.ID, who)
	if err != nil {
		e.t.Fatalf("used: %v", err)
	}
	return n
}

func (e *env) me(who uuid.UUID) *Me {
	e.t.Helper()
	m, err := e.svc.Me(e.ctx(), e.org.ID, who)
	if err != nil {
		e.t.Fatalf("me: %v", err)
	}
	return m
}

func (e *env) setPerson(who uuid.UUID, mode string, q *int64) {
	e.t.Helper()
	if err := e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, who, mode, q); err != nil {
		e.t.Fatalf("set %s quota: %v", mode, err)
	}
}

func (e *env) setOrg(defaultQuota int64, total *int64) {
	e.t.Helper()
	if err := e.svc.SetSettings(e.ctx(), e.org.ID, e.hal, defaultQuota, total); err != nil {
		e.t.Fatalf("set settings: %v", err)
	}
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx(), sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func isQuotaRefusal(err error) bool { return apperrors.IsCode(err, apperrors.CodeQuotaExceeded) }

// ── Q-1: the default ──────────────────────────────────────────────────────

func TestQ1AMemberWithNoRowHasTheDefaultQuota(t *testing.T) {
	e := newEnv(t)
	if n := e.count(`SELECT COUNT(*) FROM org_storage_settings WHERE org_id = $1`, e.org.ID); n != 0 {
		t.Fatalf("Q-1 starts from an organization with no settings row, found %d", n)
	}
	m := e.me(e.ann)
	if m.QuotaBytes == nil || *m.QuotaBytes != 5368709120 {
		t.Errorf("Q-1: quotaBytes 5,368,709,120, got %v", m.QuotaBytes)
	}
	if m.UsedBytes != 0 || m.State != OK || m.OrgState != OK || m.OrgQuotaBytes != nil {
		t.Errorf("Q-1: nothing used, ok, and the organization has no limit: %+v", m)
	}
	s, err := e.svc.Settings(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultQuotaBytes != 5368709120 || s.OrgQuotaBytes != nil || s.OrgState != OK {
		t.Errorf("Q-1: the organization behaves as if it had the defaults: %+v", s)
	}
}

// ── Q-2 and Q-24: migration 0069 ──────────────────────────────────────────

func migration0069(t *testing.T) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join("..", "..", "migrations", "0069_*.up.sql"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("one migration 0069 (0069_storage_quotas.up.sql), found %v (%v)", matches, err)
	}
	if filepath.Base(matches[0]) != "0069_storage_quotas.up.sql" {
		t.Errorf("the spec names it 0069_storage_quotas: %s", matches[0])
	}
	raw, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// stripSQLComments drops -- comments, so a word in a comment is not a statement.
func stripSQLComments(sql string) string {
	return regexp.MustCompile(`(?m)--.*$`).ReplaceAllString(sql, "")
}

// Q-2: the migration deletes nothing, and somebody already over 5 GB is full
// afterwards with every file still there.
func TestQ2TheMigrationDeletesNothingAndABigUserIsFull(t *testing.T) {
	e := newEnv(t)
	// "ON DELETE CASCADE" and "ON DELETE SET NULL" on a new foreign key say what
	// happens later, when a user or organization goes; they delete nothing now.
	sql := regexp.MustCompile(`ON DELETE (CASCADE|SET NULL|RESTRICT|NO ACTION)`).ReplaceAllString(strings.ToUpper(stripSQLComments(migration0069(t))), "")
	for _, word := range []string{"DELETE ", "TRUNCATE", "DROP TABLE", "DROP COLUMN"} {
		if strings.Contains(sql, word) {
			t.Errorf("Q-2: migration 0069 must not %s anything", strings.TrimSpace(word))
		}
	}
	// Somebody who sent 6 GB in chat before quotas existed.
	a, _ := e.chatFile(e.ann, 3<<30, true)
	b, _ := e.chatFile(e.ann, 3<<30, true)
	m := e.me(e.ann)
	if m.UsedBytes != 6<<30 || m.State != Full {
		t.Errorf("Q-2: over 5 GB is full: %+v", m)
	}
	if n := e.count(`SELECT COUNT(*) FROM attachments WHERE id = ANY($1) AND deleted_at IS NULL AND removed_at IS NULL`, []uuid.UUID{a, b}); n != 2 {
		t.Errorf("Q-2: every file is still there, found %d of 2", n)
	}
}

// Q-24: the migration gives storage.manage to the system admin role, and only
// there; the owner keeps "*"; a custom role is left alone.
func TestQ24TheMigrationGivesStorageManageToSystemAdminsOnly(t *testing.T) {
	e := newEnv(t)
	sql := stripSQLComments(migration0069(t))
	update := regexp.MustCompile(`(?is)UPDATE\s+roles\s+SET.*?;`).FindString(sql)
	if update == "" || !strings.Contains(update, "storage.manage") {
		t.Fatalf("Q-24: migration 0069 updates roles with storage.manage: %q", update)
	}

	// The roles as they were before 0069: the seeded admin without the new key.
	e.exec(`UPDATE roles SET permissions = permissions - 'storage.manage' WHERE org_id = $1`, e.org.ID)
	custom := uuid.New()
	e.exec(`INSERT INTO roles (id, org_id, name, permissions, is_system, created_at)
		VALUES ($1, $2, 'HR', '["leave.approve"]'::jsonb, false, NOW())`, custom, e.org.ID)
	customAdmin := uuid.New()
	e.exec(`INSERT INTO roles (id, org_id, name, permissions, is_system, created_at)
		VALUES ($1, $2, 'admin-like', '["members.manage"]'::jsonb, false, NOW())`, customAdmin, e.org.ID)

	e.exec(update)
	e.exec(update) // run twice: it must not add the key twice

	perms := func(id uuid.UUID) []string {
		var raw []byte
		if err := e.pool.QueryRow(e.ctx(), `SELECT permissions FROM roles WHERE id = $1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var out []string
		_ = json.Unmarshal(raw, &out)
		return out
	}
	countOf := func(list []string, key string) int {
		n := 0
		for _, p := range list {
			if p == key {
				n++
			}
		}
		return n
	}
	if got := perms(e.org.RoleIDs["admin"]); countOf(got, "storage.manage") != 1 {
		t.Errorf("Q-24: the system admin role gets storage.manage once: %v", got)
	}
	if got := perms(e.org.RoleIDs["owner"]); len(got) != 1 || got[0] != "*" {
		t.Errorf("Q-24: the owner keeps *: %v", got)
	}
	for name, id := range map[string]uuid.UUID{"member": e.org.RoleIDs["member"], "manager": e.org.RoleIDs["manager"], "custom": custom, "custom admin-like": customAdmin} {
		if got := perms(id); countOf(got, "storage.manage") != 0 {
			t.Errorf("Q-24: the %s role is left alone: %v", name, got)
		}
	}
}

// ── Q-3, Q-4, Q-5: what counts ────────────────────────────────────────────

func TestQ3UsageCountsChatTaskAndMeetingFilesTheyUploaded(t *testing.T) {
	e := newEnv(t)
	e.chatFile(e.ann, 100, true)
	e.chatFile(e.ann, 20, false) // waiting to be sent still counts
	e.taskFile(e.ann, 300)
	e.meetingFile(e.ann, 4000)
	// Somebody else's files are theirs.
	e.chatFile(e.bob, 7, true)
	e.taskFile(e.bob, 70)
	e.meetingFile(e.bob, 700)

	m := e.me(e.ann)
	if m.UsedBytes != 4420 {
		t.Errorf("Q-3: Ann uses 100 + 20 + 300 + 4,000 = 4,420, got %d", m.UsedBytes)
	}
	want := Breakdown{MyFiles: 0, Trash: 0, Chat: 120, Tasks: 300, Meetings: 4000}
	if m.Breakdown != want {
		t.Errorf("Q-3: breakdown %+v, want %+v", m.Breakdown, want)
	}
	if got := e.used(e.bob); got != 777 {
		t.Errorf("Q-3: Bob uses 777, got %d", got)
	}
}

func TestQ3ADeletedMessagesFileAndADeletedTasksFileStopCounting(t *testing.T) {
	e := newEnv(t)
	_, msg := e.chatFile(e.ann, 100, true)
	_, task := e.taskFile(e.ann, 300)
	e.chatFile(e.ann, 5, true)
	if got := e.used(e.ann); got != 405 {
		t.Fatalf("Q-3: before: %d", got)
	}

	// Deleting a message today marks the message, and its files may keep a
	// NULL deleted_at: usage joins the message.
	e.exec(`UPDATE messages SET deleted_at = NOW() WHERE id = $1`, *msg)
	if got := e.used(e.ann); got != 305 {
		t.Errorf("Q-3: a deleted message's file stops counting: %d", got)
	}
	// Deleting a task marks only the task.
	e.exec(`UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, task)
	if got := e.used(e.ann); got != 5 {
		t.Errorf("Q-3: a deleted task's file stops counting: %d", got)
	}
	// A file deleted on its own (discarded, swept) does not count either.
	other, _ := e.chatFile(e.ann, 1000, false)
	e.exec(`UPDATE attachments SET deleted_at = NOW() WHERE id = $1`, other)
	if got := e.used(e.ann); got != 5 {
		t.Errorf("Q-3: a deleted file does not count: %d", got)
	}
}

func TestQ4ProfilePicturesBrandingExportsAndRecordingsDoNotCount(t *testing.T) {
	e := newEnv(t)
	for _, category := range []string{"avatars", "exports", "recordings"} {
		e.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes)
			VALUES ($1, $2, $3, $4, $5, 'x', 'image/png', 1000000)`,
			e.org.ID, e.ann, category, e.ann.String(), nextKey("org-"+e.org.ID.String()+"/"+category+"/"+e.ann.String()))
	}
	e.exec(`UPDATE organizations SET logo_url = 'https://example.test/logo.png' WHERE id = $1`, e.org.ID)
	e.exec(`UPDATE users SET avatar_url = 'https://example.test/me.png' WHERE id = $1`, e.ann)
	// A two-hour recording Ann started.
	e.exec(`INSERT INTO call_recordings (org_id, call_id, object_key, status, started_by, size_bytes)
		VALUES ($1, $2, $3, 'ready', $4, 900000000)`, e.org.ID, e.call, nextKey("org-"+e.org.ID.String()+"/recordings/"+e.call.String()), e.ann)

	if got := e.used(e.ann); got != 0 {
		t.Errorf("Q-4: none of that counts against Ann: %d", got)
	}
	// The recording still counts in the organization's total.
	org, err := e.svc.OrgUsed(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if org != 900000000 {
		t.Errorf("Q-4 (decided here 4): a recording counts in the organization's total only: %d", org)
	}
}

func TestQ5AGuestsMeetingFileCountsAgainstNobodyButTheOrganization(t *testing.T) {
	e := newEnv(t)
	e.meetingFile(e.ann, 10)
	e.guestFile(5000)

	for _, who := range []uuid.UUID{e.ann, e.bob, e.hal, e.org.OwnerID} {
		want := int64(0)
		if who == e.ann {
			want = 10
		}
		if got := e.used(who); got != want {
			t.Errorf("Q-5: a guest's file adds nothing to anybody: %s uses %d", who, got)
		}
	}
	people, err := e.svc.People(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if people.GuestBytes != 5000 {
		t.Errorf("Q-5: guestBytes 5,000, got %d", people.GuestBytes)
	}
	org, err := e.svc.OrgUsed(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if org != 5010 {
		t.Errorf("Q-5: the organization uses 5,010, got %d", org)
	}
}

// Former members' conversation files count only in the organization's total,
// shown as "Former members".
func TestAFormerMembersFilesCountOnlyInTheOrganization(t *testing.T) {
	e := newEnv(t)
	e.chatFile(e.bob, 800, true)
	e.chatFile(e.ann, 1, true)
	e.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, e.bob)

	people, err := e.svc.People(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if people.FormerMembersBytes != 800 {
		t.Errorf("former members: 800, got %d", people.FormerMembersBytes)
	}
	for _, p := range people.People {
		if p.UserID == e.bob {
			t.Errorf("a deactivated person is not listed: %+v", p)
		}
	}
	if org, _ := e.svc.OrgUsed(e.ctx(), e.org.ID); org != 801 {
		t.Errorf("the organization still counts them: %d", org)
	}
}

// A removed file counts against nobody from the moment removed_at is set
// (spec, "What counts"; the server side of Q-34 and Q-44).
func TestQ34ARemovedFileStopsCountingAtOnce(t *testing.T) {
	e := newEnv(t)
	chat, _ := e.chatFile(e.ann, 100, true)
	task, _ := e.taskFile(e.ann, 200)
	meet := e.meetingFile(e.ann, 400)
	if got := e.used(e.ann); got != 700 {
		t.Fatalf("before: %d", got)
	}
	e.exec(`UPDATE attachments SET removed_at = NOW(), removed_by = $2 WHERE id = $1`, chat, e.ann)
	e.exec(`UPDATE attachments SET removed_at = NOW(), removed_by = $2 WHERE id = $1`, task, e.ann)
	e.exec(`UPDATE call_message_files SET removed_at = NOW(), removed_by = $2 WHERE id = $1`, meet, e.ann)
	if got := e.used(e.ann); got != 0 {
		t.Errorf("Q-34: removed files count against nobody, even before their bytes are gone: %d", got)
	}
	if org, _ := e.svc.OrgUsed(e.ctx(), e.org.ID); org != 0 {
		t.Errorf("Q-34: nor against the organization: %d", org)
	}
}

// ── Q-15 to Q-20: quotas ──────────────────────────────────────────────────

func TestQ15NoLimitIsNeverRefusedByTheirOwnQuota(t *testing.T) {
	e := newEnv(t)
	e.setPerson(e.ann, ModeUnlimited, nil)
	e.chatFile(e.ann, 7<<30, true)
	m := e.me(e.ann)
	if m.QuotaBytes != nil || m.State != OK {
		t.Errorf("Q-15: no limit, ok, at 7 GB: %+v", m)
	}
	if err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "huge.mp4", 1<<40); err != nil {
		t.Errorf("Q-15: never refused by their own quota: %v", err)
	}
}

func TestQ16TheOrganizationsTotalRefusesMembersAndGuests(t *testing.T) {
	e := newEnv(t)
	total := int64(10000)
	e.setOrg(DefaultQuotaBytes, &total)
	e.chatFile(e.bob, 9000, true)
	e.guestFile(1000)

	m := e.me(e.ann)
	if m.OrgState != Full || m.OrgQuotaBytes == nil || *m.OrgQuotaBytes != 10000 || m.State != OK {
		t.Errorf("Q-16: Ann has room, the organization is full: %+v", m)
	}
	err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "a.txt", 1)
	if !isQuotaRefusal(err) {
		t.Fatalf("Q-16: a member with room is refused by the organization's total: %v", err)
	}
	if got := apperrors.GetMessage(err); got != OrgRefusal(10000) {
		t.Errorf("Q-16: the organization's words: %q", got)
	}
	if d := apperrors.GetDetails(err); d["scope"] != "organization" {
		t.Errorf("Q-16: the refusal says it is the organization's: %v", d)
	}
	if err := e.svc.CheckGuest(e.ctx(), e.org.ID, "b.txt", 1); !isQuotaRefusal(err) {
		t.Errorf("Q-16: a guest's file is refused too: %v", err)
	}
	// An administrator with no limit of their own is refused as well.
	e.setPerson(e.hal, ModeUnlimited, nil)
	if err := e.svc.Check(e.ctx(), e.org.ID, e.hal, "c.txt", 1); !isQuotaRefusal(err) {
		t.Errorf("Q-15/Q-16: no personal limit, and still the organization's total: %v", err)
	}
	// Raising the total lets them in again.
	more := int64(20000)
	e.setOrg(DefaultQuotaBytes, &more)
	if err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "a.txt", 1); err != nil {
		t.Errorf("Q-16: under a higher total: %v", err)
	}
}

func TestQ16TheOrganizationWarnsAtNinetyPercentOfItsTotal(t *testing.T) {
	e := newEnv(t)
	total := int64(10000)
	e.setOrg(DefaultQuotaBytes, &total)
	e.chatFile(e.bob, 8999, true)
	if s, _ := e.svc.Settings(e.ctx(), e.org.ID); s.OrgState != OK || s.OrgUsedBytes != 8999 {
		t.Errorf("Q-16: 89.99%% is ok: %+v", s)
	}
	e.chatFile(e.bob, 1, true)
	if s, _ := e.svc.Settings(e.ctx(), e.org.ID); s.OrgState != Warning {
		t.Errorf("Q-16: 90%% is a warning: %+v", s)
	}
}

func TestQ17WithNoTotalTheOrganizationIsNeverWarningOrFull(t *testing.T) {
	e := newEnv(t)
	e.setPerson(e.ann, ModeUnlimited, nil)
	e.chatFile(e.ann, 1<<40, true)
	s, err := e.svc.Settings(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.OrgQuotaBytes != nil || s.OrgState != OK || s.OrgUsedBytes != 1<<40 {
		t.Errorf("Q-17: no total, ok, whatever is used: %+v", s)
	}
	if m := e.me(e.bob); m.OrgState != OK {
		t.Errorf("Q-17: everybody sees the organization ok: %+v", m)
	}
}

func TestQ18AQuotaOfZeroOrBelowUsageIsFullAndKeepsEveryFile(t *testing.T) {
	e := newEnv(t)
	zero := int64(0)
	e.setPerson(e.bob, ModeCustom, &zero)
	if m := e.me(e.bob); m.State != Full || m.QuotaBytes == nil || *m.QuotaBytes != 0 {
		t.Errorf("Q-18: a quota of 0 is full: %+v", m)
	}
	if err := e.svc.Check(e.ctx(), e.org.ID, e.bob, "a.txt", 1); !isQuotaRefusal(err) {
		t.Errorf("Q-18: and refuses every upload: %v", err)
	}

	a, _ := e.chatFile(e.ann, 3000, true)
	b, _ := e.taskFile(e.ann, 3000)
	low := int64(1000)
	e.setPerson(e.ann, ModeCustom, &low)
	m := e.me(e.ann)
	if m.State != Full || m.UsedBytes != 6000 {
		t.Errorf("Q-18: below usage is full, and usage is unchanged: %+v", m)
	}
	if n := e.count(`SELECT COUNT(*) FROM attachments WHERE id = ANY($1) AND deleted_at IS NULL AND removed_at IS NULL`, []uuid.UUID{a, b}); n != 2 {
		t.Errorf("Q-18: nothing is deleted because of a quota: %d of 2 left", n)
	}
}

func TestQ19ModeDefaultRemovesTheRowSoTheyFollowTheDefault(t *testing.T) {
	e := newEnv(t)
	twenty := int64(20 << 30)
	e.setPerson(e.ann, ModeCustom, &twenty)
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas WHERE user_id = $1`, e.ann); n != 1 {
		t.Fatalf("Q-19: a custom quota is a row: %d", n)
	}
	e.setPerson(e.ann, ModeDefault, nil)
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas WHERE user_id = $1`, e.ann); n != 0 {
		t.Errorf("Q-19: mode default removes the row: %d", n)
	}
	e.setOrg(7<<30, nil)
	if m := e.me(e.ann); m.QuotaBytes == nil || *m.QuotaBytes != 7<<30 {
		t.Errorf("Q-19: they follow a later change to the default: %+v", m.QuotaBytes)
	}
	// Unlimited is a row with no number.
	e.setPerson(e.ann, ModeUnlimited, nil)
	var q *int64
	if err := e.pool.QueryRow(e.ctx(), `SELECT quota_bytes FROM storage_quotas WHERE user_id = $1`, e.ann).Scan(&q); err != nil || q != nil {
		t.Errorf("unlimited is a row with quota_bytes NULL: %v %v", q, err)
	}
}

func TestQ20ChangingTheDefaultChangesOnlyThoseOnTheDefault(t *testing.T) {
	e := newEnv(t)
	twenty := int64(20 << 30)
	e.setPerson(e.bob, ModeCustom, &twenty)
	e.setPerson(e.hal, ModeUnlimited, nil)
	e.setOrg(2<<30, nil)

	if m := e.me(e.ann); m.QuotaBytes == nil || *m.QuotaBytes != 2<<30 {
		t.Errorf("Q-20: on the default, Ann has the new default: %v", m.QuotaBytes)
	}
	if m := e.me(e.bob); m.QuotaBytes == nil || *m.QuotaBytes != 20<<30 {
		t.Errorf("Q-20: a custom quota is untouched: %v", m.QuotaBytes)
	}
	if m := e.me(e.hal); m.QuotaBytes != nil {
		t.Errorf("Q-20: no limit is untouched: %v", *m.QuotaBytes)
	}
	people, err := e.svc.People(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, p := range people.People {
		switch p.UserID {
		case e.ann:
			seen++
			if !p.QuotaIsDefault || p.QuotaBytes == nil || *p.QuotaBytes != 2<<30 {
				t.Errorf("Q-20: Ann's row says default: %+v", p)
			}
		case e.bob:
			seen++
			if p.QuotaIsDefault || p.QuotaBytes == nil || *p.QuotaBytes != 20<<30 {
				t.Errorf("Q-20: Bob's row says custom: %+v", p)
			}
		case e.hal:
			seen++
			if p.QuotaIsDefault || p.QuotaBytes != nil {
				t.Errorf("Q-20: Hal's row says no limit: %+v", p)
			}
		}
	}
	if seen != 3 {
		t.Errorf("every active member is listed: saw %d of 3", seen)
	}
}

func TestPeopleAreSortedByUsageAndCarryTheirState(t *testing.T) {
	e := newEnv(t)
	small := int64(1000)
	e.setPerson(e.ann, ModeCustom, &small)
	e.chatFile(e.ann, 950, true)
	e.chatFile(e.bob, 5000, true)
	people, err := e.svc.People(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(people.People) < 2 || people.People[0].UserID != e.bob || people.People[1].UserID != e.ann {
		t.Fatalf("most used first: %+v", people.People)
	}
	if people.People[1].State != Warning || people.People[1].Name != "Ann Archer" || people.People[1].UsedBytes != 950 {
		t.Errorf("each person carries name, usage and state: %+v", people.People[1])
	}
}

func TestQuotasOutsideTheRangeAreRefused(t *testing.T) {
	e := newEnv(t)
	neg := int64(-1)
	tooBig := MaxQuotaBytes + 1
	maxOK := MaxQuotaBytes
	for name, err := range map[string]error{
		"negative person":     e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, ModeCustom, &neg),
		"too big person":      e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, ModeCustom, &tooBig),
		"custom with nothing": e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, ModeCustom, nil),
		"unknown mode":        e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, "lots", nil),
		"negative default":    e.svc.SetSettings(e.ctx(), e.org.ID, e.hal, -1, nil),
		"too big default":     e.svc.SetSettings(e.ctx(), e.org.ID, e.hal, MaxQuotaBytes+1, nil),
		"negative total":      e.svc.SetSettings(e.ctx(), e.org.ID, e.hal, DefaultQuotaBytes, &neg),
	} {
		if !apperrors.IsCode(err, apperrors.CodeValidation) {
			t.Errorf("%s is a validation error: %v", name, err)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas WHERE org_id = $1`, e.org.ID) + e.count(`SELECT COUNT(*) FROM audit_logs WHERE org_id = $1`, e.org.ID); n != 0 {
		t.Errorf("nothing refused was written: %d rows", n)
	}
	if err := e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, e.ann, ModeCustom, &maxOK); err != nil {
		t.Errorf("100 TB exactly is allowed: %v", err)
	}
}

// ── Q-22: another organization ───────────────────────────────────────────

func TestQ22AnotherOrganizationsPersonIsNotFoundAndNothingChanges(t *testing.T) {
	e := newEnv(t)
	other := testsupport.SeedOrg(t, e.pool)
	stranger := testsupport.SeedUser(t, e.pool, other, "stranger-"+uuid.NewString()[:6]+"@example.test", "member")
	q := int64(1)
	err := e.svc.SetPersonQuota(e.ctx(), e.org.ID, e.hal, stranger, ModeCustom, &q)
	if !errors.Is(err, apperrors.ErrNotFound) && !apperrors.IsCode(err, apperrors.CodeNotFound) {
		t.Errorf("Q-22: not found: %v", err)
	}
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas WHERE user_id = $1`, stranger); n != 0 {
		t.Errorf("Q-22: nothing changed for the stranger: %d rows", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM audit_logs`); n != 0 {
		t.Errorf("Q-22: nothing audited: %d rows", n)
	}
}

// ── Q-23: every change is audited ────────────────────────────────────────

type auditRow struct {
	actor        *uuid.UUID
	action       string
	resourceType string
	resourceID   *uuid.UUID
	old, new     map[string]any
}

func (e *env) auditRows() []auditRow {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx(), `
		SELECT user_id, action, resource_type, resource_id, old_value, new_value
		FROM audit_logs WHERE org_id = $1 ORDER BY created_at, id`, e.org.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		var oldRaw, newRaw []byte
		if err := rows.Scan(&r.actor, &r.action, &r.resourceType, &r.resourceID, &oldRaw, &newRaw); err != nil {
			e.t.Fatal(err)
		}
		_ = json.Unmarshal(oldRaw, &r.old)
		_ = json.Unmarshal(newRaw, &r.new)
		out = append(out, r)
	}
	return out
}

func TestQ23EveryQuotaChangeWritesOneAuditRow(t *testing.T) {
	e := newEnv(t)
	twenty := int64(20 << 30)
	e.setPerson(e.ann, ModeCustom, &twenty)
	e.setPerson(e.ann, ModeUnlimited, nil)
	e.setPerson(e.ann, ModeDefault, nil)
	total := int64(500 << 30)
	e.setOrg(DefaultQuotaBytes, &total) // the default is unchanged: one row, for the total
	e.setOrg(10<<30, &total)            // the total is unchanged: one row, for the default
	e.setOrg(10<<30, &total)            // nothing changed: no row

	rows := e.auditRows()
	if len(rows) != 5 {
		t.Fatalf("Q-23: one row per change, five changes: %d rows %+v", len(rows), rows)
	}
	for _, r := range rows {
		if r.actor == nil || *r.actor != e.hal || r.resourceType != "storage" {
			t.Errorf("Q-23: the actor and the resource type: %+v", r)
		}
	}
	num := func(v any) any {
		if f, ok := v.(float64); ok {
			return int64(f)
		}
		return v
	}
	person := rows[0]
	if person.action != "storage.person_quota_changed" || person.resourceID == nil || *person.resourceID != e.ann {
		t.Errorf("Q-23: a person's change names them: %+v", person)
	}
	if person.old["mode"] != "default" || num(person.old["quotaBytes"]) != DefaultQuotaBytes ||
		person.new["mode"] != "custom" || num(person.new["quotaBytes"]) != int64(20<<30) {
		t.Errorf("Q-23: from the default 5 GB to custom 20 GB: old %v new %v", person.old, person.new)
	}
	if rows[1].new["mode"] != "unlimited" || rows[1].new["quotaBytes"] != nil {
		t.Errorf("Q-23: to no limit: %v", rows[1].new)
	}
	if rows[2].old["mode"] != "unlimited" || rows[2].new["mode"] != "default" {
		t.Errorf("Q-23: back to the default: %v -> %v", rows[2].old, rows[2].new)
	}
	if rows[3].action != "storage.org_quota_changed" || rows[3].old["quotaBytes"] != nil || num(rows[3].new["quotaBytes"]) != int64(500<<30) || rows[3].resourceID != nil {
		t.Errorf("Q-23: the organization's total from none to 500 GB: %+v", rows[3])
	}
	if rows[4].action != "storage.default_quota_changed" || num(rows[4].old["quotaBytes"]) != DefaultQuotaBytes || num(rows[4].new["quotaBytes"]) != int64(10<<30) {
		t.Errorf("Q-23: the default from 5 GB to 10 GB: %+v", rows[4])
	}

	changes, err := e.svc.Changes(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 5 || changes[0].Action != "storage.default_quota_changed" || changes[4].Action != "storage.person_quota_changed" {
		t.Fatalf("Q-23: the changes, newest first: %+v", changes)
	}
	last := changes[4]
	if last.ActorName != "Hal Admin" || last.PersonID == nil || *last.PersonID != e.ann || last.PersonName != "Ann Archer" {
		t.Errorf("Q-23: who changed whose quota: %+v", last)
	}
	if !strings.Contains(string(last.OldValue), `"default"`) || !strings.Contains(string(last.NewValue), `"custom"`) {
		t.Errorf("Q-23: from what to what: %s -> %s", last.OldValue, last.NewValue)
	}
}

func TestQ23TheChangesListStopsAtFifty(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 55; i++ {
		q := int64(1000 + i)
		e.setPerson(e.ann, ModeCustom, &q)
	}
	changes, err := e.svc.Changes(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 50 {
		t.Errorf("Q-23: the latest 50: %d", len(changes))
	}
	if !strings.Contains(string(changes[0].NewValue), "1054") {
		t.Errorf("Q-23: newest first: %s", changes[0].NewValue)
	}
	// Other organizations' rows never show.
	other := testsupport.SeedOrg(t, e.pool)
	if c, _ := e.svc.Changes(e.ctx(), other.ID); len(c) != 0 {
		t.Errorf("another organization sees none of it: %d", len(c))
	}
}

// ── Q-25: teams ───────────────────────────────────────────────────────────

func TestQ25APersonOnTwoTeamsCountsInBoth(t *testing.T) {
	e := newEnv(t)
	backend := testsupport.SeedTeam(t, e.pool, e.org, "Backend", &e.hal, nil, e.ann, e.bob)
	sales := testsupport.SeedTeam(t, e.pool, e.org, "Sales", nil, nil, e.ann)
	e.chatFile(e.ann, 100, true)
	e.chatFile(e.bob, 10, true)
	e.chatFile(e.hal, 1, true) // a manager who is not a direct member is not counted

	teams, err := e.svc.Teams(e.ctx(), e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]Team{}
	for _, tm := range teams {
		got[tm.TeamID] = tm
	}
	if b := got[backend]; b.Name != "Backend" || b.MemberCount != 2 || b.MembersUsedBytes != 110 || b.TeamFolderBytes != 0 {
		t.Errorf("Q-25: Backend is Ann and Bob, 110 bytes, no team folder yet: %+v", b)
	}
	if s := got[sales]; s.MemberCount != 1 || s.MembersUsedBytes != 100 {
		t.Errorf("Q-25: Ann counts in Sales as well: %+v", s)
	}
}

// ── The checks ────────────────────────────────────────────────────────────

func TestTheCheckRefusesWithTheNumbersAndTheWords(t *testing.T) {
	e := newEnv(t)
	q := int64(1000)
	e.setPerson(e.ann, ModeCustom, &q)
	e.chatFile(e.ann, 950, true)

	if err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "ok.txt", 50); err != nil {
		t.Errorf("Q-7: reaching exactly 100%% is allowed: %v", err)
	}
	err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "estimate.pdf", 100)
	if !isQuotaRefusal(err) {
		t.Fatalf("Q-9: refused: %v", err)
	}
	if got := apperrors.GetMessage(err); got != PersonRefusal("estimate.pdf", 100, 950, 1000) {
		t.Errorf("Q-9: the words: %q", got)
	}
	d := apperrors.GetDetails(err)
	if fmt.Sprint(d["usedBytes"]) != "950" || fmt.Sprint(d["quotaBytes"]) != "1000" || d["scope"] != "person" {
		t.Errorf("Q-9: the numbers: %v", d)
	}
}

// Q-13: under the owner's lock, two recordings at once cannot both slip under.
func TestQ13TheLockedCheckLetsOnlyOneOfTwoUploadsIn(t *testing.T) {
	e := newEnv(t)
	q := int64(1000)
	e.setPerson(e.ann, ModeCustom, &q)

	// Both asked for with 600 declared: both fit an empty quota.
	for i := 0; i < 2; i++ {
		if err := e.svc.Check(e.ctx(), e.org.ID, e.ann, "half.bin", 600); err != nil {
			t.Fatalf("Q-13: upload %d gets a URL: %v", i+1, err)
		}
	}

	// Both recorded at the same moment, each in its own transaction that
	// checks under the lock and then writes the row.
	var wg sync.WaitGroup
	results := make([]error, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			tx, err := e.pool.Begin(e.ctx())
			if err != nil {
				results[i] = err
				return
			}
			defer func() { _ = tx.Rollback(e.ctx()) }()
			if err := e.svc.CheckTx(e.ctx(), tx, e.org.ID, e.ann, "half.bin", 600); err != nil {
				results[i] = err
				return
			}
			if _, err := tx.Exec(e.ctx(), `
				INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes)
				VALUES ($1, $2, 'chat', $3, $4, 'half.bin', 'application/octet-stream', 600)`,
				e.org.ID, e.ann, e.channel.String(), nextKey("org-"+e.org.ID.String()+"/chat/"+e.channel.String())); err != nil {
				results[i] = err
				return
			}
			results[i] = tx.Commit(e.ctx())
		}(i)
	}
	close(start)
	wg.Wait()

	ok, refused := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case isQuotaRefusal(err):
			refused++
		default:
			t.Errorf("Q-13: unexpected error: %v", err)
		}
	}
	if ok != 1 || refused != 1 {
		t.Errorf("Q-13: one in, one refused: %d in, %d refused", ok, refused)
	}
	if got := e.used(e.ann); got != 600 {
		t.Errorf("Q-13: usage ends at 600: %d", got)
	}
}
