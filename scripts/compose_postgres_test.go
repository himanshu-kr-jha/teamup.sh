package scripts

import (
	"strings"
	"testing"
)

// PostgreSQL's JIT compiler is on by default and, once an organization has
// about 800 conversations, spent 20 to 200 ms compiling the conversation list
// and the message search on every call (load test, 28 Dec 2026). The server
// turns it off on its own connections; both compose files also start
// PostgreSQL with it off, so psql sessions and other clients plan the same way.
func TestComposePostgresRunsWithoutJIT(t *testing.T) {
	for _, file := range []string{"../docker-compose.prod.yml", "../docker-compose.yml"} {
		c, _ := readCompose(t, file)
		pg, ok := c.Services["postgres"]
		if !ok {
			t.Fatalf("%s has no postgres service", file)
		}
		cmd := strings.Join(strs(pg["command"]), " ")
		if !strings.HasPrefix(cmd, "postgres ") || !strings.Contains(cmd, "-c jit=off") {
			t.Errorf("%s: postgres command should be `postgres ... -c jit=off`, got %q", file, cmd)
		}
	}
}
