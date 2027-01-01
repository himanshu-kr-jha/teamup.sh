package mailsetup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// BIMI (Brand Indicators for Message Identification,
// draft-brand-indicators-for-message-identification-15, 31 October 2026):
// the organization's logo beside its mail in its recipients' inboxes. The
// administrator uploads an SVG Tiny PS logo for a proved domain; TeamUp
// serves it at a fixed public address on its own site and shows the TXT
// record to publish, default._bimi.<domain>, whose l= names that address
// and whose a= names the VMC or CMC certificate the organization bought
// elsewhere, if any. The record's check, with the domain's others, also
// asks for what BIMI requires of DMARC: p=quarantine at pct=100, or
// p=reject, on the domain and on its organizational domain.

// BIMIName is where the BIMI record goes (the default selector).
func BIMIName(domain string) string { return "default._bimi." + domain }

// BIMIRecord is the record's value.
func BIMIRecord(logoURL, certificateURL string) string {
	return "v=BIMI1; l=" + logoURL + "; a=" + certificateURL
}

// bimiPath is the logo's path on TeamUp's site.
func bimiPath(domain string) string { return "/bimi/" + domain + ".svg" }

// logoURL is the logo's public address.
func (s *Service) logoURL(domain string) string {
	return strings.TrimSuffix(strings.TrimSpace(s.cfg.SiteURL), "/") + bimiPath(domain)
}

// bimiTarget is what the BIMI check compares against.
type bimiTarget struct {
	LogoURL        string
	CertificateURL string
}

// BIMIView is a domain's logo as the screen shows it.
type BIMIView struct {
	// LogoURL is the public address receivers fetch, which the record names.
	LogoURL string `json:"logoUrl"`
	// PreviewURL is the same file by this site's own path, with its version.
	PreviewURL     string    `json:"previewUrl"`
	CertificateURL string    `json:"certificateUrl"`
	RecordName     string    `json:"recordName"`
	RecordValue    string    `json:"recordValue"`
	Bytes          int       `json:"bytes"`
	UpdatedAt      time.Time `json:"updatedAt"`
	// Check is the record's last check; nil before it has been checked.
	Check *Check `json:"check"`
}

// Sentences the screen and the tests share.
const (
	SentenceBIMIDMARC  = "BIMI needs DMARC at p=quarantine or p=reject, with pct=100 for quarantine, on the domain and on its organization's domain; until then receivers show no logo."
	SentenceBIMICert   = "The certificate address must start with https://."
	SentenceBIMINoLogo = "Choose an SVG logo first."
)

// bimiRow is mail_bimi's row of a domain.
type bimiRow struct {
	Bytes          int
	Version        string
	CertificateURL string
	UpdatedAt      time.Time
}

func (s *Service) bimiOf(ctx context.Context, q querier, domainID uuid.UUID) (*bimiRow, error) {
	b := &bimiRow{}
	err := q.QueryRow(ctx, `
		SELECT octet_length(svg), left(encode(sha256(svg), 'hex'), 12), certificate_url, updated_at
		FROM mail_bimi WHERE domain_id = $1`, domainID).Scan(&b.Bytes, &b.Version, &b.CertificateURL, &b.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return b, err
}

func (s *Service) bimiTarget(d *Domain, b *bimiRow) *bimiTarget {
	if b == nil {
		return nil
	}
	return &bimiTarget{LogoURL: s.logoURL(d.Name), CertificateURL: b.CertificateURL}
}

// withBIMI fills in a domain's logo and its stored check.
func (s *Service) withBIMI(ctx context.Context, d *Domain) error {
	b, err := s.bimiOf(ctx, s.db, d.ID)
	if err != nil || b == nil {
		d.BIMI = nil
		return err
	}
	logo := s.logoURL(d.Name)
	v := &BIMIView{
		LogoURL: logo, PreviewURL: bimiPath(d.Name) + "?v=" + b.Version, CertificateURL: b.CertificateURL,
		RecordName: BIMIName(d.Name), RecordValue: BIMIRecord(logo, b.CertificateURL),
		Bytes: b.Bytes, UpdatedAt: b.UpdatedAt,
	}
	var c Check
	err = s.db.QueryRow(ctx, `
		SELECT record, state, expected, found, advice, note, checked_at FROM mail_dns_checks WHERE domain_id = $1 AND record = 'bimi'`, d.ID).
		Scan(&c.Record, &c.State, &c.Expected, &c.Found, &c.Fix, &c.Note, &c.CheckedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	default:
		if c.State == StateError {
			c.Fix = "Check again in a minute."
		}
		v.Check = &c
	}
	d.BIMI = v
	return nil
}

// BIMIInput is PUT /domains/:id/bimi: a new logo (absent keeps the one
// there), and the certificate's address ("" for none).
type BIMIInput struct {
	SVG            *string `json:"svg"`
	CertificateURL string  `json:"certificateUrl"`
}

// cleanCertificateURL is the certificate's address as typed, or a refusal.
func cleanCertificateURL(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(v) > 2048 || strings.ContainsAny(v, " ;\t") {
		return "", refuse(SentenceBIMICert)
	}
	return v, nil
}

// SetBIMIScanner is the virus scanner an uploaded BIMI logo passes; without
// one it passes unscanned, as on a server with no scanner.
func (s *Service) SetBIMIScanner(scanner virusscan.Scanner) { s.bimiScanner = scanner }

// SetBIMI saves a domain's logo and certificate address, and checks the
// record at once.
func (s *Service) SetBIMI(ctx context.Context, orgID, actor, id uuid.UUID, in BIMIInput) (*Domain, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	d, err := s.domain(ctx, s.db, orgID, id)
	if err != nil {
		return nil, err
	}
	if !d.Verified {
		return nil, refuse("Prove the domain with its TXT record first, then add its logo.")
	}
	cert, err := cleanCertificateURL(in.CertificateURL)
	if err != nil {
		return nil, err
	}
	var svg []byte
	if in.SVG != nil {
		// Scanned for viruses before anything reads it
		// (.scratch/mail/spec.md, section 11).
		if err := files.ScanBody(ctx, s.bimiScanner, s.db, orgID, virusscan.SourcePicture, "That logo", []byte(*in.SVG)); err != nil {
			return nil, err
		}
		// Kept without the byte order mark some editors put first.
		if svg, err = CleanBIMILogo([]byte(*in.SVG)); err != nil {
			return nil, err
		}
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		old, err := s.bimiOf(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		if old == nil && svg == nil {
			return refuse(SentenceBIMINoLogo)
		}
		if svg != nil {
			_, err = tx.Exec(ctx, `
				INSERT INTO mail_bimi (domain_id, org_id, svg, certificate_url, updated_by, updated_at) VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (domain_id) DO UPDATE SET svg = EXCLUDED.svg, certificate_url = EXCLUDED.certificate_url,
				    updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`, d.ID, orgID, svg, cert, actor, s.Now())
		} else {
			_, err = tx.Exec(ctx, `UPDATE mail_bimi SET certificate_url = $2, updated_by = $3, updated_at = $4 WHERE domain_id = $1`,
				d.ID, cert, actor, s.Now())
		}
		if err != nil {
			return err
		}
		next := map[string]any{"domain": d.Name, "certificateUrl": cert}
		if svg != nil {
			sum := sha256.Sum256(svg)
			next["logo"] = hex.EncodeToString(sum[:6])
			next["bytes"] = len(svg)
		}
		var prev any
		if old != nil {
			prev = map[string]any{"logo": old.Version, "certificateUrl": old.CertificateURL}
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.bimi_changed", ResourceType: "mail", ResourceID: &d.ID, Old: prev, New: next})
	})
	if err != nil {
		return nil, err
	}
	s.logos.forget(d.Name)
	// The record's check at once, so the screen shows where it stands.
	if b, err := s.bimiOf(ctx, s.db, d.ID); err == nil && b != nil {
		t := s.target(d, "none")
		t.BIMI = s.bimiTarget(d, b)
		c := withSpreading(checkBIMI)(ctx, s.resolver, t)
		c.CheckedAt = s.Now()
		if err := s.storeChecks(ctx, s.db, d.ID, []Check{c}); err != nil {
			s.logger.Warn().Err(err).Str("domain", d.Name).Msg("mail: the BIMI record's first check was not stored")
		}
	}
	return s.view(ctx, orgID, id)
}

// RemoveBIMI takes a domain's logo away: its address answers 404 from now.
func (s *Service) RemoveBIMI(ctx context.Context, orgID, actor, id uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	var name string
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		d, err := s.domain(ctx, tx, orgID, id)
		if err != nil {
			return err
		}
		name = d.Name
		tag, err := tx.Exec(ctx, `DELETE FROM mail_bimi WHERE domain_id = $1`, d.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperrors.New(apperrors.CodeNotFound, "This domain has no BIMI logo.")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail_dns_checks WHERE domain_id = $1 AND record = 'bimi'`, d.ID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.bimi_removed", ResourceType: "mail", ResourceID: &d.ID,
			Old: map[string]string{"domain": d.Name}})
	})
	if err == nil {
		s.logos.forget(name)
	}
	return err
}

// ── the check ──────────────────────────────────────────────────────────────

// bimiTags reads a BIMI or DMARC record's tags, names lower-cased.
func bimiTags(record string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(record, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok {
			out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return out
}

// isBIMIRecord says whether a TXT value is a BIMI record: v=BIMI1 is its
// first tag, written exactly so (receivers fix nothing, section 4.3).
func isBIMIRecord(v string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(v), ";")
	return strings.TrimSpace(first) == "v=BIMI1"
}

// checkBIMI is the BIMI record: one record, pointing at the logo TeamUp
// serves and the certificate it was given, and DMARC strong enough for it.
func checkBIMI(ctx context.Context, r *Resolver, t target) Check {
	c := Check{Record: "bimi"}
	if t.BIMI == nil {
		c.State = StateNotYet
		return c
	}
	name := BIMIName(t.Domain)
	want := BIMIRecord(t.BIMI.LogoURL, t.BIMI.CertificateURL)
	c.Expected = fmt.Sprintf("TXT %s = %s", name, want)
	c.Fix = fmt.Sprintf("Add a TXT record named %s with the value %s at your DNS provider.", name, want)
	if !strings.HasPrefix(t.BIMI.LogoURL, "https://") {
		c.State = StateWrong
		// What was found is where the logo is served: not over HTTPS.
		c.Found = t.BIMI.LogoURL
		c.Fix = "TeamUp's own address does not start with https://, and receivers fetch a BIMI logo only over HTTPS. Ask whoever runs this server to serve TeamUp over https:// (TEAMUP_BASE_URL)."
		return c
	}
	values, err := r.TXT(ctx, name)
	if err != nil {
		return dnsError(c)
	}
	c.Found = strings.Join(values, "\n")
	var records []string
	for _, v := range values {
		if isBIMIRecord(v) {
			records = append(records, strings.TrimSpace(v))
		}
	}
	switch {
	case len(records) == 0:
		c.State = StateMissing
		return c
	case len(records) > 1:
		c.State = StateWrong
		c.Fix = fmt.Sprintf("There must be only one BIMI record at %s. Keep the one with the value %s.", name, want)
		return c
	}
	tags := bimiTags(records[0])
	if l := tags["l"]; l != t.BIMI.LogoURL {
		c.State = StateWrong
		if l == "" {
			l = "nothing"
		}
		c.Fix = fmt.Sprintf("The record's l= names %s. Change it to l=%s, the logo TeamUp serves.", l, t.BIMI.LogoURL)
		return c
	}
	if a := tags["a"]; a != t.BIMI.CertificateURL {
		c.State = StateWrong
		if t.BIMI.CertificateURL == "" {
			c.Fix = fmt.Sprintf("The record's a= names %s, which is not the certificate entered here. Enter that certificate's address below, or change the record to end with a=.", a)
		} else {
			c.Fix = fmt.Sprintf("The record's a= must name your certificate: a=%s.", t.BIMI.CertificateURL)
		}
		return c
	}
	problem, err := bimiDMARC(ctx, r, t.Domain)
	if err != nil {
		return dnsError(c)
	}
	if problem != "" {
		c.State = StateWrong
		c.Fix = "The BIMI record is right, but " + problem + " " + SentenceBIMIDMARC
		return c
	}
	c.State = StateOK
	return c
}

// dmarcOf is the DMARC record at a domain, by its tags; nil when there is none.
func dmarcOf(ctx context.Context, r *Resolver, domain string) (map[string]string, error) {
	values, err := r.TXT(ctx, DMARCName(domain))
	if err != nil {
		return nil, err
	}
	for _, v := range values {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(v)), "V=DMARC1") {
			return bimiTags(v), nil
		}
	}
	return nil, nil
}

// weakPolicy says what is too weak for BIMI in a DMARC policy tag (p or sp)
// of the record at where, or "" when it is strong enough: quarantine or
// reject, at pct=100 when a pct is given. The draft asks pct=100 of
// quarantine only (section 2); Google asks it of every policy ("The percent
// option (pct) must be set to 100", B-9), so TeamUp asks the stricter.
func weakPolicy(tags map[string]string, tag, where string) string {
	policy := strings.ToLower(tags[tag])
	switch policy {
	case "reject", "quarantine":
		if pct, ok := tags["pct"]; ok && strings.TrimSpace(pct) != "100" {
			return fmt.Sprintf("%s has %s=%s at pct=%s, and BIMI needs pct=100.", where, tag, policy, pct)
		}
		return ""
	case "":
		return fmt.Sprintf("%s has no %s= policy.", where, tag)
	}
	return fmt.Sprintf("%s has %s=%s.", where, tag, policy)
}

// bimiDMARC says what of DMARC keeps BIMI from working for domain, or "":
// the policy that applies to the domain must be quarantine at 100 per cent
// or reject, and so must its organizational domain's, whose subdomain
// policy may not be none (draft section 2 and section 7.1).
func bimiDMARC(ctx context.Context, r *Resolver, domain string) (string, error) {
	org, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		org = domain
	}
	own, err := dmarcOf(ctx, r, domain)
	if err != nil {
		return "", err
	}
	if org == domain {
		if own == nil {
			return fmt.Sprintf("there is no DMARC record at %s.", DMARCName(domain)), nil
		}
		if p := weakPolicy(own, "p", DMARCName(domain)); p != "" {
			return p, nil
		}
		if strings.EqualFold(own["sp"], "none") {
			return fmt.Sprintf("%s has sp=none.", DMARCName(domain)), nil
		}
		return "", nil
	}
	parent, err := dmarcOf(ctx, r, org)
	if err != nil {
		return "", err
	}
	switch {
	case own != nil:
		if p := weakPolicy(own, "p", DMARCName(domain)); p != "" {
			return p, nil
		}
	case parent != nil:
		// A subdomain without a record of its own is under its organization's
		// subdomain policy, or its policy when there is none.
		tag := "p"
		if _, ok := parent["sp"]; ok {
			tag = "sp"
		}
		if p := weakPolicy(parent, tag, DMARCName(org)); p != "" {
			return p, nil
		}
	default:
		return fmt.Sprintf("there is no DMARC record at %s or %s.", DMARCName(domain), DMARCName(org)), nil
	}
	if parent == nil {
		return fmt.Sprintf("there is no DMARC record at %s, the organization's domain, which BIMI needs too.", DMARCName(org)), nil
	}
	if p := weakPolicy(parent, "p", DMARCName(org)); p != "" {
		return p + " That is " + org + ", the organization's domain, which BIMI needs strong too.", nil
	}
	if strings.EqualFold(parent["sp"], "none") {
		return fmt.Sprintf("%s has sp=none.", DMARCName(org)), nil
	}
	return "", nil
}

// ── the public logo ────────────────────────────────────────────────────────

// RegisterPublic mounts the logos at /bimi/<domain>.svg on the router itself,
// outside /api and with no session: receivers fetch them from anywhere.
func RegisterPublic(r *gin.Engine, s *Service) {
	r.GET("/bimi/:file", s.serveLogo)
	r.HEAD("/bimi/:file", s.serveLogo)
}

// logoCache keeps the logos receivers fetch in memory, by domain, so a
// public address that anybody may ask for as often as they like does not
// read the database each time. One server holds TeamUp, so forgetting a
// domain when its logo or the domain itself changes is enough; entries
// also age out, and what was not found is kept only briefly.
type logoCache struct {
	mu      sync.Mutex
	entries map[string]cachedLogo
}

type cachedLogo struct {
	svg   []byte // nil: no logo
	until time.Time
}

const (
	logoKeep    = 10 * time.Minute
	logoMissing = 30 * time.Second
	logoMost    = 2048
)

func (c *logoCache) get(domain string, now time.Time) (cachedLogo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[domain]
	if !ok || now.After(e.until) {
		return cachedLogo{}, false
	}
	return e, true
}

func (c *logoCache) put(domain string, svg []byte, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= logoMost {
		// Made-up names cannot grow it without end.
		c.entries = map[string]cachedLogo{}
	}
	keep := logoKeep
	if svg == nil {
		keep = logoMissing
	}
	c.entries[domain] = cachedLogo{svg: svg, until: now.Add(keep)}
}

func (c *logoCache) forget(domain string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, strings.ToLower(domain))
}

// logo is a domain's logo, from memory or the database; nil for none.
func (s *Service) logo(ctx context.Context, domain string) ([]byte, error) {
	now := time.Now()
	if e, ok := s.logos.get(domain, now); ok {
		return e.svg, nil
	}
	var svg []byte
	err := s.db.QueryRow(ctx, `
		SELECT b.svg FROM mail_bimi b JOIN mail_domains d ON d.id = b.domain_id
		WHERE d.name = $1 AND d.verified_at IS NOT NULL AND d.removed_at IS NULL`, domain).Scan(&svg)
	if errors.Is(err, pgx.ErrNoRows) {
		svg, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.logos.put(domain, svg, now)
	return svg, nil
}

// notFoundLogo answers 404 that nobody keeps: a logo added a moment later
// must not be hidden by a cached miss.
func notFoundLogo(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusNotFound)
}

// serveLogo answers one domain's logo, as SVG anybody may cache for an hour.
func (s *Service) serveLogo(c *gin.Context) {
	file := c.Param("file")
	domain, ok := strings.CutSuffix(strings.ToLower(file), ".svg")
	if !s.Installed() || !ok || domain == "" || strings.ContainsAny(domain, "/\\ ") {
		notFoundLogo(c)
		return
	}
	svg, err := s.logo(c.Request.Context(), domain)
	if err == nil && svg == nil {
		notFoundLogo(c)
		return
	}
	if err != nil {
		s.logger.Warn().Err(err).Str("domain", domain).Msg("mail: a BIMI logo could not be read")
		c.Status(http.StatusServiceUnavailable)
		return
	}
	sum := sha256.Sum256(svg)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	h := c.Writer.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("X-Content-Type-Options", "nosniff")
	// Checked to hold no script; sandboxed besides, as it is this origin's.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if match := c.GetHeader("If-None-Match"); match != "" && strings.Contains(match, etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "image/svg+xml", svg)
}
