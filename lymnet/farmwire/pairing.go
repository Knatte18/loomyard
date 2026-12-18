// pairing.go declares a farm's stored pairing with one hub, with its sole parser and the parser of a handoff.
// It also declares what a start script of an earlier build relies on.
// That is the server's command word, modes, mode flag, probe exit codes and the bootstrap request.
// A test flag of the serve mode, which only a test binary passes, is declared here too.

package farmwire

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
)

// The farm server's command word, modes, mode flag and probe exit codes.
// A start script of an earlier build relies on them.
// Such a script stays on the farm machine across builds, so none of them changes in a later build.
const (
	// FarmCommand is the lym command word ahead of a farm server mode, as in `lym farm serve`.
	FarmCommand = "farm"
	// ServeMode starts the server, which reads its pairing from stdin.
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
// A server started with it reads no pairing and serves the stored ones.
// A server of one build passes it to a server of another, so it never changes in a later build.
const SwappedFlag = "-swapped"

// SlotsFlag is the serve and probe modes' flag that named the run slots an earlier build's farm server offered.
// A server of one build passes it to a server of another on its restart after an update,
// so it never changes in a later build, and a later server takes it and ignores its count.
// The policy's approved caps size that server's pool.
const SlotsFlag = "-slots"

// TestToolchainsFlag is the serve mode's test flag.
// It names a test server's toolchain parent in place of its test root's.
// It takes effect only beside the test root flag.
const TestToolchainsFlag = "-test-toolchains"

// TestCachesFlag is the serve mode's test flag.
// It names a directory that holds a test server's language caches in place of its RAM root.
// Test servers that name one directory share their caches.
// It takes effect only beside the test root flag.
const TestCachesFlag = "-test-caches"

// BootstrapRequest opens the one line sent to the listener's address to fetch a farm server binary.
// A start script of an earlier build sends it.
// The binary's SHA-256 in hex and a newline follow it.
// The listener answers with the binary's bytes and then closes the connection.
// It closes the connection with no answer when it keeps no binary of that digest.
// The request carries no token, and its form never changes in a later build.
const BootstrapRequest = "lymfarm-bootstrap "

// ForwardReadyLine is the line the forward command of a peer's SSH login prints on its stdout.
// The command prints it once its reverse forward holds.
// The command then holds while its stdin stays open.
const ForwardReadyLine = "lymfarm-forward-ready"

// Pairing is what a farm needs to serve one hub.
type Pairing struct {
	// Hub is the hub's short name.
	Hub string `json:"hub"`
	// Token is the token both ends prove they hold, in hex.
	Token string `json:"token"`
	// SHA256 is the farm server binary's SHA-256, in hex.
	SHA256           string `json:"sha256"`
	HandshakeVersion int    `json:"handshake_version"`
	// InstallDir is the absolute install directory on the farm.
	InstallDir string `json:"install_dir"`
	// Candidates are the addresses the farm may dial the caller at.
	Candidates []string `json:"candidates"`
	// Peer is the sender machine's name as the server's policy names it.
	// A pairing an earlier build stored names none.
	Peer string `json:"peer,omitempty"`
	// Farm is the sender's name for the machine it sends the pairing to, which the server names back in its Hello.
	// The server's own machine name may differ from it, since each user of a machine may set one.
	Farm string `json:"farm,omitempty"`
	// Origin is the hub's origin repository.
	// A pairing an earlier build stored names none.
	Origin string `json:"origin,omitempty"`
	// Row is the hub's language row, its gate.scoper, which a farm that keeps rows off holds against its own list.
	// A pairing an earlier build stored names none.
	Row string `json:"row,omitempty"`
}

// hexDigits is the length in hex digits of a token and of a SHA-256.
const hexDigits = 64

// DecodePairing reads one Pairing from r and refuses one that is incomplete, naming the field.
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

// DecodeHandoff reads one Handoff from r and refuses one whose pairing is incomplete, naming the field.
// A handshake version other than HandshakeVersion decodes as it is, for the running server to act on.
func DecodeHandoff(r io.Reader) (Handoff, error) {
	var handoff Handoff
	if err := json.NewDecoder(r).Decode(&handoff); err != nil {
		return Handoff{}, fmt.Errorf("farmwire: decode the handoff: %w", err)
	}
	if handoff.HandshakeVersion <= 0 {
		return Handoff{}, fmt.Errorf("farmwire: handoff field handshake_version is missing or not positive")
	}
	if err := checkPairing(handoff.Pairing); err != nil {
		return Handoff{}, err
	}
	return handoff, nil
}

// checkPairing returns an error naming the first field of pairing that is missing or malformed.
func checkPairing(pairing Pairing) error {
	switch {
	case pairing.HandshakeVersion <= 0:
		return fmt.Errorf("farmwire: pairing field handshake_version is missing or not positive")
	case !IsHex256(pairing.Token):
		return fmt.Errorf("farmwire: pairing field token is not %d hex digits", hexDigits)
	case !IsHex256(pairing.SHA256):
		return fmt.Errorf("farmwire: pairing field sha256 is not %d hex digits", hexDigits)
	case pairing.Hub == "":
		return fmt.Errorf("farmwire: pairing field hub is empty")
	case pairing.InstallDir == "":
		return fmt.Errorf("farmwire: pairing field install_dir is empty")
	// The farm runs Linux, so its paths are slash paths on whatever machine reads the pairing.
	case !path.IsAbs(pairing.InstallDir):
		return fmt.Errorf("farmwire: pairing field install_dir %q is not absolute", pairing.InstallDir)
	case len(pairing.Candidates) == 0:
		return fmt.Errorf("farmwire: pairing field candidates is empty")
	}
	return nil
}

// IsHex256 reports whether text is 256 bits in hex, as a token and a SHA-256 are, with no other character.
func IsHex256(text string) bool {
	_, err := hex.DecodeString(text)
	return len(text) == hexDigits && err == nil
}
