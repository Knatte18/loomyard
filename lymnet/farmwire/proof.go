// proof.go holds the roles, the challenges and the token-keyed proofs and session keys of a connection.

package farmwire

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
)

// Role names which end of a connection a party is.
type Role string

// The two ends of a connection;
// each value is the role label its proof is computed over.
const (
	RoleFarm   Role = "farm"
	RoleCaller Role = "caller"
)

// The direction labels, which key derivation and the frame MAC are computed over.
const (
	farmToCallerLabel = "farm-to-caller"
	callerToFarmLabel = "caller-to-farm"
)

// ChallengeBytes is the length of a challenge.
const ChallengeBytes = 32

// NewChallenge reads a fresh challenge of ChallengeBytes bytes from random.
func NewChallenge(random io.Reader) ([]byte, error) {
	challenge := make([]byte, ChallengeBytes)
	if _, err := io.ReadFull(random, challenge); err != nil {
		return nil, fmt.Errorf("farmwire: read a challenge: %w", err)
	}
	return challenge, nil
}

// Proof returns the proof that the end playing role holds token, over both ends' challenges.
func Proof(token []byte, role Role, farmChallenge, callerChallenge []byte) []byte {
	return sum(token, []byte(role), farmChallenge, callerChallenge)
}

// SessionKeys returns the two keys of a connection, one per direction, derived from token and both challenges.
func SessionKeys(token, farmChallenge, callerChallenge []byte) (farmToCaller, callerToFarm []byte) {
	return sum(token, []byte(farmToCallerLabel), farmChallenge, callerChallenge),
		sum(token, []byte(callerToFarmLabel), farmChallenge, callerChallenge)
}

// sum returns the HMAC-SHA256 under key of parts in order.
func sum(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(sha256.New, key)
	for _, part := range parts {
		mac.Write(part)
	}
	return mac.Sum(nil)
}
