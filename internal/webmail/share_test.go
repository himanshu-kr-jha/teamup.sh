package webmail

// MI-3: "Share to chat" posts a card into the conversations picked (the
// forward picker's channels and direct messages), with the real chat
// service: a message of kind mail_card whose content is the card as JSON,
// {"from", "subject", "date", "excerpt"}, the excerpt at most 300 characters
// cut at a word boundary with "..." after it. The card never links into the
// mailbox. Ticked attachments go with it as chat files, copies counted
// against the sharer.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// share shares a message of a person's own mailbox and answers what was
// posted.
func (w *world) share(user uuid.UUID, id string, body ShareBody) Shared {
	w.t.Helper()
	var out Shared
	w.must(http.StatusCreated, user, http.MethodPost, w.messagePath(user, id)+"/share", body, &out)
	return out
}

// posted is the messages of a channel, oldest first.
func (tg *together) posted(w *world, ch uuid.UUID) []chat.Message {
	w.t.Helper()
	list, err := tg.chat.GetMessages(w.ctx(), ch, 50, nil, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return list
}

// cardOf reads the card a message carries.
func cardOf(t *testing.T, m chat.Message) chat.MailCard {
	t.Helper()
	if m.Kind != "mail_card" || chat.KindMailCard != "mail_card" {
		t.Fatalf("a card is a message of kind mail_card: %q", m.Kind)
	}
	var c chat.MailCard
	if err := json.Unmarshal([]byte(m.Content), &c); err != nil {
		t.Fatalf("the card's content is its JSON: %v: %q", err, m.Content)
	}
	return c
}

func TestShareToChannelPostsCard(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	ch := w.channel("Sales", w.asha, w.ravi)
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})

	out := w.share(w.asha, e.ID, ShareBody{ChannelIDs: []uuid.UUID{ch}})
	if len(out.Messages) != 1 {
		t.Fatalf("one message posted: %+v", out.Messages)
	}
	list := tg.posted(w, ch)
	if len(list) != 1 {
		t.Fatalf("the channel has the card: %+v", list)
	}
	m := list[0]
	if m.UserID != w.asha || m.ID != out.Messages[0].ID {
		t.Errorf("the card is Asha's message: %+v", m)
	}
	c := cardOf(t, m)
	if !strings.Contains(c.From, "Carol Mendes") || !strings.Contains(c.From, "carol@client.test") {
		t.Errorf("the card names the sender: %q", c.From)
	}
	if c.Subject != e.Subject {
		t.Errorf("the card's subject: %q, want %q", c.Subject, e.Subject)
	}
	at, err := time.Parse(time.RFC3339, c.Date)
	if err != nil || at.Sub(e.ReceivedAt).Abs() > time.Minute {
		t.Errorf("the card's date is when the mail arrived: %q (%v), want %s", c.Date, err, e.ReceivedAt)
	}
	if c.Excerpt != "The site report is attached as a PDF." {
		t.Errorf("the card's excerpt is the text: %q", c.Excerpt)
	}
	if strings.Contains(m.Content, "/mail") || strings.Contains(m.Content, w.box(w.asha).String()) {
		t.Errorf("the card never links into the mailbox: %q", m.Content)
	}
	if len(m.Attachments) != 0 || len(w.filesOn("chat", ch)) != 0 {
		t.Errorf("no attachment goes unless ticked: %+v", m.Attachments)
	}
	// Ravi, in the channel, reads it like any message there; he cannot open
	// Asha's mailbox, and the card does not need him to.
	if err := tg.chat.AuthorizePost(w.ctx(), w.org.ID, ch, w.ravi, false); err != nil {
		t.Fatal(err)
	}

	// A conversation Asha is not in is refused, and nothing goes anywhere.
	other := w.channel("Leadership", w.mia)
	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share", ShareBody{ChannelIDs: []uuid.UUID{ch, other}})
	if rec.Code < 400 || rec.Code >= 500 {
		t.Errorf("sharing into a channel Asha is not in is refused: %d %s", rec.Code, rec.Body)
	}
	if n := len(tg.posted(w, ch)); n != 1 {
		t.Errorf("a refused share posts nothing, even where it was allowed: %d messages", n)
	}
	if n := len(tg.posted(w, other)); n != 0 {
		t.Errorf("nothing in the other channel: %d", n)
	}
	// No conversation chosen.
	w.must(http.StatusBadRequest, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share", ShareBody{}, nil)
	// Somebody else's mailbox.
	w.must(http.StatusNotFound, w.ravi, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share", ShareBody{ChannelIDs: []uuid.UUID{ch}}, nil)
}

func TestShareCardIsAtMost300Characters(t *testing.T) {
	// The cut itself.
	short := "Lunch at one?"
	if got := excerpt(short); got != short {
		t.Errorf("a short text is whole: %q", got)
	}
	if got := excerpt("  Two\n\nlines   here \r\n"); got != "Two lines here" {
		t.Errorf("white space is one space, trimmed: %q", got)
	}
	words := strings.Repeat("abcdefghij klmnop ", 30) // 540 characters
	got := excerpt(words)
	if !strings.HasSuffix(got, "...") || utf8.RuneCountInString(got) > 303 {
		t.Fatalf("a long text is at most 300 characters and \"...\": %d %q", utf8.RuneCountInString(got), got)
	}
	cut := strings.TrimSuffix(got, "...")
	if !strings.HasPrefix(words, cut) || strings.HasSuffix(cut, " ") {
		t.Errorf("the cut keeps the start, without a space before the dots: %q", cut)
	}
	if next := words[len(cut)]; next != ' ' {
		t.Errorf("cut at a word boundary, not inside a word: next %q", next)
	}
	if len(cut) < 280 {
		t.Errorf("cut at the last boundary before 300, not much earlier: %d", len(cut))
	}
	// A cut that ends on a stop does not put four dots.
	if got := excerpt(strings.Repeat("Done. ", 60)); !strings.HasSuffix(got, "Done...") || strings.HasSuffix(got, "....") {
		t.Errorf("the stop the cut ends on gives way to the dots: %q", got[len(got)-12:])
	}
	// One word longer than 300 characters is cut where 300 ends.
	long := strings.Repeat("x", 400)
	if got := excerpt(long); got != strings.Repeat("x", 300)+"..." {
		t.Errorf("a single long word: %d characters", utf8.RuneCountInString(got))
	}
	// Characters, not bytes.
	hindi := strings.Repeat("नमस्ते ", 80)
	if got := excerpt(hindi); utf8.RuneCountInString(got) > 303 || !utf8.ValidString(got) {
		t.Errorf("counted in characters and never split inside one: %d %q", utf8.RuneCountInString(got), got)
	}

	// Through the route, with a real message of about 500 characters.
	w := newWorld(t)
	tg := w.withTogether()
	ch := w.channel("Finance", w.asha, w.ravi)
	e := w.deliver(w.asha, "long-body.eml", mailtest.EML{})
	w.share(w.asha, e.ID, ShareBody{ChannelIDs: []uuid.UUID{ch}})
	list := tg.posted(w, ch)
	if len(list) != 1 {
		t.Fatalf("the card: %+v", list)
	}
	c := cardOf(t, list[0])
	if !strings.HasPrefix(c.Excerpt, "The quarterly figures for the northern region came in below the forecast") ||
		!strings.HasSuffix(c.Excerpt, "...") || strings.HasSuffix(c.Excerpt, "....") || utf8.RuneCountInString(c.Excerpt) > 303 {
		t.Errorf("the card's excerpt is the start of the text, cut: %d %q", utf8.RuneCountInString(c.Excerpt), c.Excerpt)
	}
	if !strings.Contains(c.From, "Priya Outside") {
		t.Errorf("the sender: %q", c.From)
	}
}

func TestSharedAttachmentsCountAgainstSharer(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	sales := w.channel("Sales", w.asha, w.ravi)
	ops := w.channel("Ops", w.asha, w.mia)
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	att, data := w.attachmentOf(w.asha, e, "report.pdf")
	before := tg.used(w, w.asha)

	out := w.share(w.asha, e.ID, ShareBody{ChannelIDs: []uuid.UUID{sales, ops}, AttachmentIDs: []string{att.ID}})
	if len(out.Messages) != 2 {
		t.Fatalf("a card in each channel: %+v", out.Messages)
	}
	for _, ch := range []uuid.UUID{sales, ops} {
		list := tg.posted(w, ch)
		if len(list) != 1 {
			t.Fatalf("the card in %s: %+v", ch, list)
		}
		m := list[0]
		cardOf(t, m)
		files := w.filesOn("chat", ch)
		if len(files) != 1 {
			t.Fatalf("one chat file in %s: %+v", ch, files)
		}
		f := files[0]
		if f.Filename != "report.pdf" || f.UploadedBy != w.asha || f.Size != int64(len(data)) {
			t.Errorf("the chat file: %+v", f)
		}
		if len(m.Attachments) != 1 || m.Attachments[0].ID != f.ID.String() {
			t.Errorf("the card carries the file: %+v", m.Attachments)
		}
		if !sameBytes(tg.stored(w, f.Key), data) {
			t.Errorf("the chat file has the attachment's bytes")
		}
	}
	// A copy in each channel, each counted against Asha.
	if after := tg.used(w, w.asha); after != before+2*int64(len(data)) {
		t.Errorf("Asha's storage grew by two copies: %d, was %d, file %d", after, before, len(data))
	}
	// Ravi, in Sales, may open Sales' copy.
	f := w.filesOn("chat", sales)[0]
	if _, err := tg.files.GenerateDownloadURL(w.ctx(), w.org.ID.String(), w.ravi.String(), f.Key, f.Filename, false); err != nil {
		t.Errorf("a member of the channel opens the file: %v", err)
	}

	// When the copies do not fit, nothing is posted.
	tg.setQuota(w, w.asha, tg.used(w, w.asha)+int64(len(data))) // room for one copy, not two
	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share",
		ShareBody{ChannelIDs: []uuid.UUID{sales, ops}, AttachmentIDs: []string{att.ID}})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("copies that do not fit are refused with 413: %d %s", rec.Code, rec.Body)
	}
	if n := len(tg.posted(w, sales)) + len(tg.posted(w, ops)); n != 2 {
		t.Errorf("nothing more was posted: %d messages", n)
	}
	// An attachment the message does not have.
	w.must(http.StatusNotFound, w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share",
		ShareBody{ChannelIDs: []uuid.UUID{sales}, AttachmentIDs: []string{"99"}}, nil)
}

// Each conversation's card goes with its files or not at all: a file that is
// not what its name says is refused before any card is posted, and leaves no
// copy behind.
func TestRefusedFileSharesNothing(t *testing.T) {
	w := newWorld(t)
	tg := w.withTogether()
	sales := w.channel("Sales", w.asha, w.ravi)
	ops := w.channel("Ops", w.asha, w.mia)
	e := w.deliver(w.asha, "png-fake.eml", mailtest.EML{})
	att, _ := w.attachmentOf(w.asha, e, "photo.png")

	rec := w.raw(w.asha, http.MethodPost, w.messagePath(w.asha, e.ID)+"/share", ShareBody{ChannelIDs: []uuid.UUID{sales, ops}, AttachmentIDs: []string{att.ID}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a picture that is not one is refused: %d %s", rec.Code, rec.Body)
	}
	for _, ch := range []uuid.UUID{sales, ops} {
		if n := len(tg.posted(w, ch)); n != 0 {
			t.Errorf("a card was posted without its file in %s: %d", ch, n)
		}
		if f := w.filesOn("chat", ch); len(f) != 0 {
			t.Errorf("a copy was left behind in %s: %+v", ch, f)
		}
	}
	var out struct {
		SharedTo []uuid.UUID `json:"sharedTo"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.SharedTo) != 0 {
		t.Errorf("the refusal says it went nowhere: %+v", out.SharedTo)
	}
}

// An HTML-only mail's preheader, hidden from its reader, is not its words.
func TestHiddenPreheaderIsNotTheExcerpt(t *testing.T) {
	h := `<html><head><style>p{color:red}</style></head><body>` +
		`<div style="display:none;max-height:0">Get 20% off this week only</div>` +
		`<span hidden>tracking words</span>` +
		`<p style="font-size:0.8em">The quarterly figures are attached.</p></body></html>`
	got := excerpt(TextOf(withoutHidden(h)))
	if got != "The quarterly figures are attached." {
		t.Errorf("only what the reader sees: %q", got)
	}
}
