// offer.go makes and reads what a machine says of itself to a peer and keeps this machine's SSH key for each peer.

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

// Offer is what one machine says of itself to one peer over their link.
// It holds public data only.
type Offer struct {
	// Machine is the sending machine's name.
	Machine string `json:"machine"`
	// PublicKey is the sending machine's public key for the receiving peer, in authorized-keys form.
	PublicKey string `json:"public_key"`
	// SSH is the destination the sending machine takes inbound connections at.
	// It is empty when the machine takes none or cannot name its host.
	SSH string `json:"ssh,omitempty"`
	// SSHUser is the login user of a machine that takes inbound connections and cannot name its host.
	SSHUser string `json:"ssh_user,omitempty"`
	// SSHPort is the port that goes with SSHUser.
	SSHPort string `json:"ssh_port,omitempty"`
	// ReleaseKey is the release public key the sending machine trusts, in standard base64.
	// It is empty when the machine trusts none.
	ReleaseKey string `json:"release_key,omitempty"`
	// Mode is how the sending machine serves.
	Mode Mode `json:"mode"`
	// Hubs are the sending machine's hubs that admit the receiving peer.
	Hubs []OfferHub `json:"hubs,omitempty"`
	// Send says the sending machine may send tier runs.
	Send bool `json:"send,omitempty"`
	// Farms says the sending machine runs tier runs for the receiving peer.
	Farms bool `json:"farms,omitempty"`
}

// OfferHub is one hub a machine names, with the OS packages a machine needs to run its work.
type OfferHub struct {
	// Origin is the hub's origin repository.
	Origin string `json:"origin"`
	// Packages are the hub's configured farm packages and the system packages of its farm toolchains.
	Packages []string `json:"packages,omitempty"`
}

// OfferRequest names what BuildOffer puts in what a machine says of itself.
type OfferRequest struct {
	// Machine is this machine's name.
	Machine string
	// Peer is the machine it is said to.
	Peer string
	// SSH is the destination this machine takes inbound connections at, empty when it takes none.
	SSH string
	// Mode is how this machine serves.
	Mode Mode
	// Hubs are this machine's hubs that admit the peer.
	Hubs []OfferHub
	// SSHUser and SSHPort name the login of a machine that cannot name its host, in place of SSH.
	SSHUser string
	SSHPort string
	// Send says this machine may send tier runs.
	Send bool
	// Farms says this machine runs tier runs for Peer.
	Farms bool
}

// BuildOffer returns what this machine says of itself to request.Peer.
// It makes this machine's key for that peer when it has none.
// It names the release key this machine trusts, and none when it trusts none.
// It refuses a hub that names a package which is no Debian package name.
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
		Send:      request.Send,
		Farms:     request.Farms,
	}
	if trusting {
		offer.ReleaseKey = lymrelease.EncodeKey(trust.Key)
	}
	return offer, nil
}

// EncodeOffer returns offer as the token that travels on a link.
func EncodeOffer(offer Offer) (string, error) {
	data, err := json.Marshal(offer)
	if err != nil {
		return "", fmt.Errorf("encode offer: %w", err)
	}
	return offerTokenPrefix + base64.RawURLEncoding.EncodeToString(data), nil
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

// OfferLogin returns the login user and port the machine of record names to its peers, serving in mode.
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

// ReadOffer decodes a token from a link and checks that it names a machine and a public key.
// It also checks the release key, when the token names one, and each hub's origin and packages.
// It returns each hub's origin trimmed and without credentials, and the release key in its canonical encoding.
// It refuses a hub origin with a character that does not print, which would rewrite the text a list shows.
func ReadOffer(token string) (Offer, error) {
	const wayForward = "way forward: run `lym peer start` on both machines with the same release of lym"
	encoded, ok := strings.CutPrefix(strings.TrimSpace(token), offerTokenPrefix)
	if !ok {
		return Offer{}, fmt.Errorf("what the peer says of itself does not start with %q; %s", offerTokenPrefix, wayForward)
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Offer{}, fmt.Errorf("what the peer says of itself does not decode (%w); %s", err, wayForward)
	}
	var offer Offer
	if err := json.Unmarshal(data, &offer); err != nil {
		return Offer{}, fmt.Errorf("what the peer says of itself does not parse (%w); %s", err, wayForward)
	}
	if err := validateMachineName(offer.Machine); err != nil {
		return Offer{}, fmt.Errorf("the peer names no usable machine (%w); %s", err, wayForward)
	}
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(offer.PublicKey)); err != nil {
		return Offer{}, fmt.Errorf("the peer names no public key (%w); %s", err, wayForward)
	}
	if offer.ReleaseKey != "" {
		key, err := lymrelease.ParseKey(offer.ReleaseKey)
		if err != nil {
			return Offer{}, fmt.Errorf("the peer names no release key (%w); %s", err, wayForward)
		}
		// The base64 decoder accepts embedded newlines, which a list would print.
		offer.ReleaseKey = lymrelease.EncodeKey(key)
	}
	for i, hub := range offer.Hubs {
		origin, err := cleanOrigin(hub.Origin)
		if err != nil {
			return Offer{}, fmt.Errorf("the peer names a hub with no origin (%w); %s", err, wayForward)
		}
		if strings.IndexFunc(origin, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return Offer{}, fmt.Errorf("machine %s names a hub origin with a character that does not print; "+
				"way forward: the operator of %s corrects that hub's origin there", offer.Machine, offer.Machine)
		}
		offer.Hubs[i].Origin = origin
	}
	if err := checkPackages(offer.Hubs); err != nil {
		return Offer{}, fmt.Errorf("what machine %s says of itself is refused: %w; way forward: the operator of %s corrects "+
			"that hub's farm packages there", offer.Machine, err, offer.Machine)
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
	fileName := peerKeyFileName(peer)
	publicKey, err := ensureKey(dirs, fileName)
	if err != nil {
		return "", "", fmt.Errorf("the key for peer %s: %w", peer, err)
	}
	return publicKey, fileName, nil
}

// ensureKey returns the public half, in authorized-keys form, of the key fileName in the credential directory.
// It makes an ed25519 key when there is none, the private half readable by its owner alone.
func ensureKey(dirs Dirs, fileName string) (string, error) {
	credential := dirs.Release.Credential
	if err := os.MkdirAll(credential, 0o700); err != nil {
		return "", fmt.Errorf("make credential directory: %w", err)
	}
	// MkdirAll leaves the mode of a directory that already exists.
	if err := os.Chmod(credential, 0o700); err != nil {
		return "", fmt.Errorf("close credential directory: %w", err)
	}

	path := filepath.Join(credential, fileName)
	// The lock keeps a second creator from replacing the key whose public half the first one returned.
	held, err := filelock.Acquire(path + keyLockSuffix)
	if err != nil {
		return "", fmt.Errorf("lock key %s: %w", path, err)
	}
	defer held.Release()

	signer, err := readOrMakeSigner(path)
	if err != nil {
		return "", err
	}
	publicKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	if written, err := os.ReadFile(path + publicKeySuffix); err == nil && string(written) == publicKey+"\n" {
		return publicKey, nil
	}
	if err := records.WriteFile(path+publicKeySuffix, []byte(publicKey+"\n"), secretFileMode); err != nil {
		return "", fmt.Errorf("write public key %s: %w", path, err)
	}
	return publicKey, nil
}

// PeerPrivateKey returns this machine's private key for peer, which must have been made already.
func PeerPrivateKey(dirs Dirs, peer string) (ed25519.PrivateKey, error) {
	if err := validateMachineName(peer); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(dirs.KeyPath(peer))
	if err != nil {
		return nil, fmt.Errorf("read the key for peer %s: %w", peer, err)
	}
	parsed, err := ssh.ParseRawPrivateKey(content)
	if err != nil {
		return nil, fmt.Errorf("parse the key for peer %s: %w", peer, err)
	}
	private, ok := parsed.(*ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("the key for peer %s in %s is no ed25519 key", peer, dirs.KeyPath(peer))
	}
	return *private, nil
}

// PeerKeyText returns key in authorized-keys form, the form a record holds a peer's key in.
func PeerKeyText(key ed25519.PublicKey) (string, error) {
	public, err := ssh.NewPublicKey(key)
	if err != nil {
		return "", fmt.Errorf("encode a peer's public key: %w", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))), nil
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
