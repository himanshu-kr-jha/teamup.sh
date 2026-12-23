package webmail

// The words of writing mail, without the engine: the line above a quote,
// the References chain, Reply all's recipients and the address checks
// (.scratch/mail/stage-4-test-contract.md).

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// said is the sentence a refusal shows the person, without its code.
func said(err error) string { return apperrors.PublicMessage(err, "") }

func TestQuoteLine(t *testing.T) {
	at := time.Date(2026, 12, 19, 8, 33, 0, 0, time.UTC)
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	got := QuoteLine(mailhost.MailAddress{Name: "Ravi Kumar", Email: "ravi@example.com"}, at, kolkata)
	if want := "On 19 Dec 2026, at 14:03, Ravi Kumar wrote:"; got != want {
		t.Errorf("the quote line is %q, want %q (in the reader's time zone)", got, want)
	}
	got = QuoteLine(mailhost.MailAddress{Email: "ravi@example.com"}, at, nil)
	if want := "On 19 Dec 2026, at 08:33, ravi@example.com wrote:"; got != want {
		t.Errorf("without a name the line names the address: %q, want %q", got, want)
	}
	html := Quote("On 19 Dec 2026, at 14:03, Ravi Kumar wrote:", "", "First line\nSecond <line>")
	if !strings.Contains(html, "<blockquote>First line<br>Second &lt;line&gt;</blockquote>") {
		t.Errorf("a text message is quoted line by line, escaped: %s", html)
	}
}

func TestReferencesChain(t *testing.T) {
	got := ReferencesChain([]string{"<a@x.test>", "b@x.test"}, "<c@x.test>")
	if want := []string{"a@x.test", "b@x.test", "c@x.test"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("References is %v, want %v", got, want)
	}
	got = ReferencesChain(nil, "c@x.test")
	if want := []string{"c@x.test"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("a first reply's References is the message itself: %v", got)
	}
	got = ReferencesChain([]string{"a@x.test", "C@x.test"}, "c@x.test")
	if want := []string{"a@x.test", "C@x.test"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("each id is in the chain once: %v", got)
	}
}

func TestReplyAllLeavesOutOwnAddresses(t *testing.T) {
	ravi := mailhost.MailAddress{Name: "Ravi Kumar", Email: "ravi@client.test"}
	asha := mailhost.MailAddress{Name: "Asha Patel", Email: "asha.patel@team.test"}
	old := mailhost.MailAddress{Email: "asha@team.test"}
	sam := mailhost.MailAddress{Email: "sam@client.test"}
	own := []string{"Asha.Patel@team.test", "asha@team.test"}

	to, cc := ReplyAll([]mailhost.MailAddress{ravi}, []mailhost.MailAddress{asha, sam}, []mailhost.MailAddress{old, ravi}, own)
	if fmt.Sprint(to) != fmt.Sprint([]mailhost.MailAddress{ravi}) {
		t.Errorf("Reply all goes to the sender: %v", to)
	}
	if fmt.Sprint(cc) != fmt.Sprint([]mailhost.MailAddress{sam}) {
		t.Errorf("Reply all copies everybody else once, never the person's own addresses: %v", cc)
	}

	// Replying to all on a message the person sent goes to whom it went to.
	to, cc = ReplyAll([]mailhost.MailAddress{asha}, []mailhost.MailAddress{ravi}, []mailhost.MailAddress{sam}, own)
	if fmt.Sprint(to) != fmt.Sprint([]mailhost.MailAddress{ravi}) || fmt.Sprint(cc) != fmt.Sprint([]mailhost.MailAddress{sam}) {
		t.Errorf("replying to one's own message: to %v cc %v", to, cc)
	}
}

func TestAddressRefusals(t *testing.T) {
	if _, err := ParseRecipient("ravi@example"); err == nil || said(err) != "ravi@example is not a complete address." {
		t.Errorf("an address without a full domain is refused in words: %v", err)
	}
	for _, bad := range []string{"ravi", "ravi@", "@example.com", "ravi@example.", "ravi@-x.com", "ravi@example.c0m"} {
		if _, err := ParseRecipient(bad); err == nil || !strings.HasSuffix(said(err), " is not a complete address.") {
			t.Errorf("%q is refused as incomplete: %v", bad, err)
		}
	}
	a, err := ParseRecipient("Ravi Kumar <ravi@Example.COM>")
	if err != nil || a.Name != "Ravi Kumar" || a.Email != "ravi@example.com" {
		t.Errorf("a named address is read with its name: %+v %v", a, err)
	}

	if _, _, _, err := CheckRecipients(nil, []string{" "}, nil); err == nil || said(err) != SentenceNoRecipient {
		t.Errorf("no recipient is refused first: %v", err)
	}
	if _, _, _, err := CheckRecipients([]string{"ravi@example.com"}, []string{"sam@example"}, nil); err == nil || said(err) != "sam@example is not a complete address." {
		t.Errorf("one bad address refuses the message: %v", err)
	}
	many := make([]string, 0, 101)
	for i := range 101 {
		many = append(many, fmt.Sprintf("p%d@example.com", i))
	}
	if _, _, _, err := CheckRecipients(many[:60], nil, many[60:]); err == nil || said(err) != SentenceTooManyPeople {
		t.Errorf("101 people across To and Bcc is refused: %v", err)
	}
	if _, _, _, err := CheckRecipients(many[:100], nil, nil); err != nil {
		t.Errorf("100 people is allowed: %v", err)
	}
	if SentenceTooManyPeople != "A message can go to at most 100 people." {
		t.Errorf("the contract's sentence changed: %q", SentenceTooManyPeople)
	}
}
