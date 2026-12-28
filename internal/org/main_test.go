package org

import (
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// TestMain hashes the temporary passwords the tests make at bcrypt's
// cheapest cost: what is tested is who may do what, not the hash's strength,
// and at the default cost the package ran into go test's ten minutes under
// the race detector on CI.
func TestMain(m *testing.M) {
	passwordCost = bcrypt.MinCost
	os.Exit(m.Run())
}
