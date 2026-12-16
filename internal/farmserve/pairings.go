// pairings.go keeps the server's stored pairings, one file per peer and hub.

package farmserve

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// pairingSuffix ends the name of a stored pairing's file.
const pairingSuffix = ".json"

// readNewPairing reads one pairing from r and refuses one that a server of handshake version cannot serve.
func readNewPairing(r io.Reader, version int) (farmwire.Pairing, error) {
	pairing, err := farmwire.DecodePairing(r)
	if err != nil {
		return farmwire.Pairing{}, err
	}
	return pairing, checkServable(pairing, version)
}

// checkServable returns an error naming the field of pairing that a server of handshake version cannot serve.
func checkServable(pairing farmwire.Pairing, version int) error {
	if pairing.HandshakeVersion != version {
		return fmt.Errorf("farmserve: pairing field handshake_version is %d, and this farm server speaks %d; "+
			"way forward: run `lym gate farm pair` on the hub's machine from a lym of this farm server's build",
			pairing.HandshakeVersion, version)
	}
	// The hub and peer names become directory and file names, so they must not reach outside the pairings directory.
	if !isPlainName(pairing.Hub) {
		return fmt.Errorf("farmserve: pairing field hub %q is not a plain name", pairing.Hub)
	}
	if !isPlainName(pairing.Peer) {
		return fmt.Errorf("farmserve: pairing field peer %q is not a plain name; %s", pairing.Peer, pairingWayForward)
	}
	if pairing.Origin == "" {
		return fmt.Errorf("farmserve: pairing field origin is empty; %s", pairingWayForward)
	}
	return nil
}

// pairingWayForward names the steps that give a pairing the peer and origin this farm server needs.
const pairingWayForward = "way forward: the operator runs `lym peer approve` on each of the two machines, " +
	"from a shell outside any lym session, then `lym gate farm pair` on the hub's machine from a lym of this farm server's build"

// isPlainName reports whether name is one path element that names no directory but itself.
func isPlainName(name string) bool {
	return name == filepath.Base(name) && name != ".." && name != "."
}

// storePairing writes pairing as its hub's file in its peer's directory, readable by its owner alone.
// It creates the pairings directory and the peer's.
func storePairing(installDir string, pairing farmwire.Pairing) error {
	directory := filepath.Join(pairingsDir(installDir), pairing.Peer)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("farmserve: create the pairings directory: %w", err)
	}
	path := filepath.Join(directory, pairing.Hub+pairingSuffix)
	if err := state.WriteJSON(path, path+".lock", pairing); err != nil {
		return fmt.Errorf("farmserve: store the pairing of hub %s for peer %s: %w", pairing.Hub, pairing.Peer, err)
	}
	return nil
}

// loadPairings reads every stored pairing of installDir.
// A pairing file directly under the pairings directory, as an earlier build stored them, names no peer and no origin:
// it is removed and warned about, naming the way forward.
// A file it cannot read or decode is warned about and left out, so one hub's bad file stops no other hub.
func loadPairings(installDir string) ([]farmwire.Pairing, error) {
	earlier, err := filepath.Glob(filepath.Join(pairingsDir(installDir), "*"+pairingSuffix))
	if err != nil {
		return nil, fmt.Errorf("farmserve: list the stored pairings: %w", err)
	}
	for _, path := range earlier {
		if err := os.Remove(path); err != nil {
			logger.Warn("farmserve: a pairing an earlier build stored was not removed", "path", path, "err", err)
			continue
		}
		logger.Warn("farmserve: removed a pairing an earlier build stored, which names no peer and no origin; "+
			"way forward: the operator runs the peer setup script and `lym peer approve` on each of the two machines, "+
			"from a shell outside any lym session, then `lym gate farm pair` on the hub's machine from a lym of this build",
			"path", path)
	}
	paths, err := filepath.Glob(filepath.Join(pairingsDir(installDir), "*", "*"+pairingSuffix))
	if err != nil {
		return nil, fmt.Errorf("farmserve: list the stored pairings: %w", err)
	}
	pairings := make([]farmwire.Pairing, 0, len(paths))
	for _, path := range paths {
		pairing, err := readStoredPairing(path)
		if err != nil {
			logger.Warn("farmserve: skipped a stored pairing; running `lym gate farm pair` on the hub's machine replaces it",
				"path", path, "err", err)
			continue
		}
		pairings = append(pairings, pairing)
	}
	return pairings, nil
}

// readStoredPairing reads the pairing stored in the file at path.
func readStoredPairing(path string) (farmwire.Pairing, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return farmwire.Pairing{}, err
	}
	return farmwire.DecodePairing(bytes.NewReader(data))
}

// pairingsDir returns the directory that holds the stored pairings of installDir, a directory per peer.
func pairingsDir(installDir string) string {
	return filepath.Join(installDir, lymdirs.FarmPairingsDirName)
}
