package scripts

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// s3CurlConfig runs s3-curl-config.sh with only the given variables, so the
// developer's own shell cannot decide the outcome.
func s3CurlConfig(t *testing.T, vars ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("./s3-curl-config.sh")
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, vars...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestTheBackupSignsWithTheKeyWhenThereIsOne(t *testing.T) {
	out, _, err := s3CurlConfig(t, "FILES_ACCESS_KEY=AKIDEXAMPLE", "FILES_SECRET_KEY=secret")
	if err != nil {
		t.Fatal(err)
	}
	if out != "user = \"AKIDEXAMPLE:secret\"\n" {
		t.Fatalf("got %q", out)
	}
}

func TestTheBackupRefusesHalfAKey(t *testing.T) {
	_, stderr, err := s3CurlConfig(t, "FILES_ACCESS_KEY=AKIDEXAMPLE")
	if err == nil || !strings.Contains(stderr, "go together") {
		t.Fatalf("half a key was accepted: err=%v stderr=%q", err, stderr)
	}
}

// With no key the script asks the instance metadata service the IMDSv2 way:
// a token first, then the role, then its credentials and session token.
func TestTheBackupSignsWithTheInstanceRoleWhenThereIsNoKey(t *testing.T) {
	const token = "imds-session-token"
	mux := http.NewServeMux()
	mux.HandleFunc("/latest/api/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.Header.Get("X-aws-ec2-metadata-token-ttl-seconds") == "" {
			http.Error(w, "IMDSv2 wants a PUT with a TTL", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(token))
	})
	mux.HandleFunc("/latest/meta-data/iam/security-credentials/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-aws-ec2-metadata-token") != token {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/latest/meta-data/iam/security-credentials/") {
		case "":
			_, _ = w.Write([]byte("teamup-files"))
		case "teamup-files":
			_, _ = w.Write([]byte(`{"Code":"Success","AccessKeyId":"ASIAROLEKEY","SecretAccessKey":"role-secret","Token":"role-session-token","Expiration":"2030-01-01T00:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	out, stderr, err := s3CurlConfig(t, "TEAMUP_IMDS_ENDPOINT="+srv.URL)
	if err != nil {
		t.Fatalf("%v: %s", err, stderr)
	}
	want := "user = \"ASIAROLEKEY:role-secret\"\nheader = \"x-amz-security-token: role-session-token\"\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestTheBackupSaysSoWhenThereIsNoKeyAndNoRole(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, stderr, err := s3CurlConfig(t, "TEAMUP_IMDS_ENDPOINT="+srv.URL)
	if err == nil || !strings.Contains(stderr, "no IAM role") {
		t.Fatalf("want a clear failure, got err=%v stderr=%q", err, stderr)
	}
}
