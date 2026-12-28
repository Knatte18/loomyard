// dobbypushsummary.go fills the reads of the prime's dobby's push summary over a hub.
// It covers the push ledger, the refused pushes with their way forward, and the waits the summary lists.

package beamcli

import (
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
)

// hubPushSummary returns the reads of the push summary over the hub of prime.
// parents answers the parent of each run the waits list.
func hubPushSummary(prime *lymcwd.Location, parents *battencli.DobbyParents) dobbyengine.PushSummaryDeps {
	var timingWarnings, unreadableWaits, unreadableBeams logger.EpisodeSet
	return dobbyengine.PushSummaryDeps{
		Ledger: func() (map[pushledger.Key]pushledger.Entry, error) { return pushledger.List(prime.HubPath) },
		Refused: func(key pushledger.Key, entry pushledger.Entry) (string, bool, error) {
			return refusedPushWayForward(prime, key, entry)
		},
		Waits: func() ([]dobbyengine.RunView, error) { return hubDriveWaits(prime, parents, &unreadableWaits) },
		BeamCatchUpWaits: func() (map[string]dobbyengine.CatchUpWait, error) {
			return hubBeamCatchUpWaits(prime, &unreadableBeams)
		},
		Threshold: func() (time.Duration, error) {
			config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
			if err != nil {
				return 0, err
			}
			timing, warnings := config.PushTiming()
			for _, warning := range warnings {
				timingWarnings.Fail(warning, "beamcli: "+warning)
			}
			return timing.NoticeAfter, nil
		},
		BoardSync: fabriccore.PushStep(fabriclayout.FailedPush{Repo: fabriclayout.RepoBolt}, nil),
	}
}

// refusedPushWayForward reports whether a refused push stands on the target of key, and returns its way forward.
// A pair whose worktree is gone reads as not refused.
func refusedPushWayForward(prime *lymcwd.Location, key pushledger.Key, entry pushledger.Entry) (string, bool, error) {
	var target runpusher.Target
	switch key {
	case pushledger.BoardKey:
		target = runpusher.BoardTarget(prime)
	case pushledger.LandingKey:
		target = runpusher.LandingTarget(prime)
	default:
		if entry.Worktree == "" {
			return "", false, nil
		}
		if present, err := fileExists(entry.Worktree); err != nil || !present {
			return "", false, err
		}
		name := filepath.Base(entry.Worktree)
		location, err := lymcwd.NamedWorktree(prime.HubPath, name)
		if err != nil {
			return "", false, err
		}
		target = runpusher.Target{Location: location, Slug: entry.Slug, Pair: name != prime.WorktreeName}
	}
	refused, err := runpusher.TargetRefused(target)
	if err != nil || !refused {
		return "", false, err
	}
	records, err := fabricengine.ListFailedPushes(prime.HubPath)
	if err != nil {
		return "", false, err
	}
	for _, record := range records {
		if !fabricengine.IsPushOwed(&fabricengine.PushFailedError{Record: record}) && recordNamesTarget(record, target) {
			return fabricengine.FailedPushWayForward(record), true, nil
		}
	}
	return "read the failed-push records with `lym tender status`", true, nil
}

// recordNamesTarget reports whether the failed-push record is of a branch the target pushes.
func recordNamesTarget(record fabriclayout.FailedPush, target runpusher.Target) bool {
	primeCode := record.Repo == fabriclayout.RepoCode && record.Prime
	switch target.Kind {
	case runpusher.KindBoard:
		return record.Repo == fabriclayout.RepoBolt
	case runpusher.KindLanding:
		return primeCode
	default:
		worktree := target.Location.WorktreePath()
		return !primeCode && (record.RepoPath == worktree || record.CodeWorktree == worktree ||
			record.RepoPath == fabricengine.RecordsWorktree(target.Location))
	}
}
