// gamingfollow.go runs `lym farm gaming-follow`, which tells the Windows host at once that the operator chose anew.

package farmserve

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// gamingFollowFloor is the least wait between two reads of the record.
	gamingFollowFloor = time.Second
	// gamingFollowRecheck is the wait after which the record is read with no event, since a watch can lose one.
	gamingFollowRecheck = time.Minute
)

// followGaming writes a line to out at once, and one each time the operator's choice in the peer record changed.
// It returns nil once ctx ends, and an error once the record cannot be followed or a line cannot be written.
// after gives the waits, as time.After does.
func followGaming(ctx context.Context, dirs peerengine.Dirs, out io.Writer, after func(time.Duration) <-chan time.Time) error {
	watcher, err := watch.Watch(filepath.Dir(dirs.RecordPath()), filepath.Base(dirs.RecordPath()))
	if err != nil {
		return fmt.Errorf("watch the peer record: %w", err)
	}
	defer func() { _ = watcher.Close() }()
	var told *peerengine.GamingChoice
	for {
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return err
		}
		if choice := record.GamingChoice(); told == nil || !reflect.DeepEqual(*told, choice) {
			if _, err := fmt.Fprintln(out, "changed"); err != nil {
				return fmt.Errorf("write the change: %w", err)
			}
			told = &choice
		}
		select {
		case <-ctx.Done():
			return nil
		case <-after(gamingFollowFloor):
		}
		select {
		case <-ctx.Done():
			return nil
		case <-watcher.Events():
		case <-after(gamingFollowRecheck):
		}
	}
}

// runGamingFollowMode runs the gaming follow mode over args, the mode word alone.
// It ends with a signal, or once its standard input closes, as it does when the host's script ends.
func runGamingFollowMode(host Host, args []string) int {
	dirs, err := host.Peers()
	if err != nil {
		return fail(exitFailure, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		stop()
	}()
	if err := followGaming(ctx, dirs, os.Stdout, time.After); err != nil {
		return fail(exitFailure, args[0]+":", err)
	}
	return 0
}
