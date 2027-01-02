package calls

import (
	"testing"
	"time"
)

func TestTheModelsDraftIsReadFromAroundItsThinkingAndAnEmptyOneIsRefused(t *testing.T) {
	d, ok := parseStandupDraft("<think>{maybe}</think>Here it is: {\"yesterday\": \"Shipped PHO-1.\", \"today\": \"Test it.\", \"blocked\": \"\"}")
	if !ok || d.Yesterday != "Shipped PHO-1." || d.Today != "Test it." || d.Blocked != "Nothing" {
		t.Errorf("read the JSON after the thinking, with Nothing blocked, got %+v %v", d, ok)
	}
	for _, bad := range []string{"", "no json", `{"yesterday": "", "today": ""}`, `{"yesterday": 3}`} {
		if _, ok := parseStandupDraft(bad); ok {
			t.Errorf("%q is not a draft", bad)
		}
	}
}

func TestThePlainDraftListsTheThingsAndSaysNothingIsBlocked(t *testing.T) {
	f := standupFacts{
		yesterday: []StandupSource{{Text: "Moved PHO-2 to In review"}, {Text: "In #platform: ship at 4"}},
		today:     []StandupSource{{Text: "PHO-3 Fix (due today)"}},
	}
	d := f.plainDraft()
	if d.Yesterday != "- Moved PHO-2 to In review\n- In #platform: ship at 4" || d.Today != "- PHO-3 Fix (due today)" || d.Blocked != "Nothing" {
		t.Errorf("got %+v", d)
	}
	if p := f.prompt("Platform", time.Time{}, time.Time{}); p == "" {
		t.Error("a prompt")
	}
}
