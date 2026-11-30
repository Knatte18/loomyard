// pairing.go declares a farm's stored pairing with one hub and its sole parser,
// and the command line that opens a run on the farm machine.

package farmwire

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
)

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
}

// WSLAsRoot is the Windows command line that opens a run as root in the farm machine's Linux distribution.
// The command to run follows it.
const WSLAsRoot = "wsl -d Ubuntu -u root --"

// hexDigits is the length in hex digits of a token and of a SHA-256.
const hexDigits = 64

// DecodePairing reads one Pairing from r and refuses one that is incomplete, naming the field.
// A handshake version above HandshakeVersion decodes as it is, for the caller to act on.
func DecodePairing(r io.Reader) (Pairing, error) {
	var pairing Pairing
	if err := json.NewDecoder(r).Decode(&pairing); err != nil {
		return Pairing{}, fmt.Errorf("farmwire: decode the pairing: %w", err)
	}
	switch {
	case pairing.HandshakeVersion <= 0:
		return Pairing{}, fmt.Errorf("farmwire: pairing field handshake_version is missing or not positive")
	case !isHex(pairing.Token):
		return Pairing{}, fmt.Errorf("farmwire: pairing field token is not %d hex digits", hexDigits)
	case !isHex(pairing.SHA256):
		return Pairing{}, fmt.Errorf("farmwire: pairing field sha256 is not %d hex digits", hexDigits)
	case pairing.Hub == "":
		return Pairing{}, fmt.Errorf("farmwire: pairing field hub is empty")
	case pairing.InstallDir == "":
		return Pairing{}, fmt.Errorf("farmwire: pairing field install_dir is empty")
	// The farm runs Linux, so its paths are slash paths on whatever machine reads the pairing.
	case !path.IsAbs(pairing.InstallDir):
		return Pairing{}, fmt.Errorf("farmwire: pairing field install_dir %q is not absolute", pairing.InstallDir)
	case len(pairing.Candidates) == 0:
		return Pairing{}, fmt.Errorf("farmwire: pairing field candidates is empty")
	}
	return pairing, nil
}

// isHex reports whether text is exactly hexDigits hex digits.
func isHex(text string) bool {
	_, err := hex.DecodeString(text)
	return len(text) == hexDigits && err == nil
}
