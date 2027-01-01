package webmail

// MI-1 and MI-2: "Make a task" from a message, with the real tasks service.
// The task's title is the subject, its description starts "From mail:
// <subject>, sent by <name> <address> on <date>" with the message's text
// below, it remembers where it came from (task_mail_sources), and the task
// page's line opens the message for whoever may open that mailbox and says
// "From a mail you cannot open" to anybody else. A ticked attachment becomes
// a file on the task, a copy counted against the maker.

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// makeTask makes a task from a message of a person's own mailbox.
func (w *world) makeTask(user uuid.UUID, id string, body TaskBody) tasks.Task {
	w.t.Helper()
	var t tasks.Task
	w.must(http.StatusCreated, user, http.MethodPost, w.messagePath(user, id)+"/task", body, &t)
	return t
}

func TestTaskFromMailFillsTitleAndSource(t *testing.T) {
	w := newWorld(t)
	w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})

	task := w.makeTask(w.asha, e.ID, TaskBody{})
	if task.Title != e.Subject {
		t.Errorf("the title is the subject: %q, want %q", task.Title, e.Subject)
	}
	first, rest, _ := strings.Cut(task.Description, "\n")
	wantStart := "From mail: " + e.Subject + ", sent by Carol Mendes carol@client.test on "
	if !strings.HasPrefix(first, wantStart) {
		t.Errorf("the description's first line: %q, want it to start %q", first, wantStart)
	}
	if !strings.Contains(rest, "The site report is attached as a PDF.") {
		t.Errorf("the message's text is below the first line: %q", task.Description)
	}
	if task.ReporterID != w.asha {
		t.Errorf("Asha made the task: %s", task.ReporterID)
	}

	// The task remembers where it came from.
	var box uuid.UUID
	var emailID, messageID, subj, from string
	var by *uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT mailbox_id, email_id, message_id, subject, from_address, created_by
		FROM task_mail_sources WHERE task_id = $1`, task.ID).Scan(&box, &emailID, &messageID, &subj, &from, &by); err != nil {
		t.Fatalf("the task's mail source: %v", err)
	}
	if box != w.box(w.asha) || emailID != e.ID || subj != e.Subject || from != "carol@client.test" || by == nil || *by != w.asha {
		t.Errorf("the source: box %s email %s subject %q from %q by %v", box, emailID, subj, from, by)
	}
	if len(e.MessageID) == 0 || messageID != e.MessageID[0] {
		t.Errorf("the source keeps the Message-ID %v: %q", e.MessageID, messageID)
	}

	// The task as the maker reads it says where it came from and opens it.
	src := task.MailSource
	if src == nil || !src.CanOpen || src.Subject != e.Subject || src.BoxID == nil || *src.BoxID != w.box(w.asha) ||
		src.ThreadID != e.ThreadID || src.Folder != "inbox" {
		t.Errorf("the maker's link back: %+v", src)
	}

	// The maker may change the title in the form; the source stays.
	again := w.makeTask(w.asha, e.ID, TaskBody{Title: "Chase the site report", Description: ptr("Ask Carol for the figures.")})
	if again.Title != "Chase the site report" {
		t.Errorf("the title asked for: %q", again.Title)
	}
	first, rest, _ = strings.Cut(again.Description, "\n")
	if !strings.HasPrefix(first, wantStart) || !strings.Contains(rest, "Ask Carol for the figures.") ||
		strings.Contains(rest, "The site report is attached") {
		t.Errorf("the first line stays, the words asked for are below it: %q", again.Description)
	}
	if again.MailSource == nil || !again.MailSource.CanOpen {
		t.Errorf("the second task keeps its source too: %+v", again.MailSource)
	}

	// A message that is not there is not found, and makes nothing.
	w.must(http.StatusNotFound, w.asha, http.MethodPost, w.messagePath(w.asha, "nope")+"/task", TaskBody{}, nil)
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM tasks WHERE org_id = $1 AND deleted_at IS NULL`, w.org.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("two tasks were made, not %d", n)
	}
}

func TestTaskSourceOpensForMakerOnly(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	task := w.makeTask(w.asha, e.ID, TaskBody{})

	// The task page as the maker reads it.
	mine, err := tg.tasks.GetTaskFor(w.ctx(), w.org.ID, task.ID, w.asha, false)
	if err != nil {
		t.Fatal(err)
	}
	if s := mine.MailSource; s == nil || !s.CanOpen || s.Subject != e.Subject || s.ThreadID != e.ThreadID ||
		s.BoxID == nil || *s.BoxID != w.box(w.asha) {
		t.Errorf("the maker opens the message: %+v", mine.MailSource)
	}

	// Ravi can read the task (tasks are open to the organization) but not
	// Asha's mailbox: the line says so and carries nothing of the mailbox.
	his, err := tg.tasks.GetTaskFor(w.ctx(), w.org.ID, task.ID, w.ravi, false)
	if err != nil {
		t.Fatal(err)
	}
	if s := his.MailSource; s == nil || s.CanOpen || s.BoxID != nil || s.ThreadID != "" || s.Folder != "" || s.Subject != "" {
		t.Errorf("another member cannot open it, and is told nothing of the mailbox: %+v", his.MailSource)
	}
	if SentenceMailCannotOpen != "From a mail you cannot open" {
		t.Errorf("the words the task page shows: %q", SentenceMailCannotOpen)
	}

	// Nor can Ravi make a task from Asha's mailbox.
	w.must(http.StatusNotFound, w.ravi, http.MethodPost, w.messagePath(w.asha, e.ID)+"/task", TaskBody{}, nil)

	// A task made by hand has no source.
	plain, err := tg.tasks.CreateTask(w.ctx(), w.org.ID, w.asha, "By hand", "", "", "", "", nil, nil, nil, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := tg.tasks.GetTaskFor(w.ctx(), w.org.ID, plain.ID, w.asha, false); got == nil || got.MailSource != nil {
		t.Errorf("a task made by hand says nothing of mail: %+v", got)
	}
}

// An API key reaches tasks and projects only, so a task read with one (its
// owner's own key, through the API or the MCP server) says nothing of the
// mail it came from, even to the person who may open that mailbox.
func TestTaskSourceNotToAPIKey(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	task := w.makeTask(w.asha, e.ID, TaskBody{})

	withKey := auth.WithAPIKey(w.ctx(), &auth.APIKey{ID: uuid.New(), Name: "Laptop", ReadOnly: true})
	got, err := tg.tasks.GetTaskFor(withKey, w.org.ID, task.ID, w.asha, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.MailSource != nil {
		t.Errorf("a key is told nothing of mail: %+v", got.MailSource)
	}
	mine, err := tg.tasks.GetTaskFor(w.ctx(), w.org.ID, task.ID, w.asha, false)
	if err != nil {
		t.Fatal(err)
	}
	if mine.MailSource == nil || !mine.MailSource.CanOpen {
		t.Errorf("signed in, the maker still sees where it came from: %+v", mine.MailSource)
	}
}

func TestTickedAttachmentBecomesTaskFile(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	att, data := w.attachmentOf(w.asha, e, "report.pdf")
	before := tg.used(w, w.asha)

	// Nothing ticked: nothing copied.
	bare := w.makeTask(w.asha, e.ID, TaskBody{})
	if got := w.filesOn("tasks", bare.ID); len(got) != 0 {
		t.Errorf("no attachment is copied unless ticked: %+v", got)
	}
	if got := tg.used(w, w.asha); got != before {
		t.Errorf("nothing counted: %d, was %d", got, before)
	}

	// Ticked: a file on the task, uploaded by the maker, with the same bytes.
	task := w.makeTask(w.asha, e.ID, TaskBody{AttachmentIDs: []string{att.ID}})
	got := w.filesOn("tasks", task.ID)
	if len(got) != 1 {
		t.Fatalf("one file on the task: %+v", got)
	}
	f := got[0]
	if f.Filename != "report.pdf" || f.UploadedBy != w.asha || f.Size != int64(len(data)) {
		t.Errorf("the task's file: %+v (want report.pdf, %d bytes, by Asha)", f, len(data))
	}
	if !sameBytes(tg.stored(w, f.Key), data) {
		t.Errorf("the task's file has the attachment's bytes")
	}
	// It is in a comment of the maker's, as any file on a task is.
	comments, err := tg.tasks.ListComments(w.ctx(), w.org.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].UserID != w.asha || len(comments[0].Attachments) != 1 ||
		comments[0].Attachments[0].ID != f.ID {
		t.Errorf("the file is on a comment by Asha: %+v", comments)
	}
	// Counted against the maker: the mail keeps its copy, so it counts twice.
	if after := tg.used(w, w.asha); after != before+int64(len(data)) {
		t.Errorf("Asha's storage grew by the file: %d, was %d, file %d", after, before, len(data))
	}
	// The mail keeps its attachment.
	if a, _ := w.attachmentOf(w.asha, e, "report.pdf"); a.ID != att.ID {
		t.Errorf("the mail keeps its attachment: %+v", a)
	}

	// An attachment the message does not have is not found, and makes no task.
	w.must(http.StatusNotFound, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/task",
		TaskBody{AttachmentIDs: []string{"99"}}, nil)

	// Over the maker's storage: refused before the task is made.
	tg.setQuota(w, w.asha, tg.used(w, w.asha)+10)
	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/task", TaskBody{AttachmentIDs: []string{att.ID}})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a copy that does not fit is refused with 413: %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM tasks WHERE org_id = $1 AND deleted_at IS NULL`, w.org.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("the refused task was not made: %d tasks", n)
	}
}

func ptr[T any](v T) *T { return &v }

// The task form's fields are checked as POST /api/tasks checks them.
func TestTaskFromMailRefusesABadStatus(t *testing.T) {
	w := newWorld(t)
	w.withTogether()
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	for _, body := range []TaskBody{{Status: "nonsense"}, {Priority: "whenever"}, {TaskType: "chore"}} {
		w.must(http.StatusBadRequest, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/task", body, nil)
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM tasks WHERE org_id = $1`, w.org.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("a refused task was made: %d", n)
	}
}

// taskNotes records what tasks tells people.
type taskNotes struct {
	mu   sync.Mutex
	sent []uuid.UUID
}

func (n *taskNotes) Notify(_ context.Context, _ uuid.UUID, userID uuid.UUID, _, _, _ string, _ map[string]any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, userID)
	return nil
}

func (n *taskNotes) told() []uuid.UUID {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]uuid.UUID(nil), n.sent...)
}

// A task that cannot be made whole is not made, and nobody hears of it.
func TestFailedTaskFromMailNotifiesNobody(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	notes := &taskNotes{}
	tg.tasks.SetNotifier(notes)
	// Mia runs a team Ravi is on, so she may give him the task.
	testsupport.SeedTeam(t, w.pool, w.org, "Site", &w.mia, nil, w.ravi)
	e := w.deliver(w.mia, "png-fake.eml", mailtest.EML{})
	att, _ := w.attachmentOf(w.mia, e, "photo.png")

	rec := w.raw(w.mia, http.MethodPost, w.messagePath(w.mia, e.ID)+"/task", TaskBody{AssigneeID: &w.ravi, AttachmentIDs: []string{att.ID}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a picture that is not one is refused: %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := w.pool.QueryRow(w.ctx(), `SELECT COUNT(*) FROM tasks WHERE org_id = $1 AND deleted_at IS NULL`, w.org.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("the task was left behind: %d", n)
	}
	if got := notes.told(); len(got) != 0 {
		t.Errorf("Ravi was told of a task that was never made: %v", got)
	}

	// Made whole, Ravi hears of it once.
	w.makeTask(w.mia, e.ID, TaskBody{AssigneeID: &w.ravi})
	if got := notes.told(); len(got) != 1 || got[0] != w.ravi {
		t.Errorf("the assignee is told once the task is made: %v", got)
	}
}

// The first line's time is the maker's, with its zone, as they read it.
func TestTaskDateIsInTheMakersTimeZone(t *testing.T) {
	w := newWorld(t)
	w.withTogether()
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET timezone = 'Asia/Kolkata' WHERE id = $1`, w.asha); err != nil {
		t.Fatal(err)
	}
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	task := w.makeTask(w.asha, e.ID, TaskBody{})
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	want := " on " + e.ReceivedAt.In(kolkata).Format("2 January 2006 at 15:04") + " IST"
	if first, _, _ := strings.Cut(task.Description, "\n"); !strings.HasSuffix(first, want) {
		t.Errorf("the first line ends %q: %q", want, first)
	}
}

// A task's description is Markdown, and a mail is plain text: the first line's
// subject and the mail's words, when the form sends none, are escaped so they
// show as the sender wrote them, and the sender's address still links.
func TestTaskFromMailEscapesMarkdownInTheSubjectAndTheText(t *testing.T) {
	w := newWorld(t)
	w.withTogether()
	tag := uuid.NewString()[:8]
	subject := "*Urgent* fix_this | now " + tag
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{Subject: subject, MessageID: "<" + uuid.NewString() + "@outside.test>"})

	task := w.makeTask(w.asha, e.ID, TaskBody{})
	first, rest, _ := strings.Cut(task.Description, "\n")
	want := `From mail: \*Urgent\* fix\_this \| now ` + tag + ", sent by Carol Mendes carol@client.test on "
	if !strings.HasPrefix(first, want) {
		t.Errorf("the first line is escaped: %q, want it to start %q", first, want)
	}
	if !strings.Contains(rest, "The site report is attached as a PDF.") {
		t.Errorf("the mail's words are below it: %q", task.Description)
	}
	// The title is not Markdown, and stays the subject as it was.
	if task.Title != subject {
		t.Errorf("the title: %q, want %q", task.Title, subject)
	}
}
