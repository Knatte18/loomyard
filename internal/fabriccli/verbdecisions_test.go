// verbdecisions_test.go covers the decisions the fabric verbs make over an engine's answer, with no git and no hub.
// It covers the reconcile verb's envelope and failure, and the merge verbs' envelope.
// It covers merge-in's in-flight implementer warning over real state files in a temp directory.
// It also covers the directory a clone creates its hub in.

package fabriccli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestReconcileReport covers the reconcile verb's envelope fields and the failure it exits non-zero with.
// The heal's detail and warnings reach the fields on both paths, and a failed pair takes precedence over a failed heal.
func TestReconcileReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const boltDir = "/hub/records"
	const wayForward = `; re-run "lym fabric reconcile" once the remote is reachable, ` +
		"or for a rejected push follow the way forward of the failed-push record `lym fabric status` prints, " +
		"then run `lym board sync` for the board at /hub/records"
	boardFromPrime := configsync.Result{Module: "board", Seed: configsync.SeedPrime, Applied: true}
	boardFromTemplate := configsync.Result{Module: "board", Seed: configsync.SeedTemplate, Applied: true}
	healthy := fabriclayout.ReconcilePairResult{CodeWorktree: "/hub/prime", Action: fabriclayout.ReconcileActionAlreadyHealthy}
	failed := fabriclayout.ReconcilePairResult{CodeWorktree: "/hub/task", Error: "adopt raw warp worktree: boom"}

	tests := []struct {
		name          string
		pairs         []fabriclayout.ReconcilePairResult
		heal          hubConfigHeal
		wantHubConfig []map[string]any
		// wantDetail is the hub_config_detail field, absent when empty.
		wantDetail string
		// wantWarnings is the warnings field, absent when nil.
		wantWarnings []string
		// wantErr is the failure's text, nil when empty.
		wantErr string
	}{
		{
			name:          "AHealFromThePrimeFailsNothing",
			pairs:         []fabriclayout.ReconcilePairResult{healthy},
			heal:          hubConfigHeal{results: []configsync.Result{boardFromPrime}},
			wantHubConfig: []map[string]any{{"module": "board", "seed": "prime", "applied": true}},
		},
		{
			name:          "ABoardStartedFromTheTemplateWarnsNamingItsFile",
			pairs:         []fabriclayout.ReconcilePairResult{healthy},
			heal:          hubConfigHeal{results: []configsync.Result{boardFromTemplate}},
			wantHubConfig: []map[string]any{{"module": "board", "seed": "template", "applied": true}},
			wantWarnings: []string{
				configengine.ConfigFile(boltDir, "board") + ": the prime held no copy, so custom types and labels were not carried; add them by editing that file",
			},
		},
		{
			name:          "ASkippedHealReportsWhyAndFailsNothing",
			pairs:         []fabriclayout.ReconcilePairResult{healthy},
			heal:          hubConfigHeal{skipDetail: "fetching origin for the board failed (boom)"},
			wantHubConfig: []map[string]any{},
			wantDetail:    "fetching origin for the board failed (boom)",
		},
		{
			name:          "ARejectedBoardCommitFailsTheVerb",
			pairs:         []fabriclayout.ReconcilePairResult{healthy},
			heal:          hubConfigHeal{results: []configsync.Result{boardFromPrime}, commitErr: errors.New("pre-commit hook declined")},
			wantHubConfig: []map[string]any{{"module": "board", "seed": "prime", "applied": true}},
			wantDetail:    "pre-commit hook declined",
			wantErr:       "fabric reconcile: pre-commit hook declined" + wayForward,
		},
		{
			name:          "ARejectedBoardPushFailsTheVerb",
			pairs:         []fabriclayout.ReconcilePairResult{healthy},
			heal:          hubConfigHeal{results: []configsync.Result{boardFromPrime}, pushErr: errors.New("pre-receive hook declined")},
			wantHubConfig: []map[string]any{{"module": "board", "seed": "prime", "applied": true}},
			wantDetail:    "hub-wide config committed but push failed: pre-receive hook declined",
			wantErr:       "fabric reconcile: hub-wide config committed but push failed: pre-receive hook declined" + wayForward,
		},
		{
			name:          "AFailedPairTakesPrecedenceOverAFailedHeal",
			pairs:         []fabriclayout.ReconcilePairResult{healthy, failed},
			heal:          hubConfigHeal{results: []configsync.Result{boardFromPrime}, pushErr: errors.New("pre-receive hook declined")},
			wantHubConfig: []map[string]any{{"module": "board", "seed": "prime", "applied": true}},
			wantDetail:    "hub-wide config committed but push failed: pre-receive hook declined",
			wantErr:       "reconcile could not repair 1 of 2 pair(s); first failure at /hub/task: adopt raw warp worktree: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result := fabriclayout.ReconcileResult{Pairs: tt.pairs, WarpBinding: fabriclayout.WarpBindingOutcomePresent}

			fields, err := reconcileReport(result, tt.heal, boltDir)

			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tt.wantErr {
				t.Errorf("reconcileReport() error = %q; want %q", gotErr, tt.wantErr)
			}
			if got := fields["pairs"]; !reflect.DeepEqual(got, tt.pairs) {
				t.Errorf("reconcileReport() pairs = %v; want %v", got, tt.pairs)
			}
			if got := fields["warp_binding"]; got != "present" {
				t.Errorf("reconcileReport() warp_binding = %v; want present", got)
			}
			if got := fields["hub_config"]; !reflect.DeepEqual(got, tt.wantHubConfig) {
				t.Errorf("reconcileReport() hub_config = %v; want %v", got, tt.wantHubConfig)
			}
			detail, hasDetail := fields["hub_config_detail"]
			if hasDetail != (tt.wantDetail != "") || (hasDetail && detail != tt.wantDetail) {
				t.Errorf("reconcileReport() hub_config_detail = %v (present %v); want %q", detail, hasDetail, tt.wantDetail)
			}
			warnings, hasWarnings := fields["warnings"]
			if hasWarnings != (tt.wantWarnings != nil) || (hasWarnings && !reflect.DeepEqual(warnings, tt.wantWarnings)) {
				t.Errorf("reconcileReport() warnings = %v (present %v); want %v", warnings, hasWarnings, tt.wantWarnings)
			}
		})
	}
}

// TestWriteMergeEnvelope covers the envelope a merge verb prints for each shape of the engine's answer.
// It also covers whether a merge-in with that answer checks for an implementer's run in flight.
// Only a conflict result carries "conflicts", and a refused conclusion lists its paths under "unresolved".
// "warnings" reaches the ok and conflict envelopes alone.
func TestWriteMergeEnvelope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const conflictError = `merge produced conflicts; resolve each listed path, mark it resolved with "lym fabric merge-stage <path>...", then run "lym fabric merge --continue"`
	warnings := []string{"an implementer is mid-run"}

	tests := []struct {
		name     string
		res      fabriclayout.MergeResult
		err      error
		warnings []string
		wantExit int
		wantErr  string
		// wantFields holds each key the envelope must carry with its value.
		wantFields map[string]any
		// wantAbsent names keys the envelope must not carry.
		wantAbsent []string
		// wantChecksInFlight is whether a merge-in with this answer reads the implementer's state.
		wantChecksInFlight bool
	}{
		{
			name:               "AConflictResultListsItsConflictsAndWarnings",
			res:                fabriclayout.MergeResult{Conflicts: []string{"a.txt", "b.txt"}},
			warnings:           warnings,
			wantExit:           1,
			wantErr:            conflictError,
			wantFields:         map[string]any{"conflicts": []any{"a.txt", "b.txt"}, "warnings": []any{"an implementer is mid-run"}},
			wantAbsent:         []string{"unresolved", "committed"},
			wantChecksInFlight: true,
		},
		{
			name:       "AConclusionRefusedWhileConflictsRemainListsThemAsUnresolved",
			res:        fabriclayout.MergeResult{Conflicts: []string{"b.txt"}},
			err:        errors.New("unresolved conflicts remain: b.txt"),
			warnings:   warnings,
			wantExit:   1,
			wantErr:    "unresolved conflicts remain: b.txt",
			wantFields: map[string]any{"unresolved": []any{"b.txt"}},
			wantAbsent: []string{"conflicts", "warnings"},
		},
		{
			name:       "AHardFailureCarriesNoMergeField",
			err:        errors.New("boom"),
			warnings:   warnings,
			wantExit:   1,
			wantErr:    "boom",
			wantAbsent: []string{"conflicts", "unresolved", "warnings", "committed", "already_up_to_date"},
		},
		{
			name:               "AMergeThatMovedHEADReportsItsCommitAndWarnings",
			res:                fabriclayout.MergeResult{Committed: true},
			warnings:           warnings,
			wantFields:         map[string]any{"committed": true, "already_up_to_date": false, "warnings": []any{"an implementer is mid-run"}},
			wantAbsent:         []string{"conflicts", "unresolved"},
			wantChecksInFlight: true,
		},
		{
			name:       "AnUpToDateMergeWithoutWarningsCarriesNoWarningsKey",
			res:        fabriclayout.MergeResult{AlreadyUpToDate: true},
			wantFields: map[string]any{"committed": false, "already_up_to_date": true},
			wantAbsent: []string{"warnings", "conflicts"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer

			exit := writeMergeEnvelope(&out, tt.res, tt.err, tt.warnings)

			if exit != tt.wantExit {
				t.Errorf("writeMergeEnvelope() exit = %d; want %d\noutput: %s", exit, tt.wantExit, out.String())
			}
			env := envelope.Decode(t, out.String())
			if env.OK != (tt.wantExit == 0) || env.Error != tt.wantErr {
				t.Errorf("writeMergeEnvelope() ok = %v, error = %q; want ok %v, error %q", env.OK, env.Error, tt.wantExit == 0, tt.wantErr)
			}
			// Every row's record is empty, so "partial" is present and false on every path.
			if env.Partial == nil || *env.Partial {
				t.Errorf("writeMergeEnvelope() partial = %v; want present and false", env.Partial)
			}
			if _, present := env.Raw["mutations"]; !present {
				t.Errorf("writeMergeEnvelope() output carries no mutations key: %s", out.String())
			}
			for key, want := range tt.wantFields {
				if got := env.Raw[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("writeMergeEnvelope() %s = %v; want %v", key, got, want)
				}
			}
			for _, key := range tt.wantAbsent {
				if got, present := env.Raw[key]; present {
					t.Errorf("writeMergeEnvelope() carries %s = %v; want no such key", key, got)
				}
			}
			if got := mergeInChecksInFlight(tt.res, tt.err); got != tt.wantChecksInFlight {
				t.Errorf("mergeInChecksInFlight() = %v; want %v", got, tt.wantChecksInFlight)
			}
		})
	}
}

// TestWebsterInFlightWarnings covers merge-in's warning over the implementer state a worktree holds.
// It names the active implementer's run while that run is in flight.
// It falls back to the arras.implementer setting when the state cannot say which implementer is active.
// It degrades to no warning when the state cannot be read.
// Each row writes real state files into a worktree of its own temp hub.
func TestWebsterInFlightWarnings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// websterState and websterOutcome are written as Webster's state.json and outcome.yaml when non-empty.
		websterState, websterOutcome string
		// weaverBegun writes a begun Weaver state.
		weaverBegun bool
		// implementerSetting is the worktree's arras.implementer setting, unset when empty.
		implementerSetting string
		// wantWarning is the one warning expected, none when empty.
		wantWarning string
	}{
		{name: "NoImplementerStateWarnsOfNothing"},
		{name: "AWebsterRunWithNoOutcomeIsInFlight", websterState: "{}\n", wantWarning: websterInFlightWarning},
		{name: "AFinishedWebsterRunIsNotInFlight", websterState: "{}\n", websterOutcome: "outcome: done\nstuck_reason: null\nbatches_done: 3\n"},
		{name: "AMalformedOutcomeDegradesToNoWarning", websterState: "{}\n", websterOutcome: "outcome: [unterminated\n"},
		{name: "ABegunWeaverRunIsInFlight", weaverBegun: true, wantWarning: weaverInFlightWarning},
		{
			name:               "TheSettingNamesWeaverBesideACorruptWebsterState",
			websterState:       "{not json",
			weaverBegun:        true,
			implementerSetting: "weaver",
			wantWarning:        weaverInFlightWarning,
		},
		{
			name:         "AnUnreadableSettingFallsBackToWebsterBesideACorruptWebsterState",
			websterState: "{not json",
			weaverBegun:  true,
			wantWarning:  websterInFlightWarning,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "prime", AnchorRel: "."}
			anchor := l.AnchorPath()
			if tt.websterState != "" {
				writeFile(t, filepath.Join(websterengine.Dir(anchor), "state.json"), tt.websterState)
			}
			if tt.websterOutcome != "" {
				writeFile(t, filepath.Join(websterengine.Dir(anchor), "outcome.yaml"), tt.websterOutcome)
			}
			if tt.weaverBegun {
				begun := &weaverengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{1: {Slug: "first"}}}}
				if err := weaverengine.SaveState(weaverengine.Dir(anchor), weaverengine.ScratchDir(anchor), begun); err != nil {
					t.Fatalf("SaveState(weaver): %v", err)
				}
			}
			if tt.implementerSetting != "" {
				writeFile(t, configengine.ConfigFile(fabriclayout.BoltDir(l.HubPath), "arras"), configengine.SparseBaseHeader)
				writeFile(t, configengine.ConfigFile(anchor, "arras"), "implementer: "+tt.implementerSetting+"\n")
			}

			got := websterInFlightWarnings(l)

			var want []string
			if tt.wantWarning != "" {
				want = []string{tt.wantWarning}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("websterInFlightWarnings() = %q; want %q", got, want)
			}
		})
	}
}

// TestCloneDestination covers the directory a clone creates its hub in:
// the cwd with no --into, a cleaned absolute --into, and a relative --into under the cwd.
func TestCloneDestination(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cwd := t.TempDir()
	elsewhere := t.TempDir()
	tests := []struct {
		name, into, want string
	}{
		{"NoIntoIsTheCwd", "", cwd},
		{"AnAbsoluteIntoIsCleaned", elsewhere + string(filepath.Separator) + "hubs" + string(filepath.Separator) + "..", elsewhere},
		{"ARelativeIntoResolvesUnderTheCwd", filepath.Join("repos", "hubs"), filepath.Join(cwd, "repos", "hubs")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := cloneDestination(cwd, tt.into); got != tt.want {
				t.Errorf("cloneDestination(%q, %q) = %q; want %q", cwd, tt.into, got, tt.want)
			}
		})
	}
}

// writeFile writes content at path, making its directory first.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
