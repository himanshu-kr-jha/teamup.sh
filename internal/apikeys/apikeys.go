// Package apikeys is personal API keys, with which people's AI agents and
// scripts use TeamUp tasks as their owners, and the MCP server they connect
// to. The design and the owner's decisions are in .scratch/api-keys/design.md.
package apikeys

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/auth"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

const (
	// MaxPerPerson is how many live keys one person may have.
	MaxPerPerson = 20
	// NameMax is the longest a key's name may be.
	NameMax = 60
	// WarnBefore is how long before a key expires its owner is told.
	WarnBefore = 7 * 24 * time.Hour
	// touchEvery is how often last used is written for a key used from one address.
	touchEvery = time.Minute
)

// Lifetimes a person may choose, in days; 0 is never.
var Lifetimes = []int{30, 90, 365, 0}

// DefaultLifetime is the choice a new key starts with.
const DefaultLifetime = 90

// Notifier raises a notification; an interface so this package does not
// depend on notifications.
type Notifier interface {
	Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error
}

// Service keeps the keys.
type Service struct {
	db       *pgxpool.Pool
	notifier Notifier
	logger   zerolog.Logger
	now      func() time.Time
}

// NewService is the keys over db.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db, logger: zerolog.Nop(), now: time.Now}
}

// SetNotifier wires the expiry warnings.
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// SetLogger sets where the sweep reports.
func (s *Service) SetLogger(l zerolog.Logger) { s.logger = l }

// Person is a key's owner, in the administrators' list.
type Person struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Email  string    `json:"email"`
	Active bool      `json:"active"`
}

// Key is a key as it is listed: everything but the secret, which nobody can
// see again once it is made.
type Key struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Scope      string     `json:"scope"`
	Hint       string     `json:"hint"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	LastUsedIP string     `json:"lastUsedIp,omitempty"`
	RevokedAt  *time.Time `json:"revokedAt"`
	// Expired and ExpiringSoon are as of the moment it was read.
	Expired      bool    `json:"expired"`
	ExpiringSoon bool    `json:"expiringSoon"`
	Owner        *Person `json:"owner,omitempty"`
}

// Settings are an organization's switches.
type Settings struct {
	Enabled    bool `json:"enabled"`
	AllowNever bool `json:"allowNever"`
}

const keyColumns = `
	SELECT k.id, k.name, k.scope, k.hint, k.created_at, k.expires_at, k.last_used_at,
	       COALESCE(k.last_used_ip, ''), k.revoked_at,
	       u.id, u.name, u.email, COALESCE(u.is_active, true) AND u.deleted_at IS NULL
	FROM api_keys k JOIN users u ON u.id = k.user_id`

func (s *Service) scanKeys(rows pgx.Rows, withOwner bool) ([]Key, error) {
	defer rows.Close()
	now := s.now()
	out := []Key{}
	for rows.Next() {
		var k Key
		var p Person
		if err := rows.Scan(&k.ID, &k.Name, &k.Scope, &k.Hint, &k.CreatedAt, &k.ExpiresAt, &k.LastUsedAt,
			&k.LastUsedIP, &k.RevokedAt, &p.ID, &p.Name, &p.Email, &p.Active); err != nil {
			return nil, fmt.Errorf("scan API key: %w", err)
		}
		k.mark(now)
		if withOwner {
			k.Owner = &p
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (k *Key) mark(now time.Time) {
	if k.ExpiresAt == nil || k.RevokedAt != nil {
		return
	}
	k.Expired = !now.Before(*k.ExpiresAt)
	k.ExpiringSoon = !k.Expired && k.ExpiresAt.Sub(now) <= WarnBefore
}

// Mine is a person's keys, newest first, revoked and expired ones included so
// the history they left keeps a name.
func (s *Service) Mine(ctx context.Context, orgID, userID uuid.UUID) ([]Key, error) {
	rows, err := s.db.Query(ctx, keyColumns+`
		WHERE k.org_id = $1 AND k.user_id = $2 ORDER BY k.revoked_at IS NOT NULL, k.created_at DESC`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("list API keys: %w", err)
	}
	return s.scanKeys(rows, false)
}

// All is every key of the organization, with its owner, for administrators.
func (s *Service) All(ctx context.Context, orgID uuid.UUID) ([]Key, error) {
	rows, err := s.db.Query(ctx, keyColumns+`
		WHERE k.org_id = $1 ORDER BY k.revoked_at IS NOT NULL, k.created_at DESC`, orgID)
	if err != nil {
		return nil, fmt.Errorf("list API keys: %w", err)
	}
	return s.scanKeys(rows, true)
}

// SettingsOf is the organization's switches; no row is the default.
func (s *Service) SettingsOf(ctx context.Context, orgID uuid.UUID) (Settings, error) {
	st := Settings{Enabled: true, AllowNever: true}
	err := s.db.QueryRow(ctx, `SELECT enabled, allow_never FROM api_key_settings WHERE org_id = $1`, orgID).
		Scan(&st.Enabled, &st.AllowNever)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return st, fmt.Errorf("read API key settings: %w", err)
	}
	return st, nil
}

// SetSettings changes the switches. Turning keys off stops every key of the
// organization at once, without revoking any; forbidding never stops only new
// keys that never expire. It also answers how many keys that never expired
// were given a date.
func (s *Service) SetSettings(ctx context.Context, orgID, actorID uuid.UUID, next Settings) (Settings, int, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return next, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	before, err := s.SettingsOf(ctx, orgID)
	if err != nil {
		return next, 0, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO api_key_settings (org_id, enabled, allow_never, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (org_id) DO UPDATE SET enabled = $2, allow_never = $3, updated_by = $4, updated_at = NOW()`,
		orgID, next.Enabled, next.AllowNever, actorID); err != nil {
		return next, 0, fmt.Errorf("save API key settings: %w", err)
	}
	// Keys that never expire are no longer allowed, so those already made get
	// the same 90 days a new key would, from now (the owner's decision of 25
	// December 2026). Allowing them again later does not take the date away.
	type dated struct {
		id, user uuid.UUID
		name     string
		expires  time.Time
	}
	var given []dated
	if !next.AllowNever {
		rows, err := tx.Query(ctx, `
			UPDATE api_keys SET expires_at = $2
			WHERE org_id = $1 AND expires_at IS NULL AND revoked_at IS NULL
			RETURNING id, user_id, name, expires_at`, orgID, s.now().Add(DefaultLifetime*24*time.Hour))
		if err != nil {
			return next, 0, fmt.Errorf("date the keys that never expired: %w", err)
		}
		for rows.Next() {
			var d dated
			if err := rows.Scan(&d.id, &d.user, &d.name, &d.expires); err != nil {
				rows.Close()
				return next, 0, err
			}
			given = append(given, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return next, 0, err
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "api_key.settings_changed",
		ResourceType: "api_key_settings", Old: before,
		New: map[string]any{"enabled": next.Enabled, "allowNever": next.AllowNever, "keysGivenExpiry": len(given)}}); err != nil {
		return next, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return next, 0, err
	}
	if s.notifier != nil {
		for _, d := range given {
			title := fmt.Sprintf("Your API key '%s' now expires on %s", d.name, d.expires.UTC().Format("2 January 2006"))
			body := "Your organization no longer allows keys that never expire. Make a new key in Settings, API keys, before then."
			if err := s.notifier.Notify(ctx, orgID, d.user, "apikey.expiring", title, body,
				map[string]any{"keyId": d.id.String()}); err != nil {
				s.logger.Warn().Err(err).Str("key", d.id.String()).Msg("could not tell the owner their API key now expires")
			}
		}
	}
	return next, len(given), nil
}

// NewKeyRequest is what a person asks for.
type NewKeyRequest struct {
	Name          string
	Scope         string
	ExpiresInDays int
}

var errDisabled = apperrors.New(apperrors.CodeForbidden, "API keys are turned off for this organization.")

// Create makes a key for userID and answers it with its secret, the only time
// the secret is known.
func (s *Service) Create(ctx context.Context, orgID, userID uuid.UUID, req NewKeyRequest) (*Key, string, error) {
	st, err := s.SettingsOf(ctx, orgID)
	if err != nil {
		return nil, "", err
	}
	if !st.Enabled {
		return nil, "", errDisabled
	}
	name := strings.TrimSpace(req.Name)
	bad := map[string]string{}
	switch {
	case name == "":
		bad["name"] = "Give the key a name, such as the machine or agent that uses it."
	case utf8.RuneCountInString(name) > NameMax:
		bad["name"] = fmt.Sprintf("Use %d characters or fewer.", NameMax)
	}
	if req.Scope != "read" && req.Scope != "write" {
		bad["scope"] = "Choose read only or read and write."
	}
	lifetimeOK := false
	for _, d := range Lifetimes {
		lifetimeOK = lifetimeOK || d == req.ExpiresInDays
	}
	switch {
	case !lifetimeOK:
		bad["expiresInDays"] = "Choose 30 days, 90 days, a year or never."
	case req.ExpiresInDays == 0 && !st.AllowNever:
		bad["expiresInDays"] = "Your organization does not allow keys that never expire. Choose when it expires."
	}
	if len(bad) > 0 {
		return nil, "", apperrors.Fields(apperrors.CodeValidation, bad)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The person's row is locked, so two keys made at once cannot both be the 20th.
	var live int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM api_keys WHERE user_id = u.id AND revoked_at IS NULL
		          AND (expires_at IS NULL OR expires_at > NOW()))
		FROM users u WHERE u.id = $1 AND u.org_id = $2 AND u.deleted_at IS NULL FOR UPDATE`, userID, orgID).Scan(&live); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", apperrors.New(apperrors.CodeNotFound, "user not found")
		}
		return nil, "", fmt.Errorf("count API keys: %w", err)
	}
	// Keys that still work have names of their own; a revoked or expired key
	// has given its name up. Checked under the same lock.
	var taken bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM api_keys WHERE user_id = $1 AND lower(name) = lower($2)
		  AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW()))`, userID, name).Scan(&taken); err != nil {
		return nil, "", fmt.Errorf("check the key's name: %w", err)
	}
	if taken {
		return nil, "", apperrors.Field(apperrors.CodeValidation, "name", "You already have a key with this name. Choose another.")
	}
	if live >= MaxPerPerson {
		return nil, "", apperrors.New(apperrors.CodeConflict,
			fmt.Sprintf("You have %d API keys, the most anybody may have. Revoke one you no longer use first.", MaxPerPerson))
	}

	secret := NewKey()
	var expires *time.Time
	if req.ExpiresInDays > 0 {
		t := s.now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		expires = &t
	}
	id := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO api_keys (id, org_id, user_id, name, scope, token_hash, hint, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		id, orgID, userID, name, req.Scope, Hash(secret), Hint(secret), s.now(), expires); err != nil {
		return nil, "", fmt.Errorf("create API key: %w", err)
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: userID, Action: "api_key.created",
		ResourceType: "api_key", ResourceID: &id,
		New: map[string]any{"keyId": id, "keyName": name, "scope": req.Scope, "expiresAt": expires}}); err != nil {
		return nil, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, "", err
	}
	keys, err := s.byID(ctx, orgID, id)
	if err != nil {
		return nil, "", err
	}
	return keys, secret, nil
}

func (s *Service) byID(ctx context.Context, orgID, id uuid.UUID) (*Key, error) {
	rows, err := s.db.Query(ctx, keyColumns+` WHERE k.org_id = $1 AND k.id = $2`, orgID, id)
	if err != nil {
		return nil, err
	}
	keys, err := s.scanKeys(rows, false)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, errKeyNotFound
	}
	return &keys[0], nil
}

var errKeyNotFound = apperrors.New(apperrors.CodeNotFound, "API key not found")

// Revoke stops a key for good. Its owner may revoke it, and so may whoever
// manages everybody's keys; to anybody else it does not exist. Revoking a key
// already revoked changes nothing.
func (s *Service) Revoke(ctx context.Context, orgID, actorID, keyID uuid.UUID, mayManage bool) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var owner uuid.UUID
	var name string
	var revoked *time.Time
	err = tx.QueryRow(ctx, `SELECT user_id, name, revoked_at FROM api_keys WHERE id = $1 AND org_id = $2 FOR UPDATE`,
		keyID, orgID).Scan(&owner, &name, &revoked)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != actorID && !mayManage) {
		return errKeyNotFound
	}
	if err != nil {
		return fmt.Errorf("find API key: %w", err)
	}
	if revoked != nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE api_keys SET revoked_at = NOW(), revoked_by = $2 WHERE id = $1`, keyID, actorID); err != nil {
		return fmt.Errorf("revoke API key: %w", err)
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "api_key.revoked",
		ResourceType: "api_key", ResourceID: &keyID,
		New: map[string]any{"keyId": keyID, "keyName": name, "ownerId": owner, "byOwner": owner == actorID}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ── Signing requests in ────────────────────────────────────────────────────

var (
	errInvalid  = apperrors.New(apperrors.CodeUnauthorized, "This API key is not valid.")
	errRevoked  = apperrors.New(apperrors.CodeUnauthorized, "This API key was revoked.")
	errLeft     = apperrors.New(apperrors.CodeUnauthorized, "The person this API key belongs to can no longer sign in.")
	unavailable = apperrors.New(apperrors.CodeUnavailable, "Could not check this API key. Try again.")
)

// AuthenticateKey is who a key signs in as, checked on every request against
// the key, its owner and the organization's switch as they are now: a key
// revoked, expired or turned off, or an owner deactivated or removed, stops at
// the next request.
func (s *Service) AuthenticateKey(ctx context.Context, token, clientIP string) (*auth.KeyIdentity, error) {
	if !LooksLikeKey(token) {
		return nil, errInvalid
	}
	hash := Hash(token)
	var (
		who                         auth.KeyIdentity
		stored                      []byte
		scope                       string
		revoked, lastUsed           *time.Time
		lastIP                      string
		userOrg                     uuid.UUID
		active, removed, orgEnabled bool
	)
	err := s.db.QueryRow(ctx, `
		SELECT k.id, k.org_id, k.user_id, k.name, k.scope, k.token_hash, k.expires_at, k.revoked_at,
		       k.last_used_at, COALESCE(k.last_used_ip, ''),
		       u.email, u.name, u.org_id, COALESCE(u.is_active, true), u.deleted_at IS NOT NULL,
		       COALESCE(u.must_change_password, false), COALESCE(st.enabled, true),
		       ARRAY(SELECT r.name FROM user_roles ur JOIN roles r ON r.id = ur.role_id WHERE ur.user_id = u.id ORDER BY r.name)
		FROM api_keys k
		JOIN users u ON u.id = k.user_id
		LEFT JOIN api_key_settings st ON st.org_id = k.org_id
		WHERE k.token_hash = $1`, hash).Scan(
		&who.Key.ID, &who.OrgID, &who.UserID, &who.Key.Name, &scope, &stored, &who.Key.ExpiresAt, &revoked,
		&lastUsed, &lastIP, &who.Email, &who.Key.OwnerName, &userOrg, &active, &removed, &who.MustChangePassword, &orgEnabled, &who.Roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", unavailable, err)
	}
	// Found by its hash, and compared again in constant time, as every secret
	// of TeamUp's is.
	if subtle.ConstantTimeCompare(stored, hash) != 1 {
		return nil, errInvalid
	}
	switch {
	case revoked != nil:
		return nil, errRevoked
	case who.Key.ExpiresAt != nil && !s.now().Before(*who.Key.ExpiresAt):
		return nil, apperrors.New(apperrors.CodeUnauthorized,
			"This API key expired on "+who.Key.ExpiresAt.UTC().Format("2 January 2006")+". Make a new one in Settings.")
	case !active || removed || userOrg != who.OrgID:
		return nil, errLeft
	case !orgEnabled:
		return nil, errDisabled
	}
	who.Key.ReadOnly = scope != "write"
	s.touch(ctx, who.Key.ID, lastUsed, lastIP, clientIP)
	return &who, nil
}

// touch records when and from where a key was last used: at most once a minute
// from one address, so a busy agent does not write a row per request, and at
// once from a new address, which is the one worth noticing.
func (s *Service) touch(ctx context.Context, id uuid.UUID, last *time.Time, lastIP, ip string) {
	if last != nil && s.now().Sub(*last) < touchEvery && lastIP == ip {
		return
	}
	if _, err := s.db.Exec(ctx, `UPDATE api_keys SET last_used_at = $2, last_used_ip = NULLIF($3, '') WHERE id = $1`,
		id, s.now(), ip); err != nil {
		s.logger.Warn().Err(err).Str("key", id.String()).Msg("could not record when an API key was used")
	}
}

// KeyMayReach is MayReach, for the middleware.
func (s *Service) KeyMayReach(method, route string, key auth.APIKey) error {
	return MayReach(method, route, key)
}

// KeyRequestDone writes every change made with a key to the audit log, with the
// key's id and name and never its secret. Reads are not written: last used
// records them, and they would bury the log. The MCP endpoint's own POST is not
// written either, because the requests its tools make are.
func (s *Service) KeyRequestDone(c *gin.Context) {
	key := auth.APIKeyFrom(c.Request.Context())
	if key == nil || !IsWrite(c.Request.Method) || c.FullPath() == MCPRoute {
		return
	}
	u := auth.GetUserFromContext(c)
	orgID, err1 := uuid.Parse(u.OrgID)
	userID, err2 := uuid.Parse(u.UserID)
	if err1 != nil || err2 != nil {
		return
	}
	ctx := context.WithoutCancel(c.Request.Context())
	if err := audit.Write(ctx, s.db, audit.Entry{
		OrgID: orgID, ActorID: userID, Action: "api_key.request", ResourceType: "api_key", ResourceID: &key.ID,
		New: map[string]any{
			"keyId": key.ID, "keyName": key.Name, "method": c.Request.Method,
			"route": c.FullPath(), "status": c.Writer.Status(),
		},
		IP: c.ClientIP(),
	}); err != nil {
		s.logger.Warn().Err(err).Str("key", key.ID.String()).Msg("could not audit a request made with an API key")
	}
}

// ── Expiry warnings ────────────────────────────────────────────────────────

// RunExpiryWarnings tells owners, every so often, of keys that expire within a
// week. Every replica sweeps, and claiming a key is atomic, so each owner is
// told once.
func (s *Service) RunExpiryWarnings(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if n, err := s.WarnExpiring(ctx); err != nil {
			s.logger.Warn().Err(err).Msg("could not warn about API keys that expire soon")
		} else if n > 0 {
			s.logger.Info().Int("count", n).Msg("warned about API keys that expire soon")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// WarnExpiring notifies the owners of live keys that expire within a week and
// have not been warned about, and answers how many were told.
func (s *Service) WarnExpiring(ctx context.Context) (int, error) {
	// To the microsecond, as Postgres keeps it, so this sweep's claim can be
	// told apart from another's.
	now := s.now().Truncate(time.Microsecond)
	rows, err := s.db.Query(ctx, `
		UPDATE api_keys k SET expiry_warned_at = $1
		FROM users u
		WHERE u.id = k.user_id AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		  AND k.revoked_at IS NULL AND k.expiry_warned_at IS NULL
		  AND k.expires_at > $1 AND k.expires_at <= $2
		RETURNING k.id, k.org_id, k.user_id, k.name, k.expires_at`, now, now.Add(WarnBefore))
	if err != nil {
		return 0, fmt.Errorf("claim expiring API keys: %w", err)
	}
	type warning struct {
		id, org, user uuid.UUID
		name          string
		expires       time.Time
	}
	var due []warning
	for rows.Next() {
		var w warning
		if err := rows.Scan(&w.id, &w.org, &w.user, &w.name, &w.expires); err != nil {
			rows.Close()
			return 0, err
		}
		due = append(due, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if s.notifier == nil {
		return len(due), nil
	}
	sent := 0
	for _, w := range due {
		title := fmt.Sprintf("Your API key '%s' expires on %s", w.name, w.expires.UTC().Format("2 January"))
		body := "Make a new key in Settings, API keys, and give it to whatever uses this one before it stops working."
		if err := s.notifier.Notify(ctx, w.org, w.user, "apikey.expiring", title, body,
			map[string]any{"keyId": w.id.String()}); err != nil {
			s.logger.Warn().Err(err).Str("key", w.id.String()).Msg("could not warn about an API key that expires soon; trying again next time")
			// Claimed but not told: given back, so the next sweep tells them.
			// Only this sweep's claim is undone, never a later one's.
			if _, err := s.db.Exec(ctx, `UPDATE api_keys SET expiry_warned_at = NULL WHERE id = $1 AND expiry_warned_at = $2`,
				w.id, now); err != nil {
				s.logger.Error().Err(err).Str("key", w.id.String()).Msg("could not give back an expiry warning that was not sent")
			}
			continue
		}
		sent++
	}
	return sent, nil
}
