package storagecreds

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

func TestStaticKeyWhenBothPartsAreSet(t *testing.T) {
	c, err := New("AKIDEXAMPLE", "secret")
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.GetWithContext(&credentials.CredContext{})
	if err != nil {
		t.Fatal(err)
	}
	if v.AccessKeyID != "AKIDEXAMPLE" || v.SecretAccessKey != "secret" || v.SessionToken != "" {
		t.Fatalf("got %+v, want the static key unchanged", v)
	}
	if UsesInstanceRole("AKIDEXAMPLE", "secret") {
		t.Fatal("a full key pair is not the instance role")
	}
}

func TestHalfAKeyIsRefused(t *testing.T) {
	for _, tc := range [][2]string{{"AKIDEXAMPLE", ""}, {"", "secret"}, {"  ", "secret"}} {
		if _, err := New(tc[0], tc[1]); err == nil {
			t.Errorf("New(%q, %q) accepted half a key", tc[0], tc[1])
		} else if !strings.Contains(err.Error(), "both") {
			t.Errorf("New(%q, %q): %v, want it to say both parts are needed", tc[0], tc[1], err)
		}
	}
}

// fakeIMDS answers the way EC2's instance metadata service does with IMDSv2:
// a session token first, then the role name, then that role's credentials.
func fakeIMDS(t *testing.T) *httptest.Server {
	t.Helper()
	const token = "imds-session-token"
	mux := http.NewServeMux()
	mux.HandleFunc("/latest/api/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, "PUT only", http.StatusMethodNotAllowed)
			return
		}
		_, _ = w.Write([]byte(token))
	})
	mux.HandleFunc("/latest/meta-data/iam/security-credentials/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-aws-ec2-metadata-token") != token {
			http.Error(w, "no IMDSv2 token", http.StatusUnauthorized)
			return
		}
		role := strings.TrimPrefix(r.URL.Path, "/latest/meta-data/iam/security-credentials/")
		if role == "" {
			_, _ = w.Write([]byte("teamup-files\n"))
			return
		}
		if role != "teamup-files" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"Code":            "Success",
			"Type":            "AWS-HMAC",
			"AccessKeyId":     "ASIAROLEKEY",
			"SecretAccessKey": "role-secret",
			"Token":           "role-session-token",
			"Expiration":      time.Now().Add(6 * time.Hour).UTC().Format(time.RFC3339),
			"LastUpdated":     time.Now().UTC().Format(time.RFC3339),
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestNoKeyMeansTheInstanceRole(t *testing.T) {
	srv := fakeIMDS(t)
	old := metadataEndpoint
	metadataEndpoint = srv.URL
	t.Cleanup(func() { metadataEndpoint = old })

	if !UsesInstanceRole("", "") {
		t.Fatal("no key at all should mean the instance role")
	}
	c, err := New("", " ")
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.GetWithContext(&credentials.CredContext{})
	if err != nil {
		t.Fatal(err)
	}
	if v.AccessKeyID != "ASIAROLEKEY" || v.SecretAccessKey != "role-secret" || v.SessionToken != "role-session-token" {
		t.Fatalf("got %+v, want the role's temporary credentials with their session token", v)
	}
}
