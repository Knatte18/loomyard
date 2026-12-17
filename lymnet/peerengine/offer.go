// offer.go makes and reads the offer token and keeps this machine's SSH key for each peer.

package peerengine

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
)

// offerTokenPrefix opens every offer token and names its format version.
const offerTokenPrefix = "lympeer1."

// publicKeySuffix follows the name of a private key file in the name of its public half.
const publicKeySuffix = ".pub"

// keyLockSuffix follows a key file's name in the name of the lock a key's creator holds.
const keyLockSuffix = ".lock"

// secretFileMode keeps a key file, or the operator's authorized keys file, to its owner.
const secretFileMode = 0o600

// machineNamePattern is what a machine name may be, since a name becomes part of a key file's name.
var machineNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Offer is what one machine tells another so that the other can approve it.
// It holds public data only.
type Offer struct {
	// Machine is the offering machine's name.
	Machine string `json:"machine"`
	// PublicKey is the offering machine's public key for the receiving peer, in authorized-keys form.
	PublicKey string `json:"public_key"`
	// SSH is the destination the offering machine takes inbound connections at, empty when it takes none.
	SSH string `json:"ssh,omitempty"`
	// ReleaseKey is the release public key the offering machine trusts, in standard base64.
	ReleaseKey string `json:"release_key"`
	// Mode is how the offering machine serves.
	Mode Mode `json:"mode"`
}

// OfferRequest names what MakeOffer puts in an offer.
type OfferRequest struct {
	// Machine is this machine's name.
	Machine string
	// Peer is the machine the offer is for.
	Peer string
	// SSH is the destination this machine takes inbound connections at, empty when it takes none.
	SSH string
	// Mode is how this machine serves.
	Mode Mode
	// FarmUser reports that this machine serves its peers under a farm user.
	// A non-empty SSH that differs from the record's is then stored in the record.
	// The peer setup script reads its port there.
	FarmUser bool
}

// MakeOffer returns an offer token for request.Peer, making this machine's key for that peer when it has none.
// It refuses on a machine that trusts no release key.
// With request.FarmUser set, it also stores a changed request.SSH under the record's lock and rewrites the setup script.
// It stores only a destination that logs in as the farm user and names a numeric port from 1 to 65535.
func MakeOffer(dirs Dirs, request OfferRequest) (string, error) {
	if err := validateMachineName(request.Peer); err != nil {
		return "", err
	}
	trust, err := requireTrust(dirs)
	if err != nil {
		return "", err
	}
	if request.FarmUser && request.SSH != "" {
		if err := storeSetupDestination(dirs, request.SSH); err != nil {
			return "", err
		}
	}
	publicKey, _, err := ensurePeerKey(dirs, request.Peer)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(Offer{
		Machine:    request.Machine,
		PublicKey:  publicKey,
		SSH:        request.SSH,
		ReleaseKey: lymrelease.EncodeKey(trust.Key),
		Mode:       request.Mode,
	})
	if err != nil {
		return "", fmt.Errorf("encode offer: %w", err)
	}
	return offerTokenPrefix + base64.RawURLEncoding.EncodeToString(data), nil
}

// ReadOffer decodes an offer token and checks that it names a machine, a public key and a release key.
func ReadOffer(token string) (Offer, error) {
	const wayForward = "run a fresh `lym peer offer <machine>` on the other machine and take its token"
	encoded, ok := strings.CutPrefix(strings.TrimSpace(token), offerTokenPrefix)
	if !ok {
		return Offer{}, fmt.Errorf("the offer token does not start with %q: %s", offerTokenPrefix, wayForward)
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Offer{}, fmt.Errorf("the offer token does not decode (%w): %s", err, wayForward)
	}
	var offer Offer
	if err := json.Unmarshal(data, &offer); err != nil {
		return Offer{}, fmt.Errorf("the offer token holds no offer (%w): %s", err, wayForward)
	}
	if err := validateMachineName(offer.Machine); err != nil {
		return Offer{}, fmt.Errorf("the offer token names no usable machine (%w): %s", err, wayForward)
	}
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(offer.PublicKey)); err != nil {
		return Offer{}, fmt.Errorf("the offer token holds no public key (%w): %s", err, wayForward)
	}
	if _, err := lymrelease.ParseKey(offer.ReleaseKey); err != nil {
		return Offer{}, fmt.Errorf("the offer token holds no release key (%w): %s", err, wayForward)
	}
	return offer, nil
}

// validateMachineName refuses a name that cannot be part of a key file's name.
func validateMachineName(name string) error {
	if !machineNamePattern.MatchString(name) {
		return fmt.Errorf("machine name %q must start with a letter or digit and hold only letters, digits, '.', '_' and '-'", name)
	}
	return nil
}

// requireTrust returns the release key this machine trusts, refusing when it trusts none.
func requireTrust(dirs Dirs) (lymrelease.Trust, error) {
	trust, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return lymrelease.Trust{}, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if !trusting {
		return lymrelease.Trust{}, errors.New("this machine trusts no release key: run `lym machine release trust` first")
	}
	return trust, nil
}

// peerKeyFileName returns the name of this machine's key file for peer in the credential directory.
func peerKeyFileName(peer string) string {
	return netdirs.PeerKeyPrefix + peer
}

// ensurePeerKey returns this machine's public key for peer in authorized-keys form and its private key file's name.
// It makes an ed25519 key when there is none, the private half readable by its owner alone.
func ensurePeerKey(dirs Dirs, peer string) (string, string, error) {
	credential := dirs.Release.Credential
	if err := os.MkdirAll(credential, 0o700); err != nil {
		return "", "", fmt.Errorf("make credential directory: %w", err)
	}
	// MkdirAll leaves the mode of a directory that already exists.
	if err := os.Chmod(credential, 0o700); err != nil {
		return "", "", fmt.Errorf("close credential directory: %w", err)
	}

	fileName := peerKeyFileName(peer)
	path := filepath.Join(credential, fileName)
	// The lock keeps a second creator from replacing the key whose public half the first one returned.
	held, err := filelock.Acquire(path + keyLockSuffix)
	if err != nil {
		return "", "", fmt.Errorf("lock key for peer %s: %w", peer, err)
	}
	defer held.Release()

	signer, err := readOrMakeSigner(path)
	if err != nil {
		return "", "", err
	}
	publicKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	if err := records.WriteFile(path+publicKeySuffix, []byte(publicKey+"\n"), secretFileMode); err != nil {
		return "", "", fmt.Errorf("write public key for peer %s: %w", peer, err)
	}
	return publicKey, fileName, nil
}

// readOrMakeSigner returns the signer of the private key at path, making and storing a key when there is none.
func readOrMakeSigner(path string) (ssh.Signer, error) {
	content, err := os.ReadFile(path)
	if err == nil {
		signer, err := ssh.ParsePrivateKey(content)
		if err != nil {
			return nil, fmt.Errorf("parse key %s: %w", path, err)
		}
		return signer, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read key %s: %w", path, err)
	}

	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return nil, fmt.Errorf("encode key: %w", err)
	}
	if err := records.WriteFile(path, pem.EncodeToMemory(block), secretFileMode); err != nil {
		return nil, fmt.Errorf("write key %s: %w", path, err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, fmt.Errorf("sign with key: %w", err)
	}
	return signer, nil
}
