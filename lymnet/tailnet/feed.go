// feed.go keeps in a file the tailnet status another host hands this machine.
// It also chooses whether a status comes from that file or from the program here.

package tailnet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
)

// ErrStaleFeed reports that no status feed lies there, or one older than three minutes.
var ErrStaleFeed = errors.New("tailnet: the status feed of the Windows host is missing or older than three minutes")

const (
	// feedLimit is the most bytes of a status a feed takes.
	feedLimit = 4 << 20
	// feedMaxAge is the age past which a feed says nothing of the tailnet.
	feedMaxAge = 3 * time.Minute
	// feedMode keeps the feed to the user who writes and reads it.
	feedMode = 0o600
)

// WriteFeed reads one output of `tailscale status --json` from status and writes it to path atomically.
// A refused status leaves the file as it was.
func WriteFeed(path string, status io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(status, feedLimit+1))
	if err != nil {
		return fmt.Errorf("tailnet: read the status to feed: %w", err)
	}
	if len(data) > feedLimit {
		return fmt.Errorf("tailnet: the status to feed holds more than %d bytes", feedLimit)
	}
	if _, err := Parse(data); err != nil {
		return err
	}
	if err := records.WriteFile(path, data, feedMode); err != nil {
		return fmt.Errorf("tailnet: write the status feed: %w", err)
	}
	return nil
}

// ReadFeed returns the status in the feed at path.
// It returns ErrStaleFeed when the file is missing, or was last written more than three minutes before now.
func ReadFeed(path string, now time.Time) (Status, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{}, ErrStaleFeed
	}
	if err != nil {
		return Status{}, fmt.Errorf("tailnet: look up the status feed: %w", err)
	}
	if now.Sub(info.ModTime()) > feedMaxAge {
		return Status{}, ErrStaleFeed
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Status{}, fmt.Errorf("tailnet: read the status feed: %w", err)
	}
	return Parse(data)
}

// Installed reports whether the `tailscale` program is installed on this machine.
func Installed() bool {
	_, err := exec.LookPath("tailscale")
	return err == nil
}

// Reader returns a function that reads the tailnet status.
// With hiddenSource it reads the feed at feedPath,
// and returns ErrStaleFeed when that file is missing or was last written more than three minutes ago;
// otherwise it runs `tailscale status --json`, and returns ErrNoTailscale when the program is not installed.
func Reader(feedPath string, hiddenSource bool) func(ctx context.Context) (Status, error) {
	if !hiddenSource {
		return Read
	}
	return func(context.Context) (Status, error) {
		return ReadFeed(feedPath, time.Now())
	}
}
