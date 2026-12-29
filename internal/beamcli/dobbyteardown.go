// dobbyteardown.go tears down the leftover pairs the dobby starts, each by its kind, and reads each teardown's result.
// It also ends the session a beam's vanished worktree left up.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
)

// tearDownLeftovers tears down each of pairs by its kind in the background.
// opts bounds the origin reconcile that tears down the ended runs' pairs.
// It then regenerates the hub workspace file once, so it no longer lists a removed pair.
// The channel delivers once, mapping each slug to nil when its pair was removed and to the reason otherwise;
// the reason of a pair left standing on purpose is a dobbyengine.PairKeptError.
func tearDownLeftovers(prime *lymcwd.Location, pairs []dobbyengine.LeftoverPair, opts fabricengine.ReconcileOptions) <-chan map[string]error {
	result := make(chan map[string]error, 1)
	go func() {
		results := make(map[string]error, len(pairs))
		var ended []string
		for _, pair := range pairs {
			if pair.Kind == dobbyengine.LeftoverEnded {
				ended = append(ended, pair.Slug)
				continue
			}
			results[pair.Slug] = tearDownLeftover(prime, pair)
		}
		if len(ended) > 0 {
			maps.Copy(results, reconcileEnded(prime, ended, opts))
		}
		if _, err := fabricengine.RegenerateHubWorkspace(fabricengine.NewMutations(prime.HubPath), prime); err != nil {
			logger.Warn(`beamcli: the hub workspace file was not regenerated after a leftover teardown; run "lym fabric reconcile" once the cause is fixed`, "error", err)
		}
		result <- results
	}()
	return result
}

// endGoneSession returns the seam that ends the session of the beam slug in the hub of prime.
// The beam's worktree must be gone when it is called.
func endGoneSession(prime *lymcwd.Location, slug string) func() (bool, error) {
	return func() (bool, error) {
		teardown, err := pairteardown.New(prime)
		if err != nil {
			return false, err
		}
		return teardown.EndGoneSession(slug)
	}
}

// tearDownLeftover tears down one leftover pair that is not an ended run's.
// A handed-over run's local pair is removed in local mode, and an orphan's after its tips are archived.
// A landed, cancelled or halted review run's pair is torn down with its task branch on origin;
// a landed or halted review's claim is marked done, and a cancelled or halted review's batten record goes with its pair.
// The cancel chose the removal, so the cancelled run's teardown answers dirtiness with force.
// A landed run's pair is left standing while origin lacks it, its landing is still owed or what it reviews stands,
// and a halted review run's while what it reviews stands, reported by a dobbyengine.PairKeptError naming why.
// Submodule work found nowhere else keeps a handed-over, orphan or cancelled run's pair and a landed or halted review's.
// Such a pair is reported the same way.
func tearDownLeftover(prime *lymcwd.Location, pair dobbyengine.LeftoverPair) error {
	reason, err := leftoverPairStays(prime, pair)
	if err != nil {
		return err
	}
	if reason != "" {
		return &dobbyengine.PairKeptError{Reason: reason}
	}
	switch pair.Kind {
	case dobbyengine.LeftoverHandedOver:
		_, err := pairteardown.RemoveHandedOverPair(prime, pair.Slug)
		return keptOverSubmoduleWork(err)
	case dobbyengine.LeftoverOrphan:
		_, err := pairteardown.RemoveOrphanPair(context.Background(), prime, pair.Slug)
		return keptOverSubmoduleWork(err)
	}
	teardown, err := pairteardown.New(prime)
	if err != nil {
		return err
	}
	result, err := teardown.Run(context.Background(), leftoverRequest(leftoverFacts{kind: pair.Kind, slug: pair.Slug}))
	if err != nil {
		return keptOverSubmoduleWork(err)
	}
	if result.Warning != "" {
		logger.Warn("beamcli: a leftover pair is removed but its batten run record is not settled", "slug", pair.Slug, "warning", result.Warning)
	}
	return nil
}

// keptOverSubmoduleWork returns err, as a dobbyengine.PairKeptError when it says a pair stays over submodule work.
func keptOverSubmoduleWork(err error) error {
	if errors.Is(err, pairteardown.ErrSubmoduleWork) {
		return &dobbyengine.PairKeptError{Reason: err.Error()}
	}
	return err
}

// reconcileEnded runs the hub-scope origin reconcile from prime, as `lym cleanup --apply` does.
// That reconcile tears down the local pair of every run origin has ended, and moves the hub's branches behind origin.
// Each entry of its mutation record is logged at Info.
// It maps each of slugs to nil when the reconcile removed its pair, and to the reason otherwise.
// opts bounds the reconcile's remote calls and its retries of an unreachable origin.
func reconcileEnded(prime *lymcwd.Location, slugs []string, opts fabricengine.ReconcileOptions) map[string]error {
	teardown, err := pairteardown.New(prime)
	if err != nil {
		return endedTeardownResults(slugs, fabriclayout.OriginReport{}, err)
	}
	report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{}, teardown.OriginSeams(pairteardown.HubSeamOptions(prime)), opts)
	for _, mutation := range report.Mutations.Entries() {
		logger.Info("beamcli: origin reconcile mutation", "kind", string(mutation.Kind), "target", mutation.Target, "detail", mutation.Detail)
	}
	return endedTeardownResults(slugs, report, err)
}

// endedTeardownResults maps each of slugs to nil when report shows its pair removed, and to the reason otherwise.
// reconcileErr is the error the reconcile behind report returned, which every slug then carries.
func endedTeardownResults(slugs []string, report fabriclayout.OriginReport, reconcileErr error) map[string]error {
	results := make(map[string]error, len(slugs))
	for _, slug := range slugs {
		results[slug] = endedTeardownResult(slug, report, reconcileErr)
	}
	return results
}

// endedTeardownResult reads slug's ended entry in report: nil when its pair was removed, and the reason otherwise.
func endedTeardownResult(slug string, report fabriclayout.OriginReport, reconcileErr error) error {
	switch {
	case reconcileErr != nil:
		return fmt.Errorf("the hub's origin reconcile failed: %w", reconcileErr)
	case report.Unreachable:
		return errors.New("origin was unreachable, so the reconcile judged no run ended")
	}
	for _, entry := range report.Entries {
		if entry.Slug != slug || entry.State != fabriclayout.EntryEnded {
			continue
		}
		switch {
		case entry.Removed:
			return nil
		case entry.Busy:
			return fmt.Errorf("its pair is busy; %s", entry.WayForward)
		case entry.Error != "":
			return fmt.Errorf("its pair's teardown failed: %s", entry.Error)
		}
	}
	return fmt.Errorf("origin's board does not show %s ended, so the reconcile left its pair; way forward: read lym batten status %s", slug, slug)
}
