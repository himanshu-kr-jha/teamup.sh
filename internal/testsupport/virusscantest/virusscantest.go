// Package virusscantest is the harness for tests of virus scanning
// (.scratch/mail/stage-11-test-contract.md, "Fakes and fixtures"): the real
// clamd of the test services, Fake for tests that only need a verdict,
// FakeClamd for answers the real clamd cannot be made to give, and files
// carrying the EICAR test string, made at run time.
package virusscantest

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/virusscan"
)

// The environment a test that needs ClamAV reads. CI and
// scripts/test-services.sh set them; a test skips without them, and CI turns
// a skip into a failure.
const (
	EnvClamd  = "TEAMUP_TEST_CLAMD"         // clamd's TCP socket from this machine, such as 127.0.0.1:55478
	EnvMilter = "TEAMUP_TEST_CLAMAV_MILTER" // clamav-milter as the mail engine reaches it, such as clamav:7357
	// EnvMilterCheck is clamav-milter as this machine reaches it, such as
	// 127.0.0.1:55479: the address the scanner's monitor opens
	// (TEAMUP_CLAMAV_MILTER_CHECK), which the engine's own is not from here.
	EnvMilterCheck = "TEAMUP_TEST_CLAMAV_MILTER_CHECK"
)

// Signature is the name clamd gives the EICAR string with the test database
// (scripts/clamav/test-db/teamup-test.ndb). The signature is called
// TeamUp.Test.EICAR there; clamd adds ".UNOFFICIAL" to every signature that
// is not from ClamAV's own signed databases, in every answer and in the
// milter's refusal.
const Signature = "TeamUp.Test.EICAR.UNOFFICIAL"

// EICAR is the 68-byte EICAR test string, put together at run time from two
// halves, so no file of the repository holds it and no developer's own
// antivirus deletes one.
func EICAR() []byte {
	return []byte(`X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR` + `-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`)
}

// EICARZip is a .zip holding eicar.txt, stored rather than deflated, so the
// string is in it as it is (Fake finds it; clamd finds it either way).
func EICARZip() []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "eicar.txt", Method: zip.Store})
	if err != nil {
		panic(err)
	}
	_, _ = w.Write(EICAR())
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// EICARPNG is the string behind a valid PNG signature, so a content check
// takes it for a picture and only the scanner refuses it.
func EICARPNG() []byte {
	head := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	return append(head, EICAR()...)
}

// EICARMessage is a message from outside with data attached as name, in
// base64, as mail carries a file.
func EICARMessage(name string, data []byte) []byte {
	const boundary = "teamup-virus-test"
	var b strings.Builder
	fmt.Fprintf(&b, "From: bob@outside.test\r\nTo: someone@inside.test\r\nSubject: A file for you\r\n")
	fmt.Fprintf(&b, "Date: %s\r\nMessage-ID: <%08x@outside.test>\r\nMIME-Version: 1.0\r\n", time.Now().UTC().Format(time.RFC1123Z), rand.Uint32())
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee the attachment.\r\n", boundary)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: application/octet-stream; name=%q\r\nContent-Disposition: attachment; filename=%q\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundary, name, name)
	b.WriteString(Base64Lines(data))
	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return []byte(b.String())
}

// Base64Lines is data in base64, in lines of 76 characters, as mail carries it.
func Base64Lines(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return b.String()
}

// ClamdAddr is the test services' clamd, or skips when there is none.
func ClamdAddr(t testing.TB) string {
	t.Helper()
	addr := os.Getenv(EnvClamd)
	if addr == "" {
		t.Skipf("set %s to run the virus scanner tests (scripts/test-services.sh up)", EnvClamd)
	}
	return addr
}

// Clamd is a client of the test services' clamd, which must answer PONG.
func Clamd(t testing.TB) *virusscan.Clamd {
	t.Helper()
	c := virusscan.NewClamd(ClamdAddr(t), virusscan.Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("the test clamd at %s does not answer: %v", c.Addr(), err)
	}
	return c
}

// Milter is clamav-milter's address as the test mail engine reaches it, or
// skips when it is not set.
func Milter(t testing.TB) string {
	t.Helper()
	addr := os.Getenv(EnvMilter)
	if addr == "" {
		t.Skipf("set %s to put the virus scanner in front of the mail engine (scripts/test-services.sh up)", EnvMilter)
	}
	return addr
}

// MilterCheck is clamav-milter's address as this machine reaches it, for the
// scanner's monitor, or skips when it is not set.
func MilterCheck(t testing.TB) string {
	t.Helper()
	addr := os.Getenv(EnvMilterCheck)
	if addr == "" {
		t.Skipf("set %s to look at the virus scanner's milter (scripts/test-services.sh up)", EnvMilterCheck)
	}
	return addr
}
