// pairing.go declares what a farm needs to serve one hub, with its sole parser.
// It also declares the server's command word, modes, mode flags and probe exit codes.
// A test flag of the serve mode, which only a test binary passes, is declared here too.

package farmwire

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
)

// The farm server's command word, modes, mode flag and probe exit codes.
// A server and a login script of one build pass them to a lym of another, so none of them changes in a later build.
const (
	// FarmCommand is the lym command word ahead of a farm server mode, as in `lym farm serve`.
	FarmCommand = "farm"
	// ServeMode starts the server.
	ServeMode = "serve"
	// ProbeMode checks the binary and the machine, and prints the binary's handshake version once both pass.
	ProbeMode = "--probe"
	// PeerServiceMode is the long-lived mode that keeps the policy file in step with the peer record.
	PeerServiceMode = "peer-service"
	// ProbeMachineExit is the probe mode's exit code when the machine fails a start probe.
	ProbeMachineExit = 4
	// ProbeBinaryExit is the probe mode's exit code when the binary fails its own self-check.
	ProbeBinaryExit = 5
	// RefuseReleaseMode records the stored release as refused and drops it, for the cause its argument gives.
	RefuseReleaseMode = "refuse-release"
	// RefusePreviousFlag is the refuse mode's flag that makes the refused release's previous release the stored one.
	RefusePreviousFlag = "-previous"
)

// SwappedFlag is the serve mode's flag with which a farm server restarts as the binary an update put in place.
// A server of one build passes it to a server of another, so it never changes in a later build.
const SwappedFlag = "-swapped"

// SlotsFlag is the serve and probe modes' flag that named the run slots an earlier build's farm server offered.
// A server of one build passes it to a server of another on its restart after an update,
// so it never changes in a later build,
// and a later server takes it and ignores its count.
// The policy sizes that server's pool.
const SlotsFlag = "-slots"

// TestToolchainsFlag is the serve mode's test flag.
// It names a test server's toolchain parent in place of its test root's.
// It takes effect only beside the test root flag.
const TestToolchainsFlag = "-test-toolchains"

// TestCachesFlag is the serve mode's test flag.
// It names a directory that holds a test server's language caches in place of its RAM root.
// The directory's path holds no symlink.
// Test servers that name one directory share their caches.
// It takes effect only beside the test root flag.
const TestCachesFlag = "-test-caches"

// Pairing is what a farm needs to serve one hub.
// It carries the hub's token, so it travels only between machines that proved who they are, and is stored nowhere.
type Pairing struct {
	// Hub is the hub's short name.
	Hub string `json:"hub"`
	// Token is the token both ends prove they hold, in hex.
	Token            string `json:"token"`
	HandshakeVersion int    `json:"handshake_version"`
	// Peer is the sender machine's name as the farm's machine knows it, which that machine sets itself.
	Peer string `json:"peer,omitempty"`
	// Farm is the sender's name for the machine it sends the pairing to, which the server names back in its hello.
	// The server's own machine name may differ from it, since each user of a machine may set one.
	Farm string `json:"farm,omitempty"`
	// Origin is the hub's origin repository.
	Origin string `json:"origin,omitempty"`
	// Row is the first of the hub's language rows, which a farm that keeps rows off holds against its own list.
	// It stands apart from the others for a peer of an earlier build, which reads one row.
	Row string `json:"row,omitempty"`
	// OtherRows are the hub's further language rows, empty for a hub of one row and from an earlier build.
	OtherRows []string `json:"other_rows,omitempty"`
}

// Rows returns every language row of the hub.
func (p Pairing) Rows() []string {
	return append([]string{p.Row}, p.OtherRows...)
}

// hexDigits is the length in hex digits of a token and of a SHA-256.
const hexDigits = 64

// DecodePairing reads one Pairing from r.
// A handshake version above HandshakeVersion decodes as it is, for the caller to act on.
func DecodePairing(r io.Reader) (Pairing, error) {
	var pairing Pairing
	if err := json.NewDecoder(r).Decode(&pairing); err != nil {
		return Pairing{}, fmt.Errorf("farmwire: decode the pairing: %w", err)
	}
	if err := checkPairing(pairing); err != nil {
		return Pairing{}, err
	}
	return pairing, nil
}

// checkPairing returns an error naming the first field of pairing that is missing or malformed.
func checkPairing(pairing Pairing) error {
	switch {
	case pairing.HandshakeVersion <= 0:
		return fmt.Errorf("farmwire: pairing field handshake_version is missing or not positive")
	case !IsHex256(pairing.Token):
		return fmt.Errorf("farmwire: pairing field token is not %d hex digits", hexDigits)
	case pairing.Hub == "":
		return fmt.Errorf("farmwire: pairing field hub is empty")
	}
	return nil
}

// IsHex256 reports whether text is 256 bits in hex, as a token and a SHA-256 are, with no other character.
func IsHex256(text string) bool {
	_, err := hex.DecodeString(text)
	return len(text) == hexDigits && err == nil
}
