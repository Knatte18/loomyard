// pairings.go keeps the server's stored pairings, one file per hub.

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

// storeNewPairing reads one pairing from r and stores it in installDir, replacing its hub's earlier one.
// A pairing it cannot serve is refused and nothing is stored.
func storeNewPairing(installDir string, r io.Reader) error {
	pairing, err := farmwire.DecodePairing(r)
	if err != nil {
		return err
	}
	if pairing.HandshakeVersion != farmwire.HandshakeVersion {
		return fmt.Errorf("farmserve: pairing field handshake_version is %d, and this lymfarm speaks %d; "+
			"way forward: paste the command `lym gate farm pair` prints from a lym installed beside this lymfarm",
			pairing.HandshakeVersion, farmwire.HandshakeVersion)
	}
	// The hub name becomes a file name, so it must not reach outside the pairings directory.
	if pairing.Hub != filepath.Base(pairing.Hub) || pairing.Hub == ".." || pairing.Hub == "." {
		return fmt.Errorf("farmserve: pairing field hub %q is not a plain name", pairing.Hub)
	}
	if err := os.MkdirAll(pairingsDir(installDir), 0o700); err != nil {
		return fmt.Errorf("farmserve: create the pairings directory: %w", err)
	}
	return storePairing(installDir, pairing)
}

// storePairing writes pairing as its hub's file, readable by its owner alone.
func storePairing(installDir string, pairing farmwire.Pairing) error {
	path := filepath.Join(pairingsDir(installDir), pairing.Hub+pairingSuffix)
	if err := state.WriteJSON(path, path+".lock", pairing); err != nil {
		return fmt.Errorf("farmserve: store the pairing of hub %s: %w", pairing.Hub, err)
	}
	return nil
}

// loadPairings reads every stored pairing of installDir.
// A file it cannot read or decode is warned about and left out, so one hub's bad file stops no other hub.
func loadPairings(installDir string) ([]farmwire.Pairing, error) {
	paths, err := filepath.Glob(filepath.Join(pairingsDir(installDir), "*"+pairingSuffix))
	if err != nil {
		return nil, fmt.Errorf("farmserve: list the stored pairings: %w", err)
	}
	pairings := make([]farmwire.Pairing, 0, len(paths))
	for _, path := range paths {
		pairing, err := readStoredPairing(path)
		if err != nil {
			logger.Warn("farmserve: skipped a stored pairing; pasting a new `lym gate farm pair` command replaces it",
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

// pairingsDir returns the directory that holds the stored pairings of installDir.
func pairingsDir(installDir string) string {
	return filepath.Join(installDir, lymdirs.FarmPairingsDirName)
}
