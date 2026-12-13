package org

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/secretbox"
)

// Secret settings (an API key, an SMTP password, the Web Push private key) are
// sealed before they reach org_configs, under a key derived from
// TEAMUP_AUTH_SECRET, so a database backup does not carry working credentials.
//
// A sealed value is stored as {"sealed": "<base64>"}. A value written before
// sealing existed is plain JSON and still reads; ResealSecretConfigs seals it at
// boot.

// configSealPurpose names the key derived for this: the same server secret
// gives a different key for each purpose.
const configSealPurpose = "teamup org config"

// SetConfigSecret gives the service TEAMUP_AUTH_SECRET, so SetConfig seals a
// value marked secret and GetConfig/GetConfigInto open one. An empty secret
// stores values plain, as before.
func (s *Service) SetConfigSecret(secret string) error {
	if secret == "" {
		s.configBox = nil
		return nil
	}
	box, err := secretbox.New(secret, configSealPurpose)
	if err != nil {
		return fmt.Errorf("seal org config: %w", err)
	}
	s.configBox = box
	return nil
}

// sealedConfig is the stored shape of a sealed value.
type sealedConfig struct {
	Sealed string `json:"sealed"`
}

// asSealed reports whether raw is a sealed value, and its ciphertext if so.
// Exactly one key, "sealed", holding a string: nothing a settings form writes
// looks like that.
func asSealed(raw []byte) (ciphertext string, ok bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 1 {
		return "", false
	}
	if err := json.Unmarshal(fields["sealed"], &ciphertext); err != nil {
		return "", false
	}
	return ciphertext, true
}

// sealConfig turns plain JSON into the stored sealed form. Without a secret it
// returns the value unchanged.
func (s *Service) sealConfig(raw []byte) ([]byte, error) {
	return sealWith(s.configBox, raw)
}

// SealConfigValue seals a plain JSON value the way SetConfig does, for code that
// writes org_configs itself inside a transaction (the setup wizard). An empty
// secret returns the value unchanged.
func SealConfigValue(secret string, raw []byte) ([]byte, error) {
	if secret == "" {
		return raw, nil
	}
	box, err := secretbox.New(secret, configSealPurpose)
	if err != nil {
		return nil, fmt.Errorf("seal org config: %w", err)
	}
	return sealWith(box, raw)
}

func sealWith(box *secretbox.Box, raw []byte) ([]byte, error) {
	if box == nil {
		return raw, nil
	}
	sealed, err := box.Seal(json.RawMessage(raw))
	if err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}
	return json.Marshal(sealedConfig{Sealed: base64.StdEncoding.EncodeToString(sealed)})
}

// openConfig returns the plain JSON of a stored value, opening it first when it
// is sealed. A value that cannot be opened is reported as a problem with
// TEAMUP_AUTH_SECRET, which is what it almost always is, rather than as a JSON
// error from decoding ciphertext.
func (s *Service) openConfig(key string, raw []byte) ([]byte, error) {
	ciphertext, sealed := asSealed(raw)
	if !sealed {
		return raw, nil
	}
	if s.configBox == nil {
		return nil, fmt.Errorf("setting %q is sealed but TEAMUP_AUTH_SECRET is not set; set the secret the server used when it was saved", key)
	}
	blob, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return nil, fmt.Errorf("setting %q is damaged: %w", key, err)
	}
	var plain json.RawMessage
	if err := s.configBox.Open(blob, &plain); err != nil {
		return nil, fmt.Errorf("setting %q cannot be opened with the current TEAMUP_AUTH_SECRET; it was sealed under a different one", key)
	}
	return plain, nil
}

// ResealSecretConfigs seals every is_secret row that is still stored plain and
// reports how many it sealed. Run once at boot, after migrations; a second run
// finds nothing left. Without a secret there is nothing to seal with, and it
// does nothing.
func (s *Service) ResealSecretConfigs(ctx context.Context) (int, error) {
	if s.configBox == nil {
		return 0, nil
	}
	rows, err := s.db.Query(ctx, `SELECT org_id, key, value FROM org_configs WHERE is_secret = TRUE`)
	if err != nil {
		return 0, fmt.Errorf("list secret configs: %w", err)
	}
	type plainRow struct {
		orgID uuid.UUID
		key   string
		value []byte
	}
	var plain []plainRow
	for rows.Next() {
		var r plainRow
		if err := rows.Scan(&r.orgID, &r.key, &r.value); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan secret config: %w", err)
		}
		if _, sealed := asSealed(r.value); !sealed {
			plain = append(plain, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	sealedCount := 0
	for _, r := range plain {
		sealed, err := s.sealConfig(r.value)
		if err != nil {
			return sealedCount, fmt.Errorf("seal %s: %w", r.key, err)
		}
		// Only if the row is still what was read: another replica may have
		// sealed it, or an admin saved it, since.
		tag, err := s.db.Exec(ctx,
			`UPDATE org_configs SET value = $3 WHERE org_id = $1 AND key = $2 AND value = $4`,
			r.orgID, r.key, sealed, r.value)
		if err != nil {
			return sealedCount, fmt.Errorf("store sealed %s: %w", r.key, err)
		}
		sealedCount += int(tag.RowsAffected())
	}
	return sealedCount, nil
}
