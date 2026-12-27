// registrysetter.go sets a machine's entry in the `machines` map of board.json.

package boardengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// Registration is what a machine registers: its identity and the former names it drops from its entry.
type Registration struct {
	// Identity is the machine's id, current name, former names and forgotten names.
	Identity machinename.Identity
	// Forget lists the former names `lym machine name --forget-former` drops from this machine's entry.
	Forget []string
	// Context carries the network gate the registration's pull and push go through, ahead of the process's;
	// nil carries none.
	// A wait there that the context ends fails the registration with that context's error.
	// The end of the context also cancels the pull and the push.
	Context context.Context
}

// RegistrationError is the refusal of a registration or of a missing machine file directory.
type RegistrationError struct {
	Reason string
	// Machine is the registered machine's current name the registration clashes with, empty when none is involved.
	Machine    string
	WayForward string
}

// Error reads `machine registration refused: <reason>; way forward: <way forward>`.
func (e *RegistrationError) Error() string {
	return fmt.Sprintf("machine registration refused: %s; way forward: %s", e.Reason, e.WayForward)
}

// sortedIDs returns the registry's machine ids in order, so a refusal always names the same machine.
func (r Registry) sortedIDs() []string {
	return slices.Sorted(maps.Keys(r))
}

// Check returns nil when reg may be registered in r, and otherwise a *RegistrationError describing the refusal.
// A registration that passes may still change nothing.
func (r Registry) Check(reg Registration) error {
	identity := reg.Identity
	if identity.ID == "" {
		return &RegistrationError{
			Reason:     "the registration carries no machine id",
			WayForward: "take the identity from boardengine.EnsureIdentity, which always returns one",
		}
	}
	if entry, registered := r[identity.ID]; registered && entry.Name != identity.Name &&
		!slices.Contains(identity.Former, entry.Name) && !slices.Contains(identity.Forgotten, entry.Name) {
		return &RegistrationError{
			Reason: fmt.Sprintf("the registry holds this machine id as %q, which is not this machine's name %q or a name it replaced: "+
				"the machine file was copied from another machine", entry.Name, identity.Name),
			Machine:    entry.Name,
			WayForward: "run `lym machine name <new>` on this machine",
		}
	}
	for _, id := range r.sortedIDs() {
		if id == identity.ID {
			continue
		}
		other := r[id]
		for _, name := range identity.Former {
			if name == other.Name && !slices.Contains(reg.Forget, name) {
				return &RegistrationError{
					Reason:     fmt.Sprintf("this machine's former name %q is the current name of machine %q", name, other.Name),
					Machine:    other.Name,
					WayForward: fmt.Sprintf("run `lym machine name --forget-former %s` on this machine", name),
				}
			}
		}
		if identity.Name == other.Name || slices.Contains(other.Former, identity.Name) {
			return &RegistrationError{
				Reason:     fmt.Sprintf("this machine's name %q is a name of machine %q", identity.Name, other.Name),
				Machine:    other.Name,
				WayForward: "run `lym machine name <new>` on this machine",
			}
		}
	}
	return nil
}

// apply returns the registry with this registration's entry set, and whether anything changed.
// The entry takes the registration's current name.
// Its former names are the union of the entry's, the registration's and the old current name when that changed.
// The current name and reg.Forget are removed from them.
// It never overwrites another machine's entry; Check runs first.
func (r Registry) apply(reg Registration) (Registry, bool) {
	identity := reg.Identity
	next := maps.Clone(r)
	if next == nil {
		next = Registry{}
	}
	previous, registered := r[identity.ID]

	candidates := slices.Concat(previous.Former, identity.Former)
	if registered && previous.Name != "" {
		candidates = append(candidates, previous.Name)
	}
	var former []string
	for _, name := range candidates {
		if name == "" || name == identity.Name || slices.Contains(reg.Forget, name) || slices.Contains(former, name) {
			continue
		}
		former = append(former, name)
	}

	next[identity.ID] = MachineEntry{Name: identity.Name, Former: former, Unknown: previous.Unknown}
	changed := !registered || previous.Name != identity.Name || !slices.Equal(previous.Former, former)
	return next, changed
}

// errRegistered ends a registration the registry already holds, before anything is committed or pushed.
var errRegistered = errors.New("board: the registry already holds the registration")

// RegisterMachine registers reg in the board at boardDir, and reports whether it wrote.
// A registration the registry already holds writes nothing and waits for no push.
// It starts the board's background pusher when the board is ahead of origin and no skip setting leaves pushes out.
// Otherwise it commits the change and pushes it before it returns.
// A push a held board lock kept deferring returns an error that wraps ErrPushDeferred,
// and the registration then stands committed locally.
// A refusal is a *RegistrationError and writes nothing.
// An unreachable origin returns an error that wraps ErrOwnerOriginUnreachable with its detail.
// Skip settings in the environment leave out steps:
// `BOARD_SKIP_GIT` writes the board file with no pull, commit or push,
// and `BOARD_SKIP_PUSH` commits with no pull or push.
func RegisterMachine(boardDir string, reg Registration) (bool, error) {
	write := func() ([]string, error) {
		store := NewStore(boardDir)
		if err := store.Load(); err != nil {
			return nil, err
		}
		if err := store.machines.Check(reg); err != nil {
			return nil, err
		}
		next, changed := store.machines.apply(reg)
		if !changed {
			return nil, errRegistered
		}
		store.machines = next
		return saveAndRenderOwnerWrite(boardDir, store)
	}
	message := fmt.Sprintf("board: register machine %s", reg.Identity.Name)
	err := commitBoardWriteAndPush(networkContext(reg.Context), boardDir, message, write, nil)
	if errors.Is(err, errRegistered) {
		startPusherIfUnpushed(boardDir)
		return false, nil
	}
	return err == nil, err
}

// startPusherIfUnpushed starts the background pusher of the board at boardDir when the board is ahead of origin.
// Under a skip setting that leaves pushes out it starts none, and a failure is only logged.
func startPusherIfUnpushed(boardDir string) {
	if skip := ApplySkipEnv(Config{}); skip.SkipGit || skip.SkipPush {
		return
	}
	unpushed, err := fabricengine.NewBolt(boardDir).HasUnpushed()
	if err != nil {
		logger.Warn("boardengine: whether the board is ahead of origin did not read, so no board pusher is started", "path", boardDir, "error", err)
		return
	}
	if unpushed {
		startBoardPusher(boardDir)
	}
}

// commitBoardWriteAndPush commits the change write makes to the board at boardDir with message,
// and pushes the commit before it returns, unless a skip setting leaves the push out.
// beforePush, when not nil, runs once after the commit and before the push, and not at all under a skip setting.
// The pull and the pushes go through the pause gate ctx carries, else the process's.
// The end of ctx also ends a remote git call that runs under it.
// An unreachable origin returns an error that wraps ErrOwnerOriginUnreachable with its detail.
func commitBoardWriteAndPush(ctx context.Context, boardDir, message string, write func() ([]string, error), beforePush func()) error {
	cfg := ApplySkipEnv(Config{Path: boardDir})
	opts := fabricengine.SyncOptions{SkipGit: cfg.SkipGit, SkipPush: cfg.SkipPush, Context: ctx}
	bolt := fabricengine.NewBolt(boardDir)

	if cfg.SkipGit || cfg.SkipPush {
		_, _, err := bolt.CommitWritten(message, write, opts)
		return err
	}
	rec := fabricengine.NewMutations(filepath.Dir(boardDir))
	result, err := bolt.PullThenCommitWritten(ctx, []fabricengine.BoltWrite{{Message: message, Write: write}}, rec)
	AppendReplayLosses(boardDir, "", rec.TakeReplayLosses())
	if err != nil {
		return err
	}
	if err := boltSkipError(result.Skipped, result.SkipDetail, "board: the write was refused, since the board could not be brought up to date"); err != nil {
		return err
	}
	if beforePush != nil {
		beforePush()
	}
	return pushOwnerCommit(boardDir, bolt, result.Head, opts, rec, time.Sleep, false)
}
