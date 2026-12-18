// pairing.go derives the pairing code two machines show for one approval, from the offers of both.

package peerengine

import (
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"
)

// pairingCodeChars is the length of a pairing code in base32 characters, 130 bits of the digest.
const pairingCodeChars = 26

// pairingCodeGroup is how many characters of a pairing code stand between two spaces.
const pairingCodeGroup = 4

// PairingCode returns the code both machines show for one approval,
// so an operator can tell that they approve the same two keys.
// a and b are the two machines' offers for each other, in either order.
// The code covers the release key both trust once approved, which is the one key the offers name, or none.
// It refuses two offers that name different release keys.
func PairingCode(a, b Offer) (string, error) {
	release := a.ReleaseKey
	if b.ReleaseKey != "" {
		if release != "" && release != b.ReleaseKey {
			return "", fmt.Errorf("the offers of %s and %s name different release keys, %s and %s: "+
				"run `lym machine release trust` on the machine that trusts the other key, "+
				"then run a fresh `lym peer offer` on each, since an old token keeps its key",
				a.Machine, b.Machine, a.ReleaseKey, b.ReleaseKey)
		}
		release = b.ReleaseKey
	}
	if b.PublicKey < a.PublicKey {
		a, b = b, a
	}

	releaseLine := "release"
	if release != "" {
		releaseLine += " " + release
	}
	text := strings.Join([]string{a.Machine, a.PublicKey, b.Machine, b.PublicKey, releaseLine}, "\n") + "\n"
	digest := sha256.Sum256([]byte(text))
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest[:])[:pairingCodeChars]

	var groups []string
	for start := 0; start < len(code); start += pairingCodeGroup {
		groups = append(groups, code[start:min(start+pairingCodeGroup, len(code))])
	}
	return strings.Join(groups, " "), nil
}
