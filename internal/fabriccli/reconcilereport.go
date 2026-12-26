// reconcilereport.go turns a reconcile's pair walk and hub-wide config heal into the verb's envelope fields
// and the error that fails the verb, with the way forward a failed board commit or push names.
// It also holds the heal and the write it commits.

package fabriccli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// healHubWideConfig seeds the absent hub-wide config files of the hub at hubPath, from primeBaseDir where it holds them.
// It pulls the board first, commits what it wrote and pushes it.
// rec takes every change it made, also when it returns an error.
// A dev build in a hub that is not its sandbox changes nothing, and the heal's skipDetail says why.
func healHubWideConfig(hubPath, primeBaseDir string, rec *fabricengine.Mutations) (hubConfigHeal, error) {
	if refusal := sandboxhub.RefuseDevBuild(hubPath); refusal != nil {
		return hubConfigHeal{skipDetail: fmt.Sprintf("the hub-wide config was not reconciled: %v", refusal)}, nil
	}

	// The files are written and committed under the board write lock.
	// A commit or push failure leaves the file for the next board sync.
	boltDir := fabriclayout.BoltDir(hubPath)
	var heal hubConfigHeal
	var reconcileErr error
	bolt := fabricengine.NewBolt(boltDir)
	healed, commitErr := bolt.PullThenCommitWritten(context.Background(), []fabricengine.BoltWrite{{
		Message: "fabric reconcile: hub-wide config",
		Write: func() ([]string, error) {
			results, written, err := writeHubWideConfig(boltDir, primeBaseDir)
			if err != nil {
				reconcileErr = err
				return nil, err
			}
			heal.results = results
			return written, nil
		},
	}}, rec)
	switch {
	case reconcileErr != nil:
		return hubConfigHeal{}, reconcileErr
	case commitErr != nil && heal.results == nil:
		// The write step never ran.
		return hubConfigHeal{}, commitErr
	case commitErr != nil:
		heal.commitErr = commitErr
	case healed.Skipped != "":
		heal.skipDetail = healed.SkipDetail
	default:
		heal.pushErr = bolt.PushRecorded(fabricengine.SyncOptions{}, rec)
		if heal.pushErr == nil {
			boardengine.SettleOwedPush(boltDir)
		}
	}
	return heal, nil
}

// writeHubWideConfig seeds the absent hub-wide config files of boardDir, from primeBaseDir where it holds them.
// A board with no config first gets every reinterpretation's marker.
// It returns one result per hub-wide module and the board-relative paths it wrote.
func writeHubWideConfig(boardDir, primeBaseDir string) (results []configsync.Result, written []string, err error) {
	written, err = hubreconcile.MarkReinterpretationsOnFirstWrite(boardDir)
	if err != nil {
		return nil, nil, err
	}
	results, err = configsync.ReconcileHubWideAt(boardDir, primeBaseDir, configsync.HubWideOptions{Apply: true})
	if err != nil {
		return nil, nil, err
	}
	for _, result := range results {
		written = append(written, result.ChangedFilesRel()...)
	}
	return results, written, nil
}

// hubConfigHeal is what the hub-wide config heal of one reconcile came to.
// At most one of commitErr, skipDetail and pushErr is set.
type hubConfigHeal struct {
	// results holds one entry per hub-wide module the heal reconciled; it is nil when the write step never ran.
	results []configsync.Result
	// commitErr is the failure of the board commit that carries the written files.
	commitErr error
	// skipDetail says why the heal wrote nothing, such as a board that could not be brought up to date.
	skipDetail string
	// pushErr is the failure of the board push that follows a committed heal.
	pushErr error
}

// outcome returns the heal's hub_config_detail, empty when there is nothing to report,
// and the error a failed commit or push fails the verb with, nil for a heal that ran or was skipped.
func (heal hubConfigHeal) outcome(boltDir string) (detail string, failure error) {
	switch {
	case heal.commitErr != nil:
		detail = heal.commitErr.Error()
		return detail, hubConfigFailure(detail, heal.commitErr, boltDir)
	case heal.skipDetail != "":
		return heal.skipDetail, nil
	case heal.pushErr != nil:
		detail = fmt.Sprintf("hub-wide config committed but push failed: %v", heal.pushErr)
		return detail, hubConfigFailure(detail, heal.pushErr, boltDir)
	}
	return "", nil
}

// reconcileReport builds the reconcile verb's envelope fields from the pair walk r and the hub-wide heal.
// It also returns the error that fails the verb, nil when the reconcile succeeded.
// Each hub-wide module is listed under hub_config.
// A board file started from the template adds a warning naming that file, since it carries no custom types or labels.
//
// A pair carrying an Error is a repair this verb was asked to perform and did not,
// so it must not be reported through the success path, and its failure takes precedence over the heal's.
// The fields are the same on both paths, so a caller of a failed reconcile still learns which pair failed.
func reconcileReport(r fabriclayout.ReconcileResult, heal hubConfigHeal, boltDir string) (map[string]any, error) {
	hubConfig := make([]map[string]any, 0, len(heal.results))
	var warnings []string
	for _, result := range heal.results {
		hubConfig = append(hubConfig, map[string]any{"module": result.Module, "seed": result.Seed, "applied": result.Applied})
		module, _ := configreg.Lookup(result.Module)
		if module.HubWide && len(module.OpenMaps) > 0 && result.Seed == configsync.SeedTemplate {
			warnings = append(warnings, fmt.Sprintf(
				"%s: the prime held no copy, so custom types and labels were not carried; add them by editing that file",
				configengine.ConfigFile(boltDir, result.Module),
			))
		}
	}

	fields := map[string]any{
		"pairs":        r.Pairs,
		"warp_binding": string(r.WarpBinding),
		"hub_config":   hubConfig,
	}
	if r.WarpBindingDetail != "" {
		fields["warp_binding_detail"] = r.WarpBindingDetail
	}
	detail, healFailure := heal.outcome(boltDir)
	if detail != "" {
		fields["hub_config_detail"] = detail
	}
	if len(warnings) > 0 {
		fields["warnings"] = warnings
	}

	if pairErr := failedReconcilePairs(r.Pairs); pairErr != nil {
		return fields, pairErr
	}
	return fields, healFailure
}

// reconcileFailureWayForward words the way forward of a board commit or push failure in boardDir.
func reconcileFailureWayForward(boardDir string) string {
	return fmt.Sprintf("re-run \"lym fabric reconcile\" once the remote is reachable, or for a rejected push follow the way forward of the failed-push record `lym fabric status` prints, then run `lym board sync` for the board at %s", boardDir)
}

// reconcileFailureLine returns the way-forward clause that follows a failure's detail, led by its separator.
// It is empty when every failure in cause is a classified push failure, which already carries its own way forward.
func reconcileFailureLine(cause error, boardDir string) string {
	if !fabricengine.HasUnclassifiedFailure(cause) {
		return ""
	}
	return "; " + reconcileFailureWayForward(boardDir)
}

// hubConfigFailure returns the error that fails the verb when the hub-wide config's commit or push failed with cause.
func hubConfigFailure(detail string, cause error, boardDir string) error {
	return fmt.Errorf("fabric reconcile: %s%s", detail, reconcileFailureLine(cause, boardDir))
}

// failedReconcilePairs returns an error that summarises every pair whose reconcile step failed.
// It returns nil when every pair reconciled cleanly.
// The summary names the count and the first failing pair's worktree and reason.
func failedReconcilePairs(pairs []fabriclayout.ReconcilePairResult) error {
	var failed []fabriclayout.ReconcilePairResult
	for _, pair := range pairs {
		if pair.Error != "" {
			failed = append(failed, pair)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf(
		"reconcile could not repair %d of %d pair(s); first failure at %s: %s",
		len(failed), len(pairs), failed[0].CodeWorktree, failed[0].Error,
	)
}
