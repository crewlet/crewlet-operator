package render

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
)

// The bounds of a platform mail key, which the relay that verifies the
// engine's signatures holds every key to: an id of 16 to 64 lowercase letters
// and digits, unique among the relay's keys, and 32 to 64 bytes of key.
const (
	PlatformMailKeyIDMinLength = 16
	PlatformMailKeyIDMaxLength = 64
	PlatformMailKeyMinBytes    = 32
	PlatformMailKeyMaxBytes    = 64
)

// platformMailKeyID is the alphabet and length of a platform mail key's id.
var platformMailKeyID = regexp.MustCompile(fmt.Sprintf(`^[a-z0-9]{%d,%d}$`,
	PlatformMailKeyIDMinLength, PlatformMailKeyIDMaxLength))

// ErrPlatformMailKeyInvalid is a data pod's Tier A asked for with a platform
// mail key the relay would refuse. The operator mints every key and skips one
// it cannot use, so this is the operator's own fault.
var ErrPlatformMailKeyInvalid = errors.New("a platform mail key the relay would refuse")

// PlatformMail is where a data pod's engine hands its platform mail and the
// key it signs each mail with: Crewlet's platform_mail.
type PlatformMail struct {
	// URL is the relay's address, the class's spec.platformMail.url.
	URL string
	// KeyID names the key to the relay, which finds the company by it.
	KeyID string
	// Key is the key itself, the raw bytes the relay's Secret holds.
	Key []byte
}

// PlatformMailKeyValid reports whether a key id and key are ones the relay
// accepts.
func PlatformMailKeyValid(id string, key []byte) bool {
	return platformMailKeyID.MatchString(id) && len(key) >= PlatformMailKeyMinBytes && len(key) <= PlatformMailKeyMaxBytes
}

// platformMailDoc is Crewlet's platform_mail block. The key is in standard
// base64, the one form the engine takes it in.
type platformMailDoc struct {
	URL   string `json:"url"`
	KeyID string `json:"key_id"`
	Key   string `json:"key"`
}

// platformMailOf is the platform_mail block of a data pod, or nil for none.
func platformMailOf(mail *PlatformMail) (*platformMailDoc, error) {
	if mail == nil {
		return nil, nil
	}
	if mail.URL == "" || !PlatformMailKeyValid(mail.KeyID, mail.Key) {
		return nil, fmt.Errorf("%w: key %q of %d bytes, relay %q", ErrPlatformMailKeyInvalid, mail.KeyID, len(mail.Key), mail.URL)
	}
	return &platformMailDoc{URL: mail.URL, KeyID: mail.KeyID, Key: base64.StdEncoding.EncodeToString(mail.Key)}, nil
}
