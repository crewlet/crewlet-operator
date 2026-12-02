package render

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"
)

// FounderInvitation is a company's founder seed, read from the Company's
// spec.founder and the Secret it names. Secret is the link's secret, of which
// only the SHA-256 is written.
type FounderInvitation struct {
	Seat, Email, InvitationID, Secret string
}

// ErrFounderSeedInvalid is a data pod's Tier A asked for with a founder seed
// the engine would refuse to start on, or whose link it would never admit. A
// *FounderSeedError carries what is wrong with it, never a value.
var ErrFounderSeedInvalid = errors.New("the founder seed is not one the engine takes")

// FounderSeedError is ErrFounderSeedInvalid for one seed: each problem, in
// words that name a key of the seed's Secret and none of its values.
type FounderSeedError struct {
	Problems []string
}

func (e *FounderSeedError) Error() string {
	return fmt.Sprintf("%v: %s", ErrFounderSeedInvalid, strings.Join(e.Problems, "; "))
}

// Unwrap makes a FounderSeedError ErrFounderSeedInvalid for errors.Is.
func (e *FounderSeedError) Unwrap() error { return ErrFounderSeedInvalid }

// founderDoc is api.auth.founder: the link's digest, never its secret.
type founderDoc struct {
	Email            string `json:"email"`
	Seat             string `json:"seat"`
	InvitationID     string `json:"invitation_id"`
	InvitationSHA256 string `json:"invitation_sha256"`
}

// invitationSecretChars is the length of an invitation link's secret, 32
// bytes in unpadded base64url: the only shape Crewlet admits at redemption
// (iamdomain.InvitationSecretShaped), whatever digest was set.
const invitationSecretChars = 43

// founderOf is api.auth.founder for a seed, nil for none. It refuses what
// Crewlet's config.FounderSeed.validate refuses at start, a link secret
// iamdomain.InvitationSecretShaped would never admit, a ${NAME} the engine
// would expand in the address, and a secret that is the operate credential,
// which config.Operate.validateAgainst refuses at start.
func founderOf(f *FounderInvitation, operateCredential string) (*founderDoc, error) {
	if f == nil {
		return nil, nil
	}
	var problems []string
	if parsed, err := mail.ParseAddress(f.Email); err != nil || parsed.Address != f.Email {
		problems = append(problems, "its email is not a bare email address")
	} else if HoldsReference(f.Email) {
		problems = append(problems, "its email holds a ${NAME} reference, which the engine would replace from its environment")
	}
	if id, err := uuid.Parse(f.InvitationID); err != nil || id.Version() != 7 || id.String() != f.InvitationID {
		problems = append(problems, "its invitationID is not a lowercase UUIDv7")
	}
	raw, err := base64.RawURLEncoding.DecodeString(f.Secret)
	switch {
	case err != nil || len(f.Secret) != invitationSecretChars || len(raw) != 32:
		problems = append(problems, "its secret is not 32 random bytes in unpadded base64url (43 characters)")
	case f.Secret == operateCredential:
		problems = append(problems, "its secret is the company's operate credential")
	}
	if len(problems) > 0 {
		return nil, &FounderSeedError{Problems: problems}
	}
	return &founderDoc{Email: f.Email, Seat: f.Seat, InvitationID: f.InvitationID, InvitationSHA256: digest(f.Secret)}, nil
}
