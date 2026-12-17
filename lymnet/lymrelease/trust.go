// trust.go decides which key this machine accepts releases from.

package lymrelease

import "crypto/ed25519"

// Trust is the key this machine verifies releases against.
type Trust struct {
	Key ed25519.PublicKey
	// Own reports that Key is this machine's own release key, so the machine signs releases rather than installs them.
	Own bool
}

// Trusted returns the pinned key, or this machine's own public key when it has a release key and no pin.
// It reports false with no error when the machine has neither, and so takes part in no releases.
func Trusted(dirs Dirs) (Trust, bool, error) {
	pin, pinned, err := ReadPin(dirs)
	if err != nil {
		return Trust{}, false, err
	}
	private, hasKey, err := PrivateKey(dirs)
	if err != nil {
		return Trust{}, false, err
	}

	var own ed25519.PublicKey
	if hasKey {
		own = private.Public().(ed25519.PublicKey)
	}
	switch {
	case pinned:
		return Trust{Key: pin.PublicKey, Own: pin.PublicKey.Equal(own)}, true, nil
	case hasKey:
		return Trust{Key: own, Own: true}, true, nil
	default:
		return Trust{}, false, nil
	}
}
