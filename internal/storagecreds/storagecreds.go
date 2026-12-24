// Package storagecreds decides how TeamUp signs its requests to object
// storage: with a fixed access key, or, when no key is configured, with the
// temporary credentials of the machine's IAM role.
//
// On AWS the role is attached to the EC2 instance (an "instance profile"), so
// no key is ever written to the server: the instance metadata service hands
// out short-lived credentials and AWS rotates them by itself. The same
// provider also reads the ECS task role and web-identity tokens, so a
// container platform's role works the same way.
package storagecreds

import (
	"errors"
	"strings"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// metadataEndpoint is where the instance metadata service is asked. Empty
// means the provider's default, http://169.254.169.254; tests point it at a
// fake.
var metadataEndpoint = ""

// UsesInstanceRole reports whether this key pair means "no key": both parts
// empty, so the machine's IAM role signs instead.
func UsesInstanceRole(accessKey, secretKey string) bool {
	return strings.TrimSpace(accessKey) == "" && strings.TrimSpace(secretKey) == ""
}

// New returns the credentials for a key pair. Both parts set is a fixed key;
// both empty is the machine's IAM role. Half a key is a mistake, refused
// here rather than at the first upload.
func New(accessKey, secretKey string) (*credentials.Credentials, error) {
	if UsesInstanceRole(accessKey, secretKey) {
		// The provider fetches credentials on first use and again before they
		// expire (at 80% of their lifetime), so presigned links signed just
		// before a refresh still have the remaining fifth to run. EC2 role
		// credentials last about six hours, which leaves over an hour: longer
		// than any link TeamUp signs.
		return credentials.NewIAM(metadataEndpoint), nil
	}
	if strings.TrimSpace(accessKey) == "" || strings.TrimSpace(secretKey) == "" {
		return nil, errors.New("object storage needs both the access key and the secret key, or neither to use the machine's IAM role")
	}
	return credentials.NewStaticV4(accessKey, secretKey, ""), nil
}
