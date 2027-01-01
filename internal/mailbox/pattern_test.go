package mailbox

// MB-2 as pure functions: the address patterns, folding a name to what an
// address may hold, numbering a clash, and the role names kept for the
// organization.

import "testing"

func TestPatternFirstLast(t *testing.T) {
	for name, want := range map[string]string{
		"Asha Patel":          "asha.patel",
		"Asha Rani Patel":     "asha.patel",
		"  ASHA   patel  ":    "asha.patel",
		"Jean-Luc Picard":     "jean-luc.picard",
		"Madonna":             "madonna",
		"Dr. Who":             "dr.who",
		"O'Brien Kelly-Ann":   "obrien.kelly-ann",
		"Asha (Design) Patel": "asha.patel",
	} {
		if got := LocalPartFor(PatternFirstLast, name, ""); got != want {
			t.Errorf("first.last of %q = %q, want %q", name, got, want)
		}
	}
}

func TestPatternFirstInitialLast(t *testing.T) {
	if got := LocalPartFor(PatternFirstInitialLast, "Asha Patel", ""); got != "a.patel" {
		t.Errorf("firstinitial.last = %q, want a.patel", got)
	}
	if got := LocalPartFor(PatternFirstInitialLast, "Zoë Ñúñez", ""); got != "z.nunez" {
		t.Errorf("firstinitial.last folds too: %q", got)
	}
}

func TestPatternFirst(t *testing.T) {
	if got := LocalPartFor(PatternFirst, "Asha Patel", ""); got != "asha" {
		t.Errorf("first = %q, want asha", got)
	}
}

func TestPatternFirstLastJoined(t *testing.T) {
	if got := LocalPartFor(PatternFirstLastJoined, "Asha Patel", ""); got != "ashapatel" {
		t.Errorf("firstlast = %q, want ashapatel", got)
	}
}

func TestFoldingRemovesAccents(t *testing.T) {
	if got := LocalPartFor(PatternFirstLast, "Zoë Ñúñez", ""); got != "zoe.nunez" {
		t.Errorf("Zoë Ñúñez = %q, want zoe.nunez", got)
	}
	for in, want := range map[string]string{"Søren": "soren", "Straße": "strasse", "Łukasz": "lukasz", "Renée": "renee", "Ærøskøbing": "aeroskobing"} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
	// A name with nothing left after folding falls back to the sign-in
	// address, then to "member".
	if got := LocalPartFor(PatternFirstLast, "李小龍", "bruce.lee"); got != "bruce.lee" {
		t.Errorf("a name in another script falls back to the email: %q", got)
	}
	if got := LocalPartFor(PatternFirstLast, "李小龍", "李"); got != "member" {
		t.Errorf("and with nothing at all: %q", got)
	}
}

func TestClashIsNumbered(t *testing.T) {
	taken := map[string]bool{"asha.patel": true, "asha.patel2": true}
	if got := Numbered("asha.patel", func(l string) bool { return taken[l] }); got != "asha.patel3" {
		t.Errorf("a clash with a live or reserved address = %q, want asha.patel3", got)
	}
	if got := Numbered("ravi.kumar", func(l string) bool { return taken[l] }); got != "ravi.kumar" {
		t.Errorf("no clash keeps the address: %q", got)
	}
}

func TestRoleNamesAreRefused(t *testing.T) {
	for _, r := range []string{"postmaster", "abuse", "hostmaster", "webmaster", "admin", "noreply", "mailer-daemon", "Postmaster"} {
		if !IsRoleName(r) {
			t.Errorf("%s is a role name", r)
		}
	}
	if why := CheckLocalPart("postmaster"); why == "" {
		t.Error("postmaster is refused as a person's address")
	}
	// The pattern never gives a person a role name: it is numbered past it.
	if got := Numbered(LocalPartFor(PatternFirst, "Admin", ""), IsRoleName); got != "admin2" {
		t.Errorf("a person named Admin gets %q, want admin2", got)
	}
	for local, ok := range map[string]bool{
		"asha.patel": true, "a": true, "a-b.c9": true,
		"": false, ".asha": false, "asha.": false, "asha..patel": false, "asha patel": false, "asha+x": false,
		"-asha": false, "ÄSHA": false,
	} {
		if got := CheckLocalPart(local) == ""; got != ok {
			t.Errorf("CheckLocalPart(%q) allows it: %v, want %v", local, got, ok)
		}
	}
	long := ""
	for range 65 {
		long += "a"
	}
	if CheckLocalPart(long) == "" {
		t.Error("65 characters is too long")
	}
}
