// engineworktree.go tells a launching engine the worktree its sessions run in, as a shuttleengine.Worktree.

package hubgeom

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// EngineWorktree builds the shuttleengine.Worktree an engine is told for the worktree at l.
// Its Kind is prime when l is the hub's prime, beam when l's pair is a beam, and task otherwise.
// A worktree whose prime read fails is taken as the prime, so a worktree of unknown kind is never treated as a task's.
// A failed beam read is taken as a task, and both failures are logged at Warn.
// Its Account reads the worktree's account and the place that set it when called, and does nothing before.
func EngineWorktree(l *lymcwd.Location) shuttleengine.Worktree {
	kind := engineWorktreeKind(l)
	return shuttleengine.Worktree{
		Name:       l.WorktreeName,
		Kind:       kind,
		AccountDir: fabriclayout.ClaudeAccountsDir(l.HubPath),
		Account: func(pin string) (shuttleengine.WorktreeAccount, error) {
			return worktreeAccount(l, kind, pin)
		},
	}
}

// worktreeAccount reads the account of the worktree at l of the told kind, with the place that set it.
// A task's account is its pin, else the one its chain up the board's project links resolves for a task.
// The prime's and a beam's is its orch's: its own beam.account, else the nearest place above's.
// A task's own worktree files never set the value; its board entry's account does.
// A beam's own worktree files do set it, also for a beam the board lacks.
// A prime that does not place, a chain that does not read and a value the key does not take are errors naming the key.
// So is a chain that reaches a beam whose worktree is not on this machine.
func worktreeAccount(l *lymcwd.Location, kind shuttleengine.WorktreeKind, pin string) (shuttleengine.WorktreeAccount, error) {
	key := configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.AccountKey)
	prime, err := PrimeWithoutGit(l)
	if err != nil {
		return shuttleengine.WorktreeAccount{}, fmt.Errorf("hubgeom: place the prime to read %s of %q: %w", key, l.WorktreeName, err)
	}
	slug := l.WorktreeName
	if kind == shuttleengine.WorktreePrime || slug == prime.WorktreeName {
		slug = ""
	}
	chain, err := TaskSettingChain(prime, slug)
	if err != nil {
		return shuttleengine.WorktreeAccount{}, fmt.Errorf("hubgeom: read %s of %q: %w", key, l.WorktreeName, err)
	}
	// A chain built for a slug the board lacks takes its head for a task, which a beam is not.
	if kind == shuttleengine.WorktreeBeam {
		chain.Places[0].Entry = false
	}
	if kind == shuttleengine.WorktreeTask {
		chain.Pin = pin
	}
	value, place, err := dobbyengine.LookupAccount(chain)
	if err != nil {
		return shuttleengine.WorktreeAccount{}, fmt.Errorf("hubgeom: read %s of %q: %w", key, l.WorktreeName, err)
	}
	return shuttleengine.WorktreeAccount{Value: value, Place: place}, nil
}

// engineWorktreeKind reads l's kind for EngineWorktree.
func engineWorktreeKind(l *lymcwd.Location) shuttleengine.WorktreeKind {
	prime, err := IsPrime(l)
	if err != nil {
		logger.Warn("hubgeom: could not tell whether the worktree is the prime, so it is taken as the prime", "worktree", l.WorktreeName, "err", err)
		return shuttleengine.WorktreePrime
	}
	if prime {
		return shuttleengine.WorktreePrime
	}
	beam, err := pairIsBeam(l)
	if err != nil {
		logger.Warn("hubgeom: could not tell whether the pair is a beam, so it is taken as a task", "worktree", l.WorktreeName, "err", err)
		return shuttleengine.WorktreeTask
	}
	if beam {
		return shuttleengine.WorktreeBeam
	}
	return shuttleengine.WorktreeTask
}
