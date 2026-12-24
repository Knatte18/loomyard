// farmtoken.go makes and reads the hub's farm token.

package gatecli

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
)

// farmTokenBytes is the length of a farm token.
const farmTokenBytes = 32

// errInvalidFarmToken says a token file holds something other than a farm token.
var errInvalidFarmToken = errors.New("holds no farm token")

// ensureFarmToken returns the token the file at path holds in hex.
// With no file it first writes a new token read from random, readable by its owner alone.
// Concurrent calls on one path return one token.
func ensureFarmToken(path string, random io.Reader) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the farm directory: %w", err)
	}
	held, err := lock.AcquireWriteLock(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("lock the farm token: %w", err)
	}
	defer held.Release()
	token, err := readFarmToken(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return token, err
	}
	token = make([]byte, farmTokenBytes)
	if _, err := io.ReadFull(random, token); err != nil {
		return nil, fmt.Errorf("draw a farm token: %w", err)
	}
	// The atomic write leaves no partial token behind, and its file is readable by its owner alone.
	if err := fsx.AtomicWriteBytes(path, []byte(hex.EncodeToString(token))); err != nil {
		return nil, fmt.Errorf("write the farm token: %w", err)
	}
	return token, nil
}

// readFarmToken returns the token the file at path holds in hex.
// With no file it returns an error wrapping fs.ErrNotExist.
// A file that holds no token gives an error wrapping errInvalidFarmToken.
func readFarmToken(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the farm token: %w", err)
	}
	token, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(token) != farmTokenBytes {
		return nil, fmt.Errorf("%s %w; way forward: remove that file, after which the next gate call makes a new one", path, errInvalidFarmToken)
	}
	return token, nil
}
