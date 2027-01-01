package main

import (
	"strings"
	"testing"
)

// The subject every web push is signed with. Production signed every push as
// mailto:admin@teamup.local, the old default, because docker-compose.prod.yml
// never passed TEAMUP_VAPID_SUBJECT, and Apple's push service refuses that JWT
// outright (403 BadJwtToken): no iPhone or Mac ever received a push. Left
// unset, the subject is now the address people reach TeamUp at.

func TestAnUnsetVAPIDSubjectIsTheBaseURL(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{"https://teamup.cognecto.com", "https://teamup.cognecto.com"},
		// The origin, not the page: a path has no business in a contact.
		{"https://teamup.cognecto.com/", "https://teamup.cognecto.com"},
		{"https://teamup.cognecto.com:8443/app", "https://teamup.cognecto.com:8443"},
	}
	for _, tc := range cases {
		cfg := validServerConfig(t)
		cfg.BaseURL = tc.base
		cfg.VAPIDSubject = ""
		if got := cfg.VAPIDSubjectInUse(); got != tc.want {
			t.Errorf("base %s: subject %q, want %q", tc.base, got, tc.want)
		}
		if got := cfg.NotificationsConfig().VAPIDSubject; got != tc.want {
			t.Errorf("base %s: the notifications service was handed %q, want %q", tc.base, got, tc.want)
		}
	}
}

func TestTheParsedDefaultLeavesTheSubjectToTheBaseURL(t *testing.T) {
	cfg, err := configFromEnv(t, map[string]string{"TEAMUP_BASE_URL": "https://teamup.cognecto.com"})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.VAPIDSubjectInUse(); got != "https://teamup.cognecto.com" {
		t.Errorf("with no TEAMUP_VAPID_SUBJECT the subject is %q, want the base URL", got)
	}
	// docker-compose.prod.yml passes the variable through empty when .env has
	// no VAPID_SUBJECT line, and empty must mean the same as unset.
	cfg, err = configFromEnv(t, map[string]string{
		"TEAMUP_BASE_URL":      "https://teamup.cognecto.com",
		"TEAMUP_VAPID_SUBJECT": "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.VAPIDSubjectInUse(); got != "https://teamup.cognecto.com" {
		t.Errorf("an empty TEAMUP_VAPID_SUBJECT gave %q, want the base URL", got)
	}
}

func TestASetVAPIDSubjectIsKept(t *testing.T) {
	cfg := validServerConfig(t)
	cfg.BaseURL = "https://teamup.cognecto.com"
	cfg.VAPIDSubject = "mailto:ops@cognecto.com"
	if got := cfg.VAPIDSubjectInUse(); got != "mailto:ops@cognecto.com" {
		t.Errorf("subject %q, want the one set", got)
	}
}

// Development keeps working on http://localhost: there is no https origin to
// use, so the subject is a mailto: (webpush rewrites anything that is not
// https into one anyway). Apple will refuse it, which only matters for a
// developer testing on an iPhone, and they can set TEAMUP_VAPID_SUBJECT.
func TestDevelopmentOnLocalhostStillBoots(t *testing.T) {
	cfg := validServerConfig(t)
	cfg.Environment = "development"
	cfg.BaseURL = "http://localhost:8080"
	cfg.VAPIDSubject = ""
	if err := cfg.Validate(); err != nil {
		t.Fatalf("development on localhost was refused: %v", err)
	}
	if got := cfg.VAPIDSubjectInUse(); !strings.HasPrefix(got, "mailto:") {
		t.Errorf("an http base URL gave subject %q; a plain http URL is not a subject push services accept", got)
	}
	cfg.VAPIDSubject = "mailto:admin@teamup.local"
	if err := cfg.Validate(); err != nil {
		t.Errorf("development may sign as a .local address: %v", err)
	}
}

func TestProductionRefusesAVAPIDSubjectApplesPushServiceRejects(t *testing.T) {
	for _, subject := range []string{
		"mailto:admin@teamup.local", // what production signed with
		"mailto:admin@localhost",
		"mailto:admin@example.com",
		"mailto:push@teamup.example.org",
		"mailto:nobody",
		"mailto:",
		"admin@cognecto.com", // no scheme
		"http://teamup.cognecto.com",
		"https://localhost",
		"https://127.0.0.1",
		"https://teamup.local",
		"https://example.com",
		"https://",
	} {
		t.Run(subject, func(t *testing.T) {
			cfg := validServerConfig(t)
			productionDoneProperly(&cfg)
			cfg.BaseURL = "https://teamup.cognecto.com"
			cfg.VAPIDSubject = subject
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("production accepted TEAMUP_VAPID_SUBJECT=%q", subject)
			}
			if !strings.Contains(err.Error(), "TEAMUP_VAPID_SUBJECT") {
				t.Errorf("the error should name TEAMUP_VAPID_SUBJECT, got: %v", err)
			}
		})
	}
}

func TestProductionAcceptsAUsableVAPIDSubject(t *testing.T) {
	for _, subject := range []string{
		"",
		"mailto:ops@cognecto.com",
		"https://teamup.cognecto.com",
		"https://cognecto.com/contact",
	} {
		t.Run(subject, func(t *testing.T) {
			cfg := validServerConfig(t)
			productionDoneProperly(&cfg)
			cfg.BaseURL = "https://teamup.cognecto.com"
			cfg.VAPIDSubject = subject
			if err := cfg.Validate(); err != nil {
				t.Fatalf("production refused TEAMUP_VAPID_SUBJECT=%q: %v", subject, err)
			}
		})
	}
}

// A production base URL on a .local name passes the base URL check (it is
// https and not this machine) but makes a subject Apple refuses. The message
// says what to set instead.
func TestProductionOnALocalBaseURLNeedsAnExplicitSubject(t *testing.T) {
	cfg := validServerConfig(t)
	productionDoneProperly(&cfg)
	cfg.BaseURL = "https://teamup.local"
	cfg.VAPIDSubject = ""
	err := cfg.Validate()
	if err == nil {
		t.Fatal("a .local base URL with no subject was accepted")
	}
	if !strings.Contains(err.Error(), "TEAMUP_VAPID_SUBJECT") {
		t.Errorf("the error should say to set TEAMUP_VAPID_SUBJECT, got: %v", err)
	}
	cfg.VAPIDSubject = "mailto:it@acme-corp.co.uk"
	if err := cfg.Validate(); err != nil {
		t.Errorf("an explicit subject should make it bootable: %v", err)
	}
}

// The real binary says, once at boot, which subject it signs as, and never
// prints a key.
func TestTheServerSaysWhichSubjectItSignsPushesAs(t *testing.T) {
	vars := productionBootEnv()
	vars["TEAMUP_BASE_URL"] = "https://teamup.cognecto.com"
	vars["TEAMUP_VAPID_PUBLIC_KEY"] = "BPublicKeyForTheBootLogTestxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
	vars["TEAMUP_VAPID_PRIVATE_KEY"] = "privateKeyForTheBootLogTestxxxxxxxxxxxx"
	out, _ := bootOutput(t, vars)
	var line string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "vapid_subject") {
			line = l
		}
	}
	if !strings.Contains(line, "https://teamup.cognecto.com") {
		t.Fatalf("no boot line with the subject in use; output:\n%s", out)
	}
	if !strings.Contains(line, "TEAMUP_BASE_URL") {
		t.Errorf("the boot line should say where the subject came from: %s", line)
	}
	if strings.Contains(out, vars["TEAMUP_VAPID_PRIVATE_KEY"]) || strings.Contains(out, vars["TEAMUP_VAPID_PUBLIC_KEY"]) {
		t.Errorf("a VAPID key was printed:\n%s", out)
	}
}
