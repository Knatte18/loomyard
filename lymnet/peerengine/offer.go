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
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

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

// sshdDialBound bounds the wait for an sshd on the loopback address.
const sshdDialBound = 2 * time.Second

// packageNamePattern is the form of a Debian package name, which a root script can hold as one word.
// It refuses a trailing hyphen, which apt-get reads as a request to remove the package.
var packageNamePattern = regexp.MustCompile("^[a-z0-9][a-z0-9+.-]*[a-z0-9+.]$")

// Offer is what one machine tells another so that the other can approve it.
// It holds public data only.
type Offer struct {
	// Machine is the offering machine's name.
	Machine string `json:"machine"`
	// PublicKey is the offering machine's public key for the receiving peer, in authorized-keys form.
	PublicKey string `json:"public_key"`
	// SSH is the destination the offering machine takes inbound connections at.
	// It is empty when the machine takes none or cannot name its host.
	SSH string `json:"ssh,omitempty"`
	// SSHUser is the login user of a machine that takes inbound connections and cannot name its host.
	SSHUser string `json:"ssh_user,omitempty"`
	// SSHPort is the port that goes with SSHUser.
	SSHPort string `json:"ssh_port,omitempty"`
	// ReleaseKey is the release public key the offering machine trusts, in standard base64.
	// It is empty when the machine trusts none.
	ReleaseKey string `json:"release_key,omitempty"`
	// Mode is how the offering machine serves.
	Mode Mode `json:"mode"`
	// Hubs are the offering machine's hubs that admit the receiving peer.
	Hubs []OfferHub `json:"hubs,omitempty"`
}

// OfferHub is one hub an offer names, with the OS packages a machine needs to run its work.
type OfferHub struct {
	// Origin is the hub's origin repository.
	Origin string `json:"origin"`
	// Packages are the hub's configured farm packages and the system packages of its farm toolchains.
	Packages []string `json:"packages,omitempty"`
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
	// The root steps read its port there.
	FarmUser bool
	// Hubs are this machine's hubs that admit the peer.
	Hubs []OfferHub
	// SSHUser and SSHPort name the login of a machine that cannot name its host, in place of SSH.
	SSHUser string
	SSHPort string
}

// BuildOffer returns the offer for request.Peer, making this machine's key for that peer when it has none.
// The offer names the release key this machine trusts, and none when it trusts none.
// It refuses a hub that names a package which is no Debian package name.
// With request.FarmUser set, it also stores a changed request.SSH under the record's lock.
// It stores only a destination that logs in as the farm user and names a numeric port from 1 to 65535.
func BuildOffer(dirs Dirs, request OfferRequest) (Offer, error) {
	if err := validateMachineName(request.Peer); err != nil {
		return Offer{}, err
	}
	if err := checkRequestPackages(request.Hubs); err != nil {
		return Offer{}, err
	}
	trust, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return Offer{}, fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if request.FarmUser && request.SSH != "" {
		if err := storeSetupDestination(dirs, request.SSH); err != nil {
			return Offer{}, err
		}
	}
	publicKey, _, err := ensurePeerKey(dirs, request.Peer)
	if err != nil {
		return Offer{}, err
	}
	offer := Offer{
		Machine:   request.Machine,
		PublicKey: publicKey,
		SSH:       request.SSH,
		SSHUser:   request.SSHUser,
		SSHPort:   request.SSHPort,
		Mode:      request.Mode,
		Hubs:      request.Hubs,
	}
	if trusting {
		offer.ReleaseKey = lymrelease.EncodeKey(trust.Key)
	}
	return offer, nil
}

// EncodeOffer returns offer as an offer token.
func EncodeOffer(offer Offer) (string, error) {
	data, err := json.Marshal(offer)
	if err != nil {
		return "", fmt.Errorf("encode offer: %w", err)
	}
	return offerTokenPrefix + base64.RawURLEncoding.EncodeToString(data), nil
}

// MakeOffer returns the token of the offer BuildOffer builds for request.
// The key a handed-out token names stays: it is no longer counted among the keys discovery made and may remove.
func MakeOffer(dirs Dirs, request OfferRequest) (string, error) {
	if err := validateMachineName(request.Peer); err != nil {
		return "", err
	}
	// A refused offer leaves no key behind.
	if err := checkRequestPackages(request.Hubs); err != nil {
		return "", err
	}
	if err := ensureUnmarkedKey(dirs, request.Peer); err != nil {
		return "", err
	}
	offer, err := BuildOffer(dirs, request)
	if err != nil {
		return "", err
	}
	return EncodeOffer(offer)
}

// ValidPackageNames reports whether every name in names is a Debian package name.
func ValidPackageNames(names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool { return !packageNamePattern.MatchString(name) })
}

// WithHost returns the offer with its destination formed from host, for an offer that names a login and no host.
// It returns any other offer unchanged.
func (o Offer) WithHost(host string) Offer {
	if o.SSH == "" && o.SSHUser != "" {
		o.SSH = "ssh://" + o.SSHUser + "@" + net.JoinHostPort(host, o.SSHPort)
	}
	return o
}

// OfferLogin returns the login user and port an offer of the machine of record names, serving in mode.
// A farm-user machine names the farm user.
// Any other names operator only while sshdAnswers says an sshd listens on the recorded port, and empty strings otherwise.
// It refuses a serving machine that records no port.
func OfferLogin(record Record, mode Mode, operator string, sshdAnswers bool) (user, port string, err error) {
	port, recorded := record.SetupPort()
	switch {
	case !recorded && mode == ModeNone:
		return "", "", nil
	case !recorded:
		return "", "", errors.New("this machine records no SSH port yet; way forward: run `lym peer start`, which records it")
	case mode == ModeFarmUser:
		return netdirs.FarmUserName, port, nil
	case !sshdAnswers:
		return "", "", nil
	}
	return operator, port, nil
}

// SSHDAnswers reports whether a TCP connection to the loopback address at port opens within two seconds.
func SSHDAnswers(port string) bool {
	connection, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), sshdDialBound)
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

// checkPackages refuses a hub that names a package which is no Debian package name.
func checkPackages(hubs []OfferHub) error {
	for _, hub := range hubs {
		for _, name := range hub.Packages {
			if !packageNamePattern.MatchString(name) {
				return fmt.Errorf("hub %s names the package %q, which is no Debian package name", hub.Origin, name)
			}
		}
	}
	return nil
}

// checkRequestPackages refuses a request whose hub names a package that is no Debian package name.
func checkRequestPackages(hubs []OfferHub) error {
	if err := checkPackages(hubs); err != nil {
		return fmt.Errorf("%w; way forward: correct the name in that hub's gate.farm.packages "+
			"or in the language row that names it, then run the same command again", err)
	}
	return nil
}

// ReadOffer decodes an offer token and checks that it names a machine and a public key.
// It also checks the release key, when the token names one, and each hub's origin and packages.
// It returns each hub's origin trimmed and without credentials, and the release key in its canonical encoding.
// It refuses a hub origin with a character that does not print, which would rewrite the text the approval shows.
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
	if offer.ReleaseKey != "" {
		key, err := lymrelease.ParseKey(offer.ReleaseKey)
		if err != nil {
			return Offer{}, fmt.Errorf("the offer token holds no release key (%w): %s", err, wayForward)
		}
		// The base64 decoder accepts embedded newlines, which the approval would print.
		offer.ReleaseKey = lymrelease.EncodeKey(key)
	}
	for i, hub := range offer.Hubs {
		origins, err := cleanOrigins([]string{hub.Origin})
		if err != nil {
			return Offer{}, fmt.Errorf("the offer token names a hub with no origin (%w): %s", err, wayForward)
		}
		if strings.IndexFunc(origins[0], func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return Offer{}, fmt.Errorf("the offer of machine %s names a hub origin with a character that does not print; "+
				"way forward: the operator of %s corrects that hub's origin there, then %s", offer.Machine, offer.Machine, wayForward)
		}
		offer.Hubs[i].Origin = origins[0]
	}
	if err := checkPackages(offer.Hubs); err != nil {
		return Offer{}, fmt.Errorf("the offer of machine %s is refused: %w; way forward: the operator of %s corrects "+
			"that hub's farm packages there, then %s", offer.Machine, err, offer.Machine, wayForward)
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
