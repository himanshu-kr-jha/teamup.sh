package org

import "context"

// Backend hardening, December 2026, section 4: secrets at rest in org_configs.
// These are signatures only, so the acceptance tests compile before the build.

// SetConfigSecret gives the service TEAMUP_AUTH_SECRET, so SetConfig seals a
// value marked secret and GetConfig/GetConfigInto open one. An empty secret
// stores values plain, as before.
//
// TODO(impl): section 4, criteria 1-4 - seal with secretbox purpose
// "teamup org config", store {"sealed": "<base64>"}, open transparently, read a
// legacy plain value, and name TEAMUP_AUTH_SECRET when a value cannot open.
func (s *Service) SetConfigSecret(secret string) error {
	return nil
}

// ResealSecretConfigs seals every is_secret row that is still stored plain and
// reports how many it sealed. Run once at boot, after migrations.
//
// TODO(impl): section 4, criterion 3 - idempotent: a second run seals zero.
func (s *Service) ResealSecretConfigs(ctx context.Context) (int, error) {
	return 0, nil
}
