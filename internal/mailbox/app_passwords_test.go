package mailbox

// MB-8, MB-9: app passwords for mail apps.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MB-8: an app password is shown once and is never returned by any later route.
func TestAppPasswordShownOnce(t *testing.T) {
	w := newWorld(t)
	w.domain()
	w.turnOn()
	out := w.must(http.StatusCreated, w.sam, http.MethodPost, "/api/mail/me/app-passwords", map[string]string{"label": "  Phone  "})
	secret, _ := out["secret"].(string)
	if !strings.HasPrefix(secret, "app_") || out["label"] != "Phone" || out["id"] == nil || out["createdAt"] == nil {
		t.Fatalf("made: %v", out)
	}
	me := w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/me", nil)
	raw := fmt.Sprint(me)
	if strings.Contains(raw, secret) || strings.Contains(raw, "secret") {
		t.Errorf("the secret is never returned again: %v", me)
	}
	list, _ := me["appPasswords"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["label"] != "Phone" {
		t.Errorf("only its label: %v", list)
	}
	var stored int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_app_passwords WHERE label = 'Phone' AND engine_id IS NOT NULL`).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("TeamUp keeps the label and the engine's id: %d %v", stored, err)
	}
	var secrets int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE action = 'mail.app_password_made' AND new_value::text LIKE '%' || $1 || '%'`, secret).Scan(&secrets); err != nil || secrets != 0 {
		t.Errorf("the audit holds the label, never the secret: %d %v", secrets, err)
	}
	if code, _ := w.call(w.sam, http.MethodPost, "/api/mail/me/app-passwords", map[string]string{"label": " "}); code != http.StatusBadRequest {
		t.Errorf("a password with no label answered %d", code)
	}
}

// MB-8: an app password works for IMAP and SMTP, with the address as the
// user name.
func TestAppPasswordOpensIMAPAndSMTP(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	_, secret := w.appPassword(asha, "Thunderbird")
	address := w.address(asha)
	subject := "seen over IMAP " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: subject, Verdict: mailtest.Ham})
	w.waitFor(asha, subject)
	subjects, err := mailtest.IMAP(t, address, secret, "INBOX")
	if err != nil {
		t.Fatalf("IMAP with an app password: %v", err)
	}
	if !contains(subjects, subject) {
		t.Errorf("the Inbox over IMAP: %v", subjects)
	}
	to := "carol-" + strings.TrimSuffix(mailtest.Name(), ".test") + "@example.org"
	if err := mailtest.Submit(t, address, secret, address, to, "sent from a mail app"); err != nil {
		t.Fatalf("SMTP with an app password: %v", err)
	}
	if msg := mailtest.Mailpit(t).To(to, "sent from a mail app"); msg.From.Address != address {
		t.Errorf("sent from her address: %+v", msg)
	}
	if err := mailtest.Submit(t, address, secret, "somebody.else@"+w.domainName, to, "forged"); err == nil {
		t.Errorf("a mail app cannot send from an address its account does not own")
	}
}

// MB-8: an app password stops working when revoked.
func TestRevokedAppPasswordIsRefused(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	id, secret := w.appPassword(asha, "Phone")
	_, other := w.appPassword(asha, "Laptop")
	address := w.address(asha)
	if err := mailtest.IMAPLogin(t, address, secret); err != nil {
		t.Fatalf("before revoking: %v", err)
	}
	if code, _ := w.call(w.sam, http.MethodDelete, "/api/mail/me/app-passwords/"+id, nil); code != http.StatusNotFound {
		t.Errorf("somebody else revoking it answered %d", code)
	}
	w.must(http.StatusNoContent, asha, http.MethodDelete, "/api/mail/me/app-passwords/"+id, nil)
	mailtest.Eventually(t, 30*time.Second, "IMAP refuses the revoked password", func() bool {
		w.jobs()
		return mailtest.IMAPLogin(t, address, secret) != nil
	})
	if err := mailtest.SubmissionLogin(t, address, secret); err == nil {
		t.Errorf("SMTP refuses it too")
	}
	if err := mailtest.IMAPLogin(t, address, other); err != nil {
		t.Errorf("the other password still works: %v", err)
	}
	me := w.must(http.StatusOK, asha, http.MethodGet, "/api/mail/me", nil)
	if list, _ := me["appPasswords"].([]any); len(list) != 1 {
		t.Errorf("the revoked one is gone from the list: %v", list)
	}
}

// MB-8: the eleventh app password is refused.
func TestEleventhAppPasswordIsRefused(t *testing.T) {
	w := newWorld(t)
	w.domain()
	w.turnOn()
	for i := range 10 {
		w.appPassword(w.sam, fmt.Sprintf("App %d", i+1))
	}
	code, out := w.call(w.sam, http.MethodPost, "/api/mail/me/app-passwords", map[string]string{"label": "App 11"})
	if code != http.StatusConflict || out["error"] != SentenceTooMany {
		t.Fatalf("the eleventh: %d %v", code, out)
	}
	acc := w.account(w.sam)
	list, err := w.engine.AppPasswords(w.ctx(), acc.ID)
	if err != nil || len(list) != 10 {
		t.Errorf("the engine holds ten: %d %v", len(list), err)
	}
}

// MB-9: the person's main TeamUp password does not open IMAP.
func TestMainPasswordDoesNotOpenIMAP(t *testing.T) {
	w := newWorld(t)
	w.domain()
	w.turnOn()
	// testsupport.SeedUser gives everybody this password.
	if err := mailtest.IMAPLogin(t, w.address(w.sam), "correct-horse-battery"); err == nil {
		t.Errorf("the TeamUp password opened IMAP")
	}
	if err := mailtest.SubmissionLogin(t, w.address(w.sam), "correct-horse-battery"); err == nil {
		t.Errorf("the TeamUp password opened SMTP")
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
